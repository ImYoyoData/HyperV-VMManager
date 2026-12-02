// Package rdp 让浏览器直接连接虚拟机远程桌面（RDP）。
//
// 浏览器里没有原生 TCP，所以由 IronRDP 的 WebAssembly 客户端在浏览器内跑 RDP
// 协议，再通过 WebSocket 把 TLS 之后的字节流交给本服务中转。
// 中转前需要先完成 RDCleanPath 握手：浏览器把 X.224 连接请求发给服务端，
// 服务端代替它完成 TCP + X.224 + TLS，再把服务器证书链和 X.224 响应回传。
// 这样浏览器里的 WASM 客户端无需 TCP，也能完成 CredSSP/NLA 认证。
package rdp

import (
	"encoding/asn1"
	"errors"
	"fmt"
)

// RDCleanPath 协议版本，3389 + 1。
const pduVersion = 3389 + 1

// 通用错误码，与 IronRDP 定义保持一致。
const (
	ErrorGeneral           = 1
	ErrorNegotiation       = 2
	ErrorTargetUnreachable = 103
	ErrorDNSResolution     = 104
	ErrorTLSHandshake      = 105
)

// Request 是浏览器发来的 RDCleanPath 请求中我们关心的字段。
// 其余字段（proxy_auth、server_auth 等）不使用，但保留结构以便正确跳过。
//
// Error 用 asn1.RawValue 承载：encoding/asn1 不支持指针结构体字段，
// 而错误 PDU 只在诊断时需要，延迟解析即可。
type Request struct {
	Version     int64         `asn1:"explicit,tag:0"`
	Error       asn1.RawValue `asn1:"explicit,tag:1,optional"`
	Destination string        `asn1:"utf8,explicit,tag:2,optional"`
	ProxyAuth   string        `asn1:"utf8,explicit,tag:3,optional"`
	ServerAuth  string        `asn1:"utf8,explicit,tag:4,optional"`
	PreconnBlob string        `asn1:"utf8,explicit,tag:5,optional"`
	X224        []byte        `asn1:"explicit,tag:6,optional"`
	CertChain   [][]byte      `asn1:"explicit,tag:7,optional"`
	ServerAddr  string        `asn1:"utf8,explicit,tag:9,optional"`
}

// ErrorPdu 是 RDCleanPath 的错误载荷。
// encoding/asn1 只支持有符号整数类型，这里用 int 承载，取值范围仍是 0-65535。
type ErrorPdu struct {
	Code       int `asn1:"explicit,tag:0"`
	HTTPStatus int `asn1:"explicit,tag:1,optional"`
}

// ParsedError 返回错误 PDU 内容，不存在时返回 nil。
func (r *Request) ParsedError() *ErrorPdu {
	if len(r.Error.Bytes) == 0 {
		return nil
	}
	var parsed ErrorPdu
	rest, err := asn1.Unmarshal(r.Error.Bytes, &parsed)
	if err != nil || len(rest) > 0 {
		return nil
	}
	return &parsed
}

// Response 是服务端回给浏览器的 RDCleanPath 响应。
// 字段顺序必须与 tag 顺序一致，encoding/asn1 依赖它做编解码。
type Response struct {
	Version    int64    `asn1:"explicit,tag:0"`
	X224       []byte   `asn1:"explicit,tag:6,optional"`
	CertChain  [][]byte `asn1:"explicit,tag:7,optional"`
	ServerAddr string   `asn1:"utf8,explicit,tag:9,optional"`
}

// DecodeRequest 解析浏览器发来的 RDCleanPath 请求。
func DecodeRequest(data []byte) (*Request, error) {
	req, err := decodePDU(data)
	if err != nil {
		return nil, err
	}
	if req.Version != pduVersion {
		return nil, fmt.Errorf("不支持的 RDCleanPath 版本: %d", req.Version)
	}
	if len(req.X224) == 0 {
		return nil, errors.New("RDCleanPath 请求缺少 X.224 连接请求")
	}
	return req, nil
}

// DecodeResponse 解析响应 PDU，供测试与诊断使用。
func DecodeResponse(data []byte) (*Request, error) {
	return decodePDU(data)
}

func decodePDU(data []byte) (*Request, error) {
	var req Request
	rest, err := asn1.Unmarshal(data, &req)
	if err != nil {
		return nil, fmt.Errorf("RDCleanPath 请求解析失败: %w", err)
	}
	if len(rest) > 0 {
		return nil, errors.New("RDCleanPath 请求包含多余数据")
	}
	return &req, nil
}

// EncodeResponse 编码成功响应。证书链可以为空。
func EncodeResponse(serverAddr string, x224 []byte, certChain [][]byte) ([]byte, error) {
	data, err := asn1.Marshal(Response{
		Version:    pduVersion,
		X224:       x224,
		CertChain:  certChain,
		ServerAddr: serverAddr,
	})
	if err != nil {
		return nil, fmt.Errorf("RDCleanPath 响应编码失败: %w", err)
	}
	return data, nil
}

// EncodeError 编码错误响应。
// encoding/asn1 不支持 marshal 指针结构体，这里手工拼 DER；
// 字段顺序与 IronRDP 的 RDCleanPathPdu 定义一致。
func EncodeError(code, httpStatus uint16) []byte {
	errSeq := derWrap(0x30,
		append(
			derWrap(0xa0, derEncodeInteger(int64(code))),
			derWrap(0xa1, derEncodeInteger(int64(httpStatus)))...,
		),
	)
	body := append(derWrap(0xa0, derEncodeInteger(pduVersion)), derWrap(0xa1, errSeq)...)
	return derWrap(0x30, body)
}

// ---------- 最小 DER 编码 ----------

func derWrap(tag byte, content []byte) []byte {
	out := make([]byte, 0, len(content)+6)
	out = append(out, tag)
	out = append(out, derLength(len(content))...)
	out = append(out, content...)
	return out
}

func derLength(length int) []byte {
	if length < 0x80 {
		return []byte{byte(length)}
	}
	var bytes []byte
	for n := length; n > 0; n >>= 8 {
		bytes = append([]byte{byte(n & 0xff)}, bytes...)
	}
	return append([]byte{0x80 | byte(len(bytes))}, bytes...)
}

func derEncodeInteger(value int64) []byte {
	if value == 0 {
		return []byte{0x02, 0x01, 0x00}
	}
	var bytes []byte
	for n := value; n > 0; n >>= 8 {
		bytes = append([]byte{byte(n & 0xff)}, bytes...)
	}
	if bytes[0]&0x80 != 0 {
		bytes = append([]byte{0}, bytes...)
	}
	return derWrap(0x02, bytes)
}
