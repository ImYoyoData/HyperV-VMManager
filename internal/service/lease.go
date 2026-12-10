package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/lease"
)

// leaseTickInterval 是租期巡检间隔。
//
// 到期停机与回收都不需要分钟级精度，但也不能太粗：1 分钟足够及时，
// 又不会让 PowerShell 调用占满宿主机。
const leaseTickInterval = time.Minute

// maxReclaimAttempts 是自动删除的最大尝试次数。
//
// 超过后停止重试并标记为 reclaim-failed，由人工处理：
// 继续重试既解决不了文件占用问题，又会让日志每分钟刷一条。
const maxReclaimAttempts = 5

// startLeaseWatcher 启动租期巡检。
func (s *HyperVService) startLeaseWatcher() {
	if s.leaseStore == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.leaseCancel = cancel
	s.leaseWG.Add(1)
	go func() {
		defer s.leaseWG.Done()
		ticker := time.NewTicker(leaseTickInterval)
		defer ticker.Stop()
		// 启动后先等一会儿，避开应用启动时的其他 PowerShell 调用。
		select {
		case <-time.After(20 * time.Second):
		case <-ctx.Done():
			return
		}
		s.reconcileLeases(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.reconcileLeases(ctx)
			}
		}
	}()
}

func (s *HyperVService) stopLeaseWatcher() {
	if s.leaseCancel != nil {
		s.leaseCancel()
	}
	s.leaseWG.Wait()
}

// reconcileLeases 推进所有租期记录的状态，并在需要时提交停机/删除任务。
//
// 幂等保证：
//   - 状态机只在跨越边界时前进（expired → grace → reclaiming），
//     已处于目标状态时不重复提交。
//   - 提交任务失败时写入 LastError，但不改状态，下一轮重试。
func (s *HyperVService) reconcileLeases(ctx context.Context) {
	items := s.leaseStore.List()
	if len(items) == 0 {
		return
	}

	now := time.Now()
	// 只有可能需要动虚拟机时才去查列表，避免空转。
	needVMList := false
	for _, item := range items {
		switch item.DerivedStatus(now) {
		case lease.StatusGrace, lease.StatusReclaiming:
			needVMList = true
		}
	}
	if !needVMList {
		return
	}

	vms, err := s.vmNamesForLease(ctx)
	if err != nil {
		// 读不到列表时不能静默：租期巡检会整体停摆，到期该停机和该回收的
		// 虚拟机都不会被处理。把原因记到 store 上，前端据此提示用户。
		s.leaseStore.SetHealth(fmt.Sprintf(
			"租期巡检无法读取虚拟机列表，到期停机与自动回收暂时不会执行。%s",
			leaseFailureHint(err),
		))
		applog.Warn("租期巡检无法读取虚拟机列表: %v", err)
		return
	}
	s.leaseStore.SetHealth("")

	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		s.reconcileOne(item, now, vms)
	}
}

// vmNamesForLease 返回当前存在的虚拟机名称与运行状态。
func (s *HyperVService) vmNamesForLease(ctx context.Context) (map[string]string, error) {
	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	list, err := s.currentClient().ListVMSummaries(callCtx)
	if err != nil {
		return nil, err
	}
	states := make(map[string]string, len(list))
	for _, vm := range list {
		states[vm.Name] = vm.State
	}
	return states, nil
}

