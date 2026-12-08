package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// version 由构建脚本通过 -ldflags "-X main.version=..." 注入。
var version = "dev"

// 套壳自己的配置：记住所有网页控制台地址以及当前使用的地址。
type config struct {
	Servers []string `json:"servers,omitempty"`
	Current string   `json:"current,omitempty"`
	// URL 是旧版单地址配置的字段，只用于读取迁移，不会再写入。
	URL string `json:"url,omitempty"`
}

const configDirName = "HyperV-Console-Shell"

// configDirOverride 仅用于测试，避免单元测试写入真实用户配置。
var configDirOverride string

// configPath 返回套壳配置文件的完整路径。
func configPath() (string, error) {
	if configDirOverride != "" {
		return filepath.Join(configDirOverride, "config.json"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, configDirName, "config.json"), nil
}

// readConfig 读取配置；文件不存在或内容损坏时返回空配置，让界面进入首次设置。
func readConfig() config {
	path, err := configPath()
	if err == nil {
		if value, ok := readConfigFile(path); ok {
			return value
		}
	}
	// 兼容旧版 Electron 套壳保存的 %AppData%\hyperv-console-shell\config.json。
	if dir, dirErr := os.UserConfigDir(); dirErr == nil {
		legacy := filepath.Join(dir, "hyperv-console-shell", "config.json")
		if value, ok := readConfigFile(legacy); ok {
			return value
		}
	}
	return config{}
}

func readConfigFile(path string) (config, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return config{}, false
	}
	var value config
	if err := json.Unmarshal(raw, &value); err != nil {
		return config{}, false
	}
	return normalizeConfig(value), true
}

// normalizeConfig 规范化地址列表：补全协议、去重、丢掉非法地址，
// 并保证 current 一定指向列表里的某一项。
func normalizeConfig(value config) config {
	servers := normalizeServerList(append(append([]string{}, value.Servers...), value.URL))
	current := ""
	if value.Current != "" {
		if normalized, err := normalizeURL(value.Current); err == nil && containsString(servers, normalized) {
			current = normalized
		}
	}
	if current == "" && len(servers) > 0 {
		current = servers[0]
	}
	return config{Servers: servers, Current: current}
}

// normalizeServerList 规范化并去重服务器地址，保持原有顺序。
func normalizeServerList(input []string) []string {
	seen := make(map[string]bool, len(input))
	servers := make([]string, 0, len(input))
	for _, raw := range input {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		normalized, err := normalizeURL(raw)
		if err != nil {
			continue
		}
		if seen[normalized] {
			continue
		}
		seen[normalized] = true
		servers = append(servers, normalized)
	}
	return servers
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// writeConfig 保存配置。配置文件里只有服务器地址，不包含任何凭据。
func writeConfig(value config) error {
	normalized := normalizeConfig(value)
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// normalizeURL 校验并补全用户填写的地址。
// 只接受 http/https；没有写协议时默认按 https 处理。
func normalizeURL(input string) (string, error) {
	value := strings.TrimSpace(input)
	if value == "" {
		return "", errors.New("请输入服务器地址")
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", errors.New("地址格式不正确")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("只支持 http:// 或 https:// 地址")
	}
	if parsed.Hostname() == "" {
		return "", errors.New("地址缺少主机名")
	}
	parsed.Scheme = scheme
	// 只有根路径时去掉末尾斜杠，让 https://host 和 https://host/ 视为同一个地址。
	if parsed.Path == "/" && parsed.RawQuery == "" && parsed.Fragment == "" {
		parsed.Path = ""
	}
	return parsed.String(), nil
}
