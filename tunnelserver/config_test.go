package main

import (
	"net"
	"strconv"
	"testing"
	"time"
)

func TestParsePortRange(t *testing.T) {
	start, end, err := parsePortRange("20000-30000")
	if err != nil || start != 20000 || end != 30000 {
		t.Fatalf("范围解析错误: %d-%d %v", start, end, err)
	}
	start, end, err = parsePortRange(" 20363 ")
	if err != nil || start != 20363 || end != 20363 {
		t.Fatalf("单端口解析错误: %d-%d %v", start, end, err)
	}
	for _, bad := range []string{"", "30000-20000", "0-100", "abc", "20000-70000"} {
		if _, _, err := parsePortRange(bad); err == nil {
			t.Fatalf("应拒绝无效范围 %q", bad)
		}
	}
}

func TestConfigValidate(t *testing.T) {
	cfg := defaultConfig()
	if err := cfg.validate(); err != nil {
		t.Fatalf("默认配置应有效: %v", err)
	}
	cfg.APIPort = cfg.BindPort
	if err := cfg.validate(); err == nil {
		t.Fatal("检测端口与连接端口相同时应拒绝")
	}
	cfg = defaultConfig()
	cfg.AllowPorts = "6999-7001"
	if err := cfg.validate(); err == nil {
		t.Fatal("允许端口包含连接/检测端口时应拒绝")
	}
}

func TestIsPortFree(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("创建测试监听失败: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if isPortFree("127.0.0.1", port) {
		t.Fatal("正在监听的端口不应被判断为空闲")
	}
	_ = listener.Close()
	deadline := time.Now().Add(2 * time.Second)
	for !isPortFree("127.0.0.1", port) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !isPortFree("127.0.0.1", port) {
		t.Fatalf("关闭后的端口 %s 应空闲", strconv.Itoa(port))
	}
}
