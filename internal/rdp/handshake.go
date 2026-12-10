package rdp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// 握手超时：连不上虚拟机时不要让浏览器无限等待。
const handshakeTimeout = 15 * time.Second

// Target 描述一次中转要连接的 RDP 服务器。
type Target struct {
	Host string
	Port int
}

// Addr 返回 host:port 形式。
func (t Target) Addr() string {
	return net.JoinHostPort(t.Host, fmt.Sprint(t.Port))
}

// ParseDestination 解析浏览器给出的 destination，支持 "host"、"host:port"
// 与 "[::1]:3389"。
func ParseDestination(destination string) (Target, error) {
	destination = strings.TrimSpace(destination)
	if destination == "" {
		return Target{}, errors.New("目标地址为空")
	}
	host, port, err := net.SplitHostPort(destination)
	if err != nil {
		// 没有端口信息时使用 RDP 默认端口。
		return Target{Host: strings.Trim(destination, "[]"), Port: 3389}, nil
	}
	if port == "" {
		return Target{Host: host, Port: 3389}, nil
	}
	var portNumber int
	if _, scanErr := fmt.Sscanf(port, "%d", &portNumber); scanErr != nil || portNumber < 1 || portNumber > 65535 {
		return Target{}, fmt.Errorf("目标端口无效: %s", port)
	}
	return Target{Host: host, Port: portNumber}, nil
}

// Handshake 完成 TCP + X.224 + TLS，返回 X.224 响应、服务器证书链和已经
// 完成 TLS 握手的连接。调用方随后在这条连接上双向转发字节流。
//
// x224Request 来自浏览器：RDCleanPath 把它单独带过来，因为 TLS 之后的
// 字节流里已经不再包含这段协商。
func Handshake(ctx context.Context, target Target, x224Request []byte) ([]byte, [][]byte, net.Conn, error) {
	dialer := &net.Dialer{Timeout: handshakeTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", target.Addr())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("无法连接 %s: %w", target.Addr(), err)
	}
	// 远程桌面是典型的小包交互流量，关掉 Nagle 可以避免输入事件和
	// 画面分片被合并等待。Go 默认已经开启，这里显式设置以防未来改动。
	if tcpConn, ok := conn.(*net.TCPConn); ok {
		_ = tcpConn.SetNoDelay(true)
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()

	deadline := time.Now().Add(handshakeTimeout)
	_ = conn.SetDeadline(deadline)

	if _, err := conn.Write(x224Request); err != nil {
		return nil, nil, nil, fmt.Errorf("发送 X.224 连接请求失败: %w", err)
	}
	x224Response, err := readX224Response(conn)
	if err != nil {
		return nil, nil, nil, err
	}

	// RDP 服务器普遍使用自签名证书；浏览器端通过 RDCleanPath 拿到证书链后
	// 由 WASM 客户端自行校验/展示，这里不能因为证书不受信任而中断。
	// 最低 TLS 1.2：目标固定为虚拟机地址，但没必要允许降级到 TLS 1.0/1.1。
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName:         target.Host,
		InsecureSkipVerify: true, //nolint:gosec // RDP 自签名证书，证书链会回传给客户端
		MinVersion:         tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return nil, nil, nil, fmt.Errorf("与 %s 的 TLS 握手失败: %w", target.Addr(), err)
	}
	// 中转阶段不能保留握手超时，否则长时间空闲的桌面会被断开。
	_ = tlsConn.SetDeadline(time.Time{})

	certChain := peerCertChain(tlsConn.ConnectionState())
	ok = true
	return x224Response, certChain, tlsConn, nil
}

// readX224Response 读取 RDP 服务器的 X.224 Connection Confirm。
// 前面是 TPKT 头（4 字节，第 4、5 位是长度），随后是 X.224 数据。
func readX224Response(conn net.Conn) ([]byte, error) {
	header := make([]byte, 4)
	if _, err := readFull(conn, header); err != nil {
		return nil, fmt.Errorf("读取 X.224 响应头失败: %w", err)
	}
	if header[0] != 0x03 {
		return nil, fmt.Errorf("X.224 响应格式不正确（首字节 0x%02x）", header[0])
	}
	length := int(header[2])<<8 | int(header[3])
	if length < 4 || length > 1024 {
		return nil, fmt.Errorf("X.224 响应长度异常: %d", length)
	}
	body := make([]byte, length-4)
	if _, err := readFull(conn, body); err != nil {
		return nil, fmt.Errorf("读取 X.224 响应失败: %w", err)
	}
	return append(header, body...), nil
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// peerCertChain 按叶子 → 根的顺取回证书链。RDP 服务器常只发叶子证书，
// 缺失的上级证书由 WASM 客户端根据 server_addr 判断，这里不做补全。
func peerCertChain(state tls.ConnectionState) [][]byte {
	chain := make([][]byte, 0, len(state.PeerCertificates))
	for _, cert := range state.PeerCertificates {
		if len(cert.Raw) == 0 {
			continue
		}
		chain = append(chain, cert.Raw)
	}
	// 兜底：某些服务器不会在 ConnectionState 里填充 PeerCertificates。
	if len(chain) == 0 && len(state.VerifiedChains) > 0 {
		for _, cert := range state.VerifiedChains[0] {
			chain = append(chain, cert.Raw)
		}
	}
	return chain
}
