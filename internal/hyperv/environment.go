package hyperv

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// 环境检查项状态。
const (
	CheckOK      = "ok"
	CheckWarn    = "warn"
	CheckError   = "error"
	CheckUnknown = "unknown"
)

// EnvironmentCheck 是单个环境检查结果。
//
// 除了“哪里有问题”，每项检查还要告诉用户三件事：影响什么、怎么修、能复制什么命令。
// 这些信息直接决定用户能否自己解决，而不是卡在“不满足条件”四个字上。
type EnvironmentCheck struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	// Action 由前端映射为按钮：elevate | open-features | open-services |
	// fix-enhanced-session | bios | upgrade-windows | gpu-help | none
	Action string `json:"action"`
	// Impact 说明这项检查不通过会导致什么后果，帮助用户判断优先级。
	Impact string `json:"impact,omitempty"`
	// FixSteps 是具体的修复步骤，按顺序展示。
	FixSteps []string `json:"fixSteps,omitempty"`
	// Commands 是可以直接复制执行的命令（管理员 PowerShell）。
	Commands []FixCommand `json:"commands,omitempty"`
	// DocURL 是官方文档地址，供需要深入排查时参考。
	DocURL string `json:"docUrl,omitempty"`
	// Blocking 表示这项不通过会阻止创建/运行虚拟机，前端据此区分严重程度。
	Blocking bool `json:"blocking"`
	// NeedsReboot 表示修复后需要重启电脑才能生效。
	NeedsReboot bool `json:"needsReboot,omitempty"`
}

// FixCommand 是一条可复制的修复命令。
type FixCommand struct {
	// Label 说明这条命令做什么。
	Label string `json:"label"`
	// Text 是完整命令，前端提供一键复制。
	Text string `json:"text"`
	// RequiresAdmin 提示需要管理员 PowerShell。
	RequiresAdmin bool `json:"requiresAdmin,omitempty"`
}

// EnvironmentStatus 是运行 Hyper-V 管理前的环境检查结果。
type EnvironmentStatus struct {
	ComputerName                  string             `json:"computerName"`
	ProductName                   string             `json:"productName"`
	EditionID                     string             `json:"editionId"`
	DisplayVersion                string             `json:"displayVersion"`
	BuildNumber                   string             `json:"buildNumber"`
	InstallationType              string             `json:"installationType"`
	CPUName                       string             `json:"cpuName"`
	CPUCores                      int                `json:"cpuCores"`
	LogicalProcessors             int                `json:"logicalProcessors"`
	TotalMemoryMB                 int64              `json:"totalMemoryMB"`
	IsAdmin                       bool               `json:"isAdmin"`
	SupportedEdition              bool               `json:"supportedEdition"`
	HypervisorPresent             bool               `json:"hypervisorPresent"`
	VirtualizationFirmwareEnabled bool               `json:"virtualizationFirmwareEnabled"`
	SLATSupported                 bool               `json:"slatSupported"`
	HyperVFeatureState            string             `json:"hyperVFeatureState"`
	HyperVFeatureKnown            bool               `json:"hyperVFeatureKnown"`
	HyperVFunctional              bool               `json:"hyperVFunctional"`
	HyperVModuleAvailable         bool               `json:"hyperVModuleAvailable"`
	HyperVVersion                 string             `json:"hyperVVersion"`
	VMServiceStatus               string             `json:"vmServiceStatus"`
	TermServiceStatus             string             `json:"termServiceStatus"`
	TermServicePresent            bool               `json:"termServicePresent"`
	EnhancedSessionEnabled        bool               `json:"enhancedSessionEnabled"`
	EnhancedSessionKnown          bool               `json:"enhancedSessionKnown"`
	SystemDriveFreeGB             float64            `json:"systemDriveFreeGB"`
	SystemDriveTotalGB            float64            `json:"systemDriveTotalGB"`
	BestDataDrive                 string             `json:"bestDataDrive"`
	BestDataDriveFreeGB           float64            `json:"bestDataDriveFreeGB"`
	FirmwareMode                  string             `json:"firmwareMode"`
	SecureBootCapable             bool               `json:"secureBootCapable"`
	GPUs                          []GPUDevice        `json:"gpus"`
	PartitionableGPUs             []PartitionableGPU `json:"partitionableGPUs"`
	GPUAssignmentMode             string             `json:"gpuAssignmentMode"`
	GPUAssignmentSupported        bool               `json:"gpuAssignmentSupported"`
	GPUDescription                string             `json:"gpuDescription"`
	Overall                       string             `json:"overall"` // ready | needs-action | unsupported
	Ready                         bool               `json:"ready"`
	Checks                        []EnvironmentCheck `json:"checks"`
	AIHelperPrompt                string             `json:"aiHelperPrompt"`
	// DiagnosticsReport 是纯文本诊断报告，便于复制给技术支持或 AI。
	DiagnosticsReport string `json:"diagnosticsReport"`
}

type rawEnvironment struct {
	ComputerName                  string             `json:"computerName"`
	ProductName                   string             `json:"productName"`
	EditionID                     string             `json:"editionId"`
	DisplayVersion                string             `json:"displayVersion"`
	BuildNumber                   string             `json:"buildNumber"`
	InstallationType              string             `json:"installationType"`
	CPUName                       string             `json:"cpuName"`
	CPUCores                      int                `json:"cpuCores"`
	LogicalProcessors             int                `json:"logicalProcessors"`
	TotalMemoryMB                 int64              `json:"totalMemoryMB"`
	IsAdmin                       bool               `json:"isAdmin"`
	HypervisorPresent             bool               `json:"hypervisorPresent"`
	VirtualizationFirmwareEnabled bool               `json:"virtualizationFirmwareEnabled"`
	SLATSupported                 bool               `json:"slatSupported"`
	HyperVFeatureState            string             `json:"hyperVFeatureState"`
	HyperVFeatureKnown            bool               `json:"hyperVFeatureKnown"`
	HyperVFunctional              bool               `json:"hyperVFunctional"`
	HyperVModuleAvailable         bool               `json:"hyperVModuleAvailable"`
	HyperVVersion                 string             `json:"hyperVVersion"`
	VMServiceStatus               string             `json:"vmmsStatus"`
	TermServiceStatus             string             `json:"termServiceStatus"`
	TermServicePresent            bool               `json:"termServicePresent"`
	EnhancedSessionEnabled        bool               `json:"enhancedSessionEnabled"`
	EnhancedSessionKnown          bool               `json:"enhancedSessionKnown"`
	SystemDriveFreeGB             float64            `json:"systemDriveFreeGB"`
	SystemDriveTotalGB            float64            `json:"systemDriveTotalGB"`
	BestDataDrive                 string             `json:"bestDataDrive"`
	BestDataDriveFreeGB           float64            `json:"bestDataDriveFreeGB"`
	FirmwareMode                  string             `json:"firmwareMode"`
	SecureBootCapable             bool               `json:"secureBootCapable"`
	GPUs                          []GPUDevice        `json:"gpus"`
	PartitionableGPUs             []PartitionableGPU `json:"partitionableGPUs"`
	GPUAssignmentMode             string             `json:"gpuAssignmentMode"`
	GPUAssignmentSupported        bool               `json:"gpuAssignmentSupported"`
	GPUDescription                string             `json:"gpuDescription"`
}

