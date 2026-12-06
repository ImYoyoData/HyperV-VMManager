package service

import (
	"context"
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

// metricHistory 是按虚拟机保存的环形缓冲。
type metricHistory struct {
	samples []hyperv.VMMetric
	// 下一次写入的位置；未满时等于 len(samples)。
	next int
	full bool
}

func (h *metricHistory) push(metric hyperv.VMMetric) {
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

// list 返回按时间从旧到新的采样副本。
func (h *metricHistory) list() []hyperv.VMMetric {
	if !h.full {
		out := make([]hyperv.VMMetric, len(h.samples))
		copy(out, h.samples)
		return out
	}
	out := make([]hyperv.VMMetric, 0, metricHistorySize)
	out = append(out, h.samples[h.next:]...)
	out = append(out, h.samples[:h.next]...)
	return out
}

// metricStore 管理所有虚拟机的采样历史。
type metricStore struct {
	mu      sync.Mutex
	byVM    map[string]*metricHistory
	lastRun time.Time
	lastErr string
}

func newMetricStore() *metricStore {
	return &metricStore{byVM: map[string]*metricHistory{}}
}

func (s *metricStore) record(name string, metric hyperv.VMMetric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.byVM[name]
	if h == nil {
		h = &metricHistory{}
		s.byVM[name] = h
	}
	h.push(metric)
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
	s.lastRun = time.Now()
	if err == nil {
		s.lastErr = ""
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
}
