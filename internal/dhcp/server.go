package dhcp

import (
	"fmt"
	"hash/fnv"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"hypervvmmanager/internal/applog"
)

const (
	// 租约 2 小时，续租 1 小时；足够长，避免虚拟机休眠后频繁重新申请。
	leaseDuration  = 2 * time.Hour
	dhcpClientPort = 68
)

// Network 是一条需要提供 DHCP 的 NAT 网络描述。
type Network struct {
	NATName    string `json:"natName"`
	SwitchName string `json:"switchName"`
	HostIP     string `json:"hostIP"`
	Prefix     string `json:"prefix"`
}

// Lease 是当前已分配的地址，用于在网页上展示。
type Lease struct {
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	HostName  string `json:"hostName,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}

// Status 是 DHCP 服务的运行状态。
type Status struct {
	Running       bool    `json:"running"`
	NATName       string  `json:"natName,omitempty"`
	SwitchName    string  `json:"switchName,omitempty"`
	InterfaceName string  `json:"interfaceName,omitempty"`
	HostIP        string  `json:"hostIP,omitempty"`
	Prefix        string  `json:"prefix,omitempty"`
	RangeStart    string  `json:"rangeStart,omitempty"`
	RangeEnd      string  `json:"rangeEnd,omitempty"`
	Error         string  `json:"error,omitempty"`
	Leases        []Lease `json:"leases,omitempty"`
}

type leaseEntry struct {
	ip       net.IP
	mac      net.HardwareAddr
	hostName string
	expires  time.Time
}

type server struct {
	network    Network
	ifIndex    int
	ifName     string
	serverIP   net.IP
	networkIP  net.IPNet
	rangeStart net.IP
	rangeEnd   net.IP
	dns        []net.IP
	recv       receiver

	mu       sync.Mutex
	leases   map[string]*leaseEntry // MAC -> lease
	byIP     map[string]string      // IP -> MAC
	declined map[string]time.Time
	closed   bool
}

func newServer(network Network, iface *net.Interface) (*server, error) {
	networkIP, err := cidrFromPrefix(network.Prefix)
	if err != nil {
		return nil, err
	}
	hostIP := net.ParseIP(strings.TrimSpace(network.HostIP)).To4()
	if hostIP == nil {
		return nil, fmt.Errorf("NAT 主机 IP 无效: %s", network.HostIP)
	}
	start, end := usableRange(networkIP, hostIP)
	if start == nil || end == nil || ipToUint32(start) > ipToUint32(end) {
		return nil, fmt.Errorf("NAT 网段 %s 太小，无法自动分配 IP", network.Prefix)
	}
	return &server{
		network:    network,
		ifIndex:    iface.Index,
		ifName:     iface.Name,
		serverIP:   hostIP,
		networkIP:  networkIP,
		rangeStart: start,
		rangeEnd:   end,
		dns:        []net.IP{net.ParseIP("223.5.5.5").To4(), net.ParseIP("119.29.29.29").To4()},
		leases:     map[string]*leaseEntry{},
		byIP:       map[string]string{},
		declined:   map[string]time.Time{},
	}, nil
}

func (s *server) start() error {
	recv, err := newReceiver(s.ifIndex)
	if err != nil {
		return err
	}
	s.recv = recv
	go s.loop()
	applog.Info("内部网络 DHCP 已启动：%s %s（%s - %s）", s.network.NATName, s.network.Prefix, s.rangeStart, s.rangeEnd)
	return nil
}

func (s *server) stop() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	if s.recv != nil {
		_ = s.recv.Close()
	}
}

func (s *server) loop() {
	for {
		data, _, ifIndex, err := s.recv.Receive()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			// 关闭 socket 或系统唤醒时可能出现短暂错误，稍后继续。
			applog.Warn("DHCP 接收失败: %v", err)
			time.Sleep(300 * time.Millisecond)
			continue
		}
		// 只处理来自目标内部交换机网卡的数据包，避免误应答局域网里的
		// 其他 DHCP 客户端。非 Windows 开发环境没有网卡索引，放行。
		if ifIndex != 0 && s.ifIndex != 0 && ifIndex != s.ifIndex {
			continue
		}
		s.handle(data)
	}
}

func (s *server) handle(data []byte) {
	req, err := parsePacket(data)
	if err != nil {
		return
	}
	mac := req.chaddr.String()
	s.mu.Lock()
	s.cleanupLocked()
	s.mu.Unlock()

	switch req.messageType() {
	case messageDiscover:
		ip := s.allocate(mac, req.requestedIP(), req.hostName())
		if ip == nil {
			applog.Warn("DHCP 地址池已满，无法为 %s 分配 IP", mac)
			return
		}
		s.send(req, replyOptions{
			messageType:  messageOffer,
			yourIP:       ip,
			serverIP:     s.serverIP,
			mask:         s.networkIP.Mask,
			router:       s.serverIP,
			dns:          s.dns,
			broadcast:    broadcastOf(s.networkIP),
			leaseSeconds: int(leaseDuration.Seconds()),
		})
		applog.Info("DHCP 提供地址 %s → %s（%s）", mac, ip, s.network.NATName)
	case messageRequest:
		if serverID := req.serverIdentifier(); serverID != nil && !serverID.Equal(s.serverIP) {
			// 客户端选择了别的 DHCP 服务器，释放我们之前的预留。
			s.release(mac)
			return
		}
		requested := req.requestedIP()
		if requested == nil {
			s.sendNak(req, "请求中没有 IP 地址")
			return
		}
		if !s.inPool(requested) {
			s.sendNak(req, "请求的 IP 不在内部网络网段内")
			return
		}
		if ok := s.confirm(mac, requested, req.hostName()); !ok {
			s.sendNak(req, "请求的 IP 已被占用")
			return
		}
		s.send(req, replyOptions{
			messageType:  messageAck,
			yourIP:       requested,
			serverIP:     s.serverIP,
			mask:         s.networkIP.Mask,
			router:       s.serverIP,
			dns:          s.dns,
			broadcast:    broadcastOf(s.networkIP),
			leaseSeconds: int(leaseDuration.Seconds()),
		})
		applog.Info("DHCP 分配地址 %s → %s（%s）", mac, requested, s.network.NATName)
	case messageRelease:
		s.release(mac)
	case messageDecline:
		if requested := req.requestedIP(); requested != nil {
			s.decline(requested)
		}
	case messageInform:
		s.send(req, replyOptions{
			messageType: messageAck,
			serverIP:    s.serverIP,
			mask:        s.networkIP.Mask,
			router:      s.serverIP,
			dns:         s.dns,
			broadcast:   broadcastOf(s.networkIP),
		})
	}
}

func (s *server) send(req *packet, opts replyOptions) {
	if s.recv == nil {
		return
	}
	data := buildReply(req, opts)
	// DHCP 客户端此时还没有 IP，统一广播到 255.255.255.255:68。
	if err := s.recv.Send(data, net.IPv4bcast, dhcpClientPort, s.ifIndex); err != nil {
		applog.Warn("DHCP 发送响应失败: %v", err)
	}
}

func (s *server) sendNak(req *packet, message string) {
	s.send(req, replyOptions{
		messageType: messageNak,
		serverIP:    s.serverIP,
		message:     message,
	})
}

func (s *server) inPool(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	value := ipToUint32(v4)
	return value >= ipToUint32(s.rangeStart) && value <= ipToUint32(s.rangeEnd) && !v4.Equal(s.serverIP)
}

// allocate 按 MAC 稳定分配地址：已租出的优先复用，否则从 MAC 哈希位置开始扫描。
func (s *server) allocate(mac string, requested net.IP, hostName string) net.IP {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if entry := s.leases[mac]; entry != nil {
		if now.Before(entry.expires) {
			entry.expires = now.Add(leaseDuration)
			if hostName != "" {
				entry.hostName = hostName
			}
			return entry.ip
		}
		delete(s.byIP, entry.ip.String())
		delete(s.leases, mac)
	}
	if requested != nil && s.inPool(requested) && s.ipFreeLocked(requested, mac) {
		return s.reserveLocked(mac, requested, hostName, now)
	}

	start := ipToUint32(s.rangeStart)
	end := ipToUint32(s.rangeEnd)
	size := int(end-start) + 1
	offset := hashMAC(mac) % uint32(size)
	for i := 0; i < size; i++ {
		candidate := uint32ToIP(start + (offset+uint32(i))%uint32(size))
		if s.ipFreeLocked(candidate, mac) {
			return s.reserveLocked(mac, candidate, hostName, now)
		}
	}
	return nil
}

func (s *server) confirm(mac string, requested net.IP, hostName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if entry := s.leases[mac]; entry != nil {
		if entry.ip.Equal(requested) {
			entry.expires = now.Add(leaseDuration)
			if hostName != "" {
				entry.hostName = hostName
			}
			return true
		}
		// 客户端换了地址，释放旧租约。
		delete(s.byIP, entry.ip.String())
		delete(s.leases, mac)
	}
	if !s.ipFreeLocked(requested, mac) {
		return false
	}
	s.reserveLocked(mac, requested, hostName, now)
	return true
}

func (s *server) reserveLocked(mac string, ip net.IP, hostName string, now time.Time) net.IP {
	hw, _ := net.ParseMAC(mac)
	entry := &leaseEntry{ip: append(net.IP(nil), ip...), mac: hw, hostName: hostName, expires: now.Add(leaseDuration)}
	s.leases[mac] = entry
	s.byIP[ip.String()] = mac
	return entry.ip
}

func (s *server) ipFreeLocked(ip net.IP, mac string) bool {
	key := ip.String()
	owner, used := s.byIP[key]
	if used && owner != mac {
		return false
	}
	if declined, ok := s.declined[key]; ok && time.Now().Before(declined) {
		return false
	}
	return !ip.Equal(s.serverIP)
}

func (s *server) release(mac string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.leases[mac]; entry != nil {
		delete(s.byIP, entry.ip.String())
		delete(s.leases, mac)
	}
}

func (s *server) decline(ip net.IP) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.declined[ip.String()] = time.Now().Add(10 * time.Minute)
	if mac, ok := s.byIP[ip.String()]; ok {
		delete(s.byIP, ip.String())
		delete(s.leases, mac)
	}
}

func (s *server) cleanupLocked() {
	now := time.Now()
	for mac, entry := range s.leases {
		if now.After(entry.expires) {
			delete(s.byIP, entry.ip.String())
			delete(s.leases, mac)
		}
	}
	for ip, until := range s.declined {
		if now.After(until) {
			delete(s.declined, ip)
		}
	}
}

func (s *server) leaseSnapshot() []Lease {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	items := make([]Lease, 0, len(s.leases))
	for _, entry := range s.leases {
		items = append(items, Lease{
			IP:        entry.ip.String(),
			MAC:       entry.mac.String(),
			HostName:  entry.hostName,
			ExpiresAt: entry.expires.Format(time.RFC3339),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return ipToUint32(net.ParseIP(items[i].IP)) < ipToUint32(net.ParseIP(items[j].IP))
	})
	return items
}

func (s *server) status() Status {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	status := Status{
		Running:       !closed,
		NATName:       s.network.NATName,
		SwitchName:    s.network.SwitchName,
		InterfaceName: s.ifName,
		HostIP:        s.serverIP.String(),
		Prefix:        s.network.Prefix,
		RangeStart:    s.rangeStart.String(),
		RangeEnd:      s.rangeEnd.String(),
		Leases:        s.leaseSnapshot(),
	}
	return status
}

func hashMAC(mac string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(mac)))
	return h.Sum32()
}

// Manager 根据当前 NAT 网络启停 DHCP 服务。
// 同一时间只会运行一个实例（Windows 客户端也只支持一个 NAT）。
type Manager struct {
	mu      sync.Mutex
	current string
	server  *server
	status  Status
}

// Apply 按最新的 NAT 网络列表启动/重启/停止 DHCP。
func (m *Manager) Apply(networks []Network) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(networks) == 0 {
		m.stopLocked()
		m.status = Status{Running: false}
		return
	}
	network := networks[0]
	key := strings.Join([]string{network.NATName, network.SwitchName, network.HostIP, network.Prefix}, "|")
	if m.server != nil && m.current == key {
		return
	}
	m.stopLocked()

	iface, err := findInterface(network.HostIP)
	if err != nil {
		// 新建 NAT 后 Windows 配置主机 IP 可能略有延迟，重试几次再判定失败。
		for attempt := 0; attempt < 6; attempt++ {
			time.Sleep(400 * time.Millisecond)
			iface, err = findInterface(network.HostIP)
			if err == nil {
				break
			}
		}
	}
	if err != nil {
		m.status = Status{
			Running:    false,
			NATName:    network.NATName,
			SwitchName: network.SwitchName,
			HostIP:     network.HostIP,
			Prefix:     network.Prefix,
			Error:      err.Error(),
		}
		applog.Warn("内部网络 DHCP 未启动: %v", err)
		return
	}
	srv, err := newServer(network, iface)
	if err != nil {
		m.status = Status{
			Running:    false,
			NATName:    network.NATName,
			SwitchName: network.SwitchName,
			HostIP:     network.HostIP,
			Prefix:     network.Prefix,
			Error:      err.Error(),
		}
		applog.Warn("内部网络 DHCP 配置失败: %v", err)
		return
	}
	if err := srv.start(); err != nil {
		m.status = Status{
			Running:       false,
			NATName:       network.NATName,
			SwitchName:    network.SwitchName,
			InterfaceName: iface.Name,
			HostIP:        network.HostIP,
			Prefix:        network.Prefix,
			Error:         fmt.Sprintf("监听 UDP 67 失败（需要管理员权限，且不能与系统 DHCP 服务冲突）: %v", err),
		}
		applog.Warn("内部网络 DHCP 启动失败: %v", err)
		return
	}
	m.server = srv
	m.current = key
	m.status = srv.status()
}

// Status 返回当前 DHCP 状态与租约。
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != nil {
		m.status = m.server.status()
	}
	if m.status.Leases == nil {
		m.status.Leases = []Lease{}
	}
	return m.status
}

func (m *Manager) stopLocked() {
	if m.server != nil {
		m.server.stop()
		m.server = nil
	}
	m.current = ""
}

// Stop 停止当前 DHCP 服务。
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked()
	m.status = Status{Running: false}
}

// findInterface 找到绑定着 NAT 主机 IP 的虚拟网卡（vEthernet (交换机名)）。
func findInterface(hostIP string) (*net.Interface, error) {
	ip := net.ParseIP(strings.TrimSpace(hostIP)).To4()
	if ip == nil {
		return nil, fmt.Errorf("NAT 主机 IP 无效: %s", hostIP)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for i := range ifaces {
		addrs, err := ifaces[i].Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.Equal(ip) {
				return &ifaces[i], nil
			}
		}
	}
	return nil, fmt.Errorf("找不到绑定 %s 的虚拟网卡，请确认内部交换机与 NAT 已创建完成", hostIP)
}
