package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/hyperv"
)

const (
	// metricSampleInterval 是后台采样间隔。5 秒足够画出可读趋势，
	// 又不会让 PowerShell 调用占满宿主机。
	metricSampleInterval = 5 * time.Second
	// metricHistorySize 是每台虚拟机保留的采样点数（5 秒 × 120 = 10 分钟）。
	metricHistorySize = 120
)

// metricHistory 是定长环形缓冲，虚拟机和宿主机共用。
type metricHistory[T any] struct {
	samples []T
	// 下一次写入的位置；未满时等于 len(samples)。
	next int
	full bool
}

func (h *metricHistory[T]) push(metric T) {
	if !h.full && h.next < metricHistorySize {
		if h.next < len(h.samples) {
			h.samples[h.next] = metric
		} else {
			h.samples = append(h.samples, metric)
		}
		h.next++
		if h.next >= metricHistorySize {
			h.next = 0
			h.full = true
		}
		return
	}
	h.samples[h.next] = metric
	h.next = (h.next + 1) % metricHistorySize
}

// restore 用持久化的历史填充缓冲（保持时间顺序）。
func (h *metricHistory[T]) restore(samples []T) {
	if len(samples) == 0 {
		return
	}
	// 只保留最近的 metricHistorySize 个点。
	if len(samples) > metricHistorySize {
		samples = samples[len(samples)-metricHistorySize:]
	}
	h.samples = append([]T(nil), samples...)
	h.next = len(h.samples) % metricHistorySize
	h.full = len(h.samples) >= metricHistorySize
}

// list 返回按时间从旧到新的采样副本。
func (h *metricHistory[T]) list() []T {
	if !h.full {
		out := make([]T, len(h.samples))
		copy(out, h.samples)
		return out
	}
	out := make([]T, 0, metricHistorySize)
	out = append(out, h.samples[h.next:]...)
	out = append(out, h.samples[:h.next]...)
	return out
}

// metricStore 管理所有虚拟机与宿主机的采样历史。
//
// 历史会定期落盘（historyPath），重启后能恢复趋势；只保留环形缓冲内的
// 数据点，文件大小有上限，不会无限增长。
type metricStore struct {
	mu      sync.Mutex
	byVM    map[string]*metricHistory[hyperv.VMMetric]
	byHost  *metricHistory[hyperv.HostMetric]
	lastRun time.Time
	lastErr string

	// historyPath 为空表示不持久化。
	historyPath string
	dirty       bool
	saveTimer   *time.Timer
}

func newMetricStore(historyPath string) *metricStore {
	store := &metricStore{
		byVM:        map[string]*metricHistory[hyperv.VMMetric]{},
		byHost:      &metricHistory[hyperv.HostMetric]{},
		historyPath: historyPath,
	}
	store.load()
	return store
}

func (s *metricStore) record(name string, metric hyperv.VMMetric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.byVM[name]
	if h == nil {
		h = &metricHistory[hyperv.VMMetric]{}
		s.byVM[name] = h
	}
	h.push(metric)
	s.markDirtyLocked()
}

func (s *metricStore) recordHost(metric hyperv.HostMetric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byHost.push(metric)
	s.markDirtyLocked()
}

// hostHistory 返回宿主机采样历史（按时间升序）。
func (s *metricStore) hostHistory() []hyperv.HostMetric {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byHost.list()
}

// latestHost 返回宿主机最新采样。
func (s *metricStore) latestHost() *hyperv.HostMetric {
	s.mu.Lock()
	defer s.mu.Unlock()
	samples := s.byHost.list()
	if len(samples) == 0 {
		return nil
	}
	last := samples[len(samples)-1]
	return &last
}

func (s *metricStore) history(name string) []hyperv.VMMetric {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.byVM[name]
	if h == nil {
		return nil
	}
	return h.list()
}

// latest 返回每台虚拟机的最新采样。
func (s *metricStore) latest() map[string]hyperv.VMMetric {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]hyperv.VMMetric, len(s.byVM))
	for name, h := range s.byVM {
		samples := h.list()
		if len(samples) > 0 {
			out[name] = samples[len(samples)-1]
		}
	}
	return out
}

// setLastFriendly 记录给用户看的错误说明。
func (s *metricStore) setLastFriendly(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastErr = text
}

func (s *metricStore) status() (time.Time, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRun, s.lastErr
}

func (s *metricStore) markRun(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		// 只有成功采样才推进"更新时间"。否则采样一直失败时，
		// 前端会显示"刚刚更新 + 错误"，把持续故障误判成瞬时抖动。
		s.lastRun = time.Now()
		s.lastErr = ""
	}
}

// ---------- 持久化 ----------

// metricHistoryFile 是落盘格式。
type metricHistoryFile struct {
	SavedAt string                       `json:"savedAt"`
	Host    []hyperv.HostMetric          `json:"host,omitempty"`
	VMs     map[string][]hyperv.VMMetric `json:"vms,omitempty"`
}

// load 从磁盘恢复历史。文件缺失或损坏时静默忽略，不影响启动。
func (s *metricStore) load() {
	if s.historyPath == "" {
		return
	}
	data, err := os.ReadFile(s.historyPath)
	if err != nil {
		return
	}
	var file metricHistoryFile
	if err := json.Unmarshal(data, &file); err != nil {
		return
	}
	s.byHost.restore(file.Host)
	for name, samples := range file.VMs {
		h := &metricHistory[hyperv.VMMetric]{}
		h.restore(samples)
		s.byVM[name] = h
	}
	if len(file.Host) > 0 {
		s.lastRun = time.Now()
	}
}

