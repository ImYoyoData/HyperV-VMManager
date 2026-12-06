//go:build !windows

package hyperv

import "fmt"

// RelaunchElevated 在非 Windows 平台不可用。
func RelaunchElevated(args []string) (bool, error) {
	return false, fmt.Errorf("当前平台不支持自动提权")
}