// reconcileOne 处理单条租期记录。
func (s *HyperVService) reconcileOne(item lease.Lease, now time.Time, vmStates map[string]string) {
	derived := item.DerivedStatus(now)
	state, exists := vmStates[item.VMName]

	// 虚拟机已经不在了：标记回收完成并清理记录，避免长期保留无效条目。
	if !exists {
		switch derived {
		case lease.StatusReclaiming:
			_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
				l.Status = lease.StatusReclaimed
				l.ReclaimedAt = now.Format(time.RFC3339)
				l.LastError = ""
			})
			applog.Info("租期回收完成：虚拟机 %s 已不存在", item.VMName)
		case lease.StatusGrace, lease.StatusExpired:
			// 到期后虚拟机被手工删除，视同已回收。
			_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
				l.Status = lease.StatusReclaimed
				l.ReclaimedAt = now.Format(time.RFC3339)
				l.LastError = ""
			})
		}
		return
	}

	switch derived {
	case lease.StatusGrace:
		// 宽容期内：确保虚拟机关机，但保留磁盘。
		// 已经是关机态就不提交，避免每分钟重复入队。
		if isStoppedState(state) {
			if item.Status != lease.StatusGrace {
				_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
					l.Status = lease.StatusGrace
					l.LastError = ""
				})
				applog.Info("租期到期：虚拟机 %s 已关机，进入宽容期", item.VMName)
			}
			return
		}
		if _, err := s.SubmitPower(item.VMName, string(hyperv.PowerStop)); err != nil {
			// 已有同类任务在进行时不算错误，下一轮会重新判断状态。
			if strings.Contains(err.Error(), "已有未完成的同类任务") {
				return
			}
			_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
				l.LastError = "提交关机任务失败：" + err.Error()
			})
			applog.Warn("租期停机失败 %s: %v", item.VMName, err)
			return
		}
		_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
			l.Status = lease.StatusGrace
			l.LastError = ""
		})
		applog.Info("租期到期：已提交 %s 的关机任务，进入宽容期", item.VMName)

	case lease.StatusReclaiming:
		// 有上限地重试：删除反复失败（磁盘被占用、文件被锁定）时不能每分钟
		// 无限提交，否则日志刷屏且用户永远看到"回收中"却不知道卡在哪。
		if item.ReclaimAttempts >= maxReclaimAttempts {
			_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
				l.Status = lease.StatusReclaimFailed
			})
			applog.Warn("租期回收连续失败 %d 次，已停止重试：%s", item.ReclaimAttempts, item.VMName)
			return
		}

		// 宽容期结束且开启了自动删除：删除虚拟机与虚拟硬盘。
		if _, err := s.submitDelete(item.VMName, true, true); err != nil {
			if strings.Contains(err.Error(), "已有未完成的同类任务") {
				return
			}
			_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
				l.LastError = "提交删除任务失败：" + err.Error()
				l.ReclaimAttempts++
			})
			applog.Warn("租期回收失败 %s: %v", item.VMName, err)
			return
		}
		_, _, _ = s.leaseStore.Update(item.ID, now, func(l *lease.Lease) {
			l.Status = lease.StatusReclaiming
			l.LastError = ""
			l.ReclaimAttempts++
		})
		applog.Info("租期回收：已提交 %s 的删除任务（含虚拟硬盘），第 %d 次", item.VMName, item.ReclaimAttempts)
	}
}

// isStoppedState 判断虚拟机是否已经不在运行。
func isStoppedState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "off", "stopped", "saved", "paused", "已关闭", "已停止", "已保存", "已暂停":
		return true
	}
	return false
}

// ---------- 对外方法 ----------

// ListLeases 返回全部租期记录，并按当前时间刷新展示状态。
func (s *HyperVService) ListLeases() []lease.Lease {
	items := s.leaseStore.List()
	now := time.Now()
	for i := range items {
		items[i].Status = items[i].DerivedStatus(now)
	}
	return items
}

