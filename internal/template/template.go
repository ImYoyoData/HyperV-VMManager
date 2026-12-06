// Package template 保存虚拟机模板，用于批量、可重复地创建虚拟机。
//
// 模板本质上是一份保存下来的建机参数：从空硬盘新建，或从某台基准虚拟机
// 用差异磁盘克隆。这两条路径都不需要新的镜像格式，直接复用现有任务。
package template

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hypervvmmanager/internal/hyperv"
)

// 模板的建机方式。
const (
	// KindCreate 从空硬盘新建，参数与「新建虚拟机」向导一致。
	KindCreate = "create"
	// KindClone 从基准虚拟机用差异磁盘克隆，速度快、占用小。
	KindClone = "clone"
)

// Template 是一个可重复使用的建机模板。
type Template struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Kind 决定用 Create 还是 Clone 字段。
	Kind string `json:"kind"`

	// Create 在 Kind=create 时使用。Name/Directory 只是默认值，部署时会被覆盖。
	Create *hyperv.CreateRequest `json:"create,omitempty"`
	// Clone 在 Kind=clone 时使用。SourceName 是基准虚拟机。
	Clone *hyperv.CloneRequest `json:"clone,omitempty"`

	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// DeployRequest 是从模板批量部署的请求。
type DeployRequest struct {
	TemplateID string `json:"templateId"`
	// Count 要创建的数量，1-50。
	Count int `json:"count"`
	// NamePrefix 名称前缀，最终名称为「前缀-001」「前缀-002」。
	NamePrefix string `json:"namePrefix"`
	// Directory 覆盖模板中的存储目录；为空则用模板值。
	Directory string `json:"directory,omitempty"`
	// StartAfterCreate 创建完成后是否立即启动。
	StartAfterCreate bool `json:"startAfterCreate"`
	// MemoryStartupMB 覆盖模板中的启动内存；0 表示沿用模板。
	MemoryStartupMB int64 `json:"memoryStartupMB,omitempty"`
	// CPUCount 覆盖模板中的 CPU 核数；0 表示沿用模板。
	CPUCount int `json:"cpuCount,omitempty"`
}

// Normalize 清理字段并做基本校验。
func (t *Template) Normalize() error {
	t.ID = strings.TrimSpace(t.ID)
	t.Name = strings.TrimSpace(t.Name)
	t.Description = strings.TrimSpace(t.Description)
	t.Kind = strings.ToLower(strings.TrimSpace(t.Kind))

	if t.Name == "" {
		return errors.New("模板名称不能为空")
	}
	if len([]rune(t.Name)) > 60 {
		return errors.New("模板名称不能超过 60 个字符")
	}

	switch t.Kind {
	case KindCreate:
		if t.Create == nil {
			return errors.New("新建类模板缺少建机参数")
		}
		// 名称是部署时按前缀生成的占位，这里清掉避免误导。
		t.Create.Name = strings.TrimSpace(t.Create.Name)
		t.Create.Directory = strings.TrimSpace(t.Create.Directory)
		t.Create.DiskDirectory = strings.TrimSpace(t.Create.DiskDirectory)
		t.Create.ImagePath = strings.TrimSpace(t.Create.ImagePath)
		t.Create.ISOPath = strings.TrimSpace(t.Create.ISOPath)
		if t.Create.Generation != 1 && t.Create.Generation != 2 {
			return errors.New("虚拟机代数必须是 1 或 2")
		}
		if strings.TrimSpace(t.Create.Directory) == "" {
			return errors.New("模板缺少默认存储目录")
		}
		if err := hyperv.ValidateMemory(t.Create.Memory); err != nil {
			return err
		}
		if err := hyperv.ValidateCPU(t.Create.CPUCount); err != nil {
			return err
		}
		t.Clone = nil
	case KindClone:
		if t.Clone == nil {
			return errors.New("克隆类模板缺少克隆参数")
		}
		t.Clone.SourceName = strings.TrimSpace(t.Clone.SourceName)
		t.Clone.NewName = ""
		t.Clone.TargetDirectory = strings.TrimSpace(t.Clone.TargetDirectory)
		t.Clone.ExportDirectory = strings.TrimSpace(t.Clone.ExportDirectory)
		if strings.TrimSpace(t.Clone.SourceName) == "" {
			return errors.New("克隆类模板必须指定基准虚拟机")
		}
		// 部署时名称和目录会被覆盖，这里只校验源机。
		t.Create = nil
	default:
		return fmt.Errorf("未知的模板类型：%s", t.Kind)
	}
	return nil
}

