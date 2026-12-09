package service

import (
	"errors"
	"reflect"

	"hypervvmmanager/internal/settings"
	"hypervvmmanager/internal/tunnel"
)

// GetTunnelProfileStatuses 返回所有独立穿透配置的运行状态，按配置 ID 索引。
func (s *HyperVService) GetTunnelProfileStatuses() map[string]tunnel.Status {
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	result := make(map[string]tunnel.Status, len(s.profileRunners))
	for id, runner := range s.profileRunners {
		result[id] = runner.Status()
	}
	return result
}

// RestartTunnelProfile 按当前配置重新连接某条独立穿透配置。
func (s *HyperVService) RestartTunnelProfile(id string) (tunnel.Status, error) {
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	runner := s.profileRunners[id]
	profile, ok := s.profileConfigs[id]
	if runner == nil || !ok {
		return tunnel.Status{}, errors.New("穿透配置不存在或未启用")
	}
	return runner.Apply(tunnel.ConfigFromProfile(profile)), nil
}

// ParseTunnelConfig 解析用户粘贴的 frpc TOML 配置，供内网穿透页面自动填表。
func (s *HyperVService) ParseTunnelConfig(text string) (*tunnel.ParsedConfig, error) {
	return tunnel.ParseConfig(text)
}

// applyTunnelProfiles 按配置 ID 复用、停止或重建 frpc 实例。
// 停用的配置、以及还没有添加端口的自建配置不运行 frpc。
func (s *HyperVService) applyTunnelProfiles(profiles []settings.TunnelProfile) {
	s.profileMu.Lock()
	defer s.profileMu.Unlock()

	next := make(map[string]settings.TunnelProfile, len(profiles))
	for _, profile := range profiles {
		next[profile.ID] = profile
	}
	for id, runner := range s.profileRunners {
		if _, ok := next[id]; ok {
			continue
		}
		runner.Stop()
		delete(s.profileRunners, id)
		delete(s.profileConfigs, id)
	}
	for _, profile := range profiles {
		if !profile.Enabled || len(profile.Proxies) == 0 {
			if runner := s.profileRunners[profile.ID]; runner != nil {
				runner.Stop()
				delete(s.profileRunners, profile.ID)
				delete(s.profileConfigs, profile.ID)
			}
			continue
		}
		runner := s.profileRunners[profile.ID]
		if runner == nil {
			runner = tunnel.New()
			s.profileRunners[profile.ID] = runner
		}
		if previous, ok := s.profileConfigs[profile.ID]; ok && reflect.DeepEqual(previous, profile) {
			continue
		}
		if _, ok := s.profileConfigs[profile.ID]; ok {
			// 已有客户端时热更新代理列表，避免重启 frpc 断开正在使用的隧道。
			runner.Update(tunnel.ConfigFromProfile(profile))
		} else {
			runner.Apply(tunnel.ConfigFromProfile(profile))
		}
		s.profileConfigs[profile.ID] = profile
	}
}

func (s *HyperVService) stopTunnelProfiles() {
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	for id, runner := range s.profileRunners {
		runner.Stop()
		delete(s.profileRunners, id)
		delete(s.profileConfigs, id)
	}
}
