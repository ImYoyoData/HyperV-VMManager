package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/wailsapp/wails/v3/pkg/application"

	"hypervvmmanager/internal/httpapi"
	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/service"
	"hypervvmmanager/internal/settings"
	"hypervvmmanager/internal/tasks"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/trayicon.png
var trayIcon []byte

func init() {
	// 注册事件类型，Wails 绑定生成器会据此生成强类型的前端事件定义。
	application.RegisterEvent[tasks.Task]("task:update")
	application.RegisterEvent[tasks.Task]("task:finished")
}

// runHeadless 以纯 HTTP 服务器方式运行：不创建窗口、不依赖 Wails 运行时，
// 浏览器访问设置里的网页控制台地址即可使用全部功能。
func runHeadless(printPassword bool) {
	store, err := settings.NewStore()
	if err != nil {
		log.Fatalf("无法加载设置: %v", err)
	}
	queue, err := tasks.NewQueue(store.TasksPath())
	if err != nil {
		log.Fatalf("无法加载任务历史: %v", err)
	}
	svc := service.New(queue, store)
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatalf("无法加载前端资源: %v", err)
	}
	api := httpapi.New(svc, dist)
	svc.AttachAPI(api)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	svc.StartHeadless(ctx)
	status := api.Status()
	if !status.Running {
		log.Fatalf("网页控制台启动失败: %s", status.Error)
	}
	cfg := store.Get()
	fmt.Println()
	fmt.Println("============================================================")
	fmt.Println(" Hyper-V 虚拟机管理助手 · 服务器模式")
	fmt.Println("------------------------------------------------------------")
	fmt.Printf(" 网页控制台: %s://%s\n", apiScheme(status), status.Address)
	fmt.Printf(" 登录用户名: %s\n", cfg.Web.Username)
	// 服务器模式常部署在 Docker / systemd 下，标准输出会进入容器日志、
	// journald 或 CI 记录，因此默认不回显明文密码；需要时显式加参数打印。
	if printPassword {
		fmt.Printf(" 登录密码:   %s\n", cfg.Web.Password)
	} else {
		fmt.Printf(" 登录密码:   见 %s 中的 web.password（或用 -print-password 显示）\n",
			store.Path())
	}
	fmt.Printf(" 数据目录:   %s\n", store.DataDir())
	fmt.Println("------------------------------------------------------------")
	fmt.Println(" 按 Ctrl+C 停止服务。")
	fmt.Println("============================================================")
	fmt.Println()

	<-ctx.Done()
	_ = svc.ServiceShutdown()
}

// apiScheme 返回当前网页控制台应使用的协议。
func apiScheme(status httpapi.Status) string {
	if status.TLS || status.Scheme == "https" {
		return "https"
	}
	return "http"
}

