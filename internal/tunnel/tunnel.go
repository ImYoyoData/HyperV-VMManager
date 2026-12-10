// Package tunnel 内置 frp 客户端（frpc），用于把本机网页控制台通过
// 公网 frps 服务器暴露出去。frp 是 Apache-2.0 授权的纯 Go 项目，
// 因此直接作为库编译进应用，不需要额外的 frpc.exe。
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	frpclient "github.com/fatedier/frp/client"
	frpproxy "github.com/fatedier/frp/client/proxy"
	"github.com/fatedier/frp/pkg/config/source"
	"github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/pkg/policy/security"
	"hypervvmmanager/internal/settings"
)

const defaultProxyName = "hvvm-web"

var proxyNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// Config 是启动内置 frpc 所需要的参数。
type Config struct {
	Enabled                   bool
	WebEnabled                bool
	ServerAddr                string
	ServerPort                int
	User                      string
	Token                     string
	Protocol                  string
	ProxyName                 string
	RemotePort                int
	LocalPort                 int
	TLSEnable                 *bool
	DisableCustomTLSFirstByte *bool
	Mappings                  []Mapping
}

// Mapping 是一条额外的 TCP 端口映射。
type Mapping struct {
	Enabled    bool
	Name       string
	LocalIP    string
	LocalPort  int
	RemotePort int
}

// ProxyStatus 是单个 frp 代理（端口映射）的运行状态。
type ProxyStatus struct {
	Name       string `json:"name"`
	Phase      string `json:"phase"`
	RemoteAddr string `json:"remoteAddr,omitempty"`
	Error      string `json:"error,omitempty"`
}

// frp 代理状态阶段，与 frp 库保持一致。
const (
	ProxyPhaseRunning     = "running"
	ProxyPhaseStartError  = "start error"
	ProxyPhaseCheckFailed = "check failed"
)

// Status 是内网穿透的运行时状态，供桌面端与设置页展示。
type Status struct {
	Enabled      bool          `json:"enabled"`
	Running      bool          `json:"running"`
	Connected    bool          `json:"connected"`
	Error        string        `json:"error,omitempty"`
	ServerAddr   string        `json:"serverAddr,omitempty"`
	RemoteAddr   string        `json:"remoteAddr,omitempty"`
	ProxyName    string        `json:"proxyName,omitempty"`
	LocalAddress string        `json:"localAddress,omitempty"`
	StartedAt    string        `json:"startedAt,omitempty"`
	Proxies      []ProxyStatus `json:"proxies,omitempty"`
}

// Proxy 返回指定名称的代理状态。
func (s Status) Proxy(name string) (ProxyStatus, bool) {
	for _, proxy := range s.Proxies {
		if proxy.Name == name {
			return proxy, true
		}
	}
	return ProxyStatus{}, false
}

// HumanizeError 把 frp 常见的英文错误转换成便于理解的中文提示。
func HumanizeError(message string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return ""
	}
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "port already used"):
		return "远程端口已被占用，请换一个端口，或留空让 frps 自动分配"
	case strings.Contains(lower, "port not allowed"):
		return "远程端口不在 frps 的 allowPorts 允许范围内，请换一个端口或留空自动分配"
	case strings.Contains(lower, "authentication failed"),
		strings.Contains(lower, "auth failed"),
		strings.Contains(lower, "token in login"):
		return "frps 密钥不正确，请检查 Token"
	case strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "connect to server error"),
		strings.Contains(lower, "no route to host"),
		strings.Contains(lower, "i/o timeout"):
		return "无法连接 frps 服务器，请检查地址、端口和防火墙"
	}
	return message
}

// Runner 管理单个内置 frpc 客户端的生命周期。
// 添加/删除端口时优先用 UpdateAllConfigurer 热更新，避免重启 frpc 把
// 正在通过这条隧道访问网页控制台的 HTTP 请求一起断开。
type Runner struct {
	mu         sync.Mutex
	cancel     context.CancelFunc
	generation int
	status     Status
	svc        *frpclient.Service
	common     *v1.ClientCommonConfig
	proxies    []v1.ProxyConfigurer
	proxyNames []string
}

// New 创建 Runner。
func New() *Runner {
	return &Runner{}
}