// environmentScript 读取 Windows 版本、CPU、Hyper-V 功能与增强会话状态。
const environmentScript = `
$reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction Stop
$cpu = Get-CimInstance Win32_Processor -ErrorAction Stop | Select-Object -First 1
$cs = Get-CimInstance Win32_ComputerSystem -ErrorAction Stop
$featureState = 'Unknown'
$featureKnown = $false
try {
  $feature = Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -ErrorAction Stop
  $featureState = "$($feature.State)"
  $featureKnown = $true
} catch {
  # Windows Server 把 Hyper-V 作为服务器角色安装，需要用 Get-WindowsFeature 检测。
  try {
    $winFeature = Get-WindowsFeature -Name Hyper-V -ErrorAction Stop
    if ([bool]$winFeature.Installed) { $featureState = 'Enabled' } else { $featureState = 'Disabled' }
    $featureKnown = $true
  } catch {
    # 前两种方式都要求管理员权限（DISM 接口会直接拒绝非提权进程）。
    # Win32_OptionalFeature 通过 WMI 读取，普通用户也能查询，作为最后兜底。
    try {
      $opt = Get-CimInstance -ClassName Win32_OptionalFeature -ErrorAction Stop |
        Where-Object { $_.Name -eq 'Microsoft-Hyper-V-All' } | Select-Object -First 1
      if ($opt) {
        # InstallState: 1 = Enabled, 2 = Disabled, 3 = Absent
        switch ([int]$opt.InstallState) {
          1 { $featureState = 'Enabled' }
          2 { $featureState = 'Disabled' }
          default { $featureState = 'Absent' }
        }
        $featureKnown = $true
      }
    } catch {
      $featureKnown = $false
    }
  }
}
$module = Get-Module -ListAvailable Hyper-V | Sort-Object Version -Descending | Select-Object -First 1
$moduleAvailable = $null -ne $module
$vh = $null
$hypervFunctional = $false
try {
  $vh = Get-VMHost -ErrorAction Stop
  $hypervFunctional = $true
  if (-not $module) {
    $module = Get-Module Hyper-V | Select-Object -First 1
    $moduleAvailable = $null -ne $module
  }
} catch { }
$vmms = Get-CimInstance Win32_Service -Filter "Name='vmms'" -ErrorAction SilentlyContinue | Select-Object -First 1
$term = Get-CimInstance Win32_Service -Filter "Name='TermService'" -ErrorAction SilentlyContinue | Select-Object -First 1
$vmmsStatus = if ($vmms) { "$($vmms.State)" } else { "Absent" }
$termStatus = if ($term) { "$($term.State)" } else { "Absent" }
$termPresent = $null -ne $term
$enhanced = $false
$enhancedKnown = $false
if ($vh) {
  $value = $vh.EnableEnhancedSessionMode
  if ($null -ne $value) {
    $enhanced = [bool]$value
    $enhancedKnown = $true
  }
}
if (-not $enhancedKnown) {
  try {
    $regEnhanced = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Virtualization' -Name EnableEnhancedSessionMode -ErrorAction Stop).EnableEnhancedSessionMode
    if ($null -ne $regEnhanced) {
      $enhanced = [bool]$regEnhanced
      $enhancedKnown = $true
    }
  } catch { }
}
$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$gpus = @()
foreach ($g in @(Get-CimInstance Win32_VideoController -ErrorAction SilentlyContinue | Sort-Object Name)) {
  $gpus += [ordered]@{
    name = "$($g.Name)"
    driverVersion = "$($g.DriverVersion)"
    status = "$($g.Status)"
  }
}
$partitionable = @()
$pg = @()
try {
  $pg = @(Get-VMHostPartitionableGpu -ErrorAction Stop -WarningAction SilentlyContinue)
} catch {
  try {
    $pg = @(Get-VMPartitionableGpu -ErrorAction Stop -WarningAction SilentlyContinue)
  } catch {
    $pg = @()
  }
}
foreach ($p in $pg) {
  $path = "$($p.Name)"
  $partitionable += [ordered]@{
    name = $path
    paravirtual = ($path -match '\\GPUPARAV$')
    validPartitionCounts = @($p.ValidPartitionCounts | ForEach-Object { [int]$_ })
    partitionCount = [int]$p.PartitionCount
    totalVRAMBytes = [int64]$p.TotalVRAM
    availableVRAMBytes = [int64]$p.AvailableVRAM
  }
}
# 系统盘可用空间：虚拟机镜像默认放在系统盘时，空间不足是新建失败的头号原因。
$systemDriveFreeGB = 0
$systemDriveTotalGB = 0
try {
  $sysLetter = ($env:SystemDrive -replace ':','')
  $sysDisk = Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='$($env:SystemDrive)'" -ErrorAction Stop
  if ($sysDisk) {
    $systemDriveFreeGB = [math]::Round($sysDisk.FreeSpace / 1GB, 1)
    $systemDriveTotalGB = [math]::Round($sysDisk.Size / 1GB, 1)
  }
} catch { }
# 任意数据盘的最大可用空间：用于建议虚拟机存放位置。
$bestDataDrive = ""
$bestDataDriveFreeGB = 0
try {
  $drives = @(Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" -ErrorAction SilentlyContinue)
  foreach ($d in $drives) {
    $freeGB = [math]::Round($d.FreeSpace / 1GB, 1)
    if ($freeGB -gt $bestDataDriveFreeGB) {
      $bestDataDriveFreeGB = $freeGB
      $bestDataDrive = "$($d.DeviceID)"
    }
  }
} catch { }
# 固件模式：UEFI + 安全启动会影响第 2 代虚拟机的默认配置。
$firmwareMode = "Unknown"
$secureBootCapable = $false
try {
  $firmwareMode = if ($env:firmware_type) { "$env:firmware_type" } else { "Unknown" }
  if (-not $firmwareMode -or $firmwareMode -eq "Unknown") {
    $efi = Confirm-SecureBootUEFI -ErrorAction Stop
    $firmwareMode = "UEFI"
    $secureBootCapable = [bool]$efi
  } else {
    try { $secureBootCapable = [bool](Confirm-SecureBootUEFI -ErrorAction Stop) } catch { }
  }
} catch {
  # Confirm-SecureBootUEFI 在传统 BIOS 或未启用安全启动时会抛错，均视为 Legacy/不支持。
  if ($firmwareMode -eq "Unknown") { $firmwareMode = "Legacy" }
}
Write-HvResult ([ordered]@{
  computerName = "$env:COMPUTERNAME"
  productName = "$($reg.ProductName)"
  editionId = "$($reg.EditionID)"
  displayVersion = "$($reg.DisplayVersion)"
  buildNumber = "$($reg.CurrentBuild).$($reg.UBR)"
  installationType = "$($reg.InstallationType)"
  cpuName = "$($cpu.Name)"
  cpuCores = [int]$cpu.NumberOfCores
  logicalProcessors = [int]$cpu.NumberOfLogicalProcessors
  totalMemoryMB = [int64]($cs.TotalPhysicalMemory / 1MB)
  isAdmin = $isAdmin
  hypervisorPresent = [bool]$cs.HypervisorPresent
  virtualizationFirmwareEnabled = [bool]$cpu.VirtualizationFirmwareEnabled
  slatSupported = [bool]$cpu.SecondLevelAddressTranslationExtensions
  hyperVFeatureState = $featureState
  hyperVFeatureKnown = $featureKnown
  hyperVFunctional = $hypervFunctional
  hyperVModuleAvailable = $moduleAvailable
  hyperVVersion = if ($module) { "$($module.Version)" } else { "" }
  vmmsStatus = $vmmsStatus
  termServiceStatus = $termStatus
  termServicePresent = $termPresent
  enhancedSessionEnabled = $enhanced
  enhancedSessionKnown = $enhancedKnown
  systemDriveFreeGB = $systemDriveFreeGB
  systemDriveTotalGB = $systemDriveTotalGB
  bestDataDrive = $bestDataDrive
  bestDataDriveFreeGB = $bestDataDriveFreeGB
  firmwareMode = $firmwareMode
  secureBootCapable = $secureBootCapable
  gpus = $gpus
  partitionableGPUs = $partitionable
})
`

// EnvironmentStatus 读取 Windows 版本、CPU 虚拟化、Hyper-V 功能与增强会话状态。
func (c *Client) EnvironmentStatus(ctx context.Context) (*EnvironmentStatus, error) {
	var raw rawEnvironment
	if err := c.run(ctx, environmentScript, nil, &raw); err != nil {
		return nil, err
	}
	status := evaluateEnvironment(raw)
	return &status, nil
}