// markDirtyLocked 标记需要落盘，并在 10 秒后合并写一次。
// 采样每 5 秒一次，每次都写盘没有必要，但也不能拖太久导致丢太多历史。
func (s *metricStore) markDirtyLocked() {
	if s.historyPath == "" || s.saveTimer != nil {
		return
	}
	s.dirty = true
	s.saveTimer = time.AfterFunc(10*time.Second, func() {
		s.mu.Lock()
		s.saveTimer = nil
		dirty := s.dirty
		s.dirty = false
		s.mu.Unlock()
		if dirty {
			s.flush()
		}
	})
}

// flush 把当前历史写入磁盘。
func (s *metricStore) flush() {
	if s.historyPath == "" {
		return
	}
	s.mu.Lock()
	file := metricHistoryFile{
		SavedAt: time.Now().Format(time.RFC3339),
		Host:    s.byHost.list(),
		VMs:     make(map[string][]hyperv.VMMetric, len(s.byVM)),
	}
	for name, h := range s.byVM {
		file.VMs[name] = h.list()
	}
	s.mu.Unlock()

	data, err := json.Marshal(file)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.historyPath), 0o755); err != nil {
		return
	}
	tmp := s.historyPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.historyPath)
}

// stop 停止定时器并立即落盘，供应用退出时调用。
func (s *metricStore) stop() {
	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	dirty := s.dirty
	s.dirty = false
	s.mu.Unlock()
	if dirty {
		s.flush()
	}
}

// 清理已不存在的虚拟机的历史，避免长期运行后无限增长。
func (s *metricStore) prune(keep map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.byVM {
		if !keep[name] {
			delete(s.byVM, name)
		}
	}
}

// ---------- 对外方法 ----------

// GetVMMetrics 返回指定虚拟机的历史采样（最多最近 10 分钟）。
func (s *HyperVService) GetVMMetrics(name string) []hyperv.VMMetric {
	return s.metrics.history(name)
}

// GetAllVMMetrics 返回所有虚拟机的最新采样，供列表和总览使用。
func (s *HyperVService) GetAllVMMetrics() map[string]hyperv.VMMetric {
	return s.metrics.latest()
}

// GetHostMetrics 返回宿主机最近 10 分钟的资源采样。
func (s *HyperVService) GetHostMetrics() []hyperv.HostMetric {
	return s.metrics.hostHistory()
}

// GetLatestHostMetric 返回宿主机最新采样；还没采到数据时返回 nil。
func (s *HyperVService) GetLatestHostMetric() *hyperv.HostMetric {
	return s.metrics.latestHost()
}

// GetMetricsStatus 返回最近一次采样时间与错误，前端据此显示"数据过期"。
func (s *HyperVService) GetMetricsStatus() (string, string) {
	last, errText := s.metrics.status()
	if last.IsZero() {
		return "", errText
	}
	return last.Format(time.RFC3339), errText
}

// startMetricWatcher 启动后台采样。
func (s *HyperVService) startMetricWatcher() {
	ctx, cancel := context.WithCancel(context.Background())
	s.metricCancel = cancel
	s.metricWG.Add(1)
	go func() {
		defer s.metricWG.Done()
		// 首次延迟几秒，避免和应用启动时的其他 PowerShell 抢占。
		select {
		case <-time.After(8 * time.Second):
		case <-ctx.Done():
			return
		}
		ticker := time.NewTicker(metricSampleInterval)
		defer ticker.Stop()
		for {
			s.sampleMetrics(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *HyperVService) sampleMetrics(parent context.Context) {
	// 采样本身不应该长时间占用：5 秒超时后放弃，下一轮再来。
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()

	now := time.Now().Format(time.RFC3339)

	// 宿主机指标不依赖 Hyper-V，单独采集：即使没装 Hyper-V 也能看到
	// CPU 和内存使用，用户能判断这台机器能不能再跑虚拟机。
	if hostMetric, hostErr := s.currentClient().HostMetric(ctx, now); hostErr == nil {
		s.metrics.recordHost(*hostMetric)
	} else {
		applog.Warn("宿主机指标采样失败: %v", hostErr)
	}

	samples, err := s.currentClient().ListVMMetrics(ctx, now)
	s.metrics.markRun(err)
	if err != nil {
		// 采样失败是常态（Hyper-V 未安装、权限不足），只记一次日志避免刷屏。
		applog.Warn("资源采样失败: %v", err)
		// 对外只给一句可读说明，避免把 PowerShell 原文甩到界面上。
		s.metrics.setLastFriendly("资源采样暂不可用。通常是 Hyper-V 未安装、服务未启动，或当前进程没有管理员权限。")
		return
	}
	s.metrics.setLastFriendly("")
	keep := make(map[string]bool, len(samples))
	for _, sample := range samples {
		keep[sample.Name] = true
		s.metrics.record(sample.Name, sample.Metric)
	}
	s.metrics.prune(keep)
}

func (s *HyperVService) stopMetricWatcher() {
	if s.metricCancel != nil {
		s.metricCancel()
	}
	s.metricWG.Wait()
	// 退出前把还没落盘的历史写完。
	s.metrics.stop()
}