// ValidateDeploy 校验部署请求。
func (r *DeployRequest) ValidateDeploy() error {
	if strings.TrimSpace(r.TemplateID) == "" {
		return errors.New("缺少模板 ID")
	}
	if r.Count < 1 || r.Count > 50 {
		return errors.New("一次部署数量必须在 1 到 50 之间")
	}
	prefix := strings.TrimSpace(r.NamePrefix)
	if prefix == "" {
		return errors.New("名称前缀不能为空")
	}
	if len([]rune(prefix)) > 40 {
		return errors.New("名称前缀不能超过 40 个字符")
	}
	// 名称要符合 Hyper-V 限制，且不能包含路径分隔符等非法字符。
	if strings.ContainsAny(prefix, `\\/:*?"<>|`) {
		return errors.New(`名称前缀不能包含 \ / : * ? " < > | 这些字符`)
	}
	return nil
}

// DeployName 生成第 index 个虚拟机的名称（index 从 1 开始）。
func (r *DeployRequest) DeployName(index int) string {
	return fmt.Sprintf("%s-%03d", strings.TrimSpace(r.NamePrefix), index)
}

// Names 返回本次部署会创建的全部名称，顺序与提交顺序一致。
func (r *DeployRequest) Names() []string {
	if r.Count < 1 {
		return nil
	}
	out := make([]string, 0, r.Count)
	for i := 1; i <= r.Count; i++ {
		out = append(out, r.DeployName(i))
	}
	return out
}

// DeployItemError 是某一条部署失败的原因。
type DeployItemError struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// DeployResult 是批量部署的结果。
// 部分失败是常态（例如名称已被占用），不应该因为一条失败就回滚全部。
type DeployResult struct {
	// Tasks 是成功提交的任务 ID 与目标名称。
	Tasks []DeployedTask `json:"tasks"`
	// Errors 是逐条失败原因。
	Errors []DeployItemError `json:"errors"`
	// Total 是请求创建的总数。
	Total int `json:"total"`
}

// DeployedTask 是部署成功的一条记录。
type DeployedTask struct {
	TaskID string `json:"taskId"`
	Name   string `json:"name"`
}

// Store 把模板持久化到 JSON 文件。
type Store struct {
	mu        sync.RWMutex
	path      string
	templates []Template
}

// NewStore 打开（或创建）模板文件。文件不存在或损坏时返回空集合。
func NewStore(path string) *Store {
	store := &Store{path: path, templates: []Template{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return store
	}
	var items []Template
	if err := json.Unmarshal(data, &items); err != nil {
		return store
	}
	if items != nil {
		store.templates = items
	}
	return store
}

// List 返回模板副本。
func (s *Store) List() []Template {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Template, len(s.templates))
	copy(items, s.templates)
	return items
}

// Get 按 ID 查询模板。
func (s *Store) Get(id string) (*Template, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.templates {
		if s.templates[i].ID == id {
			cp := s.templates[i]
			return &cp, true
		}
	}
	return nil, false
}

// Save 新增或更新模板，返回保存后的模板。
func (s *Store) Save(t Template) (Template, error) {
	if err := t.Normalize(); err != nil {
		return Template{}, err
	}
	now := Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if t.ID == "" {
		t.ID = NewID()
		t.CreatedAt = now
	}
	t.UpdatedAt = now

	replaced := false
	for i := range s.templates {
		if s.templates[i].ID != t.ID {
			continue
		}
		t.CreatedAt = s.templates[i].CreatedAt
		s.templates[i] = t
		replaced = true
		break
	}
	if !replaced {
		s.templates = append(s.templates, t)
	}
	if err := s.persistLocked(); err != nil {
		return Template{}, err
	}
	return t, nil
}

// Remove 删除模板。
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := make([]Template, 0, len(s.templates))
	found := false
	for _, item := range s.templates {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return errors.New("模板不存在，可能已被删除")
	}
	s.templates = next
	return s.persistLocked()
}

func (s *Store) persistLocked() error {
	data, err := json.MarshalIndent(s.templates, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// NewID 生成模板 ID。
func NewID() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "tpl-fallback"
	}
	return "tpl-" + hex.EncodeToString(buf)
}

// Now 返回统一格式的时间字符串。
func Now() string {
	return time.Now().Format(time.RFC3339)
}