func evaluateEnvironment(raw rawEnvironment) EnvironmentStatus {
	edition := strings.TrimSpace(raw.EditionID)
	supportedEdition := !isHomeEdition(edition)
	server := strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw.InstallationType)), "server")
	checks := make([]EnvironmentCheck, 0, 10)

	addCheck := func(check EnvironmentCheck) {
		checks = append(checks, check)
	}

	// 1. 管理员权限
	if raw.IsAdmin {
		addCheck(EnvironmentCheck{
			ID: "admin", Title: "管理员权限", Status: CheckOK,
			Detail: "应用已以管理员身份运行，可以创建、修改和删除虚拟机。",
			Action: "none", Blocking: true,
		})
	} else {
		addCheck(EnvironmentCheck{
			ID: "admin", Title: "管理员权限", Status: CheckError,
			Detail:   "当前进程不是以管理员身份运行，Hyper-V 会拒绝创建、修改和删除操作。",
			Action:   "elevate",
			Blocking: true,
			Impact:   "无法创建、克隆、编辑或删除虚拟机；查看虚拟机列表也可能失败。",
			FixSteps: []string{
				"关闭本应用。",
				"右键应用图标，选择“以管理员身份运行”。",
				"如果每次都要手动提权，可以右键属性 → 兼容性 → 勾选“以管理员身份运行此程序”。",
			},
		})
	}

	// 2. Windows 版本
	editionDetail := fmt.Sprintf("%s（%s，版本 %s，Build %s）", raw.ProductName, edition, raw.DisplayVersion, raw.BuildNumber)
	editionTarget := "客户端"
	if server {
		editionTarget = "服务器"
	}
	if supportedEdition {
		addCheck(EnvironmentCheck{
			ID: "edition", Title: "Windows 版本", Status: CheckOK,
			Detail: editionDetail + "，支持" + editionTarget + " Hyper-V。",
			Action: "none", Blocking: true,
		})
	} else {
		addCheck(EnvironmentCheck{
			ID: "edition", Title: "Windows 版本", Status: CheckError,
			Detail:   editionDetail + "。Windows 家庭版默认不包含 Hyper-V 的图形管理组件。",
			Action:   "upgrade-windows",
			Blocking: true,
			Impact:   "无法使用 Hyper-V 管理功能，虚拟机创建与运行都不可用。",
			FixSteps: []string{
				"打开“设置 → 系统 → 激活 → 更改产品密钥”，或到微软商店购买升级。",
				"可升级的目标：专业版、专业工作站版、企业版、教育版。",
				"升级完成后重启电脑，回到本页面重新检查。",
				"如果不方便升级系统，可以在另一台支持 Hyper-V 的 Windows 上部署本应用的服务器端，用浏览器远程管理。",
			},
			Commands: []FixCommand{
				{Label: "查看当前 Windows 版本与激活状态", Text: "winver", RequiresAdmin: false},
				{Label: "查看当前版本标识", Text: "Get-WindowsEdition -Online", RequiresAdmin: true},
			},
			DocURL: "https://learn.microsoft.com/zh-cn/virtualization/hyper-v-on-windows/quick-start/enable-hyper-v",
		})
	}

	// 3. CPU 虚拟化 / SLAT
	// Win32_Processor.SecondLevelAddressTranslationExtensions 在部分新 CPU、
	// 或 Hyper-V 已接管虚拟化时可能返回 false，不能单独作为“不支持”的依据。
	virtualizationReady := raw.HypervisorPresent || raw.VirtualizationFirmwareEnabled
	if raw.HypervisorPresent {
		addCheck(EnvironmentCheck{
			ID: "virtualization", Title: "CPU 虚拟化", Status: CheckOK,
			Detail:   fmt.Sprintf("CPU：%s。Hypervisor 已在运行，硬件虚拟化已启用。", raw.CPUName),
			Action:   "none",
			Blocking: true,
		})
	} else if raw.VirtualizationFirmwareEnabled {
		detail := fmt.Sprintf("CPU：%s。BIOS/UEFI 已开启硬件虚拟化，启用 Hyper-V 后会接管。", raw.CPUName)
		if !raw.SLATSupported {
			detail += "（WMI 未报告 SLAT，但这通常是系统或驱动的读取限制，不影响 Hyper-V 启用。）"
		}
		addCheck(EnvironmentCheck{
			ID: "virtualization", Title: "CPU 虚拟化", Status: CheckOK,
			Detail: detail, Action: "none", Blocking: true,
		})
	} else {
		detail := fmt.Sprintf("CPU：%s。BIOS/UEFI 中尚未开启硬件虚拟化（Intel VT-x / AMD-V）。", raw.CPUName)
		if !raw.SLATSupported {
			detail += " 系统同时未报告 SLAT 支持，开启虚拟化后请用任务管理器确认。"
		}
		addCheck(EnvironmentCheck{
			ID: "virtualization", Title: "CPU 虚拟化", Status: CheckError,
			Detail:   detail,
			Action:   "bios",
			Blocking: true,
			Impact:   "Hyper-V 无法启动，所有虚拟机都无法运行。",
			FixSteps: []string{
				"重启电脑，在品牌 Logo 出现时连续按 Del / F2 / F10 / Esc 进入 BIOS/UEFI（品牌不同按键不同）。",
				"Intel 平台找到 Advanced → CPU Configuration，把 Intel Virtualization Technology（VT-x）设为 Enabled。",
				"AMD 平台找到 Advanced → CPU Configuration，把 SVM Mode 设为 Enabled。",
				"如果是笔记本，部分机型还需要同时开启 VT-d / IOMMU。",
				"保存并退出（通常是 F10），电脑重启后回到本页面重新检查。",
				"验证：打开任务管理器 → 性能 → CPU，右下角应显示“虚拟化：已启用”。",
			},
			Commands: []FixCommand{
				{
					Label: "检查固件虚拟化与 SLAT 状态",
					Text:  "Get-CimInstance Win32_Processor | Select-Object Name, VirtualizationFirmwareEnabled, SecondLevelAddressTranslationExtensions",
				},
				{
					Label: "查看 Hypervisor 是否已在运行",
					Text:  "Get-CimInstance Win32_ComputerSystem | Select-Object HypervisorPresent",
				},
			},
			DocURL: "https://learn.microsoft.com/zh-cn/virtualization/hyper-v-on-windows/quick-start/enable-hyper-v",
		})
	}

	// 4. Hyper-V 功能与模块
	switch {
	case !supportedEdition:
		addCheck(EnvironmentCheck{
			ID: "hyperv-feature", Title: "Hyper-V 组件", Status: CheckError,
			Detail:   "当前 Windows 版本不支持客户端 Hyper-V，无法安装相关组件。",
			Action:   "upgrade-windows",
			Blocking: true,
			Impact:   "无法创建或运行虚拟机。",
		})
	case raw.HyperVFunctional && raw.HyperVModuleAvailable && raw.VMServiceStatus == "Running":
		detail := fmt.Sprintf("Hyper-V 已可用，PowerShell 模块版本 %s，vmms 服务运行中。", raw.HyperVVersion)
		if !raw.HyperVFeatureKnown {
			detail += " 功能状态无法通过 Get-WindowsOptionalFeature / Get-WindowsFeature 读取，但 Get-VMHost 已成功，说明 Hyper-V 角色已安装。"
		} else if !hyperVFeatureEnabled(raw.HyperVFeatureState) {
			detail += fmt.Sprintf(" 检测到的功能状态为 %s，以 Get-VMHost 验证结果为准。", raw.HyperVFeatureState)
		}
		addCheck(EnvironmentCheck{
			ID: "hyperv-feature", Title: "Hyper-V 组件", Status: CheckOK,
			Detail: detail, Action: "none", Blocking: true,
		})
	case raw.HyperVFeatureKnown && hyperVFeatureEnabled(raw.HyperVFeatureState) && raw.HyperVModuleAvailable && raw.VMServiceStatus == "Running":
		addCheck(EnvironmentCheck{
			ID: "hyperv-feature", Title: "Hyper-V 组件", Status: CheckOK,
			Detail:   fmt.Sprintf("Hyper-V 功能已启用，PowerShell 模块版本 %s，vmms 服务运行中。", raw.HyperVVersion),
			Action:   "none",
			Blocking: true,
		})
	case raw.HyperVFeatureKnown && hyperVFeatureEnabled(raw.HyperVFeatureState):
		// 服务“不存在”和“存在但没启动”是两种完全不同的故障：
		// 前者说明组件注册不完整（常见于安装被中断、被精简工具清理、
		// 或只在其它功能里启用了虚拟化平台），重启电脑或启动服务都无效。
		serviceMissing := strings.EqualFold(raw.VMServiceStatus, "Absent")
		detail := "Hyper-V 功能已启用，但"
		if !raw.HyperVModuleAvailable {
			detail += " 未找到 Hyper-V PowerShell 模块"
		}
		if serviceMissing {
			detail += " 系统里没有注册 vmms（Hyper-V 虚拟机管理）服务"
		} else if raw.VMServiceStatus != "Running" {
			detail += fmt.Sprintf(" vmms 服务状态为 %s", raw.VMServiceStatus)
		}
		detail += "。"

		check := EnvironmentCheck{
			ID: "hyperv-feature", Title: "Hyper-V 组件", Status: CheckWarn,
			Detail:   detail,
			Action:   "open-services",
			Blocking: true,
		}
		if serviceMissing {
			check.Impact = "Hyper-V 组件注册不完整，无法创建或管理虚拟机；重启电脑不会自动修复。"
			// 这里用一键启用而不是打开服务管理器：服务对象根本不存在，
			// 在 services.msc 里找不到可启动的项，用户会卡住。
			check.Action = "install-hyperv"
			check.FixSteps = []string{
				"先点击下方“一键启用 Hyper-V”，让应用重新注册组件。",
				"命令完成后必须重启电脑。",
				"重启后如果 vmms 服务仍然不存在，说明系统组件已被破坏或精简。",
				"这种情况建议用“系统文件检查”修复：先执行 sfc /scannow，再执行 DISM /Online /Cleanup-Image /RestoreHealth。",
				"如果修复无效，需要在“设置 → 系统 → 恢复”里选择“重置此电脑（保留个人文件）”，或使用原版镜像覆盖安装。",
			}
			check.Commands = []FixCommand{
				{
					Label:         "重新安装 Hyper-V 组件（会提示重启）",
					Text:          "Enable-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -All -NoRestart",
					RequiresAdmin: true,
				},
				{Label: "修复系统文件", Text: "sfc /scannow", RequiresAdmin: true},
				{Label: "修复系统映像", Text: "DISM /Online /Cleanup-Image /RestoreHealth", RequiresAdmin: true},
				{Label: "确认 vmms 服务是否已注册", Text: "Get-Service vmms, vmcompute | Select-Object Name, Status, StartType", RequiresAdmin: true},
			}
			check.NeedsReboot = true
			check.DocURL = "https://learn.microsoft.com/zh-cn/virtualization/hyper-v-on-windows/quick-start/enable-hyper-v"
		} else {
			check.NeedsReboot = true
			check.Impact = "Hyper-V 已启用但服务未正常工作，虚拟机可能无法启动。"
			check.FixSteps = []string{
				"先重启电脑，很多情况下组件注册需要重启后完成。",
				"重启后仍不正常，打开“服务”（services.msc），找到 Hyper-V 虚拟机管理（vmms）。",
				"右键 → 属性，把启动类型改为“自动”，点击“启动”。",
				"回到本页面重新检查。",
			}
			check.Commands = []FixCommand{
				{Label: "启动 Hyper-V 虚拟机管理服务", Text: "Start-Service vmms", RequiresAdmin: true},
				{Label: "设为开机自动启动", Text: "Set-Service vmms -StartupType Automatic", RequiresAdmin: true},
				{Label: "查看相关服务状态", Text: "Get-Service vmms, vmcompute, nvspwmi | Select-Object Name, Status, StartType", RequiresAdmin: true},
			}
		}
		addCheck(check)
	case raw.HyperVFeatureKnown && strings.EqualFold(raw.HyperVFeatureState, "Disabled"):
		addCheck(EnvironmentCheck{
			ID: "hyperv-feature", Title: "Hyper-V 组件", Status: CheckError,
			Detail:      "Hyper-V 功能已安装但未启用。",
			Action:      "install-hyperv",
			Blocking:    true,
			NeedsReboot: true,
			Impact:      "无法创建或运行任何虚拟机。",
			FixSteps: []string{
				"点击下方“一键启用 Hyper-V”，应用会自动启用功能并安装管理工具。",
				"也可以在“启用或关闭 Windows 功能”里手动勾选 Hyper-V（包含管理工具和平台）。",
				"安装过程可能需要几分钟到十几分钟，期间请不要关闭电脑。",
				"完成后必须重启电脑。",
				"重启后回到本页面，点击“重新检查”。",
			},
			Commands: []FixCommand{
				{
					Label:         "手动启用 Hyper-V（会提示重启）",
					Text:          "Enable-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -All",
					RequiresAdmin: true,
				},
				{Label: "仅安装管理工具（不启用平台）", Text: "Enable-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-Management-PowerShell", RequiresAdmin: true},
				{Label: "查看当前功能状态", Text: "Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All | Select-Object FeatureName, State", RequiresAdmin: true},
			},
			DocURL: "https://learn.microsoft.com/zh-cn/virtualization/hyper-v-on-windows/quick-start/enable-hyper-v",
		})
	case server:
		addCheck(EnvironmentCheck{
			ID: "hyperv-feature", Title: "Hyper-V 组件", Status: CheckError,
			Detail:      "Windows Server 未安装 Hyper-V 角色。",
			Action:      "open-features",
			Blocking:    true,
			NeedsReboot: true,
			Impact:      "无法创建或运行虚拟机。",
			FixSteps: []string{
				"在服务器管理器中打开“添加角色和功能”。",
				"选择“基于角色或基于功能的安装”，勾选 Hyper-V。",
				"完成向导后重启服务器。",
			},
			Commands: []FixCommand{
				{Label: "安装 Hyper-V 服务器角色（会提示重启）", Text: "Install-WindowsFeature -Name Hyper-V -IncludeManagementTools -Restart", RequiresAdmin: true},
			},
		})
	default:
		addCheck(EnvironmentCheck{
			ID:       "hyperv-feature",
			Title:    "Hyper-V 组件",
			Status:   CheckUnknown,
			Detail:   "无法读取 Hyper-V 功能状态，可能被系统策略或精简版系统移除。",
			Action:   "open-features",
			Blocking: true,
			Impact:   "无法确认 Hyper-V 是否可用，虚拟机操作大概率失败。",
			FixSteps: []string{
				"打开“启用或关闭 Windows 功能”，确认列表里是否存在 Hyper-V 选项。",
				"如果不存在，说明系统被精简或组策略禁用了该功能。",
				"在 PowerShell（管理员）执行下面的命令尝试重新启用。",
				"如果命令报错“找不到功能名称”，需要重装系统或使用原版镜像修复。",
			},
			Commands: []FixCommand{
				{Label: "列出所有与 Hyper-V 相关的功能", Text: "Get-WindowsOptionalFeature -Online | Where-Object FeatureName -like '*Hyper-V*' | Select-Object FeatureName, State", RequiresAdmin: true},
				{Label: "尝试启用 Hyper-V 全部组件", Text: "Enable-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -All", RequiresAdmin: true},
			},
		})
	}

	// 5. 物理内存
	const minMemoryMB int64 = 4 * 1024
	const warnMemoryMB int64 = 8 * 1024
	switch {
	case raw.TotalMemoryMB < minMemoryMB:
		addCheck(EnvironmentCheck{
			ID: "memory", Title: "物理内存", Status: CheckError,
			Detail:   fmt.Sprintf("当前物理内存 %d MB，低于 Hyper-V 要求的 4 GB。", raw.TotalMemoryMB),
			Action:   "none",
			Blocking: true,
			Impact:   "宿主机自身内存不足，虚拟机无法分配启动内存，创建或启动会失败。",
			FixSteps: []string{
				"增加物理内存（推荐至少 16 GB，才能同时运行 2-3 台虚拟机）。",
				"如果无法加内存，可以在设置里把虚拟机启动内存降到 2048 MB 以内，并只开一台。",
			},
		})
	case raw.TotalMemoryMB < warnMemoryMB:
		addCheck(EnvironmentCheck{
			ID: "memory", Title: "物理内存", Status: CheckWarn,
			Detail:   fmt.Sprintf("当前物理内存 %d MB。可以运行 Hyper-V，但同时开多台虚拟机会比较紧张。", raw.TotalMemoryMB),
			Action:   "none",
			Blocking: false,
			Impact:   "同时运行 2 台以上虚拟机容易触发内存不足，虚拟机可能变慢或被暂停。",
			FixSteps: []string{
				"建议宿主机至少 16 GB 内存。",
				"内存有限时，在虚拟机设置里开启动态内存，并把最大值控制在可用范围内。",
			},
		})
	default:
		addCheck(EnvironmentCheck{
			ID: "memory", Title: "物理内存", Status: CheckOK,
			Detail: fmt.Sprintf("物理内存 %d MB，足够运行虚拟机。", raw.TotalMemoryMB),
			Action: "none", Blocking: false,
		})
	}

	// 6. 磁盘空间
	const minFreeGB = 20.0
	const warnFreeGB = 60.0
	freeDrive := raw.BestDataDrive
	freeGB := raw.BestDataDriveFreeGB
	if freeDrive == "" {
		freeDrive = "C:"
		freeGB = raw.SystemDriveFreeGB
	}
	switch {
	case freeGB < minFreeGB:
		addCheck(EnvironmentCheck{
			ID: "disk", Title: "磁盘空间", Status: CheckError,
			Detail:   fmt.Sprintf("可用空间最大的磁盘 %s 只剩 %.1f GB。创建虚拟机至少需要 20 GB。", freeDrive, freeGB),
			Action:   "none",
			Blocking: true,
			Impact:   "创建或克隆虚拟机会因磁盘空间不足而失败，并可能留下不完整的文件。",
			FixSteps: []string{
				"清理磁盘，或在“设置 → 默认虚拟机配置”里把存储目录改到空间更大的磁盘。",
				"删除不再使用的虚拟机时，记得勾选“同时删除虚拟机文件目录”。",
				"用下面的命令查看各磁盘占用，找出可以清理的位置。",
			},
			Commands: []FixCommand{
				{Label: "查看各磁盘可用空间", Text: "Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3' | Select-Object DeviceID, @{n='FreeGB';e={[math]::Round($_.FreeSpace/1GB,1)}}, @{n='TotalGB';e={[math]::Round($_.Size/1GB,1)}}"},
			},
		})
	case freeGB < warnFreeGB:
		addCheck(EnvironmentCheck{
			ID: "disk", Title: "磁盘空间", Status: CheckWarn,
			Detail:   fmt.Sprintf("可用空间最大的磁盘 %s 有 %.1f GB。够用，但克隆大镜像时可能紧张。", freeDrive, freeGB),
			Action:   "none",
			Blocking: false,
			Impact:   "完整克隆会临时占用与源虚拟盘等量的空间，可能中途失败。",
			FixSteps: []string{
				"优先使用差异磁盘克隆，占用空间小很多。",
				"完整克隆前确认目标磁盘至少留出源盘大小 2 倍的空间。",
			},
		})
	default:
		addCheck(EnvironmentCheck{
			ID: "disk", Title: "磁盘空间", Status: CheckOK,
			Detail: fmt.Sprintf("可用空间最大的磁盘 %s 有 %.1f GB。", freeDrive, freeGB),
			Action: "none", Blocking: false,
		})
	}

	// 7. 固件与安全启动
	switch {
	case strings.EqualFold(raw.FirmwareMode, "UEFI"):
		fwDetail := "宿主机使用 UEFI 启动。"
		if raw.SecureBootCapable {
			fwDetail += "安全启动已启用，第 2 代虚拟机可以正常使用安全启动。"
		} else {
			fwDetail += "安全启动未启用，第 2 代虚拟机仍可创建，但无法开启安全启动。"
		}
		addCheck(EnvironmentCheck{
			ID: "firmware", Title: "固件与安全启动", Status: CheckOK,
			Detail: fwDetail, Action: "none", Blocking: false,
		})
	case strings.EqualFold(raw.FirmwareMode, "Legacy"):
		addCheck(EnvironmentCheck{
			ID: "firmware", Title: "固件与安全启动", Status: CheckWarn,
			Detail:   "宿主机使用传统 BIOS（Legacy）启动。",
			Action:   "none",
			Blocking: false,
			Impact:   "不影响第 1 代虚拟机。第 2 代虚拟机需要 UEFI 固件，部分功能（安全启动、vTPM）不可用。",
			FixSteps: []string{
				"新建虚拟机时选择“第 1 代”，兼容性最好。",
				"需要 vTPM 或安全启动（例如 Windows 11 客户机）时，宿主机需要以 UEFI 模式安装系统。",
			},
		})
	default:
		addCheck(EnvironmentCheck{
			ID: "firmware", Title: "固件与安全启动", Status: CheckUnknown,
			Detail: "无法读取固件模式。", Action: "none", Blocking: false,
			FixSteps: []string{
				"执行下面的命令查看固件类型。",
			},
			Commands: []FixCommand{
				{Label: "查看固件类型与安全启动状态", Text: "$env:firmware_type; Confirm-SecureBootUEFI"},
			},
		})
	}

	// 8. GPU 显存分配（附加能力，不阻止 Hyper-V 主功能）
	gpu := evaluateGPUSupport(raw)
	gpuStatus := CheckWarn
	if gpu.mode == "gpup" || (gpu.mode == "none" && len(raw.GPUs) == 0) {
		gpuStatus = CheckOK
	}
	gpuCheck := EnvironmentCheck{
		ID: "gpu", Title: "GPU 显存分配", Status: gpuStatus,
		Detail: gpu.description, Action: "gpu-help", Blocking: false,
	}
	if gpuStatus != CheckOK {
		gpuCheck.Impact = "虚拟机只能使用默认虚拟显示适配器，无法运行依赖 GPU 的应用（3D、视频编码、AI 推理等）。"
		gpuCheck.FixSteps = []string{
			"确认需求：如果只是普通办公或服务器用途，默认显示适配器已经够用。",
			"需要 GPU 加速时，宿主机建议使用 Windows Server 2025 + 受支持的数据中心 GPU（GPU-P）。",
			"单台虚拟机独占整卡可以用 DDA 直通（Windows Server 2016 及以上）。",
			"客户端 Windows 只支持非官方 GPU-PV，微软不提供支持，系统更新后可能失效。",
		}
		gpuCheck.Commands = []FixCommand{
			{Label: "查看本机显卡", Text: "Get-CimInstance Win32_VideoController | Select-Object Name, DriverVersion, AdapterRAM"},
			{Label: "查看可分区 GPU（Windows Server 2025）", Text: "Get-VMHostPartitionableGpu", RequiresAdmin: true},
		}
	}
	addCheck(gpuCheck)

	// 8.5 嵌套虚拟化（只在系统支持时出现，属于可选能力）
	if majorBuild(raw.BuildNumber) >= 17763 {
		addCheck(EnvironmentCheck{
			ID: "nested", Title: "嵌套虚拟化", Status: CheckOK,
			Detail:   "系统版本支持嵌套虚拟化，可以在虚拟机里再运行 Hyper-V、WSL2 或容器。",
			Action:   "none",
			Blocking: false,
			FixSteps: []string{
				"新建或编辑虚拟机时，在“高级 / 处理器”里勾选“嵌套虚拟化”。",
				"开启后应用会自动为该虚拟机的网卡启用 MAC 地址欺骗，否则内层网络的地址会被丢弃。",
				"Windows 11 客户机还需要 vTPM 与安全启动才能安装 Hyper-V 角色。",
			},
			Commands: []FixCommand{
				{Label: "为指定虚拟机开启嵌套虚拟化（示例：win11）", Text: "Set-VMProcessor -VMName 'win11' -ExposeVirtualizationExtensions $true", RequiresAdmin: true},
				{Label: "同时开启网卡 MAC 欺骗（嵌套网络的必需项）", Text: "Get-VMNetworkAdapter -VMName 'win11' | Set-VMNetworkAdapter -MacAddressSpoofing On", RequiresAdmin: true},
			},
		})
	} else {
		addCheck(EnvironmentCheck{
			ID: "nested", Title: "嵌套虚拟化", Status: CheckWarn,
			Detail:   fmt.Sprintf("当前系统 Build %s 低于 17763，不支持嵌套虚拟化。", raw.BuildNumber),
			Action:   "none",
			Blocking: false,
			Impact:   "无法在虚拟机里再运行 Hyper-V、WSL2 或 Docker 等依赖虚拟化的软件。",
			FixSteps: []string{
				"把宿主机升级到 Windows 10 1809（Build 17763）或更高版本。",
				"如果只是需要容器，可以考虑直接在宿主机上运行，或使用 WSL2。",
			},
		})
	}

	// 9. 增强会话
	enhancedSupported := raw.InstallationType != "Server Core" && raw.TermServicePresent
	switch {
	case !supportEnough(raw):
		addCheck(EnvironmentCheck{
			ID: "enhanced-session", Title: "增强会话", Status: CheckUnknown,
			Detail:   "Hyper-V 环境尚未就绪，暂时无法判断增强会话。",
			Action:   "none",
			Blocking: false,
			Impact:   "先解决前面的阻塞项，增强会话状态会在环境就绪后自动显示。",
			FixSteps: []string{
				"先处理上方标红的检查项。",
				"全部通过后回到本页面重新检查。",
			},
		})
	case !enhancedSupported:
		addCheck(EnvironmentCheck{
			ID: "enhanced-session", Title: "增强会话", Status: CheckWarn,
			Detail:   "当前系统缺少远程桌面服务（TermService）或属于 Server Core，增强会话不可用。",
			Action:   "none",
			Blocking: false,
			Impact:   "只能用基础 VMConnect：没有剪贴板共享、驱动器重定向和高分辨率。",
			FixSteps: []string{
				"Server Core 无法使用增强会话，这是系统限制。",
				"客户端系统请确认远程桌面服务未被禁用或移除。",
				"本应用的网页远程桌面不受影响，可以直接在浏览器里操作虚拟机。",
			},
			Commands: []FixCommand{
				{Label: "查看远程桌面服务状态", Text: "Get-Service TermService | Select-Object Name, Status, StartType", RequiresAdmin: true},
			},
		})
	case raw.EnhancedSessionKnown && raw.EnhancedSessionEnabled:
		addCheck(EnvironmentCheck{
			ID: "enhanced-session", Title: "增强会话", Status: CheckOK,
			Detail:   "增强会话已开启，VMConnect 可使用剪贴板、驱动器重定向和高分辨率。",
			Action:   "none",
			Blocking: false,
		})
	case raw.EnhancedSessionKnown && !raw.EnhancedSessionEnabled:
		addCheck(EnvironmentCheck{
			ID: "enhanced-session", Title: "增强会话", Status: CheckWarn,
			Detail:   "增强会话当前关闭。",
			Action:   "fix-enhanced-session",
			Blocking: false,
			Impact:   "VMConnect 只能使用基础模式，没有剪贴板和驱动器重定向。",
			FixSteps: []string{
				"点击下方的“修复增强会话”，应用会自动配置主机策略和必要的服务。",
				"配置完成后需要关闭并重新打开 VMConnect 窗口才会生效。",
				"如果仍然无效，用下面的命令手动检查策略键值。",
			},
			Commands: []FixCommand{
				{Label: "查看增强会话策略", Text: "Get-ItemProperty 'HKLM:\\SOFTWARE\\Policies\\Microsoft\\Windows NT\\Terminal Services' -ErrorAction SilentlyContinue | Select-Object fEnableRemoteFXAdvancedRemoteApp", RequiresAdmin: true},
			},
		})
	default:
		addCheck(EnvironmentCheck{
			ID: "enhanced-session", Title: "增强会话", Status: CheckWarn,
			Detail:   "无法读取增强会话状态。",
			Action:   "fix-enhanced-session",
			Blocking: false,
			Impact:   "可能只能使用基础 VMConnect 模式。",
			FixSteps: []string{
				"点击“修复增强会话”自动配置。",
				"配置后关闭并重新打开 VMConnect 验证。",
			},
		})
	}

	// 按严重程度排序：用户第一眼应该看到“需要修什么”。
	sortChecksByPriority(checks)

	// 只要存在“阻断项”未通过，就不能正常使用；非阻断项（GPU、增强会话、
	// 固件提示）不影响主功能，仅作为建议。
	ready := true
	overall := "ready"
	for _, check := range checks {
		if !check.Blocking {
			continue
		}
		if check.Status == CheckError || check.Status == CheckUnknown {
			ready = false
			if overall == "ready" {
				overall = "needs-action"
			}
		}
	}
	// 家庭版单独标记为“不支持”，前端会显示不同的引导文案。
	if !supportedEdition {
		overall = "unsupported"
		ready = false
	}
	// 兜底：即使某项检查状态被误判为通过，缺少管理员权限、虚拟化或
	// vmms 服务时也不能声称“已就绪”。
	if !raw.IsAdmin || !virtualizationReady || !raw.HyperVFunctional ||
		!raw.HyperVModuleAvailable || raw.VMServiceStatus != "Running" {
		ready = false
		if overall == "ready" {
			overall = "needs-action"
		}
	}

	status := EnvironmentStatus{
		ComputerName:                  raw.ComputerName,
		ProductName:                   raw.ProductName,
		EditionID:                     raw.EditionID,
		DisplayVersion:                raw.DisplayVersion,
		BuildNumber:                   raw.BuildNumber,
		InstallationType:              raw.InstallationType,
		CPUName:                       raw.CPUName,
		CPUCores:                      raw.CPUCores,
		LogicalProcessors:             raw.LogicalProcessors,
		TotalMemoryMB:                 raw.TotalMemoryMB,
		IsAdmin:                       raw.IsAdmin,
		SupportedEdition:              supportedEdition,
		HypervisorPresent:             raw.HypervisorPresent,
		VirtualizationFirmwareEnabled: raw.VirtualizationFirmwareEnabled,
		SLATSupported:                 raw.SLATSupported,
		HyperVFeatureState:            raw.HyperVFeatureState,
		HyperVFeatureKnown:            raw.HyperVFeatureKnown,
		HyperVFunctional:              raw.HyperVFunctional,
		HyperVModuleAvailable:         raw.HyperVModuleAvailable,
		HyperVVersion:                 raw.HyperVVersion,
		VMServiceStatus:               raw.VMServiceStatus,
		TermServiceStatus:             raw.TermServiceStatus,
		TermServicePresent:            raw.TermServicePresent,
		EnhancedSessionEnabled:        raw.EnhancedSessionEnabled,
		EnhancedSessionKnown:          raw.EnhancedSessionKnown,
		GPUs:                          raw.GPUs,
		PartitionableGPUs:             raw.PartitionableGPUs,
		GPUAssignmentMode:             gpu.mode,
		GPUAssignmentSupported:        gpu.supported,
		SystemDriveFreeGB:             raw.SystemDriveFreeGB,
		SystemDriveTotalGB:            raw.SystemDriveTotalGB,
		BestDataDrive:                 raw.BestDataDrive,
		BestDataDriveFreeGB:           raw.BestDataDriveFreeGB,
		FirmwareMode:                  raw.FirmwareMode,
		SecureBootCapable:             raw.SecureBootCapable,
		GPUDescription:                gpu.description,
		Overall:                       overall,
		Ready:                         ready,
		Checks:                        checks,
	}
	status.AIHelperPrompt = buildAIHelperPrompt(status)
	status.DiagnosticsReport = BuildDiagnosticsReport(status)
	return status
}

