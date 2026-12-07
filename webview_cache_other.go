//go:build !windows

package main

// webviewDataPath 在非 Windows 平台上由 Wails 自行决定，返回空表示使用默认值。
func webviewDataPath() string { return "" }

// webviewStartURL 在非 Windows 平台上保持原入口地址。
func webviewStartURL() string { return "/" }

// clearWebviewCache 只处理 Windows 的 WebView2 缓存，其它平台无需清理。
func clearWebviewCache() {}
