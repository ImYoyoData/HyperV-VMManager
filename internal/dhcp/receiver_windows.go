//go:build windows

package dhcp

import (
	"fmt"
	"net"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// winReceiver 直接使用 Winsock 的 WSARecvMsg，拿到每个数据包的网卡索引
// （IP_PKTINFO）。x/net/ipv4 在 Windows 上没有实现控制消息，因此不能用它。
type winReceiver struct {
	fd      windows.Handle
	ifIndex int
	once    sync.Once
}

func newReceiver(ifIndex int) (receiver, error) {
	ensureFirewallRule()
	fd, err := windows.Socket(windows.AF_INET, windows.SOCK_DGRAM, windows.IPPROTO_UDP)
	if err != nil {
		return nil, fmt.Errorf("创建 DHCP socket 失败: %w", err)
	}
	closeOnError := func(err error) (receiver, error) {
		_ = windows.Closesocket(fd)
		return nil, err
	}
	if err := windows.SetsockoptInt(fd, windows.SOL_SOCKET, windows.SO_REUSEADDR, 1); err != nil {
		return closeOnError(fmt.Errorf("设置 SO_REUSEADDR 失败: %w", err))
	}
	if err := windows.SetsockoptInt(fd, windows.SOL_SOCKET, windows.SO_BROADCAST, 1); err != nil {
		return closeOnError(fmt.Errorf("设置 SO_BROADCAST 失败: %w", err))
	}
	if err := windows.SetsockoptInt(fd, windows.IPPROTO_IP, windows.IP_PKTINFO, 1); err != nil {
		return closeOnError(fmt.Errorf("设置 IP_PKTINFO 失败: %w", err))
	}
	addr := &windows.SockaddrInet4{Port: 67}
	if err := windows.Bind(fd, addr); err != nil {
		return closeOnError(fmt.Errorf("绑定 UDP 67 失败: %w", err))
	}
	return &winReceiver{fd: fd, ifIndex: ifIndex}, nil
}

func (r *winReceiver) Receive() ([]byte, net.IP, int, error) {
	data := make([]byte, 2048)
	var name [128]byte
	var control [256]byte

	dataBuf := windows.WSABuf{Len: uint32(len(data)), Buf: &data[0]}
	controlBuf := windows.WSABuf{Len: uint32(len(control)), Buf: &control[0]}
	msg := windows.WSAMsg{
		Name:        (*syscall.RawSockaddrAny)(unsafe.Pointer(&name[0])),
		Namelen:     int32(len(name)),
		Buffers:     &dataBuf,
		BufferCount: 1,
		Control:     controlBuf,
	}
	var received uint32
	if err := windows.WSARecvMsg(r.fd, &msg, &received, nil, nil); err != nil {
		return nil, nil, 0, err
	}
	ifIndex := parsePacketInfo(control[:msg.Control.Len])
	if received == 0 {
		return nil, nil, ifIndex, fmt.Errorf("收到空 DHCP 数据包")
	}
	return data[:received], nil, ifIndex, nil
}

func (r *winReceiver) Send(data []byte, dst net.IP, port int, ifIndex int) error {
	v4 := dst.To4()
	if v4 == nil {
		return fmt.Errorf("DHCP 响应目标地址无效: %v", dst)
	}
	sa := &windows.RawSockaddrInet4{
		Family: windows.AF_INET,
		Port:   htons(uint16(port)),
	}
	copy(sa.Addr[:], v4)

	dataBuf := windows.WSABuf{Len: uint32(len(data)), Buf: &data[0]}
	msg := windows.WSAMsg{
		Name:        (*syscall.RawSockaddrAny)(unsafe.Pointer(sa)),
		Namelen:     int32(unsafe.Sizeof(*sa)),
		Buffers:     &dataBuf,
		BufferCount: 1,
	}
	var control []byte
	if ifIndex > 0 {
		// 指定从内部交换机对应的虚拟网卡发出，避免广播到物理网卡。
		control = make([]byte, 64)
		headerSize := cmsgAlignOf(int(unsafe.Sizeof(windows.WSACMSGHDR{})))
		infoSize := int(unsafe.Sizeof(windows.IN_PKTINFO{}))
		hdr := (*windows.WSACMSGHDR)(unsafe.Pointer(&control[0]))
		hdr.Level = windows.IPPROTO_IP
		hdr.Type = windows.IP_PKTINFO
		hdr.Len = uintptr(headerSize + infoSize)
		info := (*windows.IN_PKTINFO)(unsafe.Pointer(uintptr(unsafe.Pointer(hdr)) + uintptr(headerSize)))
		info.Ifindex = uint32(ifIndex)
		msg.Control = windows.WSABuf{Len: uint32(cmsgAlignOf(headerSize + infoSize)), Buf: &control[0]}
	}
	var sent uint32
	if err := windows.WSASendMsg(r.fd, &msg, 0, &sent, nil, nil); err != nil {
		// 少数系统不允许在 UDP 发送时带 IP_PKTINFO，退化为普通广播，
		// 至少保证虚拟机还能拿到地址。
		if msg.Control.Len > 0 {
			msg.Control = windows.WSABuf{}
			if fallbackErr := windows.WSASendMsg(r.fd, &msg, 0, &sent, nil, nil); fallbackErr == nil {
				return nil
			}
		}
		return err
	}
	return nil
}

func (r *winReceiver) Close() error {
	var err error
	r.once.Do(func() {
		err = windows.Closesocket(r.fd)
	})
	return err
}

func parsePacketInfo(control []byte) int {
	offset := 0
	align := cmsgAlignOf(int(unsafe.Sizeof(uintptr(0))))
	headerSize := cmsgAlignOf(int(unsafe.Sizeof(windows.WSACMSGHDR{})))
	for offset+headerSize <= len(control) {
		hdr := (*windows.WSACMSGHDR)(unsafe.Pointer(&control[offset]))
		length := int(hdr.Len)
		if length < headerSize || offset+length > len(control) {
			break
		}
		if hdr.Level == windows.IPPROTO_IP && hdr.Type == windows.IP_PKTINFO {
			if offset+headerSize+int(unsafe.Sizeof(windows.IN_PKTINFO{})) <= len(control) {
				info := (*windows.IN_PKTINFO)(unsafe.Pointer(&control[offset+headerSize]))
				return int(info.Ifindex)
			}
		}
		offset += cmsgAlignOf(length)
		if align <= 0 {
			break
		}
	}
	return 0
}

func cmsgAlignOf(length int) int {
	align := int(unsafe.Sizeof(uintptr(0)))
	return (length + align - 1) &^ (align - 1)
}

func htons(value uint16) uint16 {
	return value<<8 | value>>8
}

// ensureFirewallRule 放行内部网卡上的 DHCP 请求。Windows 防火墙默认
// 阻止入站 UDP 67，不添加规则时虚拟机会一直拿不到地址。
func ensureFirewallRule() {
	script := `
$name = 'HyperV-VMManager DHCP'
if (-not (Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue)) {
  New-NetFirewallRule -DisplayName $name -Direction Inbound -Protocol UDP -LocalPort 67 -Action Allow -Profile Any -ErrorAction SilentlyContinue | Out-Null
}
`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = cmd.Run()
}