// checkPriority 决定检查项的展示顺序：先看要修的，再看 FYI。
func checkPriority(status string) int {
	switch status {
	case CheckError:
		return 0
	case CheckUnknown:
		return 1
	case CheckWarn:
		return 2
	default:
		return 3
	}
}

// sortChecksByPriority 把错误项排到最前面，通过的项放到最后。
// 稳定排序保证同优先级内保持填写顺序（管理员 → 版本 → 虚拟化 → 组件）。
func sortChecksByPriority(checks []EnvironmentCheck) {
	sort.SliceStable(checks, func(i, j int) bool {
		return checkPriority(checks[i].Status) < checkPriority(checks[j].Status)
	})
}

func supportEnough(raw rawEnvironment) bool {
	return raw.SupportedEdition() && raw.HyperVFunctional && raw.HyperVModuleAvailable
}

func hyperVFeatureEnabled(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "enabled", "installed":
		return true
	default:
		return false
	}
}

func (raw rawEnvironment) SupportedEdition() bool {
	return !isHomeEdition(raw.EditionID)
}

func isHomeEdition(edition string) bool {
	switch strings.ToLower(strings.TrimSpace(edition)) {
	case "core", "coresinglelanguage", "corecountryspecific",
		"home", "homesinglelanguage", "homecountryspecific",
		"starter", "startern":
		return true
	default:
		return false
	}
}

