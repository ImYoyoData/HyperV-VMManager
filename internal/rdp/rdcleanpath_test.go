package rdp

import (
	"encoding/hex"
	"testing"
)

// 浏览器端 IronRDP WASM 发出的请求，字段顺序与编码方式必须完全一致，
// 否则 WASM 客户端会拒绝握手。
func TestDecodeRequestMatchesIronRDPEncoding(t *testing.T) {
	// version=3390, destination="10.0.0.5:3389", x224_connection_pdu=19 字节
	raw, err := hex.DecodeString("302ea00402020d3ea20f0c0d31302e302e302e353a33333839a6150413030000130ee000000000000100080003000000")
	if err != nil {
		t.Fatalf("测试数据无效: %v", err)
	}
	req, err := DecodeRequest(raw)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if req.Version != pduVersion {
		t.Fatalf("版本 = %d，期望 %d", req.Version, pduVersion)
	}
	if req.Destination != "10.0.0.5:3389" {
		t.Fatalf("destination = %q", req.Destination)
	}
	if len(req.X224) != 19 {
		t.Fatalf("X.224 长度 = %d，期望 19", len(req.X224))
	}
}

func TestDecodeRequestRejectsBadVersion(t *testing.T) {
	// [0] version = 3389（错误），[6] x224 = 1 字节
	raw := derWrap(0x30, append(
		derWrap(0xa0, derEncodeInteger(3389)),
		derWrap(0xa6, derWrap(0x04, []byte{0x01}))...,
	))
	if _, err := DecodeRequest(raw); err == nil {
		t.Fatal("版本不匹配时应当报错")
	}
}

func TestDecodeRequestRejectsMissingX224(t *testing.T) {
	raw := derWrap(0x30, derWrap(0xa0, derEncodeInteger(pduVersion)))
	if _, err := DecodeRequest(raw); err == nil {
		t.Fatal("缺少 X.224 时应当报错")
	}
}

func TestEncodeResponseMatchesIronRDPLayout(t *testing.T) {
	// 与 IronRDP/RDCleanPath 参考实现的字节序一致：version、x224、addr。
	got, err := EncodeResponse("10.0.0.5:3389", []byte{0x03, 0x00, 0x00, 0x0d}, nil)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	want := "301fa00402020d3ea60604040300000da90f0c0d31302e302e302e353a33333839"
	if hex.EncodeToString(got) != want {
		t.Fatalf("响应字节不一致:\n got=%s\nwant=%s", hex.EncodeToString(got), want)
	}
}

func TestEncodeResponseRoundTripWithCertChain(t *testing.T) {
	chain := [][]byte{{0xde, 0xad}, {0xbe, 0xef}}
	raw, err := EncodeResponse("192.168.1.20:3389", []byte{1, 2, 3}, chain)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	// 用请求结构回读：两者字段布局兼容。
	req, err := DecodeResponse(raw)
	if err != nil {
		t.Fatalf("回读失败: %v", err)
	}
	if req.ServerAddr != "192.168.1.20:3389" {
		t.Fatalf("server_addr = %q", req.ServerAddr)
	}
	if len(req.CertChain) != 2 {
		t.Fatalf("证书链长度 = %d，期望 2", len(req.CertChain))
	}
	if string(req.X224) != string([]byte{1, 2, 3}) {
		t.Fatalf("X.224 = %x", req.X224)
	}
}

func TestEncodeErrorDecodesAsGeneralError(t *testing.T) {
	raw := EncodeError(ErrorTargetUnreachable, 502)
	parsed, err := decodePDU(raw)
	if err != nil {
		t.Fatalf("错误 PDU 解析失败: %v", err)
	}
	parsedErr := parsed.ParsedError()
	if parsedErr == nil {
		t.Fatal("错误 PDU 缺少 error 字段")
	}
	if parsedErr.Code != ErrorTargetUnreachable {
		t.Fatalf("error_code = %d", parsedErr.Code)
	}
	if parsedErr.HTTPStatus != 502 {
		t.Fatalf("http_status_code = %d", parsedErr.HTTPStatus)
	}
	if _, err := DecodeRequest(raw); err == nil {
		t.Fatal("错误 PDU 不应被当作可用请求")
	}
}

func TestParseDestination(t *testing.T) {
	cases := []struct {
		in   string
		host string
		port int
	}{
		{"10.0.0.5:3389", "10.0.0.5", 3389},
		{"vm-name", "vm-name", 3389},
		{"[fe80::1]:3390", "fe80::1", 3390},
		{"192.168.1.7", "192.168.1.7", 3389},
	}
	for _, tc := range cases {
		target, err := ParseDestination(tc.in)
		if err != nil {
			t.Fatalf("%s 解析失败: %v", tc.in, err)
		}
		if target.Host != tc.host || target.Port != tc.port {
			t.Fatalf("%s → %s:%d，期望 %s:%d", tc.in, target.Host, target.Port, tc.host, tc.port)
		}
	}
}

func TestParseDestinationRejectsBadPort(t *testing.T) {
	if _, err := ParseDestination("10.0.0.5:99999"); err == nil {
		t.Fatal("端口越界时应当报错")
	}
}
