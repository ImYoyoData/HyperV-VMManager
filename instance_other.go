//go:build !windows

package main

// 非 Windows 开发环境不做单实例限制。
func acquireSingleInstance() bool { return true }

func notifyAlreadyRunning() {}
