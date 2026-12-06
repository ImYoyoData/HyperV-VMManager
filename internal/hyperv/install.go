package hyperv

import (
	"context"
	"fmt"
	"strings"
)

// featureStateScript 读取 Hyper-V 功能状态。
const featureStateScript = `
$state = 'unknown'
try {
  $feature = Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -ErrorAction Stop
  $state = if ("$($feature.State)" -eq 'Enabled') { 'enabled' } else { 'disabled' }
} catch {
  try {
    $role = Get-WindowsFeature -Name Hyper-V -ErrorAction Stop
    $state = if ([bool]$role.InstallState -or [bool]$role.Installed) { 'enabled' } else { 'disabled' }
  } catch {
    # DISM 接口同样要求管理员权限；WMI 查询普通用户也能读。
    try {
      $opt = Get-CimInstance -ClassName Win32_OptionalFeature -ErrorAction Stop |
        Where-Object { $_.Name -eq 'Microsoft-Hyper-V-All' } | Select-Object -First 1
      if ($opt) {
        $state = if ([int]$opt.InstallState -eq 1) { 'enabled' } else { 'disabled' }
      } else {
        $reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction SilentlyContinue
        if ("$($reg.EditionID)" -match 'Core|Home|Starter') { $state = 'unsupported' }
      }
    } catch {
      # 家庭版没有这个功能项，直接视为不支持。
      $reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction SilentlyContinue
      $edition = "$($reg.EditionID)"
      if ($edition -match 'Core|Home|Starter') { $state = 'unsupported' }
    }
  }
}
Write-HvResult $state
`

// HyperVFeatureState 返回 Hyper-V 功能状态：enabled | disabled | unsupported | unknown。
//
// 客户端用 Get-WindowsOptionalFeature，服务器用 Get-WindowsFeature，
// 两条路径都可能因权限或精简系统失败，失败时回退到免管理员的
// Win32_OptionalFeature（WMI），最后才返回 unknown。
func (c *Client) HyperVFeatureState(ctx context.Context) (string, error) {
	var state string
	if err := c.run(ctx, featureStateScript, nil, &state); err != nil {
		return "unknown", err
	}
	return strings.ToLower(strings.TrimSpace(state)), nil
}

// enableHyperVScript 启用 Hyper-V 组件，%s 处填入重启开关。
//
// 关键点：功能项标记为"已启用"不等于"可用"。安装被中断、被清理工具
// 处理过，或只在其它功能里启用了虚拟化平台时，功能项仍可能是 Enabled，
// 但 vmms 服务没有注册、Hyper-V 模块也不存在。这种残缺状态下再执行一次
// 启用命令可以补齐组件，所以要把它计入"需要安装"，不能直接返回"无需安装"。
const enableHyperVScript = `
$isServer = $false
try {
  $reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction Stop
  $isServer = "$($reg.InstallationType)" -like 'Server*'
} catch { }

$serviceOk = $false
try {
  $null = Get-Service -Name vmms -ErrorAction Stop
  $serviceOk = $true
} catch { }
$moduleOk = [bool](Get-Module -ListAvailable Hyper-V -ErrorAction SilentlyContinue)

$alreadyInstalled = $false
if ($isServer) {
  $role = Get-WindowsFeature -Name Hyper-V -ErrorAction SilentlyContinue
  $alreadyInstalled = [bool]$role.Installed -and $serviceOk -and $moduleOk
  if (-not $alreadyInstalled) {
    $result = Install-WindowsFeature -Name Hyper-V -IncludeManagementTools %s -ErrorAction Stop
    $needsReboot = [bool]$result.RestartNeeded
  } else {
    $needsReboot = $false
  }
} else {
  $feature = Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -ErrorAction SilentlyContinue
  $featureEnabled = ($feature -and "$($feature.State)" -eq 'Enabled')
  $alreadyInstalled = $featureEnabled -and $serviceOk -and $moduleOk
  if (-not $alreadyInstalled) {
    $result = Enable-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -All %s -ErrorAction Stop
    $needsReboot = [bool]$result.RestartNeeded
  } else {
    $needsReboot = $false
  }
}
Write-HvResult ([ordered]@{
  alreadyInstalled = $alreadyInstalled
  needsReboot = $needsReboot
  serviceMissing = (-not $serviceOk)
  moduleMissing = (-not $moduleOk)
})
`

// EnableHyperV 启用 Hyper-V 组件。
//
// 只调用 Enable-WindowsOptionalFeature / Install-WindowsFeature，
// 不自动重启系统：重启由用户决定，命令返回后前端会提示手动重启。
// restart=true 时使用 -Restart 立即重启，调用方必须已经取得明确确认。
func (c *Client) EnableHyperV(ctx context.Context, restart bool) (*HyperVInstallResult, error) {
	// 服务器版走 Install-WindowsFeature，客户端走 Enable-WindowsOptionalFeature。
	// 两者都不带 -NoRestart 时会自动重启，这里显式控制。
	restartFlag := ""
	if !restart {
		restartFlag = "-NoRestart"
	}

	script := fmt.Sprintf(enableHyperVScript, restartFlag, restartFlag)

	var raw struct {
		AlreadyInstalled bool `json:"alreadyInstalled"`
		NeedsReboot      bool `json:"needsReboot"`
		ServiceMissing   bool `json:"serviceMissing"`
		ModuleMissing    bool `json:"moduleMissing"`
	}
	if err := c.run(ctx, script, nil, &raw); err != nil {
		return nil, err
	}

	if raw.AlreadyInstalled {
		return &HyperVInstallResult{
			Ok:      true,
			Message: "Hyper-V 组件已经启用，无需重复安装。",
		}, nil
	}
	if restart {
		return &HyperVInstallResult{
			Ok:          true,
			NeedsReboot: true,
			Restarted:   true,
			Message:     "Hyper-V 组件已安装，系统正在重启。重启完成后请重新检查环境。",
		}, nil
	}
	// 补齐残缺安装时说明修了什么，否则用户不知道这次和上次的区别。
	repaired := ""
	if raw.ServiceMissing {
		repaired = "已重新注册 Hyper-V 服务组件。"
	} else if raw.ModuleMissing {
		repaired = "已补齐 Hyper-V 管理工具。"
	}
	if raw.NeedsReboot {
		return &HyperVInstallResult{
			Ok:          true,
			NeedsReboot: true,
			Message:     repaired + "需要重启电脑才能生效。请手动重启后重新检查环境。",
		}, nil
	}
	return &HyperVInstallResult{
		Ok:      true,
		Message: repaired + "Hyper-V 组件已安装完成。请重新检查环境。",
	}, nil
}

// HyperVInstallResult 与 service 层的结构保持一致，避免跨包转换。
type HyperVInstallResult struct {
	Ok          bool   `json:"ok"`
	NeedsReboot bool   `json:"needsReboot"`
	Message     string `json:"message"`
	Restarted   bool   `json:"restarted,omitempty"`
}
