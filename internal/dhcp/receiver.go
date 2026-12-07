package dhcp

import "net"

// receiver 抽象接收/发送，方便 Windows 使用 Winsock 控制消息，
// 其他平台退化为普通 UDP。
type receiver interface {
	// Receive 返回数据、来源地址与接收网卡索引（0 表示未知）。
	Receive() ([]byte, net.IP, int, error)
	Send(data []byte, dst net.IP, port int, ifIndex int) error
	Close() error
}