// ConfigFromSettings 将持久化配置转换为运行参数。
func ConfigFromSettings(value settings.Settings) Config {
	webEnabled := value.Web.Enabled && !value.Tunnel.DisableWebProxy
	cfg := Config{
		Enabled:                   value.Tunnel.Enabled && (webEnabled || len(value.Tunnel.Mappings) > 0),
		WebEnabled:                webEnabled,
		ServerAddr:                value.Tunnel.ServerAddr,
		ServerPort:                value.Tunnel.ServerPort,
		User:                      strings.TrimSpace(value.Tunnel.User),
		Token:                     value.Tunnel.Token,
		Protocol:                  value.Tunnel.Protocol,
		ProxyName:                 value.Tunnel.ProxyName,
		RemotePort:                value.Tunnel.RemotePort,
		LocalPort:                 value.Web.Port,
		TLSEnable:                 value.Tunnel.TLSEnable,
		DisableCustomTLSFirstByte: value.Tunnel.DisableCustomTLSFirstByte,
	}
	for _, mapping := range value.Tunnel.Mappings {
		cfg.Mappings = append(cfg.Mappings, Mapping{
			Enabled:    mapping.Enabled,
			Name:       mapping.Name,
			LocalIP:    mapping.LocalIP,
			LocalPort:  mapping.LocalPort,
			RemotePort: mapping.RemotePort,
		})
	}
	return cfg
}

// ConfigFromProfile 将一条独立穿透配置转换为 frpc 运行参数。
// 独立配置不包含网页控制台代理，只运行它自己的 proxies。
func ConfigFromProfile(profile settings.TunnelProfile) Config {
	mappings := make([]Mapping, 0, len(profile.Proxies))
	for _, proxy := range profile.Proxies {
		mappings = append(mappings, Mapping{
			Enabled:    true,
			Name:       proxy.Name,
			LocalIP:    proxy.LocalIP,
			LocalPort:  proxy.LocalPort,
			RemotePort: proxy.RemotePort,
		})
	}
	return Config{
		Enabled:                   profile.Enabled,
		WebEnabled:                false,
		ServerAddr:                profile.ServerAddr,
		ServerPort:                profile.ServerPort,
		User:                      profile.User,
		Token:                     profile.Token,
		Protocol:                  profile.Protocol,
		ProxyName:                 "hvvm-web",
		TLSEnable:                 profile.TLSEnable,
		DisableCustomTLSFirstByte: profile.DisableCustomTLSFirstByte,
		Mappings:                  mappings,
	}
}

// Validate 校验内网穿透配置。
func Validate(cfg Config) error {
	if strings.TrimSpace(cfg.ServerAddr) == "" {
		return errors.New("请填写 frps 服务器地址")
	}
	if cfg.ServerPort < 1 || cfg.ServerPort > 65535 {
		return errors.New("frps 服务器端口必须在 1 到 65535 之间")
	}
	switch cfg.Protocol {
	case "", "tcp", "kcp", "quic", "websocket", "wss":
	default:
		return errors.New("frp 传输协议必须是 tcp、kcp、quic、websocket 或 wss")
	}
	proxyName := strings.TrimSpace(cfg.ProxyName)
	if proxyName == "" {
		proxyName = defaultProxyName
	}
	if !proxyNamePattern.MatchString(proxyName) {
		return errors.New("代理名称只能包含字母、数字、点、下划线和短横线，长度不超过 64")
	}
	if cfg.RemotePort < 0 || cfg.RemotePort > 65535 {
		return errors.New("远程端口必须在 0 到 65535 之间，0 表示由 frps 随机分配")
	}
	enabledMappings := 0
	for _, mapping := range cfg.Mappings {
		if !mapping.Enabled {
			continue
		}
		enabledMappings++
		name := strings.TrimSpace(mapping.Name)
		if name != "" && !proxyNamePattern.MatchString(name) {
			return errors.New("端口映射名称只能包含字母、数字、点、下划线和短横线，长度不超过 64")
		}
		if mapping.LocalPort < 1 || mapping.LocalPort > 65535 {
			return errors.New("端口映射的目标端口必须在 1 到 65535 之间")
		}
		if mapping.RemotePort < 0 || mapping.RemotePort > 65535 {
			return errors.New("端口映射的远程端口必须在 0 到 65535 之间")
		}
	}
	if cfg.WebEnabled {
		if cfg.LocalPort < 1 || cfg.LocalPort > 65535 {
			return errors.New("本地网页控制台端口无效")
		}
	} else if enabledMappings == 0 {
		return errors.New("启用内网穿透时，至少需要网页控制台或一条自定义端口映射")
	}
	return nil
}

