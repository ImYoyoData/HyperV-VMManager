package hyperv

import "context"

// HostMetric 是宿主机在某一时刻的资源使用快照。
//
// 与 VMMetric 分开：宿主机指标用于判断"整机还能不能再开一台虚拟机"，
// 字段含义与单机指标不同（例如内存是已用/总量，而不是分配/需求）。
type HostMetric struct {
	// Timestamp 是采样时间（RFC3339）。
	Timestamp string `json:"timestamp"`
	// CPUUsagePercent 是整机 CPU 使用率（0-100）。
	CPUUsagePercent float64 `json:"cpuUsagePercent"`
	// LogicalProcessors 是逻辑处理器数量，用于说明并发上限。
	LogicalProcessors int `json:"logicalProcessors"`
	// MemoryTotalMB 是物理内存总量。
	MemoryTotalMB int64 `json:"memoryTotalMB"`
	// MemoryUsedMB 是已用物理内存。
	MemoryUsedMB int64 `json:"memoryUsedMB"`
	// MemoryFreeMB 是可用物理内存。
	MemoryFreeMB int64 `json:"memoryFreeMB"`
	// MemoryUsagePercent 是内存使用率。
	MemoryUsagePercent float64 `json:"memoryUsagePercent"`
	// DiskFreeGB / DiskTotalGB 是系统盘空间。
	DiskFreeGB  float64 `json:"diskFreeGB"`
	DiskTotalGB float64 `json:"diskTotalGB"`
	// DiskUsagePercent 是系统盘使用率。
	DiskUsagePercent float64 `json:"diskUsagePercent"`
	// VMCount / RunningVMCount 是虚拟机数量统计。
	VMCount        int `json:"vmCount"`
	RunningVMCount int `json:"runningVmCount"`
}

// hostMetricScript 采集宿主机整体资源使用。
//
// CPU 使用率用 Get-CimInstance Win32_PerfFormattedData 读取，这是无需计数器
// 名称、也不依赖语言版本的稳定方式；磁盘只统计系统盘，与"能不能放虚拟机"
// 最相关的判断口径一致。
const hostMetricScript = `
$cpuPercent = 0.0
try {
  $cpuPerf = Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'" -ErrorAction Stop
  if ($cpuPerf) { $cpuPercent = [double]$cpuPerf.PercentProcessorTime }
} catch { }

$logical = 0
try {
  $cpu = Get-CimInstance Win32_Processor -ErrorAction Stop | Select-Object -First 1
  $logical = [int]$cpu.NumberOfLogicalProcessors
} catch { }

$totalMB = [int64]0
$freeMB = [int64]0
try {
  $os = Get-CimInstance Win32_OperatingSystem -ErrorAction Stop
  $totalMB = [int64]($os.TotalVisibleMemorySize / 1KB)
  $freeMB = [int64]($os.FreePhysicalMemory / 1KB)
} catch { }
$usedMB = $totalMB - $freeMB
if ($usedMB -lt 0) { $usedMB = 0 }

$diskFreeGB = 0.0
$diskTotalGB = 0.0
try {
  $disk = Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='$($env:SystemDrive)'" -ErrorAction Stop
  if ($disk) {
    $diskFreeGB = [math]::Round($disk.FreeSpace / 1GB, 1)
    $diskTotalGB = [math]::Round($disk.Size / 1GB, 1)
  }
} catch { }

$vmCount = 0
$runningCount = 0
try {
  $vms = @(Get-VM -ErrorAction SilentlyContinue)
  $vmCount = $vms.Count
  $runningCount = @($vms | Where-Object { $_.State -eq 'Running' }).Count
} catch { }

Write-HvResult ([ordered]@{
  cpuUsagePercent = [math]::Round($cpuPercent, 1)
  logicalProcessors = $logical
  memoryTotalMB = $totalMB
  memoryUsedMB = $usedMB
  memoryFreeMB = $freeMB
  diskFreeGB = $diskFreeGB
  diskTotalGB = $diskTotalGB
  vmCount = $vmCount
  runningVmCount = $runningCount
})
`

type rawHostMetric struct {
	CPUUsagePercent   float64 `json:"cpuUsagePercent"`
	LogicalProcessors int     `json:"logicalProcessors"`
	MemoryTotalMB     int64   `json:"memoryTotalMB"`
	MemoryUsedMB      int64   `json:"memoryUsedMB"`
	MemoryFreeMB      int64   `json:"memoryFreeMB"`
	DiskFreeGB        float64 `json:"diskFreeGB"`
	DiskTotalGB       float64 `json:"diskTotalGB"`
	VMCount           int     `json:"vmCount"`
	RunningVMCount    int     `json:"runningVmCount"`
}

// HostMetric 采样宿主机整体资源使用。
func (c *Client) HostMetric(ctx context.Context, now string) (*HostMetric, error) {
	var raw rawHostMetric
	if err := c.run(ctx, hostMetricScript, nil, &raw); err != nil {
		return nil, err
	}
	metric := &HostMetric{
		Timestamp:         now,
		CPUUsagePercent:   clampPercent(raw.CPUUsagePercent),
		LogicalProcessors: raw.LogicalProcessors,
		MemoryTotalMB:     raw.MemoryTotalMB,
		MemoryUsedMB:      raw.MemoryUsedMB,
		MemoryFreeMB:      raw.MemoryFreeMB,
		DiskFreeGB:        raw.DiskFreeGB,
		DiskTotalGB:       raw.DiskTotalGB,
		VMCount:           raw.VMCount,
		RunningVMCount:    raw.RunningVMCount,
	}
	if metric.MemoryTotalMB > 0 {
		metric.MemoryUsagePercent = clampPercent(
			float64(metric.MemoryUsedMB) / float64(metric.MemoryTotalMB) * 100,
		)
	}
	if metric.DiskTotalGB > 0 {
		metric.DiskUsagePercent = clampPercent(
			(1 - metric.DiskFreeGB/metric.DiskTotalGB) * 100,
		)
	}
	return metric, nil
}
