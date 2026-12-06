// Package lease 管理虚拟机的租期：到期停机、宽容期、自动回收。
//
// 这是对接付费平台的基础能力：外部系统通过 API 开通虚拟机并设置到期时间，
// 到期后自动关机并进入宽容期；宽容期结束仍无续费，则删除虚拟机及其虚拟硬盘。
//
// 设计要点：
//   - 只做状态推导与持久化，实际停机/删除仍通过现有的任务队列执行，
//     因此与手动操作共享同一套幂等与并发保护。
//   - 状态由到期时间实时推导，不依赖定时器精度：即使程序停机数天，
//     重启后第一次 tick 就会按正确状态处理。
//   - 所有操作幂等：重复 tick 不会重复提交任务。
package lease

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
)

// 租期状态。
const (
	// StatusActive 未到期，正常使用。
	StatusActive = "active"
	// StatusExpired 已到期，等待停机（或已提交停机任务）。
	StatusExpired = "expired"
	// StatusGrace 宽容期内：已停机，但允许续费恢复。
	StatusGrace = "grace"
	// StatusReclaiming 宽容期结束，正在提交删除任务。
	StatusReclaiming = "reclaiming"
	// StatusReclaimFailed 自动删除连续失败，需要人工处理。
	StatusReclaimFailed = "reclaim-failed"
	// StatusReclaimed 已删除（含磁盘）。
	StatusReclaimed = "reclaimed"
	// StatusCanceled 已取消租期管理，不再自动处理。
	StatusCanceled = "canceled"
)

// DefaultGraceDays 是默认宽容期天数。
const DefaultGraceDays = 3

// Lease 是一台虚拟机的租期记录。
type Lease struct {
	// ID 是租期记录 ID。
	ID string `json:"id"`
	// VMName 是绑定的虚拟机名称，全局唯一。
	VMName string `json:"vmName"`
	// ExpiresAt 是到期时间（RFC3339）。
	ExpiresAt string `json:"expiresAt"`
	// GraceDays 是到期后保留的天数，期间只停机不删除。
	GraceDays int `json:"graceDays"`
	// AutoDelete 为 true 时，宽容期结束后自动删除虚拟机与虚拟硬盘。
	AutoDelete bool `json:"autoDelete"`
	// Status 是当前状态，由 Reconcile 推导并写入。
	Status string `json:"status"`
	// CreatedAt / UpdatedAt 是记录时间。
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	// ReclaimAttempts 记录已提交的删除次数，用于避免无限重试。
	ReclaimAttempts int `json:"reclaimAttempts,omitempty"`
	// ReclaimedAt 是实际回收时间。
	ReclaimedAt string `json:"reclaimedAt,omitempty"`
	// LastError 记录最近一次自动处理失败的原因，便于排查。
	LastError string `json:"lastError,omitempty"`
	// Note 是备注，可用于记录订单号等外部信息。
	Note string `json:"note,omitempty"`
	// ExternalID 是外部系统（如计费平台）的标识，便于对账。
	ExternalID string `json:"externalId,omitempty"`
}

// Normalize 校验并规整租期记录。
func (l *Lease) Normalize(now time.Time) error {
	l.VMName = strings.TrimSpace(l.VMName)
	l.ExternalID = strings.TrimSpace(l.ExternalID)
	l.Note = strings.TrimSpace(l.Note)
	if l.VMName == "" {
		return errors.New("虚拟机名称不能为空")
	}
	if l.GraceDays < 0 {
		return errors.New("宽容期天数不能为负数")
	}
	if l.GraceDays > 365 {
		return errors.New("宽容期天数不能超过 365 天")
	}
	expires, err := time.Parse(time.RFC3339, strings.TrimSpace(l.ExpiresAt))
	if err != nil {
		return errors.New("到期时间格式无效，应为 RFC3339（例如 2026-01-31T23:59:59+08:00）")
	}
	if expires.Before(now.Add(-10 * 365 * 24 * time.Hour)) {
		return errors.New("到期时间过于久远，请检查是否填错年份")
	}
	l.ExpiresAt = expires.Format(time.RFC3339)
	if l.Status == "" {
		l.Status = StatusActive
	}
	return nil
}

