package rdp

import (
	"errors"
	"io"
	"net"
	"time"
)

// 连接建立阶段等待半个 TPKT 包的宽限时间。真实的 RDP 数据不会在同一个
// 包里停顿这么久，超时说明对端不是预期的 RDP 字节流，退回原样转发。
const splitterPendingTimeout = 2 * time.Second

// TPKT 长度字段是 2 字节大端整数（含 4 字节头）。
const maxTPKTLength = 0xffff

// tpktSplitter 把 RDP 连接建立阶段的服务端字节流按 TPKT 包边界拆开，
// 每个包单独作为一条 WebSocket 消息发给浏览器。
//
// 背景：浏览器端 RDP 客户端（IronRDP）的 connect() 读完服务端 Font Map PDU 后，
// 会把帧缓冲里剩余的字节直接丢掉（Framed::into_inner_no_leftover，
// debug_assert 在 release 版本不生效）。如果同一个 WebSocket 消息里既包含
// Font Map，又包含服务器紧接着发来的首批画面更新，这些更新就被静默丢弃，
// 表现为“已连接但一直黑屏”，而且是否出现取决于 TCP / WebSocket 的拆包时机，
// 所以时好时坏。
//
// 连接建立阶段的服务器数据全部是 TPKT（slow-path），逐包发送可以保证 Font
// Map 恰好落在一条消息的末尾；之后的数据由会话循环（run）读取，它会把
// 半包留在自己的缓冲里，不会再丢。
//
// 一旦遇到 fast-path 数据（首字节 & 0b11 == 0，例如图形更新）或无法识别的
// 字节，就永久退回原样转发，避免影响正常会话的吞吐与兼容性。
type tpktSplitter struct {
	enabled bool
	pending []byte
}

func newTPKTSplitter() *tpktSplitter {
	return &tpktSplitter{enabled: true}
}

func (s *tpktSplitter) hasPending() bool {
	return len(s.pending) > 0
}

// write 把新读到的字节并入缓冲，并发送所有已经完整的 TPKT 包。
func (s *tpktSplitter) write(dst io.Writer, data []byte) error {
	if !s.enabled {
		return writeWSMessage(dst, data)
	}
	s.pending = append(s.pending, data...)
	return s.flush(dst)
}

// flush 发送缓冲里的完整 TPKT 包，不完整的包留给下一次读取。
func (s *tpktSplitter) flush(dst io.Writer) error {
	for len(s.pending) > 0 {
		if s.pending[0] != 0x03 {
			return s.flushRaw(dst)
		}
		if len(s.pending) < 4 {
			return nil
		}
		if s.pending[1] != 0x00 {
			return s.flushRaw(dst)
		}
		length := int(s.pending[2])<<8 | int(s.pending[3])
		if length < 4 || length > maxTPKTLength {
			return s.flushRaw(dst)
		}
		if len(s.pending) < length {
			return nil
		}
		if err := writeWSMessage(dst, s.pending[:length]); err != nil {
			return err
		}
		s.pending = s.pending[length:]
	}
	return nil
}

// flushRaw 关闭拆分，把当前缓冲原样作为一条消息发出。
func (s *tpktSplitter) flushRaw(dst io.Writer) error {
	s.enabled = false
	if len(s.pending) == 0 {
		return nil
	}
	data := s.pending
	s.pending = nil
	return writeWSMessage(dst, data)
}

// writeWSMessage 保证一段字节完整写出（Writer 每次调用对应一条
// WebSocket 二进制消息）。
func writeWSMessage(dst io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := dst.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// copyServerToClient 把 RDP 服务器的字节流转发给浏览器，连接建立阶段逐
// TPKT 发送，之后原样转发。
func copyServerToClient(dst io.Writer, src net.Conn) error {
	splitter := newTPKTSplitter()
	buf := make([]byte, relayCopyBufferSize)
	deadlineSet := false
	for {
		// 只在等待半包时设置读超时；拆分结束后不再反复调整 deadline。
		if splitter.enabled && splitter.hasPending() {
			if !deadlineSet {
				_ = src.SetReadDeadline(time.Now().Add(splitterPendingTimeout))
				deadlineSet = true
			}
		} else if deadlineSet {
			_ = src.SetReadDeadline(time.Time{})
			deadlineSet = false
		}
		n, err := src.Read(buf)
		if n > 0 {
			if writeErr := splitter.write(dst, buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				// 半包迟迟补不齐：按非 RDP 流处理，原样发出去后继续转发。
				if flushErr := splitter.flushRaw(dst); flushErr != nil {
					return flushErr
				}
				deadlineSet = false
				continue
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
