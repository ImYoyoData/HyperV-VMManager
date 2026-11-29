package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const defaultConfigName = "hvfrps.toml"

// Config 是本程序自己的简化配置，不直接暴露 frps 的完整配置项。
// 用户只需要关心连接端口、密钥和允许分配的远程端口范围。
type Config struct {
	BindAddr   string `toml:"bindAddr" json:"bindAddr"`
	BindPort   int    `toml:"bindPort" json:"bindPort"`
	APIAddr    string `toml:"apiAddr" json:"apiAddr"`
	APIPort    int    `toml:"apiPort" json:"apiPort"`
	Token      string `toml:"token" json:"token"`
	AllowPorts string `toml:"allowPorts" json:"allowPorts"`
	LogLevel   string `toml:"logLevel" json:"logLevel"`
}

func defaultConfig() Config {
	return Config{
		BindAddr:   "0.0.0.0",
		BindPort:   7000,
		APIAddr:    "0.0.0.0",
		APIPort:    7001,
		Token:      newToken(),
		AllowPorts: "20000-30000",
		LogLevel:   "info",
	}
}

func newToken() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func defaultConfigPath() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return defaultConfigName, nil
	}
	return filepath.Join(filepath.Dir(executable), defaultConfigName), nil
}

// loadOrCreateConfig 读取配置；不存在时生成一份带随机密钥的默认配置。
func loadOrCreateConfig(path string) (Config, bool, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		cfg := defaultConfig()
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return Config{}, false, fmt.Errorf("配置文件格式错误: %w", err)
		}
		return cfg, false, nil
	}
	if !os.IsNotExist(err) {
		return Config{}, false, err
	}
	cfg := defaultConfig()
	if err := saveConfig(path, cfg); err != nil {
		return Config{}, false, err
	}
	return cfg, true, nil
}

func saveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	header := []byte("# HyperV 内网穿透服务端配置\n" +
		"# bindPort: 客户端连接端口；apiPort: 客户端检测与端口分配端口（建议 bindPort+1）\n" +
		"# token: 客户端密钥，请妥善保管；allowPorts: 允许分配的远程 TCP 端口范围\n")
	content := append(header, data...)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return err
	}
	return nil
}

func (c *Config) normalize() {
	c.BindAddr = strings.TrimSpace(c.BindAddr)
	if c.BindAddr == "" {
		c.BindAddr = "0.0.0.0"
	}
	c.APIAddr = strings.TrimSpace(c.APIAddr)
	if c.APIAddr == "" {
		c.APIAddr = "0.0.0.0"
	}
	c.Token = strings.TrimSpace(c.Token)
	c.AllowPorts = strings.TrimSpace(c.AllowPorts)
	c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel))
	switch c.LogLevel {
	case "trace", "debug", "info", "warn", "error":
	default:
		c.LogLevel = "info"
	}
}

func (c Config) validate() error {
	if c.BindPort < 1 || c.BindPort > 65535 {
		return errors.New("bindPort 必须在 1 到 65535 之间")
	}
	if c.APIPort < 1 || c.APIPort > 65535 {
		return errors.New("apiPort 必须在 1 到 65535 之间")
	}
	if c.APIPort == c.BindPort {
		return errors.New("apiPort 不能与 bindPort 相同")
	}
	if len(c.Token) < 8 {
		return errors.New("token 至少需要 8 个字符，建议使用程序自动生成的随机密钥")
	}
	start, end, err := parsePortRange(c.AllowPorts)
	if err != nil {
		return err
	}
	if start <= c.BindPort && c.BindPort <= end {
		return errors.New("allowPorts 不能包含 bindPort")
	}
	if start <= c.APIPort && c.APIPort <= end {
		return errors.New("allowPorts 不能包含 apiPort")
	}
	return nil
}

// parsePortRange 解析 “20000-30000” 或单个端口 “20363”。
func parsePortRange(value string) (int, int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, 0, errors.New("allowPorts 不能为空，例如 20000-30000")
	}
	if strings.Contains(value, "-") {
		parts := strings.SplitN(value, "-", 2)
		start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil {
			return 0, 0, errors.New("allowPorts 格式应为 20000-30000")
		}
		if start < 1 || end > 65535 || start > end {
			return 0, 0, errors.New("allowPorts 范围必须在 1 到 65535 之间，且起始端口不能大于结束端口")
		}
		return start, end, nil
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, 0, errors.New("allowPorts 必须是单个端口或 20000-30000 这样的范围")
	}
	return port, port, nil
}
