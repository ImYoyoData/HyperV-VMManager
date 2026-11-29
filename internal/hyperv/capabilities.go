package hyperv

import (
	"context"
	"fmt"
	"strings"
)

// HostCapabilities 描述当前宿主机支持的 Hyper-V 高级能力。
// 前端只展示值为 true 的选项，避免用户填完配置后才发现不支持。
type HostCapabilities struct {
	ComputerName       string `json:"computerName"`
	BuildNumber        int    `json:"buildNumber"`
	InstallationType   string `json:"installationType"`
	HyperVVersion      string `json:"hyperVVersion"`
	IsAdmin            bool   `json:"isAdmin"`
	HyperVAvailable    bool   `json:"hyperVAvailable"`
	VMServiceStatus    string `json:"vmServiceStatus"`
	NestedVirtualization bool `json:"nestedVirtualization"`
	TPM                bool   `json:"tpm"`
	SecureBoot         bool   `json:"secureBoot"`
	SecureBootTemplates []string `json:"secureBootTemplates"`
	VMQ                bool   `json:"vmq"`
	SRIOV              bool   `json:"sriov"`
	IPsecOffload       bool   `json:"ipsecOffload"`
	DynamicMemory      bool   `json:"dynamicMemory"`
	ProcessorMigration bool   `json:"processorMigration"`
	HWThreadsPerCore   bool   `json:"hwThreadsPerCore"`
	EncryptTraffic     bool   `json:"encryptTraffic"`
	VBS                bool   `json:"vbs"`
	GPUPartition       bool   `json:"gpuPartition"`
	Notes              []string `json:"notes,omitempty"`
}

type rawCapabilities struct {
	ComputerName     string `json:"computerName"`
	BuildNumber      int    `json:"buildNumber"`
	InstallationType string `json:"installationType"`
	HyperVVersion    string `json:"hyperVVersion"`
	IsAdmin          bool   `json:"isAdmin"`
	ModuleAvailable  bool   `json:"moduleAvailable"`
	VMServiceStatus  string `json:"vmmsStatus"`
	VMQ              bool   `json:"vmq"`
	SRIOV            bool   `json:"sriov"`
	GPUPartition     bool   `json:"gpuPartition"`
}

const capabilitiesScript = `
$reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction Stop
$build = 0
[void][int]::TryParse("$($reg.CurrentBuild)", [ref]$build)
$installationType = "$($reg.InstallationType)"
$module = Get-Module -ListAvailable Hyper-V | Sort-Object Version -Descending | Select-Object -First 1
$vmms = Get-CimInstance Win32_Service -Filter "Name='vmms'" -ErrorAction SilentlyContinue | Select-Object -First 1
$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)

$vmq = $false
try {
  $vmq = @(Get-NetAdapterVmq -ErrorAction Stop | Where-Object { $_.Enabled }).Count -gt 0
} catch { }

$sriov = $false
try {
  $sriov = @(Get-NetAdapterSriov -ErrorAction Stop | Where-Object { $_.SriovSupport -eq 'Supported' -or $_.SriovSupport -eq 'SupportedByDefault' }).Count -gt 0
} catch { }

$gpuPartition = $false
try {
  $gpuPartition = @(Get-VMHostPartitionableGpu -ErrorAction Stop -WarningAction SilentlyContinue).Count -gt 0
} catch {
  try {
    $gpuPartition = @(Get-VMPartitionableGpu -ErrorAction Stop -WarningAction SilentlyContinue).Count -gt 0
  } catch { }
}

Write-HvResult ([ordered]@{
  computerName = "$env:COMPUTERNAME"
  buildNumber = [int]$build
  installationType = $installationType
  hyperVVersion = if ($module) { "$($module.Version)" } else { "" }
  isAdmin = $isAdmin
  moduleAvailable = ($null -ne $module)
  vmmsStatus = if ($vmms) { "$($vmms.State)" } else { "Absent" }
  vmq = $vmq
  sriov = $sriov
  gpuPartition = $gpuPartition
})
`

// Capabilities 读取宿主机能力。只读取轻量信息，不启动虚拟机。
func (c *Client) Capabilities(ctx context.Context) (*HostCapabilities, error) {
	var raw rawCapabilities
	if err := c.run(ctx, capabilitiesScript, nil, &raw); err != nil {
		return nil, err
	}
	return evaluateCapabilities(raw), nil
}

func evaluateCapabilities(raw rawCapabilities) *HostCapabilities {
	server := strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw.InstallationType)), "server")
	build := raw.BuildNumber
	caps := &HostCapabilities{
		ComputerName:       raw.ComputerName,
		BuildNumber:        build,
		InstallationType:   raw.InstallationType,
		HyperVVersion:      raw.HyperVVersion,
		IsAdmin:            raw.IsAdmin,
		HyperVAvailable:    raw.ModuleAvailable && raw.VMServiceStatus == "Running",
		VMServiceStatus:    raw.VMServiceStatus,
		VMQ:                raw.VMQ,
		SRIOV:              raw.SRIOV,
		GPUPartition:       raw.GPUPartition,
		DynamicMemory:      true,
		ProcessorMigration: build >= 14393,
		EncryptTraffic:     build >= 14393,
		NestedVirtualization: build >= 17763,
		HWThreadsPerCore:   build >= 17763,
		VBS:                build >= 17763,
		TPM:                build >= 14393,
		SecureBoot:         build >= 14393,
		IPsecOffload:       server && build >= 14393,
	}
	// 安全启动模板：标准客户端模板在 Windows 10 1607+ 都有；
	// OpenSourceShieldedVM 仅服务器版且较新的系统提供。
	templates := []string{"MicrosoftWindows", "MicrosoftUEFICertificateAuthority"}
	if server && build >= 17763 {
		templates = append(templates, "OpenSourceShieldedVM")
	}
	caps.SecureBootTemplates = templates

	if build > 0 && build < 14393 {
		caps.Notes = append(caps.Notes, "当前系统版本较早，部分高级配置（TPM、安全启动、加密）不可用。")
	}
	if !raw.ModuleAvailable || raw.VMServiceStatus != "Running" {
		caps.Notes = append(caps.Notes, "Hyper-V 模块或 vmms 服务不可用，部分能力无法确认。")
	}
	if !raw.IsAdmin {
		caps.Notes = append(caps.Notes, "当前进程不是管理员，部分能力检测可能不完整。")
	}
	return caps
}

// CapabilitySummary 返回一行便于日志排查的能力摘要。
func (c *HostCapabilities) CapabilitySummary() string {
	if c == nil {
		return "未检测"
	}
	return fmt.Sprintf("build=%d nested=%v tpm=%v secureBoot=%v vmq=%v sriov=%v ipsec=%v",
		c.BuildNumber, c.NestedVirtualization, c.TPM, c.SecureBoot, c.VMQ, c.SRIOV, c.IPsecOffload)
}
