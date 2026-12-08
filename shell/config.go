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

// 套壳自己的配置：只记住网页控制台地址。
type config struct {
	URL string `json:"url"`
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
	value.URL = strings.TrimSpace(value.URL)
	return value, true
}

// writeConfig 保存配置。配置文件里只有服务器地址，不包含任何凭据。
func writeConfig(value config) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(value, "", "  ")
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
	return parsed.String(), nil
}