func main() {
	headless := flag.Bool("headless", false, "只启动网页控制台 / HTTP API，不创建窗口")
	// 服务器模式常部署在容器 / systemd 下，标准输出可能被长期保留，
	// 因此默认不回显明文密码，需要时显式开启。
	printPassword := flag.Bool("print-password", false, "在服务器模式启动时打印网页登录密码")
	// 自动化环境（CI、Windows 服务、容器）里无法响应 UAC 弹窗，
	// 用这个开关跳过自动提权，保持以当前权限运行。
	noElevate := flag.Bool("no-elevate", false, "不尝试以管理员身份重新启动")
	// 开机计划任务以 SYSTEM 运行时，用它继续使用当前用户的数据目录。
	dataDir := flag.String("data-dir", "", "指定应用数据目录（开机计划任务使用）")
	flag.Parse()

	if strings.TrimSpace(*dataDir) != "" {
		settings.SetDataDirOverride(*dataDir)
	}

	// 同一时间只允许一个实例。开机后台服务运行时，用户再打开桌面程序
	// 会提示已运行，避免两套端口映射、穿透和 DHCP 互相打架。
	// 注意要在“自动提权重启”之后再抢互斥量，否则原进程还没退出时，
	// 提权后的新进程会误判成已有实例而直接退出。
	if *headless || builtAsServer {
		// 服务端构建没有管理员清单，普通权限下所有 Hyper-V 操作都会失败。
		// 启动时自动请求提权；用户拒绝则继续以普通权限运行并在界面上提示。
		if !*noElevate && !hyperv.IsAdmin() {
			launched, err := hyperv.RelaunchElevated(os.Args[1:])
			if launched {
				log.Println("已以管理员身份重新启动，当前进程退出")
				return
			}
			log.Printf("未能以管理员身份启动：%v", err)
		}
		if !acquireSingleInstance() {
			return
		}
		runHeadless(*printPassword)
		return
	}

	if !acquireSingleInstance() {
		notifyAlreadyRunning()
		return
	}

	store, err := settings.NewStore()
	if err != nil {
		log.Fatalf("无法加载设置: %v", err)
	}

	// 桌面窗口由 WebView2 加载内嵌前端，换 exe 前先清一次页面缓存，
	// 否则窗口会继续显示上一个版本打包的旧界面。
	clearWebviewCache()

	queue, err := tasks.NewQueue(store.TasksPath())
	if err != nil {
		log.Fatalf("无法加载任务历史: %v", err)
	}

	svc := service.New(queue, store)

	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatalf("无法加载前端资源: %v", err)
	}
	api := httpapi.New(svc, dist)
	svc.AttachAPI(api)

	app := application.New(application.Options{
		Name:        "Hyper-V 虚拟机管理助手",
		Description: "Hyper-V 虚拟机可视化管理工具",
		Windows: application.WindowsOptions{
			// 固定 WebView2 数据目录，避免不同 exe 文件名各建一套缓存。
			WebviewUserDataPath: webviewDataPath(),
		},
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
			// 桌面窗口由 WebView2 打开前端，默认会缓存 JS/HTML。
			// 不禁止缓存的话，换了新 exe 界面还会显示上一次打包的旧页面。
			Middleware: func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Cache-Control", "no-store")
					next.ServeHTTP(w, r)
				})
			},
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	windowTheme := application.SystemDefault
	switch store.Get().Theme {
	case "dark":
		windowTheme = application.Dark
	case "light":
		windowTheme = application.Light
	}

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Hyper-V 虚拟机管理助手",
		Frameless:        true,
		Width:            1440,
		Height:           900,
		MinWidth:         1080,
		MinHeight:        700,
		BackgroundType:   application.BackgroundTypeSolid,
		BackgroundColour: application.NewRGB(14, 16, 20),
		URL:              webviewStartURL(),
		Windows: application.WindowsWindow{
			// 关闭系统绘制的无边框装饰（Aero 阴影/圆角），避免窗口顶部出现
			// 与内容不一致的白色条带；标题栏完全由前端自绘。
			DisableFramelessWindowDecorations: true,
			Theme:                             windowTheme,
		},
	})
	window.Center()

	// 系统托盘：关闭到托盘时可以从托盘重新显示或退出。
	tray := app.SystemTray.New()
	tray.SetTooltip("Hyper-V 虚拟机管理助手")
	tray.SetIcon(trayIcon)
	trayMenu := application.NewMenu()

	// Wails 的窗口关闭默认监听器会在事件回调里直接销毁窗口。
	// 必须用 RegisterHook（同步、可取消）而不是 OnWindowEvent，
	// 否则我们的 Cancel 会与默认监听器并发执行，窗口仍然被关掉。
	hideToTray := func() {
		// 真正的"隐藏到托盘"：窗口从任务栏消失，进程和托盘图标继续运行。
		window.Hide()
	}
	showFromTray := func() {
		window.Show()
		window.Restore()
		window.Focus()
	}

	trayMenu.Add("显示主窗口").OnClick(func(_ *application.Context) {
		showFromTray()
	})
	var quitting atomic.Bool
	trayMenu.Add("退出").OnClick(func(_ *application.Context) {
		quitting.Store(true)
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	tray.OnClick(func() {
		showFromTray()
	})

	var quitOnce sync.Once
	quitApp := func() {
		quitOnce.Do(func() {
			quitting.Store(true)
			app.Quit()
		})
	}

	// cleanup() 会先运行 shutdown 任务，再关闭窗口；提前标记正在退出，
	// 避免关闭窗口时又弹出“关闭还是最小化到托盘”的对话框。
	app.OnShutdown(func() {
		quitting.Store(true)
	})

	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		// 应用正在退出（托盘菜单、系统注销等）时不拦截，让 Wails 正常关闭窗口。
		if quitting.Load() {
			return
		}
		switch store.Get().CloseBehavior {
		case "tray":
			event.Cancel()
			hideToTray()
		case "close":
			event.Cancel()
			// Quit 可能需要在事件循环完成后再执行，放到后台协程避免阻塞关闭事件。
			go quitApp()
		default:
			event.Cancel()
			dialog := app.Dialog.Question().
				SetTitle("关闭 Hyper-V 虚拟机管理助手").
				SetMessage("你是想直接关闭应用，还是最小化到系统托盘继续运行？\n\n选择后会记住，可在“设置 → 外观与关闭行为”中修改。")

			closeButton := &application.Button{Label: "直接关闭", IsCancel: true}
			closeButton.OnClick(func() {
				_, _ = store.Update(func(current *settings.Settings) {
					current.CloseBehavior = "close"
				})
				go quitApp()
			})
			trayButton := &application.Button{Label: "最小化到托盘", IsDefault: true}
			trayButton.OnClick(func() {
				_, _ = store.Update(func(current *settings.Settings) {
					current.CloseBehavior = "tray"
				})
				hideToTray()
			})
			dialog.AddButtons([]*application.Button{closeButton, trayButton}).Show()
		}
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