type gpuSupport struct {
	mode        string
	supported   bool
	description string
}

// evaluateGPUSupport 判断当前宿主机能否进行 GPU 显存分配。
// 官方 GPU-P 从 Windows Server 2025 开始；客户端 Win10/Win11 只有非官方
// GPU-PV，虚拟机共享整块显卡的显存，无法按虚拟机限制显存。
func evaluateGPUSupport(raw rawEnvironment) gpuSupport {
	server := strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw.InstallationType)), "server")
	build := majorBuild(raw.BuildNumber)
	hasGPU := len(raw.GPUs) > 0
	realPartition := false
	paravirtual := false
	for _, gpu := range raw.PartitionableGPUs {
		if gpu.Paravirtual {
			paravirtual = true
			continue
		}
		if len(gpu.ValidPartitionCounts) > 0 {
			realPartition = true
		}
	}

	if !hasGPU && !realPartition && !paravirtual {
		return gpuSupport{
			mode:        "none",
			description: "未检测到显示适配器。虚拟机将使用 Hyper-V 默认虚拟显示适配器；默认显示适配器没有可调节的显存设置。",
		}
	}

	displayNames := gpuDisplayNames(raw.GPUs)

	switch {
	case server && build >= 26100 && realPartition:
		detail := fmt.Sprintf("Windows Server 2025 已检测到 %d 个可分区 GPU", len(raw.PartitionableGPUs))
		if displayNames != "" {
			detail += "（" + displayNames + "）"
		}
		detail += "。GPU-P 让每台虚拟机获得一个硬件分区，显存按「显卡总显存 ÷ 分区数」分配，不能给单台虚拟机任意指定显存；目前每台虚拟机最多分配一个分区。可运行 Get-VMHostPartitionableGpu 查看 ValidPartitionCounts。"
		return gpuSupport{mode: "gpup", supported: true, description: detail}
	case server && build >= 26100:
		detail := "Windows Server 2025 支持 GPU-P，但未检测到可分区 GPU。"
		if hasGPU {
			detail += "当前显卡可能不是受支持的数据中心 GPU，或没有安装厂商的 vGPU/分区驱动。"
		}
		if !raw.IsAdmin {
			detail += "当前不是以管理员身份运行，也可能无法读取可分区 GPU 信息，请以管理员身份重新检查。"
		}
		detail += "GPU-P 需要 NVIDIA A2、A10、A16、A40、L2、L4、L40、L40S、RTX Pro 6000 Blackwell Server Edition 或 AMD Radeon PRO V710 等受支持 GPU，并安装厂商 vGPU 驱动。若只想让一台虚拟机独占整块显卡，Windows Server 的 DDA 整卡直通支持更多型号。"
		return gpuSupport{mode: "gpup-unsupported", description: detail}
	case server && build >= 20348:
		return gpuSupport{
			mode:        "gpupv",
			description: "官方 GPU-P 从 Windows Server 2025 开始。当前 Windows Server 2019/2022 可以使用 DDA 整卡直通（一台虚拟机独占一块 GPU），也可以尝试非官方 GPU-PV（取决于显卡驱动）；如果需要多台虚拟机共享一块 GPU 并按分区限制显存，请把宿主机升级到 Windows Server 2025。",
		}
	case server:
		return gpuSupport{
			mode:        "gpupv",
			description: "当前服务器版本不支持官方 GPU-P；可以使用 DDA 整卡直通（Windows Server 2016 及以上）。如果需要 GPU 分区和显存分配，请使用 Windows Server 2025。",
		}
	case build >= 17763:
		return gpuSupport{
			mode:        "gpupv",
			description: "当前是客户端 Windows（Win10/Win11）。客户端 Hyper-V 没有官方的 GPU-P 显存分配；如果显卡驱动支持 GPU-PV，可以用非官方方式把整块显卡共享给虚拟机，但虚拟机看到的是动态共享的显存，无法限制或预留，而且需要手动把宿主机显卡驱动复制到虚拟机，微软不支持，系统和驱动更新后可能失效。如果需要可管理的分区显存，建议宿主机改用 Windows Server 2025 加受支持的数据中心 GPU。",
		}
	default:
		return gpuSupport{
			mode:        "none",
			description: "当前 Windows 版本过旧，不支持 GPU-PV（需要 Windows 10 1809 或更高版本）。请升级系统，或使用 Windows Server 2025 作为宿主机。",
		}
	}
}

