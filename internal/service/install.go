package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/hyperv"
)

// InstallHyperV 启用 Hyper-V 组件。
//
// 这是不可逆的系统操作，调用前前端必须完成明确确认。服务端会再做一次
// 前置检查：只有确实未启用时才执行，避免用户误点后对已装好的系统重复操作。
func (s *HyperVService) InstallHyperV(restart bool) (*hyperv.HyperVInstallResult, error) {
	if !hyperv.IsAdmin() {
		return nil, errors.New("启用 Hyper-V 需要管理员权限。请以管理员身份运行本应用后重试")
	}

	// 先确认当前状态，防止重复启用。
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	state, err := s.currentClient().HyperVFeatureState(ctx)
	if err != nil {
		// 读不到状态不阻断，交给命令本身报错，但记录日志便于排查。
		applog.Warn("读取 Hyper-V 功能状态失败: %v", err)
	}
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "enabled":
		return &hyperv.HyperVInstallResult{
			Ok:      true,
			Message: "Hyper-V 组件已经启用，无需重复安装。",
		}, nil
	case "unsupported":
		return nil, errors.New("当前 Windows 版本不支持 Hyper-V（家庭版需要升级到专业版或更高版本）")
	}

	applog.Info("用户确认启用 Hyper-V 组件，restart=%v", restart)
	result, err := s.currentClient().EnableHyperV(ctx, restart)
	if err != nil {
		return nil, err
	}
	// 组件状态变了，清掉缓存让下次检查重新读取。
	s.invalidateEnvironmentCache()
	return result, nil
}

// invalidateEnvironmentCache 丢弃环境检查缓存。
func (s *HyperVService) invalidateEnvironmentCache() {
	s.envMu.Lock()
	s.envStatus = nil
	s.envMu.Unlock()
}
