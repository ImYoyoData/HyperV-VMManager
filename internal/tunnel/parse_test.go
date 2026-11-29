package tunnel

import "testing"

func TestParseConfigFromFRPClientTOML(t *testing.T) {
	text := `
user = "test-user"
auth.token = "test-token"

serverAddr = "frp.example.com"
serverPort = 7000

transport.tls.enable = false
transport.tls.disableCustomTLSFirstByte = false

[[proxies]]
# id = 123456
name = "my-tcp"
type = "tcp"

localIP = "127.0.0.1"
localPort = 5000
remotePort = 20000
`
	parsed, err := ParseConfig(text)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if parsed.User != "test-user" {
		t.Fatalf("user 解析错误: %q", parsed.User)
	}
	if parsed.ServerAddr != "frp.example.com" || parsed.ServerPort != 7000 {
		t.Fatalf("服务器地址解析错误: %+v", parsed)
	}
	if parsed.Token != "test-token" {
		t.Fatalf("token 解析错误: %q", parsed.Token)
	}
	if parsed.TLSEnable == nil || *parsed.TLSEnable {
		t.Fatalf("transport.tls.enable 应为 false: %+v", parsed.TLSEnable)
	}
	if parsed.DisableCustomTLSFirstByte == nil || *parsed.DisableCustomTLSFirstByte {
		t.Fatalf("transport.tls.disableCustomTLSFirstByte 应为 false: %+v", parsed.DisableCustomTLSFirstByte)
	}
	if len(parsed.Proxies) != 1 {
		t.Fatalf("代理数量错误: %+v", parsed.Proxies)
	}
	proxy := parsed.Proxies[0]
	if proxy.Name != "my-tcp" || proxy.Type != "tcp" {
		t.Fatalf("代理名称/类型错误: %+v", proxy)
	}
	if proxy.LocalIP != "127.0.0.1" || proxy.LocalPort != 5000 || proxy.RemotePort != 20000 {
		t.Fatalf("代理端口错误: %+v", proxy)
	}
}

func TestParseConfigLegacySnakeCase(t *testing.T) {
	text := `
server_addr = "frp.example.com"
server_port = 7000
auth.token = "secret"

[[proxies]]
name = "legacy"
type = "tcp"
local_ip = "127.0.0.1"
local_port = 3389
remote_port = 13389
`
	parsed, err := ParseConfig(text)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if parsed.ServerAddr != "frp.example.com" || parsed.ServerPort != 7000 {
		t.Fatalf("旧版服务器字段解析错误: %+v", parsed)
	}
	if len(parsed.Proxies) != 1 || parsed.Proxies[0].LocalIP != "127.0.0.1" {
		t.Fatalf("旧版代理字段解析错误: %+v", parsed.Proxies)
	}
}

func TestParseConfigRejectsEmptyAndMissingProxies(t *testing.T) {
	if _, err := ParseConfig("   "); err == nil {
		t.Fatal("空配置应返回错误")
	}
	if _, err := ParseConfig(`serverAddr = "frp.example.com"`); err == nil {
		t.Fatal("没有 proxies 时应返回错误")
	}
}
