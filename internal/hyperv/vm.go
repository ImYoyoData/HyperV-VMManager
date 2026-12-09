package hyperv

import (
	"context"
	"fmt"
	"strings"
)

// vmDTOScript 是列表中每个虚拟机对象的统一序列化逻辑，供列表与详情复用。
const vmDTOScript = `
function New-VmDto($vm) {
  $proc = Get-VMProcessor -VMName $vm.Name -ErrorAction SilentlyContinue | Select-Object -First 1
  $mem = Get-VMMemory -VMName $vm.Name -ErrorAction SilentlyContinue | Select-Object -First 1
  $firmware = $null
  try { $firmware = Get-VMFirmware -VMName $vm.Name -ErrorAction Stop } catch { }
  $security = $null
  try { $security = Get-VMSecurity -VMName $vm.Name -ErrorAction Stop } catch { }
  $integration = @()
  foreach ($svc in @(Get-VMIntegrationService -VMName $vm.Name -ErrorAction SilentlyContinue | Sort-Object Name)) {
    $integration += [ordered]@{
      name = "$($svc.Name)"
      displayName = "$($svc.DisplayName)"
      enabled = [bool]$svc.Enabled
    }
  }
  $adapters = @()
  foreach ($a in @(Get-VMNetworkAdapter -VMName $vm.Name -ErrorAction SilentlyContinue)) {
    $vlan = Get-VMNetworkAdapterVlan -VMNetworkAdapter $a -ErrorAction SilentlyContinue | Select-Object -First 1
    $adapters += [ordered]@{
      id = "$($a.Id)"
      name = "$($a.Name)"
      switchName = "$($a.SwitchName)"
      macAddress = "$($a.MacAddress)"
      dynamicMacAddress = [bool]$a.DynamicMacAddress
      macAddressSpoofing = "$($a.MacAddressSpoofing)"
      dhcpGuard = "$($a.DhcpGuard)"
      routerGuard = "$($a.RouterGuard)"
      vlanMode = "$($vlan.OperationMode)"
      vlanID = if ($vlan -and $vlan.AccessVlanId) { [int]$vlan.AccessVlanId } else { 0 }
      deviceNaming = "$($a.DeviceNaming)"
      vmqWeight = [int]$a.VmqWeight
      iovWeight = [int]$a.IovWeight
      ipsecOffload = [bool]$a.IPsecOffloadMaximumSecurityAssociation
      stormLimit = [int]$a.StormLimit
      maximumBandwidthBps = [int64]$a.MaximumBandwidth
      status = "$($a.Status)"
      ipAddresses = @($a.IPAddresses | ForEach-Object { "$_" })
    }
  }
  $disks = @()
  foreach ($d in @(Get-VMHardDiskDrive -VMName $vm.Name -ErrorAction SilentlyContinue)) {
    $vhd = Get-VHD -Path $d.Path -ErrorAction SilentlyContinue
    $disks += [ordered]@{
      path = "$($d.Path)"
      controllerType = "$($d.ControllerType)"
      controllerNumber = [int]$d.ControllerNumber
      controllerLocation = [int]$d.ControllerLocation
      virtualSizeBytes = if ($vhd) { [int64]$vhd.Size } else { 0 }
      fileSizeBytes = if ($vhd) { [int64]$vhd.FileSize } else { 0 }
      minimumSizeBytes = if ($vhd) { [int64]$vhd.MinimumSize } else { 0 }
      vhdType = if ($vhd) { "$($vhd.VhdType)" } else { "" }
      parentPath = if ($vhd) { "$($vhd.ParentPath)" } else { "" }
    }
  }
  $dvds = @()
  foreach ($d in @(Get-VMDvdDrive -VMName $vm.Name -ErrorAction SilentlyContinue)) {
    $dvds += [ordered]@{
      path = "$($d.Path)"
      controllerNumber = [int]$d.ControllerNumber
      controllerLocation = [int]$d.ControllerLocation
    }
  }
  [ordered]@{
    name = "$($vm.Name)"
    vmId = "$($vm.VMId)"
    state = "$($vm.State)"
    generation = [int]$vm.Generation
    processorCount = [int]$vm.ProcessorCount
    nestedVirtualization = [bool]($proc.ExposeVirtualizationExtensions)
    notes = "$($vm.Notes)"
    automaticStartAction = "$($vm.AutomaticStartAction)"
    automaticStartDelay = [int]$vm.AutomaticStartDelay
    automaticStopAction = "$($vm.AutomaticStopAction)"
    automaticCheckpoints = [bool]$vm.AutomaticCheckpointsEnabled
    processorReserve = [int]$proc.Reserve
    processorMaximum = [int]$proc.Maximum
    processorWeight = [int]$proc.RelativeWeight
    processorMigration = [bool]$proc.CompatibilityForMigrationEnabled
    hwThreadsPerCore = [int]$proc.HwThreadCountPerCore
    memoryBuffer = [int]$mem.Buffer
    memoryPriority = [int]$mem.Priority
    secureBoot = if ($firmware) { "$($firmware.SecureBoot)" } else { "" }
    secureBootTemplate = if ($firmware) { "$($firmware.SecureBootTemplate)" } else { "" }
    networkBootProtocol = if ($firmware) { "$($firmware.PreferredNetworkBootProtocol)" } else { "" }
    tpmEnabled = if ($security) { [bool]$security.TpmEnabled } else { $false }
    shielded = if ($security) { [bool]$security.Shielded } else { $false }
    encryptTraffic = if ($security) { [bool]$security.EncryptStateAndVmMigrationTraffic } else { $false }
    vbsOptOut = if ($security) { [bool]$security.VirtualizationBasedSecurityOptOut } else { $false }
    integrationServices = @($integration)
    memoryStartupMB = [int64]($vm.MemoryStartup / 1MB)
    memoryAssignedMB = [int64]($vm.MemoryAssigned / 1MB)
    dynamicMemoryEnabled = [bool]$vm.DynamicMemoryEnabled
    memoryMinimumMB = [int64]($vm.MemoryMinimum / 1MB)
    memoryMaximumMB = [int64]($vm.MemoryMaximum / 1MB)
    uptimeSeconds = [int64]$vm.Uptime.TotalSeconds
    path = "$($vm.Path)"
    version = "$($vm.Version)"
    checkpointType = "$($vm.CheckpointType)"
    status = "$($vm.Status)"
    networks = $adapters
    hardDrives = $disks
    dvdDrives = $dvds
  }
}
`

