package hyperv

import (
	"context"
	"fmt"
	"strings"
)

// HyperVFeatureState 返回 Hyper-V 功能状态：enabled | disabled | unsupported | unknown。
//
// 客户端用 Get-WindowsOptionalFeature，服务器用 Get-WindowsFeature，
// 两条路径都可能因权限或精简系统失败，失败时返回 unknown 而不是报错。
func (c *Client) HyperVFeatureState(ctx context.Context) (string, error) {
	const script = `
$state = 'unknown'
try {
  $feature = Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -ErrorAction Stop
  $state = if ("$($feature.State)" -eq 'Enabled') { 'enabled' } else { 'disabled' }
} catch {
  try {
    $role = Get-WindowsFeature -Name Hyper-V -ErrorAction Stop
    $state = if ([bool]$role.InstallState -or [bool]$role.Installed) { 'enabled' } else { 'disabled' }
  } catch {
    # 家庭版没有这个功能项，直接视为不支持。
    $reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction SilentlyContinue
    $edition = "$($reg.EditionID)"
    if ($edition -match 'Core|Home|Starter') { $state = 'unsupported' }
  }
}
Write-HvResult $state
`
	var state string
	if err := c.run(ctx, script, nil, &state); err != nil {
		return "unknown", err
	}
	return strings.ToLower(strings.TrimSpace(state)), nil
}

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

	script := fmt.Sprintf(`
$isServer = $false
try {
  $reg = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -ErrorAction Stop
  $isServer = "$($reg.InstallationType)" -like 'Server*'
} catch { }

$alreadyInstalled = $false
if ($isServer) {
  $role = Get-WindowsFeature -Name Hyper-V -ErrorAction SilentlyContinue
  $alreadyInstalled = [bool]$role.Installed
  if (-not $alreadyInstalled) {
    $result = Install-WindowsFeature -Name Hyper-V -IncludeManagementTools %s -ErrorAction Stop
    $needsReboot = [bool]$result.RestartNeeded
  } else {
    $needsReboot = $false
  }
} else {
  $feature = Get-WindowsOptionalFeature -Online -FeatureName Microsoft-Hyper-V-All -ErrorAction SilentlyContinue
  $alreadyInstalled = ($feature -and "$($feature.State)" -eq 'Enabled')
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
})
`, restartFlag, restartFlag)

	var raw struct {
		AlreadyInstalled bool `json:"alreadyInstalled"`
		NeedsReboot      bool `json:"needsReboot"`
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
	if raw.NeedsReboot {
		return &HyperVInstallResult{
			Ok:          true,
			NeedsReboot: true,
			Message:     "Hyper-V 组件已安装，需要重启电脑才能生效。请手动重启后重新检查环境。",
		}, nil
	}
	return &HyperVInstallResult{
		Ok:      true,
		Message: "Hyper-V 组件已安装完成。请重新检查环境。",
	}, nil
}

// HyperVInstallResult 与 service 层的结构保持一致，避免跨包转换。
type HyperVInstallResult struct {
	Ok          bool   `json:"ok"`
	NeedsReboot bool   `json:"needsReboot"`
	Message     string `json:"message"`
	Restarted   bool   `json:"restarted,omitempty"`
}
