//go:build windows

package hyperv

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// shellExecuteRelaunch 调用 ShellExecuteW 以管理员身份重新启动当前进程。
var (
	shell32             = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW   = shell32.NewProc("ShellExecuteW")
	procGetModuleHandle = syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

// RelaunchElevated 以管理员身份重新启动当前程序。
//
// 返回 launched=true 表示已经拉起提权进程，调用方应当立即退出，
// 避免两个实例同时监听同一端口。
// 用户拒绝 UAC 时返回 launched=false 与可读原因，调用方可以继续以
// 普通权限运行（只读浏览仍可用）。
//
// 为什么需要它：web 服务端构建（-tags server）不带管理员清单，
// 双击或服务化启动后是普通权限，所有 Hyper-V 操作都会失败。
func RelaunchElevated(args []string) (bool, error) {
	executable, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("无法获取程序路径: %w", err)
	}

	operation, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return false, err
	}
	file, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return false, err
	}
	// 参数逐个加引号，避免路径含空格时被拆开。
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		if strings.ContainsAny(arg, " \t") && !strings.HasPrefix(arg, `"`) {
			quoted = append(quoted, `"`+arg+`"`)
			continue
		}
		quoted = append(quoted, arg)
	}
	var params *uint16
	if len(quoted) > 0 {
		params, err = syscall.UTF16PtrFromString(strings.Join(quoted, " "))
		if err != nil {
			return false, err
		}
	}

	result, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(operation)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		0,
		1, // SW_SHOWNORMAL
	)
	// ShellExecuteW 返回值 <= 32 表示失败；最常见的 5 是用户取消 UAC。
	if result <= 32 {
		if result == 5 {
			return false, fmt.Errorf("用户取消了管理员权限请求，已按普通权限启动；Hyper-V 操作可能失败")
		}
		if callErr != nil {
			return false, fmt.Errorf("提权启动失败: %v", callErr)
		}
		return false, fmt.Errorf("提权启动失败（ShellExecute 返回 %d）", result)
	}
	return true, nil
}
