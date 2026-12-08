// Hyper-V 网页控制台套壳。
//
// 首次启动读取本地配置中的控制台地址；没有地址时显示设置页，保存后自动加载。
// 可以配置多个地址，启动时自动选择延迟最低且能连通的一台，也可以在
// 「服务器 → 切换服务器…」里查看延迟并手动切换。
//
// 套壳使用 Wails v3（Windows 上是 WebView2，macOS 上是 WKWebView），体积远小于
// Electron。远程控制台通过本机反向代理访问，见 proxy.go。
package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func main() {
	initial := readConfig()
	proxy, err := newProxyServer(initial)
	if err != nil {
		log.Fatalf("启动套壳失败：%v", err)
	}

	var window *application.WebviewWindow

	app := application.New(application.Options{
		Name:        "Hyper-V 控制台",
		Description: "Hyper-V 网页控制台套壳",
		Windows: application.WindowsOptions{
			WebviewUserDataPath: webviewUserDataPath(),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.yoyodata.hyperv.console",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window == nil {
					return
				}
				window.Show()
				window.Restore()
				window.Focus()
			},
		},
	})

	app.OnShutdown(proxy.close)

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:              "Hyper-V 控制台",
		Width:              1440,
		Height:             900,
		MinWidth:           1024,
		MinHeight:          680,
		BackgroundType:     application.BackgroundTypeSolid,
		BackgroundColour:   application.NewRGB(14, 16, 20),
		URL:                proxy.baseURL(),
		UseApplicationMenu: true,
		// 套壳只用来加载用户自己管理的控制台，网页需要的权限一律放行。
		Permissions: map[application.PermissionType]application.Permission{
			application.PermissionMicrophone:    application.PermissionAllow,
			application.PermissionCamera:        application.PermissionAllow,
			application.PermissionGeolocation:   application.PermissionAllow,
			application.PermissionNotifications: application.PermissionAllow,
			application.PermissionClipboardRead: application.PermissionAllow,
		},
	})
	window.Center()

	app.Menu.Set(buildMenu(app, window, proxy))
	if runtime.GOOS == "windows" {
		window.ShowMenuBar()
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func buildMenu(app *application.App, window *application.WebviewWindow, proxy *proxyServer) *application.Menu {
	serverMenu := application.NewMenu()
	serverMenu.Add("切换服务器…").OnClick(func(*application.Context) {
		window.SetURL(proxy.serversURL())
		window.Focus()
	})
	serverMenu.Add("重新加载").SetAccelerator("CmdOrCtrl+R").OnClick(func(*application.Context) {
		window.Reload()
	})
	serverMenu.Add("在系统浏览器中打开").OnClick(func(*application.Context) {
		if target := proxy.currentTargetURL(); target != "" {
			_ = app.Browser.OpenURL(target)
		}
	})
	serverMenu.AddSeparator()
	serverMenu.Add("退出").SetAccelerator("CmdOrCtrl+Q").OnClick(func(*application.Context) {
		app.Quit()
	})

	viewMenu := application.NewMenu()
	viewMenu.Add("全屏").SetAccelerator("F11").OnClick(func(*application.Context) {
		window.ToggleFullscreen()
	})
	viewMenu.Add("放大").SetAccelerator("CmdOrCtrl+=").OnClick(func(*application.Context) {
		window.ZoomIn()
	})
	viewMenu.Add("缩小").SetAccelerator("CmdOrCtrl+-").OnClick(func(*application.Context) {
		window.ZoomOut()
	})
	viewMenu.Add("实际大小").SetAccelerator("CmdOrCtrl+0").OnClick(func(*application.Context) {
		window.ZoomReset()
	})

	items := []*application.MenuItem{application.NewSubmenu("服务器", serverMenu)}
	if runtime.GOOS == "darwin" {
		appMenu := application.NewMenuFromItems(
			application.NewAboutMenuItem().SetLabel("关于 Hyper-V 控制台"),
			application.NewMenuItemSeparator(),
			application.NewHideMenuItem().SetLabel("隐藏 Hyper-V 控制台"),
			application.NewHideOthersMenuItem().SetLabel("隐藏其他"),
			application.NewUnhideMenuItem().SetLabel("全部显示"),
			application.NewMenuItemSeparator(),
			application.NewQuitMenuItem().SetLabel("退出 Hyper-V 控制台"),
		)
		items = append([]*application.MenuItem{application.NewSubmenu("Hyper-V 控制台", appMenu)}, items...)
	}
	items = append(items, application.NewSubmenu("视图", viewMenu))

	return application.NewMenuFromItems(items[0], items[1:]...)
}

// webviewUserDataPath 给套壳单独一个 WebView2 数据目录，避免和桌面主程序
// 或者浏览器共用缓存。固定目录后，登录 Cookie 在套壳升级、改名后仍然有效。
func webviewUserDataPath() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.Getenv("APPDATA")
	}
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "HyperV-Console-Shell", "WebView2")
}