// vmSummaryScript 是列表中使用的轻量查询：只调用一次 Get-VM 和一次
// Get-VMNetworkAdapter -All，不逐台查询磁盘、DVD、处理器等重字段。
// 磁盘与嵌套虚拟化详情在打开详情/编辑时由 GetVM 再补全。
const vmSummaryScript = `
$networkByVm = @{}
foreach ($adapter in @(Get-VMNetworkAdapter -All -ErrorAction SilentlyContinue)) {
  $vmName = "$($adapter.VMName)"
  if (-not $vmName) { continue }
  if (-not $networkByVm.ContainsKey($vmName)) {
    $networkByVm[$vmName] = New-Object System.Collections.ArrayList
  }
  [void]$networkByVm[$vmName].Add([ordered]@{
    name = "$($adapter.Name)"
    switchName = "$($adapter.SwitchName)"
    macAddress = "$($adapter.MacAddress)"
    status = "$($adapter.Status)"
    ipAddresses = @($adapter.IPAddresses | ForEach-Object { "$_" })
  })
}
$items = New-Object System.Collections.ArrayList
foreach ($vm in @(Get-VM | Sort-Object Name)) {
  $networks = @()
  if ($networkByVm.ContainsKey($vm.Name)) { $networks = @($networkByVm[$vm.Name]) }
  [void]$items.Add([ordered]@{
    name = "$($vm.Name)"
    vmId = "$($vm.VMId)"
    state = "$($vm.State)"
    generation = [int]$vm.Generation
    processorCount = [int]$vm.ProcessorCount
    nestedVirtualization = $false
    memoryStartupMB = [int64]($vm.MemoryStartup / 1MB)
    memoryAssignedMB = [int64]($vm.MemoryAssigned / 1MB)
    dynamicMemoryEnabled = [bool]$vm.DynamicMemoryEnabled
    memoryMinimumMB = [int64]($vm.MemoryMinimum / 1MB)
    memoryMaximumMB = [int64]($vm.MemoryMaximum / 1MB)
    uptimeSeconds = [int64]$vm.Uptime.TotalSeconds
    path = "$($vm.Path)"
    version = "$($vm.Version)"
    checkpointType = "$($vm.CheckpointType)"
    status = "$($vm.Status)"
    networks = $networks
    hardDrives = @()
    dvdDrives = @()
  })
}
Write-HvResult @($items)
`