func majorBuild(value string) int {
	value = strings.TrimSpace(value)
	if idx := strings.IndexByte(value, '.'); idx >= 0 {
		value = value[:idx]
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return number
}

func gpuDisplayNames(gpus []GPUDevice) string {
	names := make([]string, 0, len(gpus))
	for _, gpu := range gpus {
		name := strings.TrimSpace(gpu.Name)
		if name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, "、")
}

func buildAIHelperPrompt(status EnvironmentStatus) string {
	var b strings.Builder
	b.WriteString("我在 Windows 上准备使用 Hyper-V 运行虚拟机，但环境检查没有完全通过。请根据下面的设备信息和检查结果，给我一份一步一步的排查和配置教程。\n\n")

	b.WriteString("【要求】\n")
	b.WriteString("1. 先按下面的“未通过项”判断最可能的阻塞原因，按优先级排列。\n")
	b.WriteString("2. 每一步请说明：具体操作、是否需要重启、如何验证成功。\n")
	b.WriteString("3. 涉及命令时给出完整可复制的 PowerShell（区分是否需要管理员）。\n")
	b.WriteString("4. 如果某项在当前 Windows 版本上无法解决，请明确说明并给出替代方案。\n\n")

	fmt.Fprintf(&b, "【设备信息】\n")
	fmt.Fprintf(&b, "- 计算机名：%s\n", status.ComputerName)
	fmt.Fprintf(&b, "- 系统：%s（%s，版本 %s，Build %s）\n", status.ProductName, status.EditionID, status.DisplayVersion, status.BuildNumber)
	fmt.Fprintf(&b, "- 系统安装类型：%s\n", status.InstallationType)
	fmt.Fprintf(&b, "- CPU：%s（%d 核 / %d 线程）\n", status.CPUName, status.CPUCores, status.LogicalProcessors)
	fmt.Fprintf(&b, "- 物理内存：%d MB\n", status.TotalMemoryMB)
	fmt.Fprintf(&b, "- 固件模式：%s（安全启动可用：%v）\n", status.FirmwareMode, status.SecureBootCapable)
	if status.BestDataDrive != "" {
		fmt.Fprintf(&b, "- 可用空间最大的磁盘：%s（%.1f GB）\n", status.BestDataDrive, status.BestDataDriveFreeGB)
	}
	fmt.Fprintf(&b, "- 系统盘可用空间：%.1f GB / 共 %.1f GB\n", status.SystemDriveFreeGB, status.SystemDriveTotalGB)
	fmt.Fprintf(&b, "- 当前进程是否管理员：%v\n\n", status.IsAdmin)

	b.WriteString("【虚拟化与组件状态】\n")
	fmt.Fprintf(&b, "- BIOS/UEFI 硬件虚拟化：%v\n", status.VirtualizationFirmwareEnabled)
	fmt.Fprintf(&b, "- SLAT（二级地址转换）：%v\n", status.SLATSupported)
	fmt.Fprintf(&b, "- Hypervisor 已运行：%v\n", status.HypervisorPresent)
	fmt.Fprintf(&b, "- Hyper-V 功能状态：%s（可读取：%v）\n", status.HyperVFeatureState, status.HyperVFeatureKnown)
	fmt.Fprintf(&b, "- Hyper-V 可用（Get-VMHost）：%v\n", status.HyperVFunctional)
	fmt.Fprintf(&b, "- Hyper-V PowerShell 模块：%v（%s）\n", status.HyperVModuleAvailable, status.HyperVVersion)
	fmt.Fprintf(&b, "- vmms 服务：%s\n", status.VMServiceStatus)
	fmt.Fprintf(&b, "- TermService（增强会话依赖）：%s\n", status.TermServiceStatus)

	if len(status.GPUs) > 0 {
		var names []string
		for _, gpu := range status.GPUs {
			if strings.TrimSpace(gpu.Name) != "" {
				names = append(names, gpu.Name)
			}
		}
		fmt.Fprintf(&b, "- 显示适配器：%s\n", strings.Join(names, "、"))
	} else {
		b.WriteString("- 显示适配器：未检测到\n")
	}
	fmt.Fprintf(&b, "- 可分区 GPU 数量：%d\n", len(status.PartitionableGPUs))
	fmt.Fprintf(&b, "- GPU 分配模式：%s（官方支持：%v）\n\n", status.GPUAssignmentMode, status.GPUAssignmentSupported)

	b.WriteString("【未通过项（按优先级）】\n")
	failed := 0
	for _, check := range status.Checks {
		if check.Status == CheckOK {
			continue
		}
		failed++
		blocking := "非阻塞"
		if check.Blocking {
			blocking = "阻塞"
		}
		fmt.Fprintf(&b, "\n%d. [%s / %s] %s\n", failed, strings.ToUpper(check.Status), blocking, check.Title)
		fmt.Fprintf(&b, "   现状：%s\n", check.Detail)
		if check.Impact != "" {
			fmt.Fprintf(&b, "   影响：%s\n", check.Impact)
		}
		if len(check.FixSteps) > 0 {
			b.WriteString("   已建议的步骤：\n")
			for i, step := range check.FixSteps {
				fmt.Fprintf(&b, "     %d) %s\n", i+1, step)
			}
		}
		if len(check.Commands) > 0 {
			b.WriteString("   可用命令：\n")
			for _, cmd := range check.Commands {
				admin := ""
				if cmd.RequiresAdmin {
					admin = "（管理员）"
				}
				fmt.Fprintf(&b, "     - %s%s：`%s`\n", cmd.Label, admin, cmd.Text)
			}
		}
	}
	if failed == 0 {
		b.WriteString("（全部通过）\n")
	}

	b.WriteString("\n【已通过项】\n")
	for _, check := range status.Checks {
		if check.Status != CheckOK {
			continue
		}
		fmt.Fprintf(&b, "- %s\n", check.Title)
	}

	b.WriteString("\n【我的目标】\n在这台电脑上创建并运行 Hyper-V 虚拟机，需要时使用 VMConnect 增强会话，也希望通过浏览器远程管理。\n")
	b.WriteString("请先解决阻塞项，再处理非阻塞项；如果宿主机硬件或系统版本确实不满足，请直接说明并给出最可行的替代方案（例如换用支持 Hyper-V 的版本，或改用其他虚拟化方案）。")
	return b.String()
}

// BuildDiagnosticsReport 生成一份可直接粘贴给技术支持或 AI 的纯文本诊断报告。
// 与 AIHelperPrompt 不同，它更偏向客观事实罗列，便于人工比对。
func BuildDiagnosticsReport(status EnvironmentStatus) string {
	var b strings.Builder
	b.WriteString("Hyper-V 环境诊断报告\n")
	b.WriteString(strings.Repeat("=", 46) + "\n\n")

	fmt.Fprintf(&b, "主机：%s\n", status.ComputerName)
	fmt.Fprintf(&b, "系统：%s\n", status.ProductName)
	fmt.Fprintf(&b, "版本：%s（%s）Build %s\n", status.DisplayVersion, status.EditionID, status.BuildNumber)
	fmt.Fprintf(&b, "安装类型：%s\n", status.InstallationType)
	fmt.Fprintf(&b, "CPU：%s（%d 核 / %d 线程）\n", status.CPUName, status.CPUCores, status.LogicalProcessors)
	fmt.Fprintf(&b, "内存：%d MB\n", status.TotalMemoryMB)
	fmt.Fprintf(&b, "固件：%s（安全启动可用：%v）\n", status.FirmwareMode, status.SecureBootCapable)
	fmt.Fprintf(&b, "磁盘：%s 可用 %.1f GB；系统盘 %.1f / %.1f GB\n\n",
		status.BestDataDrive, status.BestDataDriveFreeGB, status.SystemDriveFreeGB, status.SystemDriveTotalGB)

	fmt.Fprintf(&b, "管理员权限：%v\n", status.IsAdmin)
	fmt.Fprintf(&b, "固件虚拟化：%v\n", status.VirtualizationFirmwareEnabled)
	fmt.Fprintf(&b, "SLAT：%v\n", status.SLATSupported)
	fmt.Fprintf(&b, "Hypervisor 运行中：%v\n", status.HypervisorPresent)
	fmt.Fprintf(&b, "Hyper-V 功能：%s（可读取：%v）\n", status.HyperVFeatureState, status.HyperVFeatureKnown)
	fmt.Fprintf(&b, "Get-VMHost 可用：%v\n", status.HyperVFunctional)
	fmt.Fprintf(&b, "PowerShell 模块：%v（%s）\n", status.HyperVModuleAvailable, status.HyperVVersion)
	fmt.Fprintf(&b, "vmms：%s\n", status.VMServiceStatus)
	fmt.Fprintf(&b, "TermService：%s\n", status.TermServiceStatus)
	fmt.Fprintf(&b, "增强会话：%v（可读取：%v）\n\n", status.EnhancedSessionEnabled, status.EnhancedSessionKnown)

	fmt.Fprintf(&b, "总体结论：%s（ready=%v）\n\n", status.Overall, status.Ready)
	b.WriteString("检查明细：\n")
	for _, check := range status.Checks {
		flag := "非阻塞"
		if check.Blocking {
			flag = "阻塞"
		}
		fmt.Fprintf(&b, "  [%s][%s] %s：%s\n", strings.ToUpper(check.Status), flag, check.Title, check.Detail)
	}
	b.WriteString("\n（此报告不含任何账号或密码信息）\n")
	return b.String()
}
