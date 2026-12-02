package rdp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeRDPServer 模拟 RDP 服务器的 TCP + X.224 + TLS 握手。
// 握手完成后把收到的字节原样回显，用来验证中转链路。
func fakeRDPServer(t *testing.T) (addr string, certDER []byte) {
	t.Helper()

	cert := selfSignedCert(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveFakeRDP(conn, tlsConfig)
		}
	}()

	return listener.Addr().String(), cert.Certificate[0]
}

func serveFakeRDP(conn net.Conn, tlsConfig *tls.Config) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	// 读一条完整的 X.224 连接请求（TPKT 头里的长度字段是对的）。
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}
	length := int(header[2])<<8 | int(header[3])
	if rest := length - 4; rest > 0 {
		if _, err := io.ReadFull(conn, make([]byte, rest)); err != nil {
			return
		}
	}

	// 回一条 X.224 Connection Confirm（含 RDP 协商响应）。
	response := []byte{0x03, 0x00, 0x00, 0x13, 0x0e, 0xd0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00}
	if _, err := conn.Write(response); err != nil {
		return
	}

	tlsConn := tls.Server(conn, tlsConfig)
	if err := tlsConn.Handshake(); err != nil {
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	// 回显，模拟 TLS 之后的 RDP 数据流。
	_, _ = io.Copy(tlsConn, tlsConn)
}

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "fake-rdp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// handshakeRequest 构造浏览器端 IronRDP 会发来的首帧。
func handshakeRequest(t *testing.T, destination string) []byte {
	t.Helper()
	x224 := []byte{0x03, 0x00, 0x00, 0x13, 0x0e, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00}
	body := append(
		derWrap(0xa0, derEncodeInteger(pduVersion)),
		append(
			derWrap(0xa2, derWrap(0x0c, []byte(destination))),
			derWrap(0xa6, derWrap(0x04, x224))...,
		)...,
	)
	return derWrap(0x30, body)
}

func TestRelayEndToEnd(t *testing.T) {
	serverAddr, certDER := fakeRDPServer(t)
	target, err := ParseDestination(serverAddr)
	if err != nil {
		t.Fatalf("解析目标失败: %v", err)
	}

	// WebSocket 服务端：只跑 Relay，模拟 httpapi 的 console 端点。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = Relay(conn, target)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("连接 WebSocket 失败: %v", err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageBinary, handshakeRequest(t, serverAddr)); err != nil {
		t.Fatalf("发送 RDCleanPath 请求失败: %v", err)
	}

	msgType, response, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("读取 RDCleanPath 响应失败: %v", err)
	}
	if msgType != websocket.MessageBinary {
		t.Fatalf("响应类型 = %v", msgType)
	}
	parsed, err := DecodeResponse(response)
	if err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if parsed.ServerAddr != serverAddr {
		t.Fatalf("server_addr = %q，期望 %q", parsed.ServerAddr, serverAddr)
	}
	if len(parsed.X224) == 0 {
		t.Fatal("响应缺少 X.224 数据")
	}
	if len(parsed.CertChain) != 1 || !strings.HasPrefix(string(parsed.CertChain[0]), string(certDER)) {
		t.Fatalf("证书链不正确，长度 = %d", len(parsed.CertChain))
	}

	// 握手完成后发数据，伪服务器会原样回显。
	payload := []byte("hello-rdp-bytes")
	if err := conn.Write(ctx, websocket.MessageBinary, payload); err != nil {
		t.Fatalf("发送数据失败: %v", err)
	}
	_, echo, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("读取回显失败: %v", err)
	}
	if string(echo) != string(payload) {
		t.Fatalf("回显 = %q，期望 %q", echo, payload)
	}
}

func TestRelayRejectsNonBinaryFirstFrame(t *testing.T) {
	serverAddr, _ := fakeRDPServer(t)
	target, _ := ParseDestination(serverAddr)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = Relay(conn, target)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageText, []byte("not a pdu")); err != nil {
		t.Fatalf("发送文本失败: %v", err)
	}
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("文本首帧应当被拒绝")
	}
}

func TestRelayReportsUnreachableTarget(t *testing.T) {
	// 关闭的端口：确保返回可读错误而不是挂起。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	target, _ := ParseDestination(addr)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = Relay(conn, target)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageBinary, handshakeRequest(t, addr)); err != nil {
		t.Fatalf("发送请求失败: %v", err)
	}
	_, response, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("读取错误响应失败: %v", err)
	}
	parsed, err := DecodeResponse(response)
	if err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	parsedErr := parsed.ParsedError()
	if parsedErr == nil || parsedErr.Code != ErrorTargetUnreachable {
		t.Fatalf("error pdu = %+v", parsedErr)
	}
}
