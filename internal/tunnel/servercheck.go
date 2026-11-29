package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ServerInfo 是自建穿透服务端（hv-tunnelserver）的探测结果。
type ServerInfo struct {
	Reachable  bool   `json:"reachable"`
	Managed    bool   `json:"managed"`
	Version    string `json:"version,omitempty"`
	BindPort   int    `json:"bindPort,omitempty"`
	APIPort    int    `json:"apiPort,omitempty"`
	AllowStart int    `json:"allowStart,omitempty"`
	AllowEnd   int    `json:"allowEnd,omitempty"`
	Message    string `json:"message,omitempty"`
}

// ServerPortCheck 是远程端口检测结果。
type ServerPortCheck struct {
	Port      int    `json:"port"`
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"`
}

// SplitServerAddress 兼容用户把 “http://host:port” 或 “host:7000” 直接粘进地址框。
func SplitServerAddress(value string, defaultPort int) (string, int) {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "http://")
	value = strings.TrimPrefix(value, "https://")
	value = strings.TrimSuffix(value, "/")
	if host, portText, err := net.SplitHostPort(value); err == nil {
		if port, err := strconv.Atoi(portText); err == nil && port > 0 && port <= 65535 {
			return strings.Trim(host, "[]"), port
		}
	}
	return value, defaultPort
}

func apiBaseURL(addr string, apiPort int) string {
	if apiPort <= 0 {
		apiPort = 7001
	}
	host, _ := SplitServerAddress(addr, apiPort)
	return "http://" + net.JoinHostPort(host, strconv.Itoa(apiPort))
}

func doAPIRequest(ctx context.Context, addr string, apiPort int, token, path string) ([]byte, int, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBaseURL(addr, apiPort)+path, nil)
	if err != nil {
		return nil, 0, err
	}
	if strings.TrimSpace(token) != "" {
		req.Header.Set("X-Tunnel-Token", token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

// ProbeServer 先尝试访问自建服务端的检测接口；失败时回退到检测连接端口是否开放。
// 这样可以同时兼容第三方 frps（没有检测接口）和本程序自带的 hv-tunnelserver。
func ProbeServer(ctx context.Context, addr string, bindPort, apiPort int, token string) (*ServerInfo, error) {
	host, port := SplitServerAddress(addr, bindPort)
	if strings.TrimSpace(host) == "" {
		return nil, errors.New("请填写服务器地址")
	}
	if port < 1 || port > 65535 {
		return nil, errors.New("服务器连接端口必须在 1 到 65535 之间")
	}
	if apiPort <= 0 {
		apiPort = port + 1
	}

	body, status, err := doAPIRequest(ctx, host, apiPort, token, "/api/v1/info")
	if err == nil {
		switch status {
		case http.StatusOK:
			var info ServerInfo
			if err := json.Unmarshal(body, &info); err != nil {
				return nil, fmt.Errorf("检测接口返回格式错误: %w", err)
			}
			info.Reachable = true
			info.Managed = true
			if info.BindPort == 0 {
				info.BindPort = port
			}
			if info.APIPort == 0 {
				info.APIPort = apiPort
			}
			return &info, nil
		case http.StatusUnauthorized:
			return nil, errors.New("服务器可以连接，但密钥不正确")
		}
	}

	// 没有检测接口时，至少确认 frps 连接端口是否开放。
	dialer := net.Dialer{Timeout: 4 * time.Second}
	conn, dialErr := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if dialErr != nil {
		if err != nil {
			return nil, fmt.Errorf("无法连接服务器 %s:%d：%v", host, port, dialErr)
		}
		return nil, fmt.Errorf("无法连接服务器 %s:%d：%v", host, port, dialErr)
	}
	_ = conn.Close()
	return &ServerInfo{
		Reachable: true,
		Managed:   false,
		BindPort:  port,
		Message:   "连接端口已开放，但没有检测到 HyperV 穿透服务端的检测接口（可能是第三方 frps）",
	}, nil
}

// CheckServerPort 通过自建服务端接口检查远程端口是否可用。
func CheckServerPort(ctx context.Context, addr string, apiPort int, token string, port int) (*ServerPortCheck, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("端口必须在 1 到 65535 之间")
	}
	body, status, err := doAPIRequest(ctx, addr, apiPort, token, fmt.Sprintf("/api/v1/ports/check?port=%d", port))
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("检测端口失败（HTTP %d）", status)
	}
	var result ServerPortCheck
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("检测接口返回格式错误: %w", err)
	}
	return &result, nil
}

// AllocateServerPort 让自建服务端在允许范围内随机分配一个可用端口。
func AllocateServerPort(ctx context.Context, addr string, apiPort int, token string) (int, error) {
	body, status, err := doAPIRequest(ctx, addr, apiPort, token, "/api/v1/ports/random")
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK {
		return 0, errors.New("服务端没有可用端口，请检查 allowPorts 范围")
	}
	var result struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, err
	}
	if result.Port < 1 || result.Port > 65535 {
		return 0, errors.New("服务端返回了无效端口")
	}
	return result.Port, nil
}
