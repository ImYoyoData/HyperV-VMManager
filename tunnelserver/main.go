// HyperV 内网穿透服务端（hv-tunnelserver）
//
// 这是一个独立的小程序：把 frp 的 frps 服务端包在里面，
// 用一套更简单的配置（连接端口、密钥、允许分配的端口范围）启动，
// 并额外提供一个带密钥的 HTTP 检测接口，让桌面客户端可以：
//   - 检测服务端是否在线、密钥是否正确；
//   - 查询远程端口是否已被占用；
//   - 在允许范围内随机分配一个可用端口。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fatedier/frp/pkg/config/types"
	v1 "github.com/fatedier/frp/pkg/config/v1"
	frps "github.com/fatedier/frp/server"
)

const displayName = "HyperV 内网穿透服务端"

var version = "0.16.12"

func main() {
	log.SetFlags(log.LstdFlags)

	configFlag := flag.String("config", "", "配置文件路径，默认程序同目录的 hvfrps.toml")
	bindPortFlag := flag.Int("bind-port", 0, "客户端连接端口（覆盖配置文件）")
	apiPortFlag := flag.Int("api-port", 0, "检测接口端口（覆盖配置文件，默认 bind-port+1）")
	tokenFlag := flag.String("token", "", "客户端密钥（覆盖配置文件）")
	portsFlag := flag.String("allow-ports", "", "允许分配的远程端口范围，例如 20000-30000")
	initFlag := flag.Bool("init", false, "只生成配置文件并退出")
	printFlag := flag.Bool("print-config", false, "打印当前生效配置并退出")
	versionFlag := flag.Bool("version", false, "打印版本并退出")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("%s v%s\n", displayName, version)
		return
	}

	configPath := strings.TrimSpace(*configFlag)
	if configPath == "" {
		path, err := defaultConfigPath()
		if err != nil {
			log.Fatalf("无法确定配置文件路径: %v", err)
		}
		configPath = path
	}

	cfg, created, err := loadOrCreateConfig(configPath)
	if err != nil {
		log.Fatalf("读取配置失败: %v", err)
	}
	cfg.normalize()

	visited := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if *bindPortFlag > 0 {
		cfg.BindPort = *bindPortFlag
	}
	if visited["api-port"] && *apiPortFlag > 0 {
		cfg.APIPort = *apiPortFlag
	} else if visited["bind-port"] {
		cfg.APIPort = cfg.BindPort + 1
	}
	if strings.TrimSpace(*tokenFlag) != "" {
		cfg.Token = strings.TrimSpace(*tokenFlag)
	}
	if strings.TrimSpace(*portsFlag) != "" {
		cfg.AllowPorts = strings.TrimSpace(*portsFlag)
	}
	if err := cfg.validate(); err != nil {
		log.Fatalf("配置无效: %v", err)
	}
	allowFrom, allowTo, err := parsePortRange(cfg.AllowPorts)
	if err != nil {
		log.Fatalf("配置无效: %v", err)
	}

	if created {
		if err := saveConfig(configPath, cfg); err != nil {
			log.Printf("保存配置文件失败: %v", err)
		}
		log.Printf("首次运行，已生成配置文件: %s", configPath)
	}
	if *initFlag {
		log.Printf("配置文件已就绪: %s", configPath)
		return
	}
	if *printFlag {
		fmt.Printf("配置文件: %s\n连接端口: %d\n检测端口: %d\n允许端口: %d-%d\n密钥: %s\n",
			configPath, cfg.BindPort, cfg.APIPort, allowFrom, allowTo, cfg.Token)
		return
	}

	if !isPortFree(cfg.BindAddr, cfg.BindPort) {
		log.Fatalf("连接端口 %d 已被占用，请检查是否已经运行了另一个穿透服务端", cfg.BindPort)
	}
	apiListener, err := net.Listen("tcp", net.JoinHostPort(cfg.APIAddr, strconv.Itoa(cfg.APIPort)))
	if err != nil {
		log.Fatalf("检测端口 %d 无法监听: %v", cfg.APIPort, err)
	}

	frpConfig := &v1.ServerConfig{
		BindAddr:               cfg.BindAddr,
		BindPort:               cfg.BindPort,
		ProxyBindAddr:          cfg.BindAddr,
		AllowPorts:             []types.PortsRange{{Start: allowFrom, End: allowTo}},
		DetailedErrorsToClient: boolPtr(true),
		Auth: v1.AuthServerConfig{
			Method: v1.AuthMethodToken,
			Token:  cfg.Token,
		},
		Log: v1.LogConfig{
			To:                "console",
			Level:             cfg.LogLevel,
			DisablePrintColor: true,
		},
	}
	if err := frpConfig.Complete(); err != nil {
		log.Fatalf("生成 frps 配置失败: %v", err)
	}
	service, err := frps.NewService(frpConfig)
	if err != nil {
		log.Fatalf("启动 frps 失败: %v", err)
	}

	api := newAPIServer(cfg, allowFrom, allowTo)
	httpServer := &http.Server{
		Handler:           api.handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := httpServer.Serve(apiListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("检测接口异常退出: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	printBanner(cfg, configPath, allowFrom, allowTo)
	service.Run(ctx)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	log.Printf("内网穿透服务端已退出")
}

func boolPtr(value bool) *bool { return &value }

func printBanner(cfg Config, configPath string, allowFrom, allowTo int) {
	fmt.Println()
	fmt.Println("============================================================")
	fmt.Printf(" %s v%s 已启动\n", displayName, version)
	fmt.Println("------------------------------------------------------------")
	for _, ip := range localIPv4() {
		fmt.Printf(" 局域网地址: %s:%d\n", ip, cfg.BindPort)
	}
	fmt.Printf(" 连接端口:   %d\n", cfg.BindPort)
	fmt.Printf(" 检测端口:   %d（客户端默认使用 连接端口+1）\n", cfg.APIPort)
	fmt.Printf(" 允许端口:   %d-%d\n", allowFrom, allowTo)
	fmt.Printf(" 密钥:       %s\n", cfg.Token)
	fmt.Printf(" 配置文件:   %s\n", configPath)
	fmt.Println("------------------------------------------------------------")
	fmt.Println(" 在客户端新建“自建服务器”，填写服务器公网 IP/域名、连接端口和密钥即可。")
	fmt.Println(" 云服务器请在安全组/防火墙放行连接端口、检测端口和允许端口范围。")
	fmt.Println("============================================================")
	fmt.Println()
}

// localIPv4 返回本机的局域网 IPv4，方便用户判断要填写的地址。
func localIPv4() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	result := make([]string, 0, 2)
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		ip := ipNet.IP.To4()
		if ip == nil {
			continue
		}
		result = append(result, ip.String())
	}
	return result
}
