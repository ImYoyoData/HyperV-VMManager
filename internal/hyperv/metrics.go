package hyperv

import (
	"context"
	"strings"
)

// VMMetric 是一台虚拟机在某一时刻的资源使用快照。
//
// 数据来自 Hyper-V 的资源计量（Measure-VM）与网卡统计。字段全部为 0
// 时通常表示虚拟机未运行，调用方应结合 State 判断。
type VMMetric struct {
	// Timestamp 是采样时间（RFC3339）。
	Timestamp string `json:"timestamp"`
	// CPUUsagePercent 是本周期内 CPU 使用率（0-100）。
	CPUUsagePercent float64 `json:"cpuUsagePercent"`
	// MemoryAssignedMB 是当前分配的内存。
	MemoryAssignedMB int64 `json:"memoryAssignedMB"`
	// MemoryDemandMB 是客户机实际需求的内存，用于判断是否该调高上限。
	MemoryDemandMB int64 `json:"memoryDemandMB"`
	// MemoryUsagePercent 是 需求/分配 的百分比，动态内存是否紧张看这个值。
	MemoryUsagePercent float64 `json:"memoryUsagePercent"`
	// NetworkInBytes / NetworkOutBytes 是本周期内累计流量。
	NetworkInBytes  int64 `json:"networkInBytes"`
	NetworkOutBytes int64 `json:"networkOutBytes"`
	// DiskReadBytes / DiskWriteBytes 是本周期内磁盘累计读写。
	DiskReadBytes  int64 `json:"diskReadBytes"`
	DiskWriteBytes int64 `json:"diskWriteBytes"`
	// UptimeSeconds 是虚拟机运行时长。
	UptimeSeconds int64 `json:"uptimeSeconds"`
	// State 是 Hyper-V 报告的虚拟机状态。
	State string `json:"state"`
}

// metricsScript 一次性采集所有虚拟机的资源使用。
// 使用 Measure-VM 而不是 Get-Counter：前者按虚拟机聚合，不需要猜测计数器路径，
// 也不会因为某台虚拟机的网卡改名而失败。
const metricsScript = `
$enabled = $false
try {
  $null = Get-VMResourcePool -ErrorAction Stop | Select-Object -First 1
  $enabled = $true
} catch { }
$items = New-Object System.Collections.ArrayList
foreach ($vm in @(Get-VM -ErrorAction SilentlyContinue)) {
  $cpu = 0.0
  $memAssigned = [int64]$vm.MemoryAssigned
  $memDemand = [int64]$vm.MemoryDemand
  $netIn = [int64]0
  $netOut = [int64]0
  $diskRead = [int64]0
  $diskWrite = [int64]0
  if ($enabled) {
    $m = Get-VM -Name $vm.Name | Measure-VM -ErrorAction SilentlyContinue
    if ($m) {
      $cpu = [double]$m.AverageProcessorUsage
      $netIn = [int64]$m.NetworkReceivedBytes
      $netOut = [int64]$m.NetworkSentBytes
      $diskRead = [int64]$m.DiskReadBytes
      $diskWrite = [int64]$m.DiskWriteBytes
    }
  }
  # 网卡层面的实时速率兜底：资源计量未启用时用它估算。
  if ($netIn -eq 0 -and $netOut -eq 0) {
    try {
      foreach ($a in @(Get-VMNetworkAdapter -VMName $vm.Name -ErrorAction SilentlyContinue)) {
        foreach ($st in @($a.Statistics)) {
          $netIn += [int64]$st.BytesReceived
          $netOut += [int64]$st.BytesSent
        }
      }
    } catch { }
  }
  [void]$items.Add([ordered]@{
    name = "$($vm.Name)"
    state = "$($vm.State)"
    cpuUsagePercent = [math]::Round($cpu, 1)
    memoryAssignedMB = [int64]($memAssigned / 1MB)
    memoryDemandMB = [int64]($memDemand / 1MB)
    networkInBytes = $netIn
    networkOutBytes = $netOut
    diskReadBytes = $diskRead
    diskWriteBytes = $diskWrite
    uptimeSeconds = if ($vm.Uptime) { [int64]$vm.Uptime.TotalSeconds } else { 0 }
  })
}
Write-HvResult @($items)
`

// rawVMMetric 是脚本输出的字段集合。
type rawVMMetric struct {
	Name             string  `json:"name"`
	State            string  `json:"state"`
	CPUUsagePercent  float64 `json:"cpuUsagePercent"`
	MemoryAssignedMB int64   `json:"memoryAssignedMB"`
	MemoryDemandMB   int64   `json:"memoryDemandMB"`
	NetworkInBytes   int64   `json:"networkInBytes"`
	NetworkOutBytes  int64   `json:"networkOutBytes"`
	DiskReadBytes    int64   `json:"diskReadBytes"`
	DiskWriteBytes   int64   `json:"diskWriteBytes"`
	UptimeSeconds    int64   `json:"uptimeSeconds"`
}

// VMetricSample 是带虚拟机名的采样结果。
type VMetricSample struct {
	Name   string   `json:"name"`
	Metric VMMetric `json:"metric"`
}

// ListVMMetrics 采集所有虚拟机的当前资源使用。
func (c *Client) ListVMMetrics(ctx context.Context, now string) ([]VMetricSample, error) {
	var items []rawVMMetric
	if err := c.run(ctx, metricsScript, nil, &items); err != nil {
		return nil, err
	}
	result := make([]VMetricSample, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		metric := VMMetric{
			Timestamp:        now,
			CPUUsagePercent:  clampPercent(item.CPUUsagePercent),
			MemoryAssignedMB: item.MemoryAssignedMB,
			MemoryDemandMB:   item.MemoryDemandMB,
			NetworkInBytes:   item.NetworkInBytes,
			NetworkOutBytes:  item.NetworkOutBytes,
			DiskReadBytes:    item.DiskReadBytes,
			DiskWriteBytes:   item.DiskWriteBytes,
			UptimeSeconds:    item.UptimeSeconds,
			State:            item.State,
		}
		// 动态内存下“需求/分配”才是有意义的紧张度；未分配时不计算。
		if metric.MemoryAssignedMB > 0 {
			metric.MemoryUsagePercent = clampPercent(
				float64(metric.MemoryDemandMB) / float64(metric.MemoryAssignedMB) * 100,
			)
		}
		result = append(result, VMetricSample{Name: name, Metric: metric})
	}
	return result, nil
}

func clampPercent(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	// 保留一位小数，避免前端显示 33.333333333。
	return float64(int64(value*10+0.5)) / 10
}
