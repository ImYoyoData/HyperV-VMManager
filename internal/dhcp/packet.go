// Package dhcp 为内部 NAT 网络提供轻量 DHCPv4 服务。
//
// Windows 的“内部交换机 + New-NetNat”默认没有 DHCP，虚拟机必须手工配置
// 静态 IP。这里启动一个最小 DHCP 服务，按 MAC 稳定分配 NAT 网段内的地址，
// 让虚拟机保持"自动获取 IP"即可上网，同时端口映射的目标 IP 不会频繁变化。
package dhcp

import (
	"encoding/binary"
	"fmt"
	"net"
	"strings"
)

const (
	bootRequest = 1
	bootReply   = 2

	optionPad           = 0
	optionSubnetMask    = 1
	optionRouter        = 3
	optionDNS           = 6
	optionHostName      = 12
	optionDomainName    = 15
	optionBroadcast     = 28
	optionRequestedIP   = 50
	optionLeaseTime     = 51
	optionMessageType   = 53
	optionServerID      = 54
	optionMessage       = 56
	optionRenewalTime   = 58
	optionRebindingTime = 59
	optionClientID      = 61
	optionEnd           = 255

	messageDiscover = 1
	messageOffer    = 2
	messageRequest  = 3
	messageDecline  = 4
	messageAck      = 5
	messageNak      = 6
	messageRelease  = 7
	messageInform   = 8

	magicCookie = 0x63825363
)

// packet 是解析后的 DHCP 消息，只保留服务端需要的字段。
type packet struct {
	xid     [4]byte
	flags   uint16
	ciaddr  net.IP
	giaddr  net.IP
	chaddr  net.HardwareAddr
	options map[byte][]byte
}

func parsePacket(data []byte) (*packet, error) {
	if len(data) < 240 {
		return nil, fmt.Errorf("DHCP 包太短: %d 字节", len(data))
	}
	if data[0] != bootRequest {
		return nil, fmt.Errorf("不是 DHCP 请求包")
	}
	if binary.BigEndian.Uint32(data[236:240]) != magicCookie {
		return nil, fmt.Errorf("DHCP magic cookie 不正确")
	}
	hlen := int(data[2])
	if hlen <= 0 || hlen > 16 {
		hlen = 6
	}
	p := &packet{
		flags:   binary.BigEndian.Uint16(data[10:12]),
		ciaddr:  net.IPv4(data[12], data[13], data[14], data[15]).To4(),
		giaddr:  net.IPv4(data[24], data[25], data[26], data[27]).To4(),
		chaddr:  net.HardwareAddr(append([]byte(nil), data[28:28+hlen]...)),
		options: map[byte][]byte{},
	}
	copy(p.xid[:], data[4:8])

	for i := 240; i < len(data); {
		code := data[i]
		i++
		if code == optionPad {
			continue
		}
		if code == optionEnd {
			break
		}
		if i >= len(data) {
			break
		}
		length := int(data[i])
		i++
		if i+length > len(data) {
			break
		}
		p.options[code] = append([]byte(nil), data[i:i+length]...)
		i += length
	}
	return p, nil
}

func (p *packet) messageType() byte {
	if value := p.options[optionMessageType]; len(value) > 0 {
		return value[0]
	}
	return 0
}

func (p *packet) requestedIP() net.IP {
	if value := p.options[optionRequestedIP]; len(value) == 4 {
		return net.IPv4(value[0], value[1], value[2], value[3]).To4()
	}
	if p.ciaddr != nil && !p.ciaddr.Equal(net.IPv4zero) {
		return p.ciaddr.To4()
	}
	return nil
}

func (p *packet) serverIdentifier() net.IP {
	if value := p.options[optionServerID]; len(value) == 4 {
		return net.IPv4(value[0], value[1], value[2], value[3]).To4()
	}
	return nil
}

func (p *packet) hostName() string {
	if value := p.options[optionHostName]; len(value) > 0 {
		return strings.TrimSpace(string(value))
	}
	return ""
}

// buildReply 生成 OFFER/ACK/NAK 响应。
type replyOptions struct {
	messageType  byte
	yourIP       net.IP
	serverIP     net.IP
	mask         net.IPMask
	router       net.IP
	dns          []net.IP
	broadcast    net.IP
	leaseSeconds int
	message      string
}

