//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// webviewDataPath 返回 WebView2 的固定用户数据目录。
//
// 不指定时 Wails 会用可执行文件名派生目录，升级/改名后缓存仍然留在旧目录里，
// 导致换了 exe 桌面窗口还显示上一版的界面。固定路径后清理逻辑才有确定的
// 目标，也避免不同版本的 exe 各建一套缓存。
func webviewDataPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.Getenv("APPDATA")
	}
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "HyperV-VMManager", "WebView2")
}

// webviewStartURL 给入口地址附加一个每次启动都不同的查询参数。
//
// WebView2 会缓存自定义协议下的 HTML/JS；仅靠响应头不一定能让已经存在的
// 旧缓存失效。URL 变化后浏览器必须重新请求入口页面，入口里引用的 JS
// 文件名带内容哈希，也就不会命中旧版本的资源。
func webviewStartURL() string {
	return "/?v=" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

// clearWebviewCache 清理 WebView2 的页面缓存，但保留 Cookie、localStorage
// 等用户数据。桌面窗口的界面资源内嵌在 exe 里，重新加载几乎不增加耗时。
func clearWebviewCache() {
	roots := []string{
		webviewDataPath(),
		filepath.Join(os.Getenv("APPDATA"), "hyperv-vmmanager.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "hyperv-vmmanager.exe"),
	}
	subdirs := []string{
		filepath.Join("EBWebView", "Default", "Cache"),
		filepath.Join("EBWebView", "Default", "Code Cache"),
		filepath.Join("EBWebView", "Default", "GPUCache"),
		filepath.Join("EBWebView", "Default", "Service Worker"),
		filepath.Join("EBWebView", "Default", "CacheStorage"),
		filepath.Join("EBWebView", "GPUCache"),
		filepath.Join("Default", "Cache"),
		filepath.Join("Default", "Code Cache"),
	}
	for _, root := range roots {
		clean := filepath.Clean(root)
		if clean == "" || clean == "." {
			continue
		}
		for _, sub := range subdirs {
			_ = os.RemoveAll(filepath.Join(clean, sub))
		}
	}
}
