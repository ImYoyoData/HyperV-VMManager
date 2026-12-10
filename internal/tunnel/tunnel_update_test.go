package tunnel

import (
	"testing"

	"github.com/fatedier/frp/pkg/config/v1"
)

func testTCPProxy(name, localIP string, localPort, remotePort int) *v1.TCPProxyConfig {
	return &v1.TCPProxyConfig{
		ProxyBaseConfig: v1.ProxyBaseConfig{
			Name: name,
			Type: "tcp",
			ProxyBackend: v1.ProxyBackend{
				LocalIP:   localIP,
				LocalPort: localPort,
			},
		},
		RemotePort: remotePort,
	}
}

func TestReuseProxyConfigsKeepsUnchangedObjects(t *testing.T) {
	web := testTCPProxy("hvvm-web", "127.0.0.1", 17890, 20001)
	mapping := testTCPProxy("win-1", "127.0.0.1", 21001, 20687)

	nextWeb := testTCPProxy("hvvm-web", "127.0.0.1", 17890, 20001)
	nextMapping := testTCPProxy("win-1", "127.0.0.1", 21001, 20687)
	got := reuseProxyConfigs(
		[]v1.ProxyConfigurer{web, mapping},
		[]v1.ProxyConfigurer{nextWeb, nextMapping},
	)
	if got[0] != web || got[1] != mapping {
		t.Fatal("未变化的代理应复用旧配置对象，否则 frp 会把它们停掉重建")
	}
}

func TestReuseProxyConfigsRebuildsChangedMapping(t *testing.T) {
	web := testTCPProxy("hvvm-web", "127.0.0.1", 17890, 20001)
	oldMapping := testTCPProxy("win-1", "127.0.0.1", 21001, 20687)
	nextWeb := testTCPProxy("hvvm-web", "127.0.0.1", 17890, 20001)
	nextMapping := testTCPProxy("win-1", "127.0.0.1", 21002, 20687)

	got := reuseProxyConfigs(
		[]v1.ProxyConfigurer{web, oldMapping},
		[]v1.ProxyConfigurer{nextWeb, nextMapping},
	)
	if got[0] != web {
		t.Fatal("网页控制台代理没有变化，应复用")
	}
	if got[1] == oldMapping {
		t.Fatal("本地端口变化的映射不应复用旧配置")
	}
}

func TestSameConnectionConfigIgnoresLogDiff(t *testing.T) {
	a := &v1.ClientCommonConfig{ServerAddr: "frp.example.com", ServerPort: 7000, User: "u"}
	a.Auth.Token = "token"
	a.Transport.Protocol = "tcp"
	a.Log.Level = "warn"
	b := &v1.ClientCommonConfig{ServerAddr: "frp.example.com", ServerPort: 7000, User: "u"}
	b.Auth.Token = "token"
	b.Transport.Protocol = "tcp"
	b.Log.Level = "info"
	if !sameConnectionConfig(a, b) {
		t.Fatal("只有日志配置不同不应触发 frpc 重连")
	}
	b.Auth.Token = "other"
	if sameConnectionConfig(a, b) {
		t.Fatal("Token 变化必须触发重连")
	}
}