func buildReply(req *packet, opts replyOptions) []byte {
	buf := make([]byte, 240, 400)
	buf[0] = bootReply
	buf[1] = 1 // Ethernet
	buf[2] = byte(len(req.chaddr))
	buf[3] = 0
	copy(buf[4:8], req.xid[:])
	// 大多数客户端要求广播响应；保留请求里的广播标志。
	binary.BigEndian.PutUint16(buf[10:12], req.flags)
	copy(buf[12:16], req.ciaddr.To4())
	if opts.yourIP != nil {
		copy(buf[16:20], opts.yourIP.To4())
	}
	copy(buf[20:24], opts.serverIP.To4())
	if req.giaddr != nil && !req.giaddr.Equal(net.IPv4zero) {
		copy(buf[24:28], req.giaddr.To4())
	}
	copy(buf[28:44], req.chaddr)
	binary.BigEndian.PutUint32(buf[236:240], magicCookie)

	writeByte := func(code byte, value byte) {
		buf = append(buf, code, 1, value)
	}
	writeIP := func(code byte, ip net.IP) {
		if v4 := ip.To4(); v4 != nil {
			buf = append(buf, code, 4)
			buf = append(buf, v4...)
		}
	}
	writeIPs := func(code byte, ips []net.IP) {
		values := make([]byte, 0, len(ips)*4)
		for _, ip := range ips {
			if v4 := ip.To4(); v4 != nil {
				values = append(values, v4...)
			}
		}
		if len(values) > 0 {
			buf = append(buf, code, byte(len(values)))
			buf = append(buf, values...)
		}
	}
	writeUint32 := func(code byte, value uint32) {
		var raw [4]byte
		binary.BigEndian.PutUint32(raw[:], value)
		buf = append(buf, code, 4)
		buf = append(buf, raw[:]...)
	}

	writeByte(optionMessageType, opts.messageType)
	writeIP(optionServerID, opts.serverIP)
	if opts.messageType != messageNak {
		if opts.leaseSeconds > 0 {
			writeUint32(optionLeaseTime, uint32(opts.leaseSeconds))
			writeUint32(optionRenewalTime, uint32(opts.leaseSeconds/2))
			writeUint32(optionRebindingTime, uint32(opts.leaseSeconds*7/8))
		}
		if opts.mask != nil {
			buf = append(buf, optionSubnetMask, 4)
			buf = append(buf, opts.mask...)
		}
		writeIP(optionRouter, opts.router)
		writeIPs(optionDNS, opts.dns)
		writeIP(optionBroadcast, opts.broadcast)
		buf = append(buf, optionDomainName, byte(len("hvvm.local")))
		buf = append(buf, "hvvm.local"...)
	}
	if strings.TrimSpace(opts.message) != "" {
		text := []byte(opts.message)
		if len(text) > 200 {
			text = text[:200]
		}
		buf = append(buf, optionMessage, byte(len(text)))
		buf = append(buf, text...)
	}
	buf = append(buf, optionEnd)

	// BOOTP 固定字段规定 300 字节；不足时补零，兼容老客户端。
	if len(buf) < 300 {
		buf = append(buf, make([]byte, 300-len(buf))...)
	}
	return buf
}

func cidrFromPrefix(prefix string) (net.IPNet, error) {
	_, network, err := net.ParseCIDR(strings.TrimSpace(prefix))
	if err != nil {
		return net.IPNet{}, fmt.Errorf("NAT 网段格式不正确: %w", err)
	}
	return *network, nil
}

func broadcastOf(network net.IPNet) net.IP {
	ip := network.IP.To4()
	if ip == nil {
		return nil
	}
	mask := network.Mask
	result := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		result[i] = ip[i] | ^mask[i]
	}
	return result
}

// usableRange 返回可分配给客户端的第一个和最后一个地址。
// 约定 .1 留给网关（如果主机 IP 不是 .1 则跳过主机 IP 本身）。
func usableRange(network net.IPNet, hostIP net.IP) (net.IP, net.IP) {
	base := network.IP.To4()
	if base == nil {
		return nil, nil
	}
	start := make(net.IP, 4)
	copy(start, base)
	start[3] += 2 // 跳过网络地址与网关 .1
	end := broadcastOf(network)
	if end == nil {
		return nil, nil
	}
	end = append(net.IP(nil), end...)
	end[3]--
	if hostIP != nil {
		if start.Equal(hostIP.To4()) {
			start[3]++
		}
		if end.Equal(hostIP.To4()) {
			end[3]--
		}
	}
	return start, end
}

func ipToUint32(ip net.IP) uint32 {
	v4 := ip.To4()
	if v4 == nil {
		return 0
	}
	return binary.BigEndian.Uint32(v4)
}

func uint32ToIP(value uint32) net.IP {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], value)
	return net.IP(raw[:])
}