// Apply 按新配置重启内网穿透。返回应用后的即时状态；
func normalizeConfig(cfg Config) Config {
	cfg.ServerAddr = strings.TrimSpace(cfg.ServerAddr)
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.Protocol = strings.ToLower(strings.TrimSpace(cfg.Protocol))
	cfg.ProxyName = strings.TrimSpace(cfg.ProxyName)
	if cfg.ProxyName == "" {
		cfg.ProxyName = defaultProxyName
	}
	if cfg.Protocol == "" {
		cfg.Protocol = "tcp"
	}
	if cfg.ServerPort == 0 {
		cfg.ServerPort = 7000
	}
	return cfg
}

// 真正的连接结果会异步更新，可通过 Status 查询。
func (r *Runner) Apply(cfg Config) Status {
	cfg = normalizeConfig(cfg)
	r.stop()

	if !cfg.Enabled {
		status := Status{Enabled: false}
		r.setStatus(status)
		return status
	}

	if err := Validate(cfg); err != nil {
		status := Status{Enabled: true, Error: err.Error()}
		r.setStatus(status)
		return status
	}

	initial := Status{
		Enabled:    true,
		Running:    true,
		ServerAddr: net.JoinHostPort(cfg.ServerAddr, strconv.Itoa(cfg.ServerPort)),
		ProxyName:  cfg.ProxyName,
		StartedAt:  time.Now().Format(time.RFC3339),
	}
	if cfg.WebEnabled {
		initial.LocalAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.LocalPort))
		if cfg.RemotePort > 0 {
			initial.RemoteAddr = net.JoinHostPort(cfg.ServerAddr, strconv.Itoa(cfg.RemotePort))
		}
	}

	svc, common, proxies, proxyNames, err := newService(cfg)
	if err != nil {
		initial.Running = false
		initial.Error = err.Error()
		r.setStatus(initial)
		return initial
	}
	if len(proxyNames) > 0 {
		initial.Proxies = make([]ProxyStatus, 0, len(proxyNames))
		for _, name := range proxyNames {
			initial.Proxies = append(initial.Proxies, ProxyStatus{Name: name, Phase: "wait start"})
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.generation++
	generation := r.generation
	r.cancel = cancel
	r.status = initial
	r.svc = svc
	r.common = common
	r.proxies = proxies
	r.proxyNames = proxyNames
	r.mu.Unlock()

	go r.run(ctx, cancel, generation, svc)
	go r.watch(ctx, generation, svc)
	return initial
}

// Update 在不重启 frpc 的前提下更新代理列表。
// 只有服务器地址、Token、协议等连接参数变化，或当前客户端还没运行时才整体重启。
// 这样新增/删除端口不会把正在通过这条隧道访问的网页控制台连接断开。
func (r *Runner) Update(cfg Config) Status {
	cfg = normalizeConfig(cfg)
	if !cfg.Enabled {
		return r.Apply(cfg)
	}
	if err := Validate(cfg); err != nil {
		r.mu.Lock()
		status := r.status
		status.Error = err.Error()
		r.mu.Unlock()
		return status
	}
	proxies, names, err := buildProxyConfigs(cfg)
	if err != nil {
		r.mu.Lock()
		status := r.status
		status.Error = err.Error()
		r.mu.Unlock()
		return status
	}
	common := buildCommonConfig(cfg)

	r.mu.Lock()
	svc := r.svc
	currentCommon := r.common
	oldProxies := append([]v1.ProxyConfigurer(nil), r.proxies...)
	running := r.cancel != nil
	r.mu.Unlock()

	if svc == nil || !running || !sameConnectionConfig(currentCommon, common) {
		return r.Apply(cfg)
	}
	// 未变化的代理复用原来的配置对象。frp 的 UpdateAll 用 reflect.DeepEqual
	// 判断代理是否变化；如果每次都传新对象，网页控制台所在的 tcp-17890 也会
	// 被停掉重建，表现为每次增删端口都短暂断一下。
	proxies = reuseProxyConfigs(oldProxies, proxies)
	if err := svc.UpdateAllConfigurer(proxies, nil); err != nil {
		r.mu.Lock()
		status := r.status
		status.Error = err.Error()
		r.mu.Unlock()
		return status
	}

	r.mu.Lock()
	r.common = common
	r.proxies = proxies
	r.proxyNames = names
	status := r.status
	status.Enabled = true
	status.Running = true
	status.Error = ""
	status.Proxies = make([]ProxyStatus, 0, len(names))
	for _, name := range names {
		status.Proxies = append(status.Proxies, ProxyStatus{Name: name, Phase: "wait start"})
	}
	r.status = status
	r.mu.Unlock()
	return status
}

// Status 返回当前状态快照。
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// Stop 停止内网穿透。
func (r *Runner) Stop() {
	r.stop()
	r.setStatus(Status{})
}

func (r *Runner) stop() {
	r.mu.Lock()
	cancel := r.cancel
	enabled := r.status.Enabled
	r.cancel = nil
	r.svc = nil
	r.common = nil
	r.proxies = nil
	r.proxyNames = nil
	r.generation++
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.setStatus(Status{Enabled: enabled})
}

func (r *Runner) setStatus(status Status) {
	r.mu.Lock()
	r.status = status
	r.mu.Unlock()
}

func (r *Runner) run(ctx context.Context, cancel context.CancelFunc, generation int, svc *frpclient.Service) {
	err := svc.Run(ctx)
	cancel()

	r.mu.Lock()
	if r.generation != generation {
		r.mu.Unlock()
		return
	}
	r.cancel = nil
	r.status.Running = false
	r.status.Connected = false
	if err != nil && ctx.Err() == nil {
		r.status.Error = err.Error()
	} else if err == nil && ctx.Err() == nil {
		r.status.Error = "frpc 已退出"
	}
	r.mu.Unlock()
}

func (r *Runner) watch(ctx context.Context, generation int, svc *frpclient.Service) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			connected := false
			remoteAddr := ""
			lastErr := ""
			proxyNames := r.currentProxyNames()
			proxies := make([]ProxyStatus, 0, len(proxyNames))
			for _, name := range proxyNames {
				working, ok := svc.StatusExporter().GetProxyStatus(name)
				if !ok {
					continue
				}
				proxies = append(proxies, ProxyStatus{
					Name:       name,
					Phase:      working.Phase,
					RemoteAddr: working.RemoteAddr,
					Error:      HumanizeError(working.Err),
				})
				switch working.Phase {
				case frpproxy.ProxyPhaseRunning:
					connected = true
					if remoteAddr == "" {
						remoteAddr = working.RemoteAddr
					}
				case frpproxy.ProxyPhaseStartErr, frpproxy.ProxyPhaseCheckFailed:
					if working.Err != "" {
						lastErr = HumanizeError(working.Err)
					}
				}
			}
			r.mu.Lock()
			if r.generation == generation {
				r.status.Connected = connected
				if remoteAddr != "" {
					r.status.RemoteAddr = remoteAddr
				}
				if len(proxies) > 0 {
					r.status.Proxies = proxies
				}
				if connected {
					r.status.Error = ""
				} else if lastErr != "" {
					r.status.Error = lastErr
				}
			}
			r.mu.Unlock()
		}
	}
}

