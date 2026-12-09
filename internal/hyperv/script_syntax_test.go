package hyperv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestEmbeddedScriptsParse 用 PowerShell 解析器检查内嵌脚本的语法，
// 避免修改脚本后只有运行时才暴露语法错误。
func TestEmbeddedScriptsParse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅 Windows 需要检查 PowerShell 语法")
	}
	scripts := map[string]string{
		"create-disk":     buildScript(createDiskScript, true),
		"create-vm":       buildScript(createVMScript, true),
		"clone-export":    buildScript(cloneExportScript, true),
		"clone-diff":      buildScript(cloneDifferencingScript, true),
		"clone-import":    buildScript(cloneImportScript, true),
		"replace-disks":   buildScript(replaceDisksScript, true),
		"force-off":       buildScript(forceOffScript, true),
		"vm-thumbnail":    buildScript(vmThumbnailScript, true),
		"edit":            buildScript(editVMScript, true),
		"environment":     buildScript(environmentScript, true),
		"nat-list":        buildScript(natScriptHelpers+portProxyFunctions+listNATScript, true),
		"nat-create":      buildScript(natScriptHelpers+createNATScript, true),
		"nat-remove":      buildScript(natScriptHelpers+removeNATScript, true),
		"nat-add":         buildScript(natScriptHelpers+addNATMappingScript, true),
		"nat-del":         buildScript(natScriptHelpers+removeNATMappingScript, true),
		"portproxy-list":  buildScript(portProxyFunctions+listPortProxyScript, true),
		"portproxy-set":   buildScript(portProxyFunctions+applyPortProxyScript, true),
		"switch-list":     buildScript(listSwitchesScript, true),
		"host-metrics":    buildScript(hostMetricScript, true),
		"vm-metrics":      buildScript(metricsScript, true),
		"checkpoint-list": buildScript(listCheckpointsScript, true),
		"checkpoint-act":  buildScript(checkpointActionScript, true),
		"guest-dhcp":      buildScript(configureGuestDHCPScript, true),
		// 启用 Hyper-V 与读取功能状态：这两段脚本之前没有语法覆盖，
		// 加上 -NoRestart 分支一起检查，避免只在真实调用时才报错。
		"feature-state":         buildScript(featureStateScript, true),
		"enable-hyperv":         buildScript(fmt.Sprintf(enableHyperVScript, "-NoRestart", "-NoRestart"), true),
		"enable-hyperv-restart": buildScript(fmt.Sprintf(enableHyperVScript, "", ""), true),
	}
	for name, script := range scripts {
		name, script := name, script
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name+".ps1")
			if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
				t.Fatalf("写入脚本失败: %v", err)
			}
			command := `$null = [ScriptBlock]::Create((Get-Content -Raw -LiteralPath '` + path + `'))`
			cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("PowerShell 语法错误: %v\n%s", err, out)
			}
		})
	}
}