// ListVMSummaries 返回轻量虚拟机列表，供虚拟机页面自动刷新使用。
func (c *Client) ListVMSummaries(ctx context.Context) ([]VM, error) {
	var vms []VM
	if err := c.run(ctx, vmSummaryScript, nil, &vms); err != nil {
		return nil, err
	}
	if vms == nil {
		vms = []VM{}
	}
	sortVMsByName(vms)
	return vms, nil
}

// ListVMs 返回主机上所有虚拟机及其网络/磁盘信息。
func (c *Client) ListVMs(ctx context.Context) ([]VM, error) {
	body := vmDTOScript + `
$items = New-Object System.Collections.ArrayList
foreach ($vm in @(Get-VM | Sort-Object Name)) {
  [void]$items.Add((New-VmDto $vm))
}
Write-HvResult @($items)
`
	var vms []VM
	if err := c.run(ctx, body, nil, &vms); err != nil {
		return nil, err
	}
	if vms == nil {
		vms = []VM{}
	}
	sortVMsByName(vms)
	return vms, nil
}

// GetVM 返回单个虚拟机的详细信息。
func (c *Client) GetVM(ctx context.Context, name string) (*VM, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("虚拟机名称不能为空")
	}
	body := vmDTOScript + `
$vm = Get-VM -Name $opts.name -ErrorAction Stop
Write-HvResult (New-VmDto $vm)
`
	var vm VM
	if err := c.run(ctx, body, map[string]any{"name": name}, &vm); err != nil {
		return nil, err
	}
	return &vm, nil
}

const powerScript = `
$vm = Get-VM -Name $opts.name -ErrorAction Stop
switch ("$($opts.action)") {
  'start'   { Start-VM -VM $vm -ErrorAction Stop }
  'stop'    { Stop-VM -VM $vm -Force -ErrorAction Stop }
  'turnoff' { Stop-VM -VM $vm -Force -TurnOff -ErrorAction Stop }
  'save'    { Save-VM -VM $vm -ErrorAction Stop }
  'pause'   { Suspend-VM -VM $vm -ErrorAction Stop }
  # Resume-VM 只适用于暂停（Paused）；已保存（Saved）的状态必须用 Start-VM 恢复。
  'resume'  {
    if ($vm.State -eq 'Paused') { Resume-VM -VM $vm -ErrorAction Stop }
    else { Start-VM -VM $vm -ErrorAction Stop }
  }
  'restart' { Restart-VM -VM $vm -ErrorAction Stop }
  default   { throw "未知的电源操作: $($opts.action)" }
}
Write-HvResult ([ordered]@{ name = "$($vm.Name)"; action = "$($opts.action)" })
`