func buildCommonConfig(cfg Config) *v1.ClientCommonConfig {
	loginFailExit := true
	return &v1.ClientCommonConfig{
		User:          cfg.User,
		ServerAddr:    cfg.ServerAddr,
		ServerPort:    cfg.ServerPort,
		LoginFailExit: &loginFailExit,
		Auth: v1.AuthClientConfig{
			Method: v1.AuthMethodToken,
			Token:  cfg.Token,
		},
		Transport: v1.ClientTransportConfig{
			Protocol: cfg.Protocol,
			TLS: v1.TLSClientConfig{
				Enable:                    cfg.TLSEnable,
				DisableCustomTLSFirstByte: cfg.DisableCustomTLSFirstByte,
			},
		},
		Log: v1.LogConfig{
			To:                "console",
			Level:             "warn",
			DisablePrintColor: true,
		},
	}
}

func buildProxyConfigs(cfg Config) ([]v1.ProxyConfigurer, []string, error) {
	proxies := make([]v1.ProxyConfigurer, 0, 1+len(cfg.Mappings))
	names := make([]string, 0, 1+len(cfg.Mappings))
	usedNames := map[string]bool{}
	if cfg.WebEnabled {
		names = append(names, cfg.ProxyName)
		usedNames[cfg.ProxyName] = true
		proxies = append(proxies, &v1.TCPProxyConfig{
			ProxyBaseConfig: v1.ProxyBaseConfig{
				Name: cfg.ProxyName,
				Type: "tcp",
				ProxyBackend: v1.ProxyBackend{
					LocalIP:   "127.0.0.1",
					LocalPort: cfg.LocalPort,
				},
			},
			RemotePort: cfg.RemotePort,
		})
	}
	for i, mapping := range cfg.Mappings {
		if !mapping.Enabled {
			continue
		}
		// 直接使用配置中的代理名称，配合 frpc 的 user 字段即可保持
		// frps 端看到的 {user}.{name} 与用户粘贴的配置一致。
		name := strings.TrimSpace(mapping.Name)
		if name == "" {
			name = fmt.Sprintf("map-%d", i+1)
		}
		if usedNames[name] {
			base := name
			for suffix := 2; ; suffix++ {
				candidate := fmt.Sprintf("%s-%d", base, suffix)
				if !usedNames[candidate] {
					name = candidate
					break
				}
			}
		}
		usedNames[name] = true
		names = append(names, name)
		localIP := strings.TrimSpace(mapping.LocalIP)
		if localIP == "" {
			localIP = "127.0.0.1"
		}
		proxies = append(proxies, &v1.TCPProxyConfig{
			ProxyBaseConfig: v1.ProxyBaseConfig{
				Name: name,
				Type: "tcp",
				ProxyBackend: v1.ProxyBackend{
					LocalIP:   localIP,
					LocalPort: mapping.LocalPort,
				},
			},
			RemotePort: mapping.RemotePort,
		})
	}
	if len(proxies) == 0 {
		return nil, nil, fmt.Errorf("没有启用的 frp 端口映射")
	}
	return proxies, names, nil
}

