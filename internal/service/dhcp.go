package service

import (
	"context"
	"time"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/dhcp"
)

// GetDHCPStatus 返回内部 NAT 网络 DHCP 服务的状态与当前租约。
func (s *HyperVService) GetDHCPStatus() dhcp.Status {
	if s.dhcpManager == nil {
		return dhcp.Status{}
	}
	return s.dhcpManager.Status()
}

// RefreshDHCP 重新读取 NAT 网络并同步 DHCP 服务，返回最新状态。
// 网页端在新建/删除 NAT 后可以调用它立即生效。
func (s *HyperVService) RefreshDHCP() dhcp.Status {
	s.refreshDHCP()
	return s.GetDHCPStatus()
}

// refreshDHCP 从当前 NAT 实例推导内部网络并启动/停止 DHCP。
func (s *HyperVService) refreshDHCP() {
	if s.dhcpManager == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	networks, err := s.currentClient().ListNATNetworks(ctx)
	if err != nil {
		applog.Warn("读取 NAT 网络以启动 DHCP 失败: %v", err)
		return
	}
	items := make([]dhcp.Network, 0, len(networks))
	for _, network := range networks {
		if network.HostIP == "" || network.Prefix == "" {
			continue
		}
		items = append(items, dhcp.Network{
			NATName:    network.Name,
			SwitchName: network.SwitchName,
			HostIP:     network.HostIP,
			Prefix:     network.Prefix,
		})
	}
	s.dhcpManager.Apply(items)
}

// startDHCPWatcher 在开机早期网络/交换机还没准备好时定期重试 DHCP，
// 避免后台服务启动过一次失败后，虚拟机一直拿不到自动分配的 IP。
func (s *HyperVService) startDHCPWatcher(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.GetDHCPStatus().Running {
					s.refreshDHCP()
				}
			}
		}
	}()
}