// forceOffScript 是“强制断电”的增强版本。
//
// 普通 Stop-VM -TurnOff 在虚拟卡在 Stopping、Windows 更新关机或
// Hyper-V 状态转换未完成时会报“当前状态无法执行此操作”，然后用户就
// 再也没有办法关机。这里会：
//  1. 反复请求 TurnOff，并在每次请求后等待状态转换；
//  2. 尝试通过 WMI RequestStateChange(3) 直接请求关闭；
//  3. 仍然失败时，按虚拟机 GUID 找到对应的 vmwp.exe 工作进程并终止它。
//
// 最后一步是恢复卡死虚拟机的兜底手段，会丢失未保存数据（强制断电本来就会）。
const forceOffScript = `
$name = "$($opts.name)"
$vm = Get-VM -Name $name -ErrorAction Stop
if ($vm.State -eq 'Off') {
  Write-HvResult ([ordered]@{ state = 'Off'; method = 'none'; attempts = 0; killed = 0 })
  return
}
$lastError = ''
$attempts = 0
$deadline = (Get-Date).AddSeconds([int]$opts.timeoutSeconds)
while ((Get-Date) -lt $deadline) {
  $vm = Get-VM -Name $name -ErrorAction Stop
  if ($vm.State -eq 'Off') {
    Write-HvResult ([ordered]@{ state = 'Off'; method = 'turnoff'; attempts = $attempts; killed = 0 })
    return
  }
  $attempts++
  try {
    Stop-VM -VM $vm -TurnOff -Force -ErrorAction Stop
  } catch {
    $lastError = $_.Exception.Message
  }
  # 即使 Stop-VM 因为“当前状态”被拒绝，底层的关机任务也可能在推进，
  # 所以每次请求后都给状态转换留一点时间。
  for ($i = 0; $i -lt 10; $i++) {
    Start-Sleep -Milliseconds 500
    $vm = Get-VM -Name $name -ErrorAction Stop
    if ($vm.State -eq 'Off') {
      Write-HvResult ([ordered]@{ state = 'Off'; method = 'turnoff'; attempts = $attempts; killed = 0 })
      return
    }
  }
}

# 第二种方式：直接通过 WMI 请求 Disabled（Off）状态。
try {
  $filter = "ElementName='$($name.Replace("'", "''"))'"
  $wmi = Get-WmiObject -Namespace root\virtualization\v2 -Class Msvm_ComputerSystem -Filter $filter -ErrorAction Stop | Select-Object -First 1
  if ($wmi) {
    $result = $wmi.RequestStateChange(3)
    if ($result.ReturnValue -eq 0 -or $result.ReturnValue -eq 4096) {
      for ($i = 0; $i -lt 20; $i++) {
        Start-Sleep -Milliseconds 500
        $vm = Get-VM -Name $name -ErrorAction Stop
        if ($vm.State -eq 'Off') {
          Write-HvResult ([ordered]@{ state = 'Off'; method = 'wmi'; attempts = $attempts; killed = 0 })
          return
        }
      }
    } else {
      $lastError = "WMI RequestStateChange 返回 $($result.ReturnValue)"
    }
  }
} catch {
  $lastError = $_.Exception.Message
}

# 最后兜底：终止这台虚拟机对应的 vmwp.exe 工作进程。
# Hyper-V 工作进程的运行账户是 NT VIRTUAL MACHINE\<虚拟机 GUID>，据此精确匹配。
$vmId = "$($vm.VMId)"
$killed = 0
foreach ($process in @(Get-CimInstance Win32_Process -Filter "Name='vmwp.exe'" -ErrorAction SilentlyContinue)) {
  try {
    $owner = Invoke-CimMethod -InputObject $process -MethodName GetOwner -ErrorAction Stop
    $user = "$($owner.User)"
    if ($user -and ($user -ieq $vmId -or $user -ieq "{$vmId}")) {
      Stop-Process -Id $process.ProcessId -Force -ErrorAction Stop
      $killed++
    }
  } catch {
    # 读不到进程所有者时跳过，避免误杀其他虚拟机。
  }
}
if ($killed -gt 0) {
  $deadline = (Get-Date).AddSeconds(15)
  while ((Get-Date) -lt $deadline) {
    Start-Sleep -Milliseconds 500
    $vm = Get-VM -Name $name -ErrorAction Stop
    if ($vm.State -eq 'Off') {
      Write-HvResult ([ordered]@{ state = 'Off'; method = 'kill-worker'; attempts = $attempts; killed = $killed })
      return
    }
  }
}

$vm = Get-VM -Name $name -ErrorAction Stop
$detail = if ($lastError) { "；最后错误：$lastError" } else { '' }
throw "强制关闭失败：虚拟机仍处于 $($vm.State) 状态$detail。可以尝试在服务管理器中重启 Hyper-V 虚拟机管理服务（vmms），或在 Hyper-V 管理器里手动关闭。"
`

