package rdp

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// messageCapture 记录每次 Write 对应的一条 WebSocket 消息。
type messageCapture struct {
	messages [][]byte
}

func (c *messageCapture) Write(p []byte) (int, error) {
	c.messages = append(c.messages, append([]byte(nil), p...))
	return len(p), nil
}

// tpktPacket 构造一个 TPKT 包：03 00 + 大端长度 + 填充字节。
func tpktPacket(fill byte, payloadLength int) []byte {
	total := 4 + payloadLength
	packet := make([]byte, total)
	packet[0], packet[1] = 0x03, 0x00
	packet[2], packet[3] = byte(total>>8), byte(total)
	for i := 4; i < total; i++ {
		packet[i] = fill
	}
	return packet
}

func TestTPKTSplitterSendsOnePacketPerMessage(t *testing.T) {
	first := tpktPacket(0xaa, 16)
	second := tpktPacket(0xbb, 24)

	var capture messageCapture
	splitter := newTPKTSplitter()

	// 一次读取里同时包含两个完整 TPKT，模拟 io.Copy 合并 TCP 数据。
	if err := splitter.write(&capture, append(append([]byte(nil), first...), second...)); err != nil {
		t.Fatalf("write: %v", err)
	}

	if len(capture.messages) != 2 {
		t.Fatalf("消息数 = %d，期望 2", len(capture.messages))
	}
	if string(capture.messages[0]) != string(first) {
		t.Fatal("第一条消息不是第一个 TPKT")
	}
	if string(capture.messages[1]) != string(second) {
		t.Fatal("第二条消息不是第二个 TPKT")
	}
}

func TestTPKTSplitterWaitsForIncompletePacket(t *testing.T) {
	packet := tpktPacket(0xcc, 32)

	var capture messageCapture
	splitter := newTPKTSplitter()

	if err := splitter.write(&capture, packet[:2]); err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(capture.messages) != 0 {
		t.Fatalf("半包不应发送，实际消息数 = %d", len(capture.messages))
	}
	if !splitter.hasPending() {
		t.Fatal("半包应留在缓冲里")
	}

	if err := splitter.write(&capture, packet[2:]); err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(capture.messages) != 1 || string(capture.messages[0]) != string(packet) {
		t.Fatalf("补齐后应发送一个完整 TPKT，实际消息数 = %d", len(capture.messages))
	}
	if splitter.hasPending() {
		t.Fatal("完整包发送后缓冲应为空")
	}
}

func TestTPKTSplitterStopsAtFastPath(t *testing.T) {
	packet := tpktPacket(0x11, 8)
	// fast-path 的首字节低两位是 0，这里用一条明文更新头模拟图形更新。
	fastPath := []byte{0x00, 0x08, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}

	var capture messageCapture
	splitter := newTPKTSplitter()

	if err := splitter.write(&capture, packet); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := splitter.write(&capture, fastPath); err != nil {
		t.Fatalf("write fast-path: %v", err)
	}

	if len(capture.messages) != 2 {
		t.Fatalf("消息数 = %d，期望 2", len(capture.messages))
	}
	if string(capture.messages[0]) != string(packet) {
		t.Fatal("第一条消息不是 TPKT")
	}
	if string(capture.messages[1]) != string(fastPath) {
		t.Fatal("fast-path 之后应原样转发")
	}
	if splitter.enabled {
		t.Fatal("遇到 fast-path 后应关闭拆分")
	}

	// 关闭拆分后继续原样转发，不再按 TPKT 解释。
	followUp := tpktPacket(0x22, 4)
	if err := splitter.write(&capture, followUp); err != nil {
		t.Fatalf("write follow-up: %v", err)
	}
	if string(capture.messages[2]) != string(followUp) {
		t.Fatal("关闭拆分后应原样转发")
	}
}

func TestTPKTSplitterFallsBackForUnknownStream(t *testing.T) {
	var capture messageCapture
	splitter := newTPKTSplitter()

	// 非 TPKT 数据（例如测试里的普通回显字节）应整段原样转发。
	data := []byte("hello-rdp-bytes")
	if err := splitter.write(&capture, data); err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(capture.messages) != 1 || string(capture.messages[0]) != string(data) {
		t.Fatalf("消息数 = %d，期望 1", len(capture.messages))
	}
	if splitter.enabled {
		t.Fatal("未知数据应关闭拆分")
	}
}

// fakeRDPServerSending 完成握手后，把 payload 一次性写到 TLS 连接上。
func fakeRDPServerSending(t *testing.T, payload []byte) string {
	t.Helper()

	cert := selfSignedCert(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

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

		response := []byte{0x03, 0x00, 0x00, 0x13, 0x0e, 0xd0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00}
		if _, err := conn.Write(response); err != nil {
			return
		}

		tlsConn := tls.Server(conn, tlsConfig)
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		_ = tlsConn.SetDeadline(time.Time{})
		_, _ = tlsConn.Write(payload)
		// 保持连接，直到测试结束。
		_, _ = io.Copy(io.Discard, tlsConn)
	}()

	return listener.Addr().String()
}

func TestRelaySendsServerTPKTsAsSeparateMessages(t *testing.T) {
	first := tpktPacket(0xaa, 16)
	second := tpktPacket(0xbb, 24)
	serverAddr := fakeRDPServerSending(t, append(append([]byte(nil), first...), second...))

	target, err := ParseDestination(serverAddr)
	if err != nil {
		t.Fatalf("解析目标失败: %v", err)
	}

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
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("读取 RDCleanPath 响应失败: %v", err)
	}

	for index, want := range [][]byte{first, second} {
		_, got, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("读取第 %d 个 TPKT 失败: %v", index+1, err)
		}
		if string(got) != string(want) {
			t.Fatalf("第 %d 条消息内容不正确", index+1)
		}
	}
}
