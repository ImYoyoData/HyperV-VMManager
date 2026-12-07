//go:build windows

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"hypervvmmanager/internal/hyperv"
)

const bootTaskName = "HyperV-VMManager-Boot"

// applyBootStart 创建或删除“开机启动（无需登录）”计划任务。
// 任务以 SYSTEM 身份在开机时运行当前程序的 -headless 模式，
// 并使用当前用户的数据目录，因此端口映射、穿透配置和网页密码都一致。
func (s *HyperVService) applyBootStart(enabled bool) error {
	s.bootTaskMu.Lock()
	defer s.bootTaskMu.Unlock()
	return s.applyBootStartLocked(enabled)
}

func (s *HyperVService) applyBootStartLocked(enabled bool) error {
	if !hyperv.IsAdmin() {
		return fmt.Errorf("创建开机计划任务需要管理员权限，请以管理员身份运行程序")
	}
	if !enabled {
		script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$name = %s
$task = Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue
if ($task) {
  Unregister-ScheduledTask -TaskName $name -Confirm:$false -ErrorAction Stop
}
`, psQuote(bootTaskName))
		return runHiddenPowerShell(script)
	}

	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法获取当前程序路径: %w", err)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return fmt.Errorf("无法解析当前程序路径: %w", err)
	}
	if strings.Contains(strings.ToLower(executable), `\go-build\`) {
		return fmt.Errorf("当前是 go run 的临时程序，无法注册开机启动；请先使用编译后的 exe")
	}
	if _, err := os.Stat(executable); err != nil {
		return fmt.Errorf("当前程序路径不可用: %w", err)
	}

	dataDir := s.settings.DataDir()
	arguments := fmt.Sprintf(`-headless -no-elevate -data-dir "%s"`, dataDir)
	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$name = %s
$action = New-ScheduledTaskAction -Execute %s -Argument %s -WorkingDirectory %s
$trigger = New-ScheduledTaskTrigger -AtStartup
$taskSettings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
$principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Settings $taskSettings -Principal $principal -Description 'Hyper-V 虚拟机管理助手开机后台服务' -Force | Out-Null
`, psQuote(bootTaskName), psQuote(executable), psQuote(arguments), psQuote(filepath.Dir(executable)))
	return runHiddenPowerShell(script)
}

// applyBootStartIfNeeded 检查计划任务是否存在、是否指向当前程序；
// 程序升级到新目录后，桌面端启动时会自动把任务更新到新路径。
func (s *HyperVService) applyBootStartIfNeeded() error {
	s.bootTaskMu.Lock()
	defer s.bootTaskMu.Unlock()
	if s.headless || !s.settings.Get().BootStart {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法获取当前程序路径: %w", err)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return fmt.Errorf("无法解析当前程序路径: %w", err)
	}
	script := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
$task = Get-ScheduledTask -TaskName %s
if ($task) { ($task.Actions | Select-Object -First 1).Execute }
`, psQuote(bootTaskName))
	output, err := runHiddenPowerShellOutput(script)
	if err != nil {
		// 查询失败时不要贸然重建任务，避免影响正在运行的后台服务。
		return nil
	}
	current := strings.TrimSpace(output)
	if strings.EqualFold(filepath.Clean(current), filepath.Clean(executable)) {
		return nil
	}
	return s.applyBootStartLocked(true)
}

func runHiddenPowerShell(script string) error {
	_, err := runHiddenPowerShellOutput(script)
	return err
}

func runHiddenPowerShellOutput(script string) (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("计划任务操作失败: %s", message)
	}
	return string(output), nil
}

// psQuote 把字符串包成 PowerShell 单引号字符串，单引号本身翻倍转义。
func psQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
