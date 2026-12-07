//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

var singleInstanceMutex windows.Handle

const singleInstanceName = `Global\HyperV-VMManager-SingleInstance`

// acquireSingleInstance 创建全局命名互斥量，确保同一时间只运行一个实例。
// 开机后台服务（SYSTEM）和登录后的桌面程序会命中同一个互斥量。
func acquireSingleInstance() bool {
	name, err := windows.UTF16PtrFromString(singleInstanceName)
	if err != nil {
		return true
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if handle == 0 {
		// 无法创建互斥量时不阻止启动，保证极端环境下仍可使用。
		return true
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(handle)
		return false
	}
	singleInstanceMutex = handle
	return true
}

// notifyAlreadyRunning 提示用户已有实例在运行。
func notifyAlreadyRunning() {
	title, _ := windows.UTF16PtrFromString("Hyper-V 虚拟机管理助手")
	text, _ := windows.UTF16PtrFromString(
		"程序已经在运行。\n\n" +
			"如果开启了“开机启动（无需登录）”，后台网页服务已经在运行，请直接打开网页控制台。\n" +
			"否则请从系统托盘打开主窗口。",
	)
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}
