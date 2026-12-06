package service

import (
	"path/filepath"
	"testing"

	"hypervvmmanager/internal/hyperv"
)

// 环形缓冲写满后应按时间顺序返回最近的点。
func TestMetricHistoryRingWrap(t *testing.T) {
	h := &metricHistory[hyperv.VMMetric]{}
	for i := 0; i < metricHistorySize+5; i++ {
		h.push(hyperv.VMMetric{UptimeSeconds: int64(i)})
	}
	samples := h.list()
	if len(samples) != metricHistorySize {
		t.Fatalf("长度 = %d，期望 %d", len(samples), metricHistorySize)
	}
	// 最早的点应该是第 5 个（前 5 个被覆盖）。
	if samples[0].UptimeSeconds != 5 {
		t.Fatalf("首点 = %d，期望 5", samples[0].UptimeSeconds)
	}
	last := samples[len(samples)-1]
	if last.UptimeSeconds != int64(metricHistorySize+4) {
		t.Fatalf("末点 = %d，期望 %d", last.UptimeSeconds, metricHistorySize+4)
	}
}

// 恢复时应只保留最近的点，且顺序正确。
func TestMetricHistoryRestoreTrims(t *testing.T) {
	h := &metricHistory[hyperv.VMMetric]{}
	samples := make([]hyperv.VMMetric, 0, metricHistorySize+10)
	for i := 0; i < metricHistorySize+10; i++ {
		samples = append(samples, hyperv.VMMetric{UptimeSeconds: int64(i)})
	}
	h.restore(samples)
	out := h.list()
	if len(out) != metricHistorySize {
		t.Fatalf("恢复后长度 = %d，期望 %d", len(out), metricHistorySize)
	}
	if out[0].UptimeSeconds != 10 {
		t.Fatalf("恢复后首点 = %d，期望 10", out[0].UptimeSeconds)
	}
}

// 宿主机与虚拟机历史分开保存，互不干扰。
func TestMetricStoreSeparatesHostAndVM(t *testing.T) {
	store := newMetricStore(filepath.Join(t.TempDir(), "history.json"))
	store.record("vm-a", hyperv.VMMetric{CPUUsagePercent: 50})
	store.recordHost(hyperv.HostMetric{CPUUsagePercent: 20, MemoryTotalMB: 32768})

	if got := store.history("vm-a"); len(got) != 1 {
		t.Fatalf("虚拟机历史 = %d 条", len(got))
	}
	if got := store.hostHistory(); len(got) != 1 {
		t.Fatalf("宿主机历史 = %d 条", len(got))
	}
	if vm := store.latest()["vm-a"]; vm.CPUUsagePercent != 50 {
		t.Fatalf("虚拟机最新采样 = %+v", vm)
	}
	if host := store.latestHost(); host == nil || host.MemoryTotalMB != 32768 {
		t.Fatalf("宿主机最新采样 = %+v", host)
	}
}

// 落盘后重新加载应恢复历史（重启不丢趋势）。
func TestMetricStorePersistsAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	store := newMetricStore(path)
	store.record("vm-a", hyperv.VMMetric{CPUUsagePercent: 33})
	store.recordHost(hyperv.HostMetric{CPUUsagePercent: 12, MemoryTotalMB: 16384})
	store.flush()

	reloaded := newMetricStore(path)
	if got := reloaded.history("vm-a"); len(got) != 1 || got[0].CPUUsagePercent != 33 {
		t.Fatalf("恢复的虚拟机历史 = %+v", got)
	}
	if got := reloaded.hostHistory(); len(got) != 1 || got[0].MemoryTotalMB != 16384 {
		t.Fatalf("恢复的宿主机历史 = %+v", got)
	}
}

// 宿主机指标缺失时接口层不应 panic（返回 nil 即可）。
func TestMetricStoreEmptyHost(t *testing.T) {
	store := newMetricStore("")
	if store.latestHost() != nil {
		t.Fatal("没有采样时应返回 nil")
	}
	if len(store.hostHistory()) != 0 {
		t.Fatal("没有采样时历史应为空")
	}
}
