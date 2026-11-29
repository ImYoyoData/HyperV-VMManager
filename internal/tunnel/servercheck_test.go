package tunnel

import "testing"

func TestSplitServerAddress(t *testing.T) {
	cases := []struct {
		input string
		port  int
		host  string
		out   int
	}{
		{"frp.example.com", 7000, "frp.example.com", 7000},
		{"frp.example.com:8088", 7000, "frp.example.com", 8088},
		{"http://frp.example.com:8088/", 7000, "frp.example.com", 8088},
		{"https://frp.example.com", 7000, "frp.example.com", 7000},
	}
	for _, item := range cases {
		host, port := SplitServerAddress(item.input, item.port)
		if host != item.host || port != item.out {
			t.Fatalf("SplitServerAddress(%q) = %q, %d; want %q, %d", item.input, host, port, item.host, item.out)
		}
	}
}

func TestHumanizeError(t *testing.T) {
	cases := map[string]string{
		"port already used":            "远程端口已被占用，请换一个端口，或留空让 frps 自动分配",
		"port not allowed":             "远程端口不在 frps 的 allowPorts 允许范围内，请换一个端口或留空自动分配",
		"dial tcp: connection refused": "无法连接 frps 服务器，请检查地址、端口和防火墙",
	}
	for input, want := range cases {
		if got := HumanizeError(input); got != want {
			t.Fatalf("HumanizeError(%q) = %q; want %q", input, got, want)
		}
	}
}

func TestStatusProxy(t *testing.T) {
	status := Status{Proxies: []ProxyStatus{{Name: "a", Phase: ProxyPhaseRunning}, {Name: "b"}}}
	proxy, ok := status.Proxy("b")
	if !ok || proxy.Name != "b" {
		t.Fatalf("未找到代理 b: %+v %v", proxy, ok)
	}
	if _, ok := status.Proxy("missing"); ok {
		t.Fatal("不应找到不存在的代理")
	}
}
