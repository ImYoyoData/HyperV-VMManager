package tunnel

import (
	"errors"
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// ParsedProxy 是从 frpc TOML 配置中读取到的单个代理。
type ParsedProxy struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	LocalIP    string `json:"localIP"`
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"`
}

// ParsedConfig 是“粘贴 frpc 配置”解析后的结果，供前端填表使用。
type ParsedConfig struct {
	User                      string        `json:"user"`
	ServerAddr                string        `json:"serverAddr"`
	ServerPort                int           `json:"serverPort"`
	Token                     string        `json:"token"`
	Protocol                  string        `json:"protocol"`
	TLSEnable                 *bool         `json:"tlsEnable,omitempty"`
	DisableCustomTLSFirstByte *bool         `json:"disableCustomTLSFirstByte,omitempty"`
	Proxies                   []ParsedProxy `json:"proxies"`
}

type rawTOMLConfig struct {
	User             string           `toml:"user"`
	ServerAddr       string           `toml:"serverAddr"`
	ServerAddrLegacy string           `toml:"server_addr"`
	ServerPort       int              `toml:"serverPort"`
	ServerPortLegacy *int             `toml:"server_port"`
	Auth             rawTOMLAuth      `toml:"auth"`
	Transport        rawTOMLTransport `toml:"transport"`
	Proxies          []rawTOMLProxy   `toml:"proxies"`
}

type rawTOMLAuth struct {
	Token string `toml:"token"`
}

type rawTOMLTransport struct {
	Protocol string     `toml:"protocol"`
	TLS      rawTOMLTLS `toml:"tls"`
}

type rawTOMLTLS struct {
	Enable                          *bool `toml:"enable"`
	DisableCustomTLSFirstByte       *bool `toml:"disableCustomTLSFirstByte"`
	DisableCustomTLSFirstByteLegacy *bool `toml:"disable_custom_tls_first_byte"`
}

type rawTOMLProxy struct {
	Name             string `toml:"name"`
	Type             string `toml:"type"`
	LocalIP          string `toml:"localIP"`
	LocalIPLegacy    string `toml:"local_ip"`
	LocalPort        int    `toml:"localPort"`
	LocalPortLegacy  *int   `toml:"local_port"`
	RemotePort       int    `toml:"remotePort"`
	RemotePortLegacy *int   `toml:"remote_port"`
}

// ParseConfig 解析用户粘贴的 frpc TOML 配置。
// 支持 frp v0.50+ 的 camelCase 字段，也兼容旧版 snake_case 字段。
func ParseConfig(text string) (*ParsedConfig, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("请粘贴 frpc 配置内容")
	}
	var raw rawTOMLConfig
	if err := toml.Unmarshal([]byte(text), &raw); err != nil {
		return nil, fmt.Errorf("无法解析 TOML 配置: %w", err)
	}

	serverAddr := strings.TrimSpace(raw.ServerAddr)
	if serverAddr == "" {
		serverAddr = strings.TrimSpace(raw.ServerAddrLegacy)
	}
	if serverAddr == "" {
		return nil, errors.New("配置缺少 serverAddr（frps 服务器地址）")
	}
	serverPort := raw.ServerPort
	if serverPort == 0 && raw.ServerPortLegacy != nil {
		serverPort = *raw.ServerPortLegacy
	}
	if serverPort == 0 {
		serverPort = 7000
	}
	protocol := strings.ToLower(strings.TrimSpace(raw.Transport.Protocol))
	if protocol == "" {
		protocol = "tcp"
	}

	disableCustomTLSFirstByte := raw.Transport.TLS.DisableCustomTLSFirstByte
	if disableCustomTLSFirstByte == nil {
		disableCustomTLSFirstByte = raw.Transport.TLS.DisableCustomTLSFirstByteLegacy
	}

	result := &ParsedConfig{
		User:                      strings.TrimSpace(raw.User),
		ServerAddr:                serverAddr,
		ServerPort:                serverPort,
		Token:                     strings.TrimSpace(raw.Auth.Token),
		Protocol:                  protocol,
		TLSEnable:                 raw.Transport.TLS.Enable,
		DisableCustomTLSFirstByte: disableCustomTLSFirstByte,
		Proxies:                   make([]ParsedProxy, 0, len(raw.Proxies)),
	}

	if len(raw.Proxies) == 0 {
		return nil, errors.New("配置中没有找到 [[proxies]] 代理")
	}
	for i, proxy := range raw.Proxies {
		name := strings.TrimSpace(proxy.Name)
		if name == "" {
			name = fmt.Sprintf("proxy-%d", i+1)
		}
		proxyType := strings.ToLower(strings.TrimSpace(proxy.Type))
		if proxyType == "" {
			proxyType = "tcp"
		}
		localIP := strings.TrimSpace(proxy.LocalIP)
		if localIP == "" {
			localIP = strings.TrimSpace(proxy.LocalIPLegacy)
		}
		if localIP == "" {
			localIP = "127.0.0.1"
		}
		localPort := proxy.LocalPort
		if localPort == 0 && proxy.LocalPortLegacy != nil {
			localPort = *proxy.LocalPortLegacy
		}
		remotePort := proxy.RemotePort
		if remotePort == 0 && proxy.RemotePortLegacy != nil {
			remotePort = *proxy.RemotePortLegacy
		}
		if localPort < 1 || localPort > 65535 {
			return nil, fmt.Errorf("代理 %s 的 localPort 必须在 1 到 65535 之间", name)
		}
		if remotePort < 0 || remotePort > 65535 {
			return nil, fmt.Errorf("代理 %s 的 remotePort 必须在 0 到 65535 之间", name)
		}
		result.Proxies = append(result.Proxies, ParsedProxy{
			Name:       name,
			Type:       proxyType,
			LocalIP:    localIP,
			LocalPort:  localPort,
			RemotePort: remotePort,
		})
	}
	return result, nil
}
