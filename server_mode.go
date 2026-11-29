//go:build server

package main

// builtAsServer 由 -tags server 构建时启用。
// 服务器版二进制默认以纯 HTTP 服务运行，不需要窗口或 Wails 事件循环。
const builtAsServer = true
