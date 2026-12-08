package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMigratesLegacyBandwidthDefault(t *testing.T) {
	dir := t.TempDir()
	SetDataDirOverride(dir)
	defer SetDataDirOverride("")

	// 旧版配置文件没有 settingsVersion，带宽默认值是 100。
	legacy, err := json.Marshal(map[string]any{
		"defaultBandwidthMbps": 100,
		"logDir":               filepath.Join(dir, "logs"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore()
	if err != nil {
		t.Fatal(err)
	}
	value := store.Get()
	if value.DefaultBandwidthMbps != 0 {
		t.Fatalf("旧版默认带宽 100 应迁移为 0（不限制），实际 %d", value.DefaultBandwidthMbps)
	}
	if value.SettingsVersion != settingsVersion {
		t.Fatalf("迁移后应写入配置版本 %d，实际 %d", settingsVersion, value.SettingsVersion)
	}
}

func TestNormalizeBootStartDisablesAutoStart(t *testing.T) {
	value := Defaults()
	value.BootStart = true
	value.AutoStart = true

	normalized := normalize(value)
	if normalized.AutoStart {
		t.Fatal("开启开机后台服务时，登录自启应自动关闭，避免两个实例冲突")
	}
}

func TestNormalizeMigratesLegacyImportedTunnel(t *testing.T) {
	value := Defaults()
	value.Tunnel.Enabled = true
	value.Tunnel.ServerAddr = "frp.example.com"
	value.Tunnel.ServerPort = 8088
	value.Tunnel.User = "test-user"
	value.Tunnel.Token = "test-token"
	value.Tunnel.DisableWebProxy = true
	value.Tunnel.Mappings = []TunnelMapping{{
		Enabled:    true,
		Name:       "my-tcp",
		LocalIP:    "127.0.0.1",
		LocalPort:  5000,
		RemotePort: 20000,
	}}

	normalized := normalize(value)
	if len(normalized.TunnelProfiles) != 1 {
		t.Fatalf("旧版导入配置应迁移为 1 条独立配置，实际 %d", len(normalized.TunnelProfiles))
	}
	profile := normalized.TunnelProfiles[0]
	if profile.ServerAddr != "frp.example.com" || profile.ServerPort != 8088 {
		t.Fatalf("迁移后的服务器地址错误: %+v", profile)
	}
	if profile.User != "test-user" || profile.Token != "test-token" {
		t.Fatalf("迁移后的 user/token 错误: %+v", profile)
	}
	if len(profile.Proxies) != 1 || profile.Proxies[0].Name != "my-tcp" {
		t.Fatalf("迁移后的代理错误: %+v", profile.Proxies)
	}
	if normalized.Tunnel.Enabled || normalized.Tunnel.ServerAddr != "" || len(normalized.Tunnel.Mappings) != 0 {
		t.Fatalf("迁移后应清空旧默认连接: %+v", normalized.Tunnel)
	}
}

func TestNormalizeTunnelProfiles(t *testing.T) {
	input := []TunnelProfile{
		{
			ServerAddr: "frp.example.com",
			ServerPort: 8088,
			User:       "test-user",
			Token:      "test-token",
			Proxies: []TunnelProfileProxy{
				{Name: "my tcp", LocalPort: 5000, RemotePort: 20363},
				{Name: "my tcp", LocalIP: "127.0.0.1", LocalPort: 6000, RemotePort: 20364},
			},
		},
		{
			// 缺少 serverAddr 的配置应被丢弃。
			Proxies: []TunnelProfileProxy{{Name: "bad", LocalPort: 5000}},
		},
		{
			ServerAddr: "frp2.example.com",
			Proxies: []TunnelProfileProxy{
				// 当前只支持 TCP，UDP 代理应被忽略。
				{Name: "udp", Type: "udp", LocalPort: 5000},
			},
		},
	}

	profiles := normalizeTunnelProfiles(input)
	if len(profiles) != 1 {
		t.Fatalf("应只保留 1 条有效配置，实际 %d", len(profiles))
	}
	profile := profiles[0]
	if profile.ID == "" {
		t.Fatal("配置 ID 不应为空")
	}
	if profile.Name != "my tcp" {
		t.Fatalf("配置名称应来自第一个代理，实际 %q", profile.Name)
	}
	if profile.User != "test-user" || profile.Token != "test-token" {
		t.Fatalf("user/token 未保留: %+v", profile)
	}
	if profile.ServerPort != 8088 {
		t.Fatalf("serverPort 未保留: %+v", profile)
	}
	if len(profile.Proxies) != 2 {
		t.Fatalf("代理数量错误: %+v", profile.Proxies)
	}
	if profile.Proxies[0].Name == profile.Proxies[1].Name {
		t.Fatal("同名代理应自动去重")
	}
	if profile.Proxies[0].LocalIP != "127.0.0.1" {
		t.Fatalf("localIP 默认值错误: %+v", profile.Proxies[0])
	}
	if profile.Proxies[0].Type != "tcp" {
		t.Fatalf("代理类型应默认 tcp: %+v", profile.Proxies[0])
	}
}

func TestNormalizeKeepsManagedEmptyProfile(t *testing.T) {
	input := []TunnelProfile{{
		Managed:    true,
		ServerAddr: "frp.example.com",
		ServerPort: 7000,
	}}
	profiles := normalizeTunnelProfiles(input)
	if len(profiles) != 1 {
		t.Fatalf("自建服务器应保留空端口配置，实际 %d 条", len(profiles))
	}
	if len(profiles[0].Proxies) != 0 {
		t.Fatalf("空配置不应自动生成代理: %+v", profiles[0].Proxies)
	}
}

func TestNormalizeMigratesLegacyWebTunnel(t *testing.T) {
	value := Defaults()
	value.Tunnel.Enabled = true
	value.Tunnel.ServerAddr = "frp.example.com"
	value.Tunnel.ServerPort = 7000
	value.Tunnel.Token = "test-token"
	value.Tunnel.RemotePort = 18080

	normalized := normalize(value)
	if len(normalized.TunnelProfiles) != 1 {
		t.Fatalf("旧默认连接应迁移为 1 条独立配置，实际 %d 条", len(normalized.TunnelProfiles))
	}
	profile := normalized.TunnelProfiles[0]
	if profile.ServerAddr != "frp.example.com" || !profile.Enabled {
		t.Fatalf("迁移后的配置错误: %+v", profile)
	}
	if len(profile.Proxies) != 1 {
		t.Fatalf("网页控制台应迁移为 1 个代理，实际 %+v", profile.Proxies)
	}
	proxy := profile.Proxies[0]
	if proxy.Name != "hvvm-web" || proxy.LocalPort != normalized.Web.Port || proxy.RemotePort != 18080 {
		t.Fatalf("迁移后的网页代理错误: %+v", proxy)
	}
	if normalized.Tunnel.Enabled || normalized.Tunnel.ServerAddr != "" || normalized.Tunnel.Token != "" {
		t.Fatalf("迁移后应清空旧默认连接: %+v", normalized.Tunnel)
	}
}
