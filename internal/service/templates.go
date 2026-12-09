package service

import (
	"errors"
	"fmt"
	"strings"

	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/tasks"
	"hypervvmmanager/internal/template"
)

// ListTemplates 返回全部虚拟机模板。
func (s *HyperVService) ListTemplates() []template.Template {
	return s.templateStore.List()
}

// SaveTemplate 新增或更新模板。
func (s *HyperVService) SaveTemplate(item template.Template) (*template.Template, error) {
	// 模板里的名称是占位，部署时会按前缀重命名，这里只清除可能残留的值。
	if item.Create != nil {
		item.Create.Name = strings.TrimSpace(item.Create.Name)
		item.Create.Directory = strings.TrimSpace(item.Create.Directory)
		item.Create.DiskDirectory = strings.TrimSpace(item.Create.DiskDirectory)
		item.Create.ImagePath = strings.TrimSpace(item.Create.ImagePath)
		item.Create.ISOPath = strings.TrimSpace(item.Create.ISOPath)
	}
	if item.Clone != nil {
		item.Clone.SourceName = strings.TrimSpace(item.Clone.SourceName)
		item.Clone.NewName = ""
	}
	saved, err := s.templateStore.Save(item)
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

// RemoveTemplate 删除模板。
func (s *HyperVService) RemoveTemplate(id string) error {
	return s.templateStore.Remove(strings.TrimSpace(id))
}

// DeployTemplate 按模板批量提交建机任务。
//
// 返回值包含成功的任务列表和逐条失败原因：部分失败是常态
// （例如名称已被占用），不应该因为一条失败就回滚全部。
//
// DeployResult 定义在 template 包，避免 httpapi 依赖 service 造成循环引用。
//
// DeployTemplate 从模板批量创建虚拟机，每台生成一个独立任务。
func (s *HyperVService) DeployTemplate(req template.DeployRequest) (*template.DeployResult, error) {
	if err := req.ValidateDeploy(); err != nil {
		return nil, err
	}
	item, ok := s.templateStore.Get(req.TemplateID)
	if !ok {
		return nil, errors.New("模板不存在，可能已被删除")
	}

	// 预检整批名称是否已被占用：重复点击“部署”时，逐条提交会产出一长串
	// 完全相同的“已有未完成的同类任务”，用户看不出根因。
	// 这里提前一次性拦下，给出可以直接照做的提示。
	if busy := s.activeDeployNames(req); len(busy) > 0 {
		shown := busy
		if len(shown) > 3 {
			shown = shown[:3]
		}
		return nil, fmt.Errorf(
			"这批虚拟机里有 %d 个（如 %s）正在创建中，请等待任务完成，或换一个名称前缀再部署",
			len(busy), strings.Join(shown, "、"),
		)
	}

	result := &template.DeployResult{
		Tasks:  make([]template.DeployedTask, 0, req.Count),
		Errors: make([]template.DeployItemError, 0),
		Total:  req.Count,
	}

	for i := 1; i <= req.Count; i++ {
		name := req.DeployName(i)
		task, err := s.deployOne(*item, req, name)
		if err != nil {
			result.Errors = append(result.Errors, template.DeployItemError{Name: name, Reason: err.Error()})
			continue
		}
		if task != nil {
			result.Tasks = append(result.Tasks, template.DeployedTask{TaskID: task.ID, Name: name})
		}
	}
	return result, nil
}

// deployOne 按模板创建一台虚拟机。
func (s *HyperVService) deployOne(item template.Template, req template.DeployRequest, name string) (*tasks.Task, error) {
	switch item.Kind {
	case template.KindCreate:
		if item.Create == nil {
			return nil, errors.New("模板缺少建机参数")
		}
		create := *item.Create
		create.Name = name
		if dir := strings.TrimSpace(req.Directory); dir != "" {
			create.Directory = dir
		}
		if req.MemoryStartupMB > 0 {
			create.Memory.StartupMB = req.MemoryStartupMB
			// 启动内存不能超过动态内存上限，否则校验会失败。
			if create.Memory.MaximumMB < create.Memory.StartupMB {
				create.Memory.MaximumMB = create.Memory.StartupMB
			}
		}
		if req.CPUCount > 0 {
			create.CPUCount = req.CPUCount
		}
		return s.SubmitCreate(create)

	case template.KindClone:
		if item.Clone == nil {
			return nil, errors.New("模板缺少克隆参数")
		}
		clone := *item.Clone
		clone.NewName = name
		// 模板部署可能一次生成很多台虚拟机，不把源机的远程桌面账号密码
		// 扩散到每一台；需要的话可以部署后单独设置。
		clone.CopyCredentials = false
		if dir := strings.TrimSpace(req.Directory); dir != "" {
			clone.TargetDirectory = dir
		}
		// 模板里的内存/CPU 是零值时，说明没有显式配置：沿用源机。
		// 只有调用方明确要覆盖时才写死数值，避免零值把源机配置冲掉。
		if req.MemoryStartupMB > 0 {
			clone.Memory = hyperv.MemoryOptions{
				StartupMB: req.MemoryStartupMB,
				Dynamic:   false,
				MinimumMB: req.MemoryStartupMB,
				MaximumMB: req.MemoryStartupMB,
			}
			clone.InheritSource = false
		} else if clone.Memory.StartupMB <= 0 {
			clone.InheritSource = true
		}
		if req.CPUCount > 0 {
			clone.CPUCount = req.CPUCount
			clone.InheritSource = false
		}
		if clone.InheritSource {
			// 继承模式下这两项不会被使用，但保持非零避免下游校验失败。
			clone.Memory = hyperv.MemoryOptions{
				StartupMB: 1024, MinimumMB: 512, MaximumMB: 1024,
			}
			clone.CPUCount = 1
		}
		task, err := s.SubmitClone(clone)
		if err != nil {
			return nil, err
		}
		return task, nil

	default:
		return nil, fmt.Errorf("未知的模板类型：%s", item.Kind)
	}
}

// activeDeployNames 返回本批名称中已经有未完成任务的那些。
func (s *HyperVService) activeDeployNames(req template.DeployRequest) []string {
	active := map[string]bool{}
	for _, task := range s.queue.List(200) {
		if task.Kind != tasks.KindCreate && task.Kind != tasks.KindClone {
			continue
		}
		if task.Status == tasks.StatusQueued || task.Status == tasks.StatusRunning {
			active[task.Target] = true
		}
	}
	if len(active) == 0 {
		return nil
	}
	var busy []string
	for _, name := range req.Names() {
		if active[name] {
			busy = append(busy, name)
		}
	}
	return busy
}
