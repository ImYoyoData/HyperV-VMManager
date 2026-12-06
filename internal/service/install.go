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
// 前置检查，但只在"确定不需要修复"时才提前返回：
// 功能项显示 Enabled 并不等于可用，安装被中断时功能项仍是启用状态，
// 而 vmms 服务与 Hyper-V 模块可能缺失。此时必须继续走 EnableHyperV
// 补齐组件，否则用户点"一键启用"只会看到"无需重复安装"，问题永远修不好。
func (s *HyperVService) InstallHyperV(restart bool) (*hyperv.HyperVInstallResult, error) {
	if !hyperv.IsAdmin() {
		return nil, errors.New("启用 Hyper-V 需要管理员权限。请以管理员身份运行本应用后重试")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	state, err := s.currentClient().HyperVFeatureState(ctx)
	if err != nil {
		// 读不到状态不阻断，交给命令本身报错，但记录日志便于排查。
		applog.Warn("读取 Hyper-V 功能状态失败: %v", err)
	}
	if strings.EqualFold(strings.TrimSpace(state), "unsupported") {
		return nil, errors.New("当前 Windows 版本不支持 Hyper-V（家庭版需要升级到专业版或更高版本）")
	}

	// EnableHyperV 内部会判断"功能启用 + 服务注册 + 模块存在"三件事，
	// 全部满足才返回"无需重复安装"，这里不再重复判断。
	applog.Info("用户确认启用 Hyper-V 组件，restart=%v，当前功能状态=%s", restart, state)
	result, err := s.currentClient().EnableHyperV(ctx, restart)
	if err != nil {
		return nil, err
	}
	// 组件状态可能变了，清掉缓存让下次检查重新读取。
	s.invalidateEnvironmentCache()
	return result, nil
}

// invalidateEnvironmentCache 丢弃环境检查缓存。
func (s *HyperVService) invalidateEnvironmentCache() {
	s.envMu.Lock()
	s.envStatus = nil
	s.envMu.Unlock()
}
