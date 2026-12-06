package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hypervvmmanager/internal/settings"
	"hypervvmmanager/internal/tunnel"
)

// ProbeTunnelServer 检测服务器是否可达，并尽量读取自建服务端的端口范围。
func (s *HyperVService) ProbeTunnelServer(profile settings.TunnelProfile) (*tunnel.ServerInfo, error) {
	profile.ServerAddr = strings.TrimSpace(profile.ServerAddr)
	if profile.ServerAddr == "" {
		return nil, errors.New("请填写服务器地址")
	}
	bindPort := profile.ServerPort
	if bindPort < 1 || bindPort > 65535 {
		bindPort = 7000
	}
	apiPort := profile.APIPort
	if apiPort <= 0 {
		apiPort = bindPort + 1
	}
	token := strings.TrimSpace(profile.Token)
	if token == "" && profile.ID != "" {
		for _, existing := range s.settings.Get().TunnelProfiles {
			if existing.ID != profile.ID {
				continue
			}
			// 只在该配置原本就指向同一个服务器时才回填已保存的 Token。
			// 否则调用方只要带上别人的配置 ID、换一个自己的地址，就能让
			// 宿主机拿着存储的密钥去访问任意主机（SSRF + 密钥泄露）。
			if sameTunnelServer(existing, profile) {
				token = existing.Token
			}
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return tunnel.ProbeServer(ctx, profile.ServerAddr, bindPort, apiPort, token)
}

// sameTunnelServer 判断两条穿透配置是否指向同一个 frps 服务。
// 地址或管理端口不同就视为不同服务器，不能复用已保存的 Token。
func sameTunnelServer(a, b settings.TunnelProfile) bool {
	if !strings.EqualFold(strings.TrimSpace(a.ServerAddr), strings.TrimSpace(b.ServerAddr)) {
		return false
	}
	aAPIPort, bAPIPort := tunnelAPIPort(a), tunnelAPIPort(b)
	if aAPIPort != bAPIPort {
		return false
	}
	return a.ServerPort == b.ServerPort
}

// tunnelAPIPort 返回配置实际使用的管理端口，与 ProbeTunnelServer 的推断保持一致。
func tunnelAPIPort(profile settings.TunnelProfile) int {
	if profile.APIPort > 0 {
		return profile.APIPort
	}
	bindPort := profile.ServerPort
	if bindPort < 1 || bindPort > 65535 {
		bindPort = 7000
	}
	return bindPort + 1
}

// SaveTunnelProfile 新建或更新一条独立穿透配置（自建 frps 或第三方导入）。
// 返回保存后的完整设置，便于前端同步 app.settings。
func (s *HyperVService) SaveTunnelProfile(profile settings.TunnelProfile) (*settings.Settings, error) {
	profile.ID = strings.TrimSpace(profile.ID)
	profile.Name = strings.TrimSpace(profile.Name)
	profile.ServerAddr = strings.TrimSpace(profile.ServerAddr)
	profile.User = strings.TrimSpace(profile.User)
	profile.Token = strings.TrimSpace(profile.Token)
	profile.Protocol = strings.ToLower(strings.TrimSpace(profile.Protocol))
	if profile.Protocol == "" {
		profile.Protocol = "tcp"
	}
	if profile.ServerAddr == "" {
		return nil, errors.New("请填写 frps 服务器地址")
	}
	if profile.ServerPort == 0 {
		profile.ServerPort = 7000
	}
	if profile.ServerPort < 1 || profile.ServerPort > 65535 {
		return nil, errors.New("frps 端口必须在 1 到 65535 之间")
	}
	switch profile.Protocol {
	case "tcp", "kcp", "quic", "websocket", "wss":
	default:
		return nil, errors.New("传输协议必须是 TCP、KCP、QUIC、WebSocket 或 WSS")
	}
	if profile.Managed {
		if profile.APIPort == 0 && profile.ServerPort < 65535 {
			profile.APIPort = profile.ServerPort + 1
		}
		if profile.APIPort < 1 || profile.APIPort > 65535 {
			return nil, errors.New("检测端口必须在 1 到 65535 之间")
		}
		if profile.AllowPortStart != 0 || profile.AllowPortEnd != 0 {
			if profile.AllowPortStart < 1 || profile.AllowPortEnd > 65535 || profile.AllowPortStart > profile.AllowPortEnd {
				return nil, errors.New("允许端口范围无效，例如 20000-30000")
			}
		}
	} else {
		profile.APIPort = 0
		profile.AllowPortStart = 0
		profile.AllowPortEnd = 0
	}
	if profile.Name == "" {
		profile.Name = profile.ServerAddr
	}

	for i := range profile.Proxies {
		proxy, err := normalizeTunnelProxy(profile.Proxies[i])
		if err != nil {
			return nil, err
		}
		profile.Proxies[i] = proxy
	}
	if err := validateTunnelProxyNames(profile); err != nil {
		return nil, err
	}
	seenRemote := map[int]bool{}
	for _, proxy := range profile.Proxies {
		if proxy.RemotePort == 0 {
			continue
		}
		if seenRemote[proxy.RemotePort] {
			return nil, fmt.Errorf("远程端口 %d 在配置内重复，请换一个端口", proxy.RemotePort)
		}
		seenRemote[proxy.RemotePort] = true
	}

	current := s.settings.Get()
	var existing *settings.TunnelProfile
	for i := range current.TunnelProfiles {
		if current.TunnelProfiles[i].ID == profile.ID && profile.ID != "" {
			copied := current.TunnelProfiles[i]
			existing = &copied
			break
		}
	}
	// 编辑时 Token 留空表示保持原值，避免脱敏后的界面把 Token 清掉。
	//
	// 但这有一个安全前提：必须仍然指向同一台 frps 服务器。否则任何人只要
	// 把 ServerAddr 改成自己的地址、Token 留空，服务端就会把原 Token 回填，
	// 随后 frpc 带着这个 Token 连到攻击者的服务器上。
	if existing != nil && profile.Token == "" {
		if !sameTunnelServer(*existing, profile) {
			return nil, errors.New("服务器地址已变更，请重新填写穿透 Token；不会把原服务器的凭据发送到新地址")
		}
		profile.Token = existing.Token
	}
	if err := validateTunnelRemotePorts(current.TunnelProfiles, profile); err != nil {
		return nil, err
	}

	var saved settings.Settings
	var err error
	if existing == nil {
		profile.ID = ""
		saved, err = s.settings.Update(func(value *settings.Settings) {
			value.TunnelProfiles = append(value.TunnelProfiles, profile)
		})
	} else {
		saved, err = s.settings.Update(func(value *settings.Settings) {
			for i := range value.TunnelProfiles {
				if value.TunnelProfiles[i].ID == profile.ID {
					value.TunnelProfiles[i] = profile
					return
				}
			}
		})
	}
	if err != nil {
		return nil, err
	}
	s.applyTunnelProfiles(saved.TunnelProfiles)
	return &saved, nil
}

// RemoveTunnelProfile 删除一条穿透配置并停止对应 frpc 连接。
func (s *HyperVService) RemoveTunnelProfile(id string) (*settings.Settings, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("穿透配置 ID 不能为空")
	}
	found := false
	saved, err := s.settings.Update(func(value *settings.Settings) {
		next := make([]settings.TunnelProfile, 0, len(value.TunnelProfiles))
		for _, profile := range value.TunnelProfiles {
			if profile.ID == id {
				found = true
				continue
			}
			next = append(next, profile)
		}
		value.TunnelProfiles = next
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("穿透配置不存在")
	}
	s.applyTunnelProfiles(saved.TunnelProfiles)
	return &saved, nil
}

// SaveTunnelProfileProxy 为指定配置添加或更新一个端口，并在启用状态下
// 实际连接 frps 验证远程端口：端口被占用或不可用时会自动回滚。
func (s *HyperVService) SaveTunnelProfileProxy(profileID string, proxy settings.TunnelProfileProxy) (*settings.Settings, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("请选择要添加端口的穿透配置")
	}
	normalized, err := normalizeTunnelProxy(proxy)
	if err != nil {
		return nil, err
	}
	proxy = normalized

	current := s.settings.Get()
	var target *settings.TunnelProfile
	for i := range current.TunnelProfiles {
		if current.TunnelProfiles[i].ID == profileID {
			copied := current.TunnelProfiles[i]
			target = &copied
			break
		}
	}
	if target == nil {
		return nil, errors.New("穿透配置不存在，请刷新页面后重试")
	}

	// 自建服务端：先在服务端上检查目标端口，或直接分配一个可用端口。
	// 接口不可达时跳过，保存后的 frpc 实测仍会兜底检测。
	if target.Managed {
		apiPort := target.APIPort
		if apiPort <= 0 {
			apiPort = target.ServerPort + 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		if proxy.RemotePort == 0 && target.AllowPortStart > 0 && target.AllowPortEnd >= target.AllowPortStart {
			if allocated, allocateErr := tunnel.AllocateServerPort(ctx, target.ServerAddr, apiPort, target.Token); allocateErr == nil {
				proxy.RemotePort = allocated
			}
		} else if proxy.RemotePort > 0 {
			if check, checkErr := tunnel.CheckServerPort(ctx, target.ServerAddr, apiPort, target.Token, proxy.RemotePort); checkErr == nil && !check.Available {
				cancel()
				message := strings.TrimSpace(check.Message)
				if message == "" {
					message = fmt.Sprintf("远程端口 %d 已被占用，请换一个端口", proxy.RemotePort)
				}
				return nil, errors.New(message)
			}
		}
		cancel()
	}

	// 同一个配置内代理名唯一；重名视为编辑原端口。
	for _, item := range target.Proxies {
		if item.Name == proxy.Name {
			continue
		}
		if proxy.RemotePort > 0 && item.RemotePort == proxy.RemotePort {
			return nil, fmt.Errorf("远程端口 %d 已被配置内的代理「%s」使用", proxy.RemotePort, item.Name)
		}
	}
	candidate := *target
	candidate.Proxies = make([]settings.TunnelProfileProxy, 0, len(target.Proxies)+1)
	replaced := false
	for _, item := range target.Proxies {
		if item.Name == proxy.Name {
			candidate.Proxies = append(candidate.Proxies, proxy)
			replaced = true
			continue
		}
		candidate.Proxies = append(candidate.Proxies, item)
	}
	if !replaced {
		candidate.Proxies = append(candidate.Proxies, proxy)
	}
	if err := validateTunnelRemotePorts(current.TunnelProfiles, candidate); err != nil {
		return nil, err
	}
	proxy.Type = "tcp"

	previous := current
	saved, err := s.settings.Update(func(value *settings.Settings) {
		for i := range value.TunnelProfiles {
			if value.TunnelProfiles[i].ID != profileID {
				continue
			}
			replaced := false
			for j := range value.TunnelProfiles[i].Proxies {
				if value.TunnelProfiles[i].Proxies[j].Name == proxy.Name {
					value.TunnelProfiles[i].Proxies[j] = proxy
					replaced = true
					break
				}
			}
			if !replaced {
				value.TunnelProfiles[i].Proxies = append(value.TunnelProfiles[i].Proxies, proxy)
			}
			return
		}
	})
	if err != nil {
		return nil, err
	}
	s.applyTunnelProfiles(saved.TunnelProfiles)

	// 配置停用时无法实际连接检测，直接保存，由用户启用时再连接。
	if target.Enabled {
		if err := s.waitTunnelProxyReady(profileID, proxy.Name, 10*time.Second); err != nil {
			_, _ = s.settings.Update(func(value *settings.Settings) {
				value.TunnelProfiles = previous.TunnelProfiles
			})
			s.applyTunnelProfiles(previous.TunnelProfiles)
			return nil, err
		}
	}
	return &saved, nil
}

// RemoveTunnelProfileProxy 删除指定配置中的一个端口。
func (s *HyperVService) RemoveTunnelProfileProxy(profileID, proxyName string) (*settings.Settings, error) {
	profileID = strings.TrimSpace(profileID)
	proxyName = strings.TrimSpace(proxyName)
	if profileID == "" || proxyName == "" {
		return nil, errors.New("缺少穿透配置或端口名称")
	}
	found := false
	saved, err := s.settings.Update(func(value *settings.Settings) {
		for i := range value.TunnelProfiles {
			if value.TunnelProfiles[i].ID != profileID {
				continue
			}
			next := make([]settings.TunnelProfileProxy, 0, len(value.TunnelProfiles[i].Proxies))
			for _, item := range value.TunnelProfiles[i].Proxies {
				if item.Name == proxyName {
					found = true
					continue
				}
				next = append(next, item)
			}
			value.TunnelProfiles[i].Proxies = next
			return
		}
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("端口映射不存在，可能已被删除")
	}
	s.applyTunnelProfiles(saved.TunnelProfiles)
	return &saved, nil
}

func normalizeTunnelProxy(proxy settings.TunnelProfileProxy) (settings.TunnelProfileProxy, error) {
	proxy.Type = strings.ToLower(strings.TrimSpace(proxy.Type))
	if proxy.Type == "" {
		proxy.Type = "tcp"
	}
	if proxy.Type != "tcp" {
		return proxy, errors.New("当前只支持 TCP 端口映射")
	}
	proxy.LocalIP = strings.TrimSpace(proxy.LocalIP)
	if proxy.LocalIP == "" {
		proxy.LocalIP = "127.0.0.1"
	}
	if proxy.LocalPort < 1 || proxy.LocalPort > 65535 {
		return proxy, errors.New("本地端口必须在 1 到 65535 之间")
	}
	if proxy.RemotePort < 0 || proxy.RemotePort > 65535 {
		return proxy, errors.New("远程端口必须在 0 到 65535 之间，留空表示由 frps 随机分配")
	}
	if proxy.Name == "" {
		if proxy.RemotePort > 0 {
			proxy.Name = fmt.Sprintf("tcp-%d", proxy.RemotePort)
		} else {
			proxy.Name = fmt.Sprintf("tcp-%d", proxy.LocalPort)
		}
	}
	proxy.Name = settings.NormalizeProxyName(proxy.Name)
	if proxy.Name == "" {
		proxy.Name = fmt.Sprintf("tcp-%d", proxy.LocalPort)
	}
	return proxy, nil
}

func validateTunnelProxyNames(profile settings.TunnelProfile) error {
	seen := map[string]bool{}
	for _, proxy := range profile.Proxies {
		if seen[proxy.Name] {
			return fmt.Errorf("代理名称「%s」重复，请换一个名称", proxy.Name)
		}
		seen[proxy.Name] = true
	}
	return nil
}

// validateTunnelRemotePorts 检查同一台 frps 上的远程端口是否重复。
// 远程端口由 frps 全局绑定，重复会导致后启动的代理连接失败。
func validateTunnelRemotePorts(profiles []settings.TunnelProfile, profile settings.TunnelProfile) error {
	for _, other := range profiles {
		if other.ID == profile.ID {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(other.ServerAddr), strings.TrimSpace(profile.ServerAddr)) {
			continue
		}
		if other.ServerPort != profile.ServerPort {
			continue
		}
		for _, existing := range other.Proxies {
			if existing.RemotePort == 0 {
				continue
			}
			for _, proxy := range profile.Proxies {
				if proxy.RemotePort == existing.RemotePort {
					return fmt.Errorf(
						"远程端口 %d 已被配置「%s」的代理「%s」占用，请换一个端口",
						proxy.RemotePort, other.Name, existing.Name)
				}
			}
		}
	}
	return nil
}

// waitTunnelProxyReady 等待代理真正连上 frps 并分配远程地址。
func (s *HyperVService) waitTunnelProxyReady(profileID, proxyName string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	lastErr := ""
	for {
		s.profileMu.Lock()
		runner := s.profileRunners[profileID]
		s.profileMu.Unlock()
		if runner != nil {
			status := runner.Status()
			if proxy, ok := status.Proxy(proxyName); ok {
				switch proxy.Phase {
				case tunnel.ProxyPhaseRunning:
					return nil
				case tunnel.ProxyPhaseStartError, tunnel.ProxyPhaseCheckFailed:
					message := strings.TrimSpace(proxy.Error)
					if message == "" {
						message = strings.TrimSpace(status.Error)
					}
					if message == "" {
						message = "frp 代理启动失败"
					}
					return errors.New(cleanTunnelProxyError(message))
				}
			}
			if !status.Running && strings.TrimSpace(status.Error) != "" {
				return errors.New(cleanTunnelProxyError(status.Error))
			}
			if strings.TrimSpace(status.Error) != "" {
				lastErr = status.Error
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if lastErr != "" {
		return errors.New(cleanTunnelProxyError(lastErr))
	}
	return errors.New("等待 frps 分配远程端口超时：请确认远程端口可用，且位于 frps 的 allowPorts 允许范围内")
}

// cleanTunnelProxyError 把 frp 的英文端口冲突提示转换成中文。
func cleanTunnelProxyError(message string) string {
	return tunnel.HumanizeError(message)
}