// SaveLease 新增或更新一条租期记录。
func (s *HyperVService) SaveLease(item lease.Lease) (*lease.Lease, error) {
	saved, err := s.leaseStore.Save(item, time.Now())
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

// RemoveLease 删除租期记录（只停止自动管理，不动虚拟机）。
func (s *HyperVService) RemoveLease(id string) error {
	return s.leaseStore.Remove(strings.TrimSpace(id))
}

// RenewLease 按天数续费。
func (s *HyperVService) RenewLease(id string, days int) (*lease.Lease, error) {
	if days < 1 || days > 3650 {
		return nil, errInvalidLeaseDays
	}
	now := time.Now()
	item, ok := s.leaseStore.Get(strings.TrimSpace(id))
	if !ok {
		return nil, errLeaseNotFound
	}
	// 从"当前到期时间"往后延，已过期则从现在开始算，避免续费后仍然过期。
	base := item.ExpireTime()
	if base.Before(now) {
		base = now
	}
	updated, err := s.leaseStore.Renew(item.ID, base.AddDate(0, 0, days), now)
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// GetLeaseByVM 返回某台虚拟机的租期，便于开通后回查。
func (s *HyperVService) GetLeaseByVM(vmName string) (*lease.Lease, bool) {
	item, ok := s.leaseStore.GetByVM(strings.TrimSpace(vmName))
	if !ok {
		return nil, false
	}
	item.Status = item.DerivedStatus(time.Now())
	return item, true
}

// renameLeaseForVM 在虚拟机改名后把租期记录迁移到新名称。
//
// 租期以虚拟机名称为业务主键；不迁移的话，改名后的虚拟机会脱离租期管理，
// 旧记录则会在巡检时因为找不到虚拟机而被误判为回收/失败。
func (s *HyperVService) renameLeaseForVM(oldName, newName string) {
	if s.leaseStore == nil {
		return
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" || strings.EqualFold(oldName, newName) {
		return
	}
	item, ok := s.leaseStore.GetByVM(oldName)
	if !ok {
		return
	}
	if _, exists := s.leaseStore.GetByVM(newName); exists {
		applog.Warn("虚拟机 %s 改名为 %s，但新名称已有一条租期记录，未自动迁移", oldName, newName)
		return
	}
	if _, _, err := s.leaseStore.Update(item.ID, time.Now(), func(current *lease.Lease) {
		current.VMName = newName
	}); err != nil {
		applog.Warn("迁移虚拟机 %s -> %s 的租期记录失败: %v", oldName, newName, err)
		return
	}
	applog.Info("已把虚拟机 %s 的租期记录迁移到 %s", oldName, newName)
}

// forgetLeaseForVM 在虚拟机被手工删除后清理租期记录。
func (s *HyperVService) forgetLeaseForVM(vmName string) {
	if s.leaseStore == nil {
		return
	}
	if err := s.leaseStore.RemoveByVM(vmName); err != nil {
		applog.Warn("清理租期记录失败 %s: %v", vmName, err)
	}
}

var (
	errInvalidLeaseDays = errors.New("续费天数必须在 1 到 3650 之间")
	errLeaseNotFound    = errors.New("租期记录不存在，可能已被删除")
)

// leaseFailureHint 把底层的 PowerShell 报错翻译成用户能照做的说明。
//
// 租期巡检最常见的失败原因就是 Hyper-V 不可用；这时给出"去环境检查"
// 的指引比原文更有用。
func leaseFailureHint(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "项识别为") || strings.Contains(text, "not recognized"):
		return "通常是没有安装 Hyper-V、服务未启动，或当前进程不是管理员。请到“环境检查”页按提示处理。"
	case strings.Contains(text, "拒绝访问") || strings.Contains(text, "Access is denied"):
		return "当前进程没有权限操作 Hyper-V。请以管理员身份运行本应用。"
	case strings.Contains(text, "超时") || strings.Contains(text, "timeout"):
		return "读取超时，可能是宿主负载过高。稍后会自动重试。"
	}
	return text
}

// GetLeaseHealth 返回租期巡检的整体健康状况；空字符串表示正常。
//
// 与单条记录的 LastError 不同，这里表示"整个自动回收机制暂时不可用"，
// 例如宿主机上读不到虚拟机列表，此时所有租期都不会被处理。
func (s *HyperVService) GetLeaseHealth() string {
	if s.leaseStore == nil {
		return ""
	}
	return s.leaseStore.Health()
}