// 强制断电最多等待的时间；超时后才会尝试终止卡住的工作进程。
const forceOffTimeoutSeconds = 30

// Power 执行电源操作。action 取值见 PowerAction 常量。
func (c *Client) Power(ctx context.Context, name string, action PowerAction) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("虚拟机名称不能为空")
	}
	return c.run(ctx, powerScript, map[string]any{"name": name, "action": string(action)}, nil)
}

type forceOffResult struct {
	State    string `json:"state"`
	Method   string `json:"method"`
	Attempts int    `json:"attempts"`
	Killed   int    `json:"killed"`
}

// PowerWithProgress 执行电源操作并上报进度。
// 强制断电使用增强脚本：会等待状态转换、尝试 WMI 关闭，必要时终止卡住的
// vmwp.exe 工作进程，避免虚拟机永久卡在 Stopping / Windows 更新状态。
func (c *Client) PowerWithProgress(ctx context.Context, name string, action PowerAction, progress ProgressFunc) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("虚拟机名称不能为空")
	}
	if action != PowerTurnOff {
		err := c.Power(ctx, name, action)
		if err != nil && action == PowerStop && isVMStateError(err) {
			return fmt.Errorf("%w。虚拟机可能卡在关机或 Windows 更新状态，请在操作菜单使用「强制断电」再试", err)
		}
		return err
	}
	report(progress, 10, "正在强制断电（卡在关机/更新状态时会等待并重试）")
	var result forceOffResult
	opts := map[string]any{
		"name":           name,
		"timeoutSeconds": forceOffTimeoutSeconds,
	}
	if err := c.run(ctx, forceOffScript, opts, &result); err != nil {
		return err
	}
	switch result.Method {
	case "kill-worker":
		report(progress, 100, "已终止卡住的虚拟机工作进程，虚拟机已关闭")
	case "wmi":
		report(progress, 100, "虚拟机已通过 WMI 强制关闭")
	default:
		report(progress, 100, "虚拟机已强制关闭")
	}
	return nil
}

// isVMStateError 判断是否是 Hyper-V 的“当前状态不允许该操作”错误。
// 这类错误通常表示虚拟机还在 Stopping/Saving 或 Windows 更新关机流程中。
func isVMStateError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, keyword := range []string{
		"当前状态",
		"无法执行此操作",
		"current state",
		"cannot be performed",
		"invalid state",
	} {
		if strings.Contains(message, keyword) {
			return true
		}
	}
	return false
}

// PowerActionLabel 返回电源操作的中文描述，用于任务日志。
func PowerActionLabel(action PowerAction) string {
	switch action {
	case PowerStart:
		return "启动"
	case PowerStop:
		return "关机"
	case PowerTurnOff:
		return "强制断电"
	case PowerSave:
		return "保存状态"
	case PowerPause:
		return "暂停"
	case PowerResume:
		return "恢复"
	case PowerRestart:
		return "重启"
	default:
		return string(action)
	}
}

// DiskSpaces 返回主机上的固定磁盘容量。
func (c *Client) DiskSpaces(ctx context.Context) ([]DiskSpace, error) {
	body := `
$items = New-Object System.Collections.ArrayList
foreach ($d in @(Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" -ErrorAction SilentlyContinue | Sort-Object DeviceID)) {
  [void]$items.Add([ordered]@{
    drive = "$($d.DeviceID)"
    totalBytes = [int64]$d.Size
    freeBytes = [int64]$d.FreeSpace
  })
}
Write-HvResult @($items)
`
	var disks []DiskSpace
	if err := c.run(ctx, body, nil, &disks); err != nil {
		return nil, err
	}
	if disks == nil {
		disks = []DiskSpace{}
	}
	return disks, nil
}