// ExpireTime 返回到期时间。
func (l Lease) ExpireTime() time.Time {
	parsed, err := time.Parse(time.RFC3339, l.ExpiresAt)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// GraceDeadline 返回宽容期结束时间。宽容期为 0 时等于到期时间。
func (l Lease) GraceDeadline() time.Time {
	return l.ExpireTime().AddDate(0, 0, l.GraceDays)
}

// RemainingSeconds 返回到期还剩多少秒；已过期为负数。
func (l Lease) RemainingSeconds(now time.Time) int64 {
	expire := l.ExpireTime()
	if expire.IsZero() {
		return 0
	}
	return int64(expire.Sub(now).Seconds())
}

// DerivedStatus 根据当前时间推导租期状态。
//
// 已经进入回收流程（reclaiming / reclaimed）或已取消的记录保持原状态，
// 否则按时间推进：active → expired → grace → reclaiming。
func (l Lease) DerivedStatus(now time.Time) string {
	switch l.Status {
	case StatusCanceled, StatusReclaimed, StatusReclaiming, StatusReclaimFailed:
		return l.Status
	}
	if now.After(l.GraceDeadline()) {
		if l.AutoDelete {
			return StatusReclaiming
		}
		// 不自动删除时停在宽容期，由人工处理。
		return StatusGrace
	}
	if now.After(l.ExpireTime()) {
		return StatusGrace
	}
	return StatusActive
}

// Store 把租期记录持久化到 JSON 文件。
type Store struct {
	mu     sync.RWMutex
	path   string
	leases []Lease
	// health 记录巡检层面的故障（例如读不到虚拟机列表），
	// 与单条记录的 LastError 分开：这是整体不可用，影响所有租期。
	health string
}

// NewStore 打开（或创建）租期文件。文件缺失或损坏时返回空集合。
func NewStore(path string) *Store {
	store := &Store{path: path, leases: []Lease{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return store
	}
	var items []Lease
	if err := json.Unmarshal(data, &items); err != nil {
		return store
	}
	if items != nil {
		store.leases = items
	}
	return store
}

// List 返回全部租期记录副本。
func (s *Store) List() []Lease {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Lease, len(s.leases))
	copy(items, s.leases)
	return items
}

// Get 按租期 ID 查询。
func (s *Store) Get(id string) (*Lease, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.leases {
		if s.leases[i].ID == id {
			cp := s.leases[i]
			return &cp, true
		}
	}
	return nil, false
}

// GetByVM 按虚拟机名称查询。
func (s *Store) GetByVM(vmName string) (*Lease, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.leases {
		if s.leases[i].VMName == vmName {
			cp := s.leases[i]
			return &cp, true
		}
	}
	return nil, false
}

// Save 新增或更新租期记录。
//
// 同一台虚拟机只允许一条租期记录：以 VMName 为业务主键，重复保存视为更新。
func (s *Store) Save(item Lease, now time.Time) (Lease, error) {
	if err := item.Normalize(now); err != nil {
		return Lease{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if item.ID == "" {
		// 同名虚拟机已有记录时按更新处理，避免出现两条互相矛盾的租期。
		for i := range s.leases {
			if s.leases[i].VMName == item.VMName {
				item.ID = s.leases[i].ID
				break
			}
		}
	}
	if item.ID == "" {
		item.ID = newID()
		item.CreatedAt = now.Format(time.RFC3339)
	}
	item.UpdatedAt = now.Format(time.RFC3339)

	replaced := false
	for i := range s.leases {
		if s.leases[i].ID != item.ID {
			continue
		}
		if item.CreatedAt == "" {
			item.CreatedAt = s.leases[i].CreatedAt
		}
		s.leases[i] = item
		replaced = true
		break
	}
	if !replaced {
		s.leases = append(s.leases, item)
	}
	if err := s.persistLocked(); err != nil {
		return Lease{}, err
	}
	return item, nil
}

// Update 在写锁内修改一条记录，用于状态推进。
//
// 返回修改后的记录；记录不存在时返回 false。
func (s *Store) Update(id string, now time.Time, mutate func(*Lease)) (Lease, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.leases {
		if s.leases[i].ID != id {
			continue
		}
		mutate(&s.leases[i])
		s.leases[i].UpdatedAt = now.Format(time.RFC3339)
		if err := s.persistLocked(); err != nil {
			return Lease{}, false, err
		}
		return s.leases[i], true, nil
	}
	return Lease{}, false, nil
}

// Remove 删除租期记录。
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := make([]Lease, 0, len(s.leases))
	found := false
	for _, item := range s.leases {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return errors.New("租期记录不存在，可能已被删除")
	}
	s.leases = next
	return s.persistLocked()
}

// RemoveByVM 删除某台虚拟机的租期记录，虚拟机被删除后调用。
func (s *Store) RemoveByVM(vmName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := make([]Lease, 0, len(s.leases))
	found := false
	for _, item := range s.leases {
		if item.VMName == vmName {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return nil
	}
	s.leases = next
	return s.persistLocked()
}

// Renew 续费：延长到期时间并恢复为 active。
func (s *Store) Renew(id string, newExpiry time.Time, now time.Time) (Lease, error) {
	updated, ok, err := s.Update(id, now, func(item *Lease) {
		item.ExpiresAt = newExpiry.Format(time.RFC3339)
		if item.Status != StatusCanceled {
			item.Status = StatusActive
		}
		item.LastError = ""
		item.ReclaimedAt = ""
		// 续费相当于重新开始一轮租期：必须清零失败计数，否则此前因
		// reclaim-failed 停下的记录会带着满额计数，下次一到期就直接
		// 判定失败、不再尝试删除。
		item.ReclaimAttempts = 0
	})
	if err != nil {
		return Lease{}, err
	}
	if !ok {
		return Lease{}, errors.New("租期记录不存在，可能已被删除")
	}
	return updated, nil
}

func (s *Store) persistLocked() error {
	data, err := json.MarshalIndent(s.leases, "", "  ")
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

func newID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("lease-%d", time.Now().UnixNano())
	}
	return "lease-" + hex.EncodeToString(buf)
}

// ProvisionRequest 是一次「开通虚拟机」的请求。
//
// 放在 lease 包而不是 service 包，是因为 httpapi 需要用这个类型签名，
// 而 service 已经 import 了 httpapi，反过来引用会形成循环依赖。
type ProvisionRequest struct {
	// TemplateID 使用的模板。
	TemplateID string `json:"templateId"`
	// Name 虚拟机名称，需全局唯一。
	Name string `json:"name"`
	// Directory 覆盖模板的存储目录，留空用模板值。
	Directory string `json:"directory,omitempty"`
	// Days 租期天数，到期后自动停机。
	Days int `json:"days"`
	// GraceDays 宽容期天数：到期后保留几天再删除。0 表示不保留。
	GraceDays int `json:"graceDays,omitempty"`
	// AutoDelete 宽容期结束后是否自动删除虚拟机与虚拟硬盘。
	// 默认 false —— 删除数据不可逆，需要调用方显式开启。
	AutoDelete bool `json:"autoDelete,omitempty"`
	// Start 建机完成后是否自动启动。
	Start bool `json:"start,omitempty"`
	// MemoryStartupMB / CPUCount 覆盖模板配置，0 表示沿用。
	MemoryStartupMB int64 `json:"memoryStartupMB,omitempty"`
	CPUCount        int   `json:"cpuCount,omitempty"`
	// ExternalID 外部系统订单号，便于对账。
	ExternalID string `json:"externalId,omitempty"`
	// Note 备注。
	Note string `json:"note,omitempty"`
}

// ProvisionResult 是开通结果。
type ProvisionResult struct {
	// TaskID 是建机任务 ID，可轮询任务状态确认完成。
	TaskID string `json:"taskId"`
	// VMName 虚拟机名称。
	VMName string `json:"vmName"`
	// Lease 是写入的租期记录。
	Lease Lease `json:"lease"`
	// StartTaskID 是启动任务 ID（Start=true 且提交成功时才有）。
	StartTaskID string `json:"startTaskId,omitempty"`
	// Warning 是不影响开通成功的提示，例如启动任务未能提交。
	Warning string `json:"warning,omitempty"`
}

// SetHealth 记录或清除巡检层面的故障说明。

func (s *Store) SetHealth(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health = strings.TrimSpace(message)
}

// Health 返回当前巡检故障说明；空字符串表示正常。
func (s *Store) Health() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.health
}
