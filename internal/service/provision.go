package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/lease"
	"hypervvmmanager/internal/tasks"
	"hypervvmmanager/internal/template"
)

// validateProvision 校验开通请求。
func validateProvision(r lease.ProvisionRequest) error {
	if strings.TrimSpace(r.TemplateID) == "" {
		return errors.New("缺少模板 ID")
	}
	if err := hyperv.ValidateName(strings.TrimSpace(r.Name)); err != nil {
		return fmt.Errorf("虚拟机名称无效: %w", err)
	}
	if r.Days < 1 || r.Days > 3650 {
		return errors.New("租期天数必须在 1 到 3650 之间")
	}
	if r.GraceDays < 0 || r.GraceDays > 365 {
		return errors.New("宽容期天数必须在 0 到 365 之间")
	}
	return nil
}

// Provision 开通一台虚拟机：建机 + 设置租期。
//
// 建机是异步任务，所以这里返回任务 ID，租期记录会立即写入——
// 即使建机失败，租期也会随虚拟机不存在而在下次巡检时自动标记回收，
// 不会留下永远挂着却没有任何虚拟机的空记录。
func (s *HyperVService) Provision(req lease.ProvisionRequest) (*lease.ProvisionResult, error) {
	if err := validateProvision(req); err != nil {
		return nil, err
	}
	item, ok := s.templateStore.Get(strings.TrimSpace(req.TemplateID))
	if !ok {
		return nil, errors.New("模板不存在，可能已被删除")
	}
	name := strings.TrimSpace(req.Name)

	// 名称冲突在提交任务前就挡住，避免建机任务排进队列后才失败。
	if _, exists := s.leaseStore.GetByVM(name); exists {
		return nil, fmt.Errorf("虚拟机名称「%s」已被其它租期记录占用，请换一个名称", name)
	}

	task, err := s.deployOne(*item, template.DeployRequest{
		NamePrefix:      name,
		Count:           1,
		Directory:       req.Directory,
		MemoryStartupMB: req.MemoryStartupMB,
		CPUCount:        req.CPUCount,
	}, name)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	saved, err := s.leaseStore.Save(lease.Lease{
		VMName:     name,
		ExpiresAt:  now.AddDate(0, 0, req.Days).Format(time.RFC3339),
		GraceDays:  req.GraceDays,
		AutoDelete: req.AutoDelete,
		Status:     lease.StatusActive,
		ExternalID: req.ExternalID,
		Note:       req.Note,
	}, now)
	if err != nil {
		// 租期写入失败时不能装作成功：建机任务已经在跑，
		// 但这次开通没有归还机制，必须明确告诉调用方。
		return nil, fmt.Errorf("建机任务已提交（%s），但租期写入失败: %w", task.ID, err)
	}

	result := &lease.ProvisionResult{
		TaskID: task.ID,
		VMName: name,
		Lease:  saved,
	}

	if req.Start {
		// 建机还没完成，启动任务会排在同一个目标后面，由队列保证顺序执行。
		// 队列按「目标」分组串行，所以这里不会出现"启动一台还不存在的虚拟机"。
		startTask, startErr := s.SubmitPower(name, string(hyperv.PowerStart))
		if startErr != nil {
			result.Warning = "建机任务已提交，但自动启动未能提交：" + startErr.Error() + "。可在建机完成后手动启动。"
			applog.Warn("开通自动启动失败 %s: %v", name, startErr)
		} else {
			result.StartTaskID = startTask.ID
		}
	}

	applog.Info("已开通虚拟机 %s（模板 %s），租期 %d 天，宽容期 %d 天，自动删除=%v",
		name, item.Name, req.Days, req.GraceDays, req.AutoDelete)
	return result, nil
}

// ProvisionFromTemplate 是 Provision 的简写，仅按模板与天数开通。
func (s *HyperVService) ProvisionFromTemplate(templateID, name string, days int, autoDelete bool) (*lease.ProvisionResult, error) {
	return s.Provision(lease.ProvisionRequest{
		TemplateID: templateID,
		Name:       name,
		Days:       days,
		AutoDelete: autoDelete,
	})
}

// 断言：租期回收依赖删除任务，任务类型必须存在。
var _ = tasks.KindDelete
