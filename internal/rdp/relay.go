package rdp

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// 首帧 RDCleanPath 请求的上限，正常只有几百字节。
const maxRequestSize = 1 << 20

// relayCopyBufferSize 是双向转发使用的缓冲区大小。64KB 与常见 RDP
// 静态通道分片接近，可以减少系统调用次数，又不会额外增加等待延迟。
const relayCopyBufferSize = 64 * 1024

// Relay 在已建立的 WebSocket 与 RDP 目标之间完成 RDCleanPath 握手并双向转发。
//
// 流程：
//  1. 浏览器发来首帧二进制消息，内容为 RDCleanPath 请求（含 X.224 连接请求）；
//  2. 本函数按 target 连接 RDP 服务器，完成 TCP + X.224 + TLS；
//  3. 回传 RDCleanPath 响应（X.224 响应 + 服务器证书链）；
//  4. 之后 WebSocket 与 TLS 连接之间原样转发字节流。
//
// 注意：destination 由浏览器提供，仅用于日志与 PCB；真正连接的目标是 target，
// 由调用方根据虚拟机解析得到，避免该接口被当成任意端口扫描器。
func Relay(ws *websocket.Conn, target Target) error {
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTimeout)
	defer cancel()

	ws.SetReadLimit(maxRequestSize)
	msgType, request, err := ws.Read(ctx)
	if err != nil {
		return err
	}
	if msgType != websocket.MessageBinary {
		_ = ws.Close(websocket.StatusUnsupportedData, "需要二进制 RDCleanPath 请求")
		return errors.New("RDCleanPath 请求必须是二进制消息")
	}
	req, err := DecodeRequest(request)
	if err != nil {
		_ = ws.Write(ctx, websocket.MessageBinary, EncodeError(ErrorNegotiation, 400))
		_ = ws.Close(websocket.StatusProtocolError, err.Error())
		return err
	}

	x224Response, certChain, upstream, err := Handshake(ctx, target, req.X224)
	if err != nil {
		code := uint16(ErrorGeneral)
		if errors.Is(err, context.DeadlineExceeded) || isDialError(err) {
			// 连接超时、被拒绝、目标不可达都归为 TARGET_UNREACHABLE，
			// 以便浏览器端显示可读的错误。
			code = ErrorTargetUnreachable
		}
		if strings.Contains(strings.ToLower(err.Error()), "tls") {
			code = ErrorTLSHandshake
		}
		// 握手超时会让上面的 ctx 过期；写错误 PDU 必须换一个短超时，
		// 否则 ws.Write 立即失败，浏览器只能看到连接被关闭，报
		// “read RDCleanPath request: not enough bytes”这种无意义的错误。
		writeCtx, writeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ws.Write(writeCtx, websocket.MessageBinary, EncodeError(code, 502))
		writeCancel()
		_ = ws.Close(websocket.StatusInternalError, "远程桌面握手失败")
		return err
	}
	defer upstream.Close()

	response, err := EncodeResponse(target.Addr(), x224Response, certChain)
	if err != nil {
		_ = ws.Close(websocket.StatusInternalError, err.Error())
		return err
	}
	// 握手成功也可能刚好用掉大部分超时；响应必须用一个独立超时写完，
	// 否则写一半被取消，浏览器只会看到 “not enough bytes”。
	writeCtx, writeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	writeErr := ws.Write(writeCtx, websocket.MessageBinary, response)
	writeCancel()
	if writeErr != nil {
		return writeErr
	}

	// 中转阶段不设总超时：桌面会话可能持续很久。连接是否还活着由
	// WebSocket 心跳和 TCP 本身判断，任一侧断开都会让 io.Copy 返回。
	relayCtx, relayCancel := context.WithCancel(context.Background())
	defer relayCancel()

	// 远程桌面静止时可能长时间没有数据，定期发 WebSocket ping 保活，
	// 避免中间代理或操作系统的空闲超时把连接清掉。
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-relayCtx.Done():
				return
			case <-ticker.C:
				pingCtx, pingCancel := context.WithTimeout(relayCtx, 10*time.Second)
				err := ws.Ping(pingCtx)
				pingCancel()
				if err != nil {
					return
				}
			}
		}
	}()

	client := websocket.NetConn(relayCtx, ws, websocket.MessageBinary)
	defer client.Close()

	errCh := make(chan error, 2)
	go func() {
		// 用户输入和剪贴板走 WebSocket → TLS 连接；固定 64KB 缓冲区，
		// 避免 io.Copy 每次分配默认的 32KB 缓冲并减少读写次数。
		buf := make([]byte, relayCopyBufferSize)
		_, copyErr := io.CopyBuffer(upstream, client, buf)
		errCh <- copyErr
	}()
	go func() {
		// 服务端 → 浏览器的数据在连接建立阶段按 TPKT 包拆分发送：
		// 浏览器端 IronRDP 客户端的 connect() 会丢弃读完 Font Map 后帧缓冲里
		// 剩余的字节，同一条 WebSocket 消息里的首批画面更新会因此丢失，导致
		// 连接成功却一直黑屏。详见 splitter.go。
		copyErr := copyServerToClient(client, upstream)
		errCh <- copyErr
	}()

	firstErr := <-errCh
	// 任意一侧结束时终止另一侧，避免 goroutine 泄漏。
	relayCancel()
	_ = upstream.Close()
	_ = client.Close()
	select {
	case <-errCh:
	case <-time.After(3 * time.Second):
	}
	if firstErr == nil || errors.Is(firstErr, io.EOF) || errors.Is(firstErr, net.ErrClosed) {
		return nil
	}
	return firstErr
}

func isDialError(err error) bool {
	var netErr *net.OpError
	return errors.As(err, &netErr)
}