// currentProxyNames 返回当前需要轮询状态的代理名称快照。
func (r *Runner) currentProxyNames() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.proxyNames...)
}

// sameConnectionConfig 只比较真正影响 frpc 连接和登录的字段。
// 不能直接 DeepEqual 整个 ClientCommonConfig：日志配置、默认值指针等
// 无关变化会被误判成需要重连，导致增删端口时把隧道断一下。
func sameConnectionConfig(a, b *v1.ClientCommonConfig) bool {
	if a == nil || b == nil {
		return false
	}
	if a.ServerAddr != b.ServerAddr || a.ServerPort != b.ServerPort || a.User != b.User {
		return false
	}
	if a.Auth.Method != b.Auth.Method || a.Auth.Token != b.Auth.Token {
		return false
	}
	if a.Transport.Protocol != b.Transport.Protocol {
		return false
	}
	return sameBoolPtr(a.Transport.TLS.Enable, b.Transport.TLS.Enable) &&
		sameBoolPtr(a.Transport.TLS.DisableCustomTLSFirstByte, b.Transport.TLS.DisableCustomTLSFirstByte)
}

func sameBoolPtr(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// reuseProxyConfigs 对未变化的代理复用旧配置对象，让 frp 的
// UpdateAll 能通过 reflect.DeepEqual 判断出这些代理不用重启。
func reuseProxyConfigs(old, next []v1.ProxyConfigurer) []v1.ProxyConfigurer {
	byName := make(map[string]v1.ProxyConfigurer, len(old))
	for _, proxy := range old {
		byName[proxy.GetBaseConfig().Name] = proxy
	}
	for i, proxy := range next {
		previous, ok := byName[proxy.GetBaseConfig().Name]
		if ok && sameProxyConfig(previous, proxy) {
			next[i] = previous
		}
	}
	return next
}

func sameProxyConfig(a, b v1.ProxyConfigurer) bool {
	if a == nil || b == nil {
		return false
	}
	baseA := a.GetBaseConfig()
	baseB := b.GetBaseConfig()
	if baseA.Name != baseB.Name || baseA.Type != baseB.Type {
		return false
	}
	tcpA, okA := a.(*v1.TCPProxyConfig)
	tcpB, okB := b.(*v1.TCPProxyConfig)
	if !okA || !okB {
		return false
	}
	return tcpA.LocalIP == tcpB.LocalIP &&
		tcpA.LocalPort == tcpB.LocalPort &&
		tcpA.RemotePort == tcpB.RemotePort
}

func newService(cfg Config) (*frpclient.Service, *v1.ClientCommonConfig, []v1.ProxyConfigurer, []string, error) {
	common := buildCommonConfig(cfg)
	proxies, names, err := buildProxyConfigs(cfg)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	configSource := source.NewConfigSource()
	if err := configSource.ReplaceAll(proxies, nil); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("生成 frp 代理配置失败: %w", err)
	}
	svc, err := frpclient.NewService(frpclient.ServiceOptions{
		Common:                 common,
		ConfigSourceAggregator: source.NewAggregator(configSource),
		UnsafeFeatures:         security.NewUnsafeFeatures(nil),
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return svc, common, proxies, names, nil
}
