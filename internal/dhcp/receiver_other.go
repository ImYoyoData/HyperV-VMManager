//go:build !windows

package dhcp

import (
	"context"
	"fmt"
	"net"
	"syscall"
)

// nonWindowsReceiver 仅用于开发/测试：绑定 0.0.0.0:67，不做网卡过滤。
// 真正部署在 Windows 上时使用 receiver_windows.go 的 Winsock 实现。
type nonWindowsReceiver struct {
	conn *net.UDPConn
}

func newReceiver(_ int) (receiver, error) {
	lc := net.ListenConfig{
		Control: func(_, _ string, c syscall.RawConn) error {
			var sockErr error
			if err := c.Control(func(fd uintptr) {
				sockErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
			}); err != nil {
				return err
			}
			return sockErr
		},
	}
	packetConn, err := lc.ListenPacket(context.Background(), "udp4", "0.0.0.0:67")
	if err != nil {
		return nil, fmt.Errorf("绑定 UDP 67 失败: %w", err)
	}
	conn, ok := packetConn.(*net.UDPConn)
	if !ok {
		_ = packetConn.Close()
		return nil, fmt.Errorf("无法创建 UDP 监听")
	}
	return &nonWindowsReceiver{conn: conn}, nil
}

func (r *nonWindowsReceiver) Receive() ([]byte, net.IP, int, error) {
	data := make([]byte, 2048)
	n, addr, err := r.conn.ReadFromUDP(data)
	if err != nil {
		return nil, nil, 0, err
	}
	return data[:n], addr.IP, 0, nil
}

func (r *nonWindowsReceiver) Send(data []byte, dst net.IP, port int, _ int) error {
	_, err := r.conn.WriteToUDP(data, &net.UDPAddr{IP: dst, Port: port})
	return err
}

func (r *nonWindowsReceiver) Close() error {
	return r.conn.Close()
}
