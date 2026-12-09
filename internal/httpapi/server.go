package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/acme/autocert"
	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/captcha"
	"hypervvmmanager/internal/dhcp"
	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/lease"
	"hypervvmmanager/internal/portforward"
	"hypervvmmanager/internal/rdp"
	"hypervvmmanager/internal/settings"
	"hypervvmmanager/internal/tasks"
	"hypervvmmanager/internal/template"
	"hypervvmmanager/internal/tunnel"
	"hypervvmmanager/internal/vault"
	"hypervvmmanager/internal/webcert"
)

const (
	sessionCookieName = "hvvm_session"
	refreshCookieName = "hvvm_refresh"
	// 访问 token 有效期较短；过期后前端用 refresh cookie 静默续期。
	accessTokenTTL = 12 * time.Hour
	// refresh token 有效期较长，且签名密钥持久化在数据目录，应用重启后仍然有效。
	refreshTokenTTL = 30 * 24 * time.Hour
)

// TLSConfig 是网页控制台的 HTTPS 配置。
type TLSConfig struct {
	Enabled      bool
	Mode         string // auto（Let's Encrypt）或 manual（用户证书）
	Domain       string
	Email        string
	CertFile     string
	KeyFile      string
	DirectoryURL string
	// ChallengePort 是 HTTP-01 验证的本机监听端口，默认 80。
	// 内网穿透场景可以把公网 80 映射到本机的其他端口。
	ChallengePort int
	// CacheDir 保存 ACME 账户密钥与证书，通常位于应用数据目录下。
	CacheDir string
}

// Config 是网页控制台与 HTTP API 的运行时配置。
type Config struct {
	Enabled       bool
	ListenAddress string
	Port          int
	Username      string
	Password      string
	APIKeys       []settings.APIKey
	TLS           TLSConfig
	// AuthKey 是登录 token 的 HMAC 密钥。由服务层从数据目录持久化读取，
	// 这样应用重启后访问/刷新 token 仍然有效。
	AuthKey []byte
	// CaptchaDebug 仅供测试使用：在验证码响应中附带正确偏移量。
	// 生产配置必须保持 false，否则滑块验证会失去意义。
	CaptchaDebug bool
}

// Status 描述 API 服务状态。
type Status struct {
	Enabled bool   `json:"enabled"`
	Running bool   `json:"running"`
	Address string `json:"address"`
	Error   string `json:"error,omitempty"`
	// TLS 表示当前监听是否真的跑在 HTTPS 上；配置失败退回 HTTP 时为 false。
	TLS         bool   `json:"tls"`
	Scheme      string `json:"scheme"`
	CertExpires string `json:"certExpires,omitempty"`
	CertIssuer  string `json:"certIssuer,omitempty"`
	// TLSWarning 记录 HTTPS 配置/自动申请过程中的非致命问题，
	// 例如 80 端口被占用导致无法自动续期。
	TLSWarning string `json:"tlsWarning,omitempty"`
}

// Backend 是 GUI、网页控制台与 HTTP API 共用的业务接口。
// 应用固定管理本机，不再提供远程主机或计算机切换。
type Backend interface {
	ListVMs() ([]hyperv.VM, error)
	ListVMSummaries() ([]hyperv.VM, error)
	RefreshVMSummaries() ([]hyperv.VM, error)
	GetVM(name string) (*hyperv.VM, error)
	GetHostInfo() (*hyperv.HostInfo, error)
	GetCapabilities() *hyperv.HostCapabilities
	ListSwitches() ([]hyperv.VirtualSwitch, error)
	ListHostNetworkAdapters() ([]hyperv.HostNetworkAdapter, error)
	CreateSwitch(req hyperv.CreateSwitchRequest) error
	RemoveSwitch(name string) error
	SuggestCloneDirectory(sourceName string) (string, error)
	ListNATNetworks() ([]hyperv.NATNetwork, error)
	CreateNATNetwork(req hyperv.CreateNATRequest) error
	RemoveNATNetwork(name string) error
	AddNATStaticMapping(req hyperv.NATStaticMappingRequest) error
	RemoveNATStaticMapping(req hyperv.RemoveNATStaticMappingRequest) error
	// 内部 NAT 网络的内置 DHCP：让虚拟机自动获取 IP，不再手工设置静态地址。
	GetDHCPStatus() dhcp.Status
	RefreshDHCP() dhcp.Status
	// ResolveVMRDPAddress 返回虚拟机可连接的 RDP 地址，供浏览器内的远程桌面中转使用。
	ResolveVMRDPAddress(vmName, networkName string) (string, error)
	// MeasureVMLatency 测量管理服务到虚拟机 3389 端口的连接耗时，用于前端延迟指示。
	MeasureVMLatency(vmName, networkName string) (*hyperv.VMLatency, error)

	// 远程桌面登录凭据：按虚拟机保存，密码用 DPAPI 加密落盘。
	ListVMCredentials() []vault.View
	GetVMCredential(vmName string) (*vault.Secret, error)
	SaveVMCredential(vmName, username, domain, password string) (*vault.View, error)
	RemoveVMCredential(vmName string) error
	// SetVMNetworkDHCP 通过 PowerShell Direct 把虚拟机内网卡切换为 DHCP。
	SetVMNetworkDHCP(vmName string) (*hyperv.GuestDHCPResult, error)

	GetEnvironmentStatus() (*hyperv.EnvironmentStatus, error)
	RefreshEnvironmentStatus() (*hyperv.EnvironmentStatus, error)
	GetEnhancedSessionStatus() (*hyperv.EnhancedSessionStatus, error)
	SetEnhancedSession(enabled bool) error
	GetHostCapacity() (*hyperv.HostCapacity, error)
	GetTunnelStatus() tunnel.Status
	GetTunnelProfileStatuses() map[string]tunnel.Status
	SaveTunnelProfile(profile settings.TunnelProfile) (*settings.Settings, error)
	RemoveTunnelProfile(id string) (*settings.Settings, error)
	RestartTunnelProfile(id string) (tunnel.Status, error)
	SaveTunnelProfileProxy(profileID string, proxy settings.TunnelProfileProxy) (*settings.Settings, error)
	RemoveTunnelProfileProxy(profileID, proxyName string) (*settings.Settings, error)
	ParseTunnelConfig(text string) (*tunnel.ParsedConfig, error)
	ProbeTunnelServer(profile settings.TunnelProfile) (*tunnel.ServerInfo, error)

	ListAPIKeysWeb() ([]settings.APIKey, error)
	CreateAPIKeyWeb(name, permission string) (*settings.APIKey, error)
	UpdateAPIKeyWeb(id, name, permission string) (*settings.APIKey, error)
	DeleteAPIKeyWeb(id string) error
	RegenerateAPIKeyTokenWeb(id string) (*settings.APIKey, error)

	InstallHyperV(restart bool) (*hyperv.HyperVInstallResult, error)

	GetVMMetrics(name string) []hyperv.VMMetric
	GetAllVMMetrics() map[string]hyperv.VMMetric
	GetHostMetrics() []hyperv.HostMetric
	GetLatestHostMetric() *hyperv.HostMetric
	GetMetricsStatus() (string, string)

	ListTemplates() []template.Template
	SaveTemplate(item template.Template) (*template.Template, error)
	RemoveTemplate(id string) error
	DeployTemplate(req template.DeployRequest) (*template.DeployResult, error)

	// 租期：到期停机、宽容期、自动回收。
	ListLeases() []lease.Lease
	SaveLease(item lease.Lease) (*lease.Lease, error)
	RemoveLease(id string) error
	RenewLease(id string, days int) (*lease.Lease, error)
	GetLeaseByVM(vmName string) (*lease.Lease, bool)
	GetLeaseHealth() string
	Provision(req lease.ProvisionRequest) (*lease.ProvisionResult, error)

	ListPortForwards() []portforward.Rule
	GetPortForwardStatuses() map[string]portforward.Status
	ReconcilePortForwards() map[string]portforward.Status
	SavePortForward(rule portforward.Rule) ([]portforward.Rule, error)
	RemovePortForward(id string) ([]portforward.Rule, error)
	RestartPortForward(id string) ([]portforward.Rule, error)

	SubmitCreate(req hyperv.CreateRequest) (*tasks.Task, error)
	SubmitClone(req hyperv.CloneRequest) (*tasks.Task, error)
	SubmitReplaceDisks(req hyperv.ReplaceDisksRequest) (*tasks.Task, error)
	SubmitEdit(name string, req hyperv.EditRequest) (*tasks.Task, error)
	SubmitDelete(name string, deleteFiles bool) (*tasks.Task, error)
	SubmitPower(name string, action string) (*tasks.Task, error)
	SubmitCheckpoint(req hyperv.CheckpointRequest) (*tasks.Task, error)
	ListCheckpoints(vmName string) ([]hyperv.Checkpoint, error)

	ListTasks(limit int) ([]tasks.Task, error)
	GetTask(id string) (*tasks.Task, error)
	CancelTask(id string) error
	ClearFinishedTasks() int
	GetTaskStats() tasks.Stats

	GetSettings() (*settings.Settings, error)
	SaveSettings(value settings.Settings) (*settings.Settings, error)
	GetDataDirectory() string
	GetVersions() (string, string)
	IsAdmin() bool
}

type sessionClaims struct {
	Username string `json:"u"`
	Kind     string `json:"k"` // access | refresh
	Version  string `json:"v"`
	Expires  int64  `json:"e"`
}

// loginAttempt 记录单个客户端地址的失败次数，用于限制网页控制台的暴力破解。
type loginAttempt struct {
	Failures     int
	LastFailure  time.Time
	BlockedUntil time.Time
}

// captchaRate 限制单个 IP 每分钟申请验证码的次数，避免图片生成被滥用。
type captchaRate struct {
	Count int
	Reset time.Time
}

const (
	maxLoginFailures   = 5
	loginBlockDuration = time.Minute
)

type authContextKey struct{}

type authInfo struct {
	IsWeb    bool
	Username string
	Key      *settings.APIKey
}

// Server 是内嵌的网页控制台 / HTTP API 服务，可在设置中热启停。
type Server struct {
	backend Backend
	assets  fs.FS

	mu            sync.Mutex
	server        *http.Server
	cfg           Config
	authKey       []byte
	status        Status
	tlsManager    *autocert.Manager
	challenge     *webcert.ChallengeServer
	loginAttempts map[string]*loginAttempt
	captcha       *captcha.Store
	captchaIssued map[string]*captchaRate
}

func New(backend Backend, assets fs.FS) *Server {
	return &Server{
		backend:       backend,
		assets:        assets,
		status:        Status{Enabled: false},
		loginAttempts: map[string]*loginAttempt{},
		captcha:       captcha.NewStore(),
		captchaIssued: map[string]*captchaRate{},
	}
}

// Apply 应用新配置：先关闭旧服务，再按需启动。
func (s *Server) Apply(cfg Config) Status {
	s.Shutdown()

	s.mu.Lock()
	if len(cfg.AuthKey) < 32 {
		// 测试或旧调用没有提供持久化密钥时生成一个临时密钥，
		// 生产路径由服务层从数据目录读取，保证重启后 token 仍有效。
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		cfg.AuthKey = key
	}
	s.authKey = append([]byte(nil), cfg.AuthKey...)
	s.cfg = cfg
	s.mu.Unlock()

	if !cfg.Enabled {
		status := Status{Enabled: false, Scheme: "http"}
		s.mu.Lock()
		s.status = status
		s.mu.Unlock()
		return status
	}

	addr := net.JoinHostPort(cfg.ListenAddress, strconv.Itoa(cfg.Port))
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		status := Status{Enabled: true, Address: addr, Scheme: "http", Error: fmt.Sprintf("无法监听 %s: %v", addr, err)}
		s.mu.Lock()
		s.status = status
		s.mu.Unlock()
		return status
	}
	actualAddr := listener.Addr().String()

	status := Status{Enabled: true, Running: true, Address: actualAddr, Scheme: "http"}
	if cfg.TLS.Enabled {
		tlsCfg, tlsStatus, tlsErr := s.prepareTLS(cfg.TLS)
		if tlsErr != nil {
			// HTTPS 配置失败时退回 HTTP，保证网页控制台仍然能打开；
			// 具体原因放在状态里由设置页展示。
			status.TLSWarning = tlsErr.Error()
			applog.Warn("HTTPS 未启用，继续使用 HTTP: %v", tlsErr)
		} else {
			listener = tls.NewListener(listener, tlsCfg)
			status.TLS = true
			status.Scheme = "https"
			status.CertExpires = tlsStatus.CertExpires
			status.CertIssuer = tlsStatus.CertIssuer
			status.TLSWarning = tlsStatus.TLSWarning
		}
	}

	srv := &http.Server{
		Handler:           s.recoverPanics(s.withAuth(s.routes())),
		ReadHeaderTimeout: 5 * time.Second,
		// 远程桌面是长连接 WebSocket，不能设置整体读写超时，
		// 否则固定时间后连接会被 net/http 的 deadline 掐断。
		ReadTimeout:  0,
		WriteTimeout: 0,
		IdleTimeout:  60 * time.Second,
	}

	s.mu.Lock()
	s.server = srv
	s.status = status
	s.mu.Unlock()

	go func() {
		err := srv.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.mu.Lock()
			s.status.Running = false
			s.status.Error = err.Error()
			s.mu.Unlock()
		}
	}()

	return status
}

// challengeAddr 把 HTTP-01 验证端口转成监听地址，非法值回退到 80。
func challengeAddr(port int) string {
	if port < 1 || port > 65535 {
		port = 80
	}
	return fmt.Sprintf(":%d", port)
}

// prepareTLS 构造 HTTPS 监听所需的 TLS 配置。
// 只有确实存在可用证书时才返回成功，避免证书没准备好就把控制台切到
// 一个浏览器无法连接的地址。
func (s *Server) prepareTLS(cfg TLSConfig) (*tls.Config, Status, error) {
	var status Status
	if cfg.Mode == "manual" {
		cert, err := webcert.LoadManual(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, status, err
		}
		info, _ := webcert.Describe(cert, cfg.Domain)
		status.CertExpires = info.NotAfter
		status.CertIssuer = info.Issuer
		return &tls.Config{
			Certificates: []tls.Certificate{*cert},
			MinVersion:   tls.VersionTLS12,
		}, status, nil
	}

	manager, err := webcert.NewManager(webcert.Config{
		Domains:      []string{cfg.Domain},
		Email:        cfg.Email,
		DirectoryURL: cfg.DirectoryURL,
		CacheDir:     cfg.CacheDir,
	})
	if err != nil {
		return nil, status, err
	}
	cert, err := webcert.FindCachedCertificate(cfg.CacheDir, cfg.Domain)
	if err != nil {
		return nil, status, fmt.Errorf("自动申请尚未完成：%v。请先在设置里点「一键申请证书」", err)
	}
	if time.Now().After(cert.Leaf.NotAfter) {
		return nil, status, fmt.Errorf("已缓存的证书已于 %s 过期，请重新申请", cert.Leaf.NotAfter.Format(time.RFC3339))
	}
	info, _ := webcert.Describe(cert, cfg.Domain)
	status.CertExpires = info.NotAfter
	status.CertIssuer = info.Issuer

	// 续期仍走 HTTP-01，需要 80 端口在证书有效期内保持可用。
	// 申请本身已由「一键申请」完成，这里失败只影响自动续期。
	challenge, challengeErr := webcert.StartChallenge(manager, challengeAddr(cfg.ChallengePort))
	if challengeErr != nil {
		status.TLSWarning = fmt.Sprintf("%v；证书到期前请手动重新申请，或释放 80 端口", challengeErr)
		applog.Warn("HTTPS 自动续期暂不可用: %v", challengeErr)
	}

	s.mu.Lock()
	s.tlsManager = manager
	s.challenge = challenge
	s.mu.Unlock()
	return webcert.TLSConfig(manager), status, nil
}

// Shutdown 停止 HTTP 服务。
func (s *Server) Shutdown() {
	s.mu.Lock()
	srv := s.server
	challenge := s.challenge
	s.server = nil
	s.challenge = nil
	s.tlsManager = nil
	if s.status.Enabled {
		s.status.Running = false
	}
	s.mu.Unlock()

	if challenge != nil {
		_ = challenge.Close()
	}
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// Status 返回当前状态。
func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// CertificateRequest 是「一键申请证书」的输入。
type CertificateRequest struct {
	Domain       string `json:"domain"`
	Email        string `json:"email"`
	DirectoryURL string `json:"directoryUrl,omitempty"`
	// ChallengePort 是 HTTP-01 验证的本机端口，0 表示用当前配置或默认 80。
	ChallengePort int `json:"challengePort,omitempty"`
	// CacheDir 为空时使用网页服务当前的证书缓存目录。
	CacheDir string `json:"-"`
}

// ObtainCertificate 为指定域名申请（或读取尚未过期的）Let's Encrypt 证书。
//
// 申请使用 ACME HTTP-01：需要在公网访问本机 80 端口，并且域名已解析到
// 本机。成功后证书写入缓存目录，保存设置后网页控制台即可切换到 HTTPS。
func (s *Server) ObtainCertificate(ctx context.Context, req CertificateRequest) (webcert.Info, error) {
	domain, err := webcert.NormalizeDomain(req.Domain)
	if err != nil {
		return webcert.Info{}, err
	}
	cacheDir := strings.TrimSpace(req.CacheDir)
	challengePort := req.ChallengePort
	s.mu.Lock()
	if cacheDir == "" {
		cacheDir = s.cfg.TLS.CacheDir
	}
	if challengePort < 1 || challengePort > 65535 {
		challengePort = s.cfg.TLS.ChallengePort
	}
	manager := s.tlsManager
	challenge := s.challenge
	activeDomain := ""
	if s.cfg.TLS.Mode == "auto" {
		activeDomain = s.cfg.TLS.Domain
	}
	s.mu.Unlock()
	if cacheDir == "" {
		return webcert.Info{}, errors.New("证书缓存目录未配置")
	}

	// 正在运行的自动 HTTPS 已经占着 80 端口，直接复用它；
	// 否则临时起一个 HTTP-01 验证服务，申请完成后关闭。
	if manager == nil || challenge == nil || !strings.EqualFold(activeDomain, domain) {
		manager, err = webcert.NewManager(webcert.Config{
			Domains:      []string{domain},
			Email:        req.Email,
			DirectoryURL: req.DirectoryURL,
			CacheDir:     cacheDir,
		})
		if err != nil {
			return webcert.Info{}, err
		}
		challenge, err = webcert.StartChallenge(manager, challengeAddr(challengePort))
		if err != nil {
			return webcert.Info{}, fmt.Errorf("%v。自动申请需要公网能访问本机的 %d 端口；请在公网服务器把 80 映射到本机 %d，或改用手动证书", err, challengePort, challengePort)
		}
		defer func() { _ = challenge.Close() }()
	}

	obtainCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cert, err := webcert.Obtain(obtainCtx, manager, domain)
	if err != nil {
		return webcert.Info{}, fmt.Errorf("%v。请确认公网能访问 http://%s/.well-known/acme-challenge/（把公网 80 端口映射到本机 %d 端口）", err, domain, challengePort)
	}
	info, err := webcert.Describe(cert, domain)
	if err != nil {
		return webcert.Info{}, err
	}

	s.mu.Lock()
	if s.status.Enabled {
		s.status.CertExpires = info.NotAfter
		s.status.CertIssuer = info.Issuer
	}
	s.mu.Unlock()
	return info, nil
}

// UpdateAuth 在不重启监听的情况下更新登录凭据与 API Key。
// 这样桌面端修改密码或 API Key 时，网页控制台已有的登录会话不会被清空。
func (s *Server) UpdateAuth(cfg Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 密码变了以后旧的签名 token 会自动失效（token 里带版本号），
	// 不需要在内存里维护会话表；改密码仍然能把所有浏览器踢下线。
	s.cfg.Username = cfg.Username
	s.cfg.Password = cfg.Password
	s.cfg.APIKeys = cfg.APIKeys
	if len(cfg.AuthKey) >= 32 {
		s.authKey = append([]byte(nil), cfg.AuthKey...)
	}
}

// recoverPanics 把 handler 里的 panic 变成可读的 500 响应并记录堆栈，
// 避免用户只看到“管理服务处理请求时出错”却没有任何日志线索。
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				applog.Error("HTTP 处理异常 %s %s: %v\n%s", r.Method, r.URL.Path, recovered, debug.Stack())
				writeError(w, http.StatusInternalServerError, errors.New("管理服务内部错误，详情已写入服务端日志"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// 静态资源、登录页、滑块验证与 AI 技能包需要匿名可访问。
		anonymous := path == "/api/v1/health" ||
			path == "/api/v1/auth/login" ||
			path == "/api/v1/auth/refresh" ||
			path == "/api/v1/auth/captcha" ||
			path == "/api/v1/auth/captcha/verify" ||
			path == "/api/v1/skill.md"
		if !strings.HasPrefix(path, "/api/") || anonymous {
			next.ServeHTTP(w, r)
			return
		}

		// Cookie 走 SameSite=Lax，跨站 fetch 带不上；但顶层导航与部分
		// WebSocket 握手仍可能跨站发起。所有写操作再按 Origin 校验一次，
		// 避免已登录用户被第三方页面驱使关机、删机或改配置。
		if err := verifySameOrigin(r); err != nil {
			writeError(w, http.StatusForbidden, err)
			return
		}

		info := s.authenticate(r)
		if info == nil {
			writeError(w, http.StatusUnauthorized, errors.New("未登录或 Token 无效"))
			return
		}
		if err := s.authorizeRequest(info, r); err != nil {
			writeError(w, http.StatusForbidden, err)
			return
		}

		ctx := context.WithValue(r.Context(), authContextKey{}, info)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// verifySameOrigin 拒绝来自其他站点的写请求。
// 只对会改变状态的方泙生效；GET/HEAD 仍允许（且都要求登录）。
// Sec-Fetch-Site 由浏览器设置、脚本无法伪造，优先使用它；
// 没有该头时退回 Origin / Referer 与本机 Host 比对。
func verifySameOrigin(r *http.Request) error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "same-origin", "none":
		return nil
	case "same-site", "cross-site":
		return errors.New("拒绝跨站请求")
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// 非浏览器客户端（curl、脚本）没有 Origin；它们不携带会话 Cookie
		// 以外的 CSRF 风险，放行交给鉴权处理。
		return nil
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return errors.New("Origin 头格式不正确")
	}
	// 反向代理通常会把 Host 改写成内部地址，并把对外域名放进
	// X-Forwarded-Host；两者任一与 Origin 一致都视为同源。
	if strings.EqualFold(parsed.Host, r.Host) {
		return nil
	}
	forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if forwarded != "" {
		if forwarded == parsed.Host {
			return nil
		}
		// X-Forwarded-Host 可能是逗号分隔的代理链，取第一个。
		if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); strings.EqualFold(first, parsed.Host) {
			return nil
		}
	}
	return fmt.Errorf("拒绝来自 %s 的跨站请求", parsed.Host)
}

// sessionVersion 把当前用户名/密码混进 token 签名：改密码或改用户名后，
// 已签发的访问/刷新 token 会自动失效。
func sessionVersion(key []byte, username, password string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(username))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(password))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:16])
}

func (s *Server) signSession(kind, username string, ttl time.Duration) (string, time.Time) {
	s.mu.Lock()
	key := append([]byte(nil), s.authKey...)
	cfg := s.cfg
	s.mu.Unlock()

	expires := time.Now().Add(ttl)
	claims := sessionClaims{
		Username: username,
		Kind:     kind,
		Version:  sessionVersion(key, cfg.Username, cfg.Password),
		Expires:  expires.Unix(),
	}
	payload, _ := json.Marshal(claims)
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encoded))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encoded + "." + signature, expires
}

func (s *Server) verifySession(token, kind string) (*sessionClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}

	s.mu.Lock()
	key := append([]byte(nil), s.authKey...)
	cfg := s.cfg
	s.mu.Unlock()

	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return nil, false
	}
	var claims sessionClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, false
	}
	if claims.Kind != kind || time.Now().Unix() >= claims.Expires {
		return nil, false
	}
	if claims.Version != sessionVersion(key, cfg.Username, cfg.Password) {
		return nil, false
	}
	return &claims, true
}

func (s *Server) issueSessionCookies(w http.ResponseWriter, r *http.Request, username string) {
	access, accessExpires := s.signSession("access", username, accessTokenTTL)
	refresh, refreshExpires := s.signSession("refresh", username, refreshTokenTTL)
	secure := r.TLS != nil
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    access,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  accessExpires,
		MaxAge:   int(accessTokenTTL.Seconds()),
	})
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    refresh,
		Path:     "/api/v1/auth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  refreshExpires,
		MaxAge:   int(refreshTokenTTL.Seconds()),
	})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter) {
	expired := time.Unix(1, 0)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  expired,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/api/v1/auth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  expired,
		MaxAge:   -1,
	})
}

func (s *Server) authenticate(r *http.Request) *authInfo {
	sessionToken := ""
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		sessionToken = cookie.Value
	}
	if sessionToken != "" {
		if claims, ok := s.verifySession(sessionToken, "access"); ok {
			return &authInfo{IsWeb: true, Username: claims.Username}
		}
	}

	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	token := bearerToken(r)
	if token == "" {
		return nil
	}
	var matched *settings.APIKey
	for i := range cfg.APIKeys {
		key := cfg.APIKeys[i]
		if subtle.ConstantTimeCompare([]byte(token), []byte(key.Token)) == 1 {
			cp := key
			matched = &cp
		}
	}
	if matched == nil {
		return nil
	}
	return &authInfo{Key: matched}
}

func authFrom(r *http.Request) *authInfo {
	if info, ok := r.Context().Value(authContextKey{}).(*authInfo); ok {
		return info
	}
	return nil
}

func permissionRank(permission string) int {
	switch permission {
	case settings.PermissionAdmin:
		return 3
	case settings.PermissionWrite:
		return 2
	case settings.PermissionRead:
		return 1
	default:
		return 0
	}
}

func (s *Server) authorizeRequest(info *authInfo, r *http.Request) error {
	if info.IsWeb {
		return nil
	}
	key := info.Key
	if key == nil {
		return errors.New("未授权")
	}

	needed := settings.PermissionRead
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		needed = settings.PermissionWrite
	}
	if isAdminPath(r.URL.Path, r.Method) {
		needed = settings.PermissionAdmin
	}
	// 远程桌面会把键盘鼠标输入送进虚拟机，只读 Key 不允许打开。
	// 远程桌面会把键盘鼠标输入送进虚拟机，只读 Key 不允许打开；
	// 预检接口同样返回虚拟机地址，一并按写权限处理。
	if isConsolePath(r.URL.Path) {
		needed = settings.PermissionWrite
	}
	// 目录浏览会暴露宿主机任意目录与文件名，只读 Key 不应持有这种能力。
	if r.URL.Path == "/api/v1/fs/list" {
		needed = settings.PermissionAdmin
	}
	if permissionRank(key.Permission) < permissionRank(needed) {
		return errors.New("当前 API Key 没有执行该操作的权限")
	}
	return nil
}

func isAdminPath(path string, method string) bool {
	if strings.HasPrefix(path, "/api/v1/settings") {
		return true
	}
	// 申请/更换证书会改变网页控制台的访问方式，按管理员处理。
	if strings.HasPrefix(path, "/api/v1/web/tls") {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/apikeys") {
		return true
	}
	// 启用 Hyper-V 会改动操作系统组件并可能重启，必须是管理员权限。
	if strings.HasPrefix(path, "/api/v1/environment/install-hyperv") {
		return true
	}
	// 穿透配置里保存着 frps 的 Token，属于凭据。write 级 Key 不应该
	// 能读到或改动它，否则一个只有"提交任务"权限的 Key 就能把 Token
	// 导向自己的服务器。
	if strings.HasPrefix(path, "/api/v1/tunnel") {
		return true
	}
	// 租期到期会自动删除虚拟机和虚拟硬盘，属于不可逆操作。
	// 开通接口本身允许 write（付费平台需要它），但"改租期/续费/删记录"
	// 必须 admin，避免一个只能开机的 Key 把别人的到期时间改掉。
	if strings.HasPrefix(path, "/api/v1/leases") {
		return true
	}
	// 虚拟机登录凭据属于敏感信息，只有管理员级别的 Key 才能读写，
	// 避免只读 Key 拿到所有虚拟机的账号密码。
	if strings.HasPrefix(path, "/api/v1/credentials") {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/vms/") && strings.HasSuffix(path, "/credentials") {
		return true
	}
	// 修改来宾系统网卡配置需要用到已保存的虚拟机账号，按管理员处理。
	if strings.HasPrefix(path, "/api/v1/vms/") && strings.HasSuffix(path, "/network-dhcp") {
		return true
	}
	return false
}

// isConsolePath 判断是否是虚拟机远程桌面端点（含连接前预检）。
func isConsolePath(path string) bool {
	if !strings.HasPrefix(path, "/api/v1/vms/") {
		return false
	}
	return strings.HasSuffix(path, "/console") ||
		strings.HasSuffix(path, "/console/check") ||
		strings.HasSuffix(path, "/latency")
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// ---------- 认证 ----------
	mux.HandleFunc("POST /api/v1/auth/captcha", s.handleCaptcha)
	mux.HandleFunc("POST /api/v1/auth/captcha/verify", s.handleCaptchaVerify)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/refresh", s.handleRefresh)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/auth/me", s.handleMe)

	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "time": time.Now().Format(time.RFC3339)})
	})

	// ---------- 聚合数据 ----------
	mux.HandleFunc("GET /api/v1/bootstrap", s.handleBootstrap)

	// ---------- 设置 ----------
	mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/v1/settings", s.handleSaveSettings)
	mux.HandleFunc("POST /api/v1/web/tls/apply", s.handleApplyWebTLS)

	// ---------- 主机 ----------
	mux.HandleFunc("GET /api/v1/host", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.backend.GetHostInfo()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("GET /api/v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.GetCapabilities())
	})
	mux.HandleFunc("GET /api/v1/capacity", func(w http.ResponseWriter, r *http.Request) {
		capacity, err := s.backend.GetHostCapacity()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, capacity)
	})
	// 网页端不能打开操作系统文件对话框，用只读目录浏览接口实现同样的路径选择。
	mux.HandleFunc("GET /api/v1/fs/list", s.handleListDirectory)

	// ---------- 内网穿透 / AI 接入 ----------
	mux.HandleFunc("GET /api/v1/tunnel", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.GetTunnelStatus())
	})
	mux.HandleFunc("GET /api/v1/tunnel/profiles/statuses", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.GetTunnelProfileStatuses())
	})
	mux.HandleFunc("POST /api/v1/tunnel/profiles", s.handleSaveTunnelProfile)
	mux.HandleFunc("DELETE /api/v1/tunnel/profiles/{id}", s.handleRemoveTunnelProfile)
	mux.HandleFunc("POST /api/v1/tunnel/profiles/{id}/restart", s.handleRestartTunnelProfile)
	mux.HandleFunc("POST /api/v1/tunnel/profiles/{id}/proxies", s.handleSaveTunnelProxy)
	mux.HandleFunc("DELETE /api/v1/tunnel/profiles/{id}/proxies/{name}", s.handleRemoveTunnelProxy)
	mux.HandleFunc("POST /api/v1/tunnel/parse", s.handleParseTunnelConfig)
	mux.HandleFunc("POST /api/v1/tunnel/probe", s.handleProbeTunnelServer)
	mux.HandleFunc("GET /api/v1/apikeys", s.handleListAPIKeysWeb)
	mux.HandleFunc("POST /api/v1/apikeys", s.handleCreateAPIKeyWeb)
	mux.HandleFunc("PATCH /api/v1/apikeys/{id}", s.handleUpdateAPIKeyWeb)
	mux.HandleFunc("DELETE /api/v1/apikeys/{id}", s.handleDeleteAPIKeyWeb)
	mux.HandleFunc("POST /api/v1/apikeys/{id}/regenerate", s.handleRegenerateAPIKeyWeb)

	mux.HandleFunc("GET /api/v1/portforwards", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.ListPortForwards())
	})
	mux.HandleFunc("GET /api/v1/portforwards/statuses", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.GetPortForwardStatuses())
	})
	mux.HandleFunc("POST /api/v1/portforwards", s.handleSavePortForward)
	mux.HandleFunc("DELETE /api/v1/portforwards/{id}", s.handleRemovePortForward)
	mux.HandleFunc("POST /api/v1/portforwards/{id}/restart", s.handleRestartPortForward)
	mux.HandleFunc("POST /api/v1/portforwards/reconcile", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.ReconcilePortForwards())
	})
	mux.HandleFunc("GET /api/v1/metrics", func(w http.ResponseWriter, r *http.Request) {
		latest := s.backend.GetAllVMMetrics()
		updatedAt, errText := s.backend.GetMetricsStatus()
		writeJSON(w, http.StatusOK, map[string]any{
			"updatedAt": updatedAt,
			"error":     errText,
			"items":     latest,
		})
	})
	mux.HandleFunc("GET /api/v1/host/metrics", func(w http.ResponseWriter, r *http.Request) {
		// 宿主机指标与虚拟机采样是两条独立通路：前者只依赖 WMI，即使没装
		// Hyper-V 也能正常采集。因此不能复用虚拟机采样的错误文案，否则
		// 总览页会在宿主机数据完全正常时显示"资源采样不可用"。
		updatedAt := ""
		for _, sample := range s.backend.GetHostMetrics() {
			updatedAt = sample.Timestamp
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"updatedAt": updatedAt,
			"latest":    s.backend.GetLatestHostMetric(),
			"samples":   s.backend.GetHostMetrics(),
		})
	})
	mux.HandleFunc("GET /api/v1/vms/{name}/metrics", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		history := s.backend.GetVMMetrics(name)
		updatedAt, errText := s.backend.GetMetricsStatus()
		writeJSON(w, http.StatusOK, map[string]any{
			"name":      name,
			"updatedAt": updatedAt,
			"error":     errText,
			"samples":   history,
		})
	})
	mux.HandleFunc("GET /api/v1/templates", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": s.backend.ListTemplates()})
	})
	mux.HandleFunc("POST /api/v1/templates", s.handleSaveTemplate)
	mux.HandleFunc("DELETE /api/v1/templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.backend.RemoveTemplate(r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v1/templates/{id}/deploy", s.handleDeployTemplate)

	// ---------- 租期与自动回收 ----------
	mux.HandleFunc("GET /api/v1/leases", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"items":  s.backend.ListLeases(),
			"health": s.backend.GetLeaseHealth(),
		})
	})
	mux.HandleFunc("POST /api/v1/leases", s.handleSaveLease)
	mux.HandleFunc("DELETE /api/v1/leases/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.backend.RemoveLease(r.PathValue("id")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v1/leases/{id}/renew", s.handleRenewLease)
	mux.HandleFunc("GET /api/v1/vms/{name}/lease", func(w http.ResponseWriter, r *http.Request) {
		item, ok := s.backend.GetLeaseByVM(r.PathValue("name"))
		if !ok {
			writeError(w, http.StatusNotFound, errors.New("该虚拟机没有设置租期"))
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	// 开通：一次调用完成建机 + 设置租期，供付费平台对接。
	mux.HandleFunc("POST /api/v1/provision", s.handleProvision)

	mux.HandleFunc("GET /api/v1/skill.md", s.handleSkill)

	// ---------- 虚拟机 ----------
	mux.HandleFunc("GET /api/v1/vms", s.handleListVMs)
	mux.HandleFunc("GET /api/v1/vms/{name}", func(w http.ResponseWriter, r *http.Request) {
		vm, err := s.backend.GetVM(r.PathValue("name"))
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, vm)
	})
	mux.HandleFunc("GET /api/v1/vms/{name}/suggest-clone-path", s.handleSuggestClonePath)
	mux.HandleFunc("GET /api/v1/vms/{name}/thumbnail", s.handleVMThumbnail)
	// 远程桌面登录凭据：摘要列表、按虚拟机读取/保存/删除。
	mux.HandleFunc("GET /api/v1/credentials", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": s.backend.ListVMCredentials()})
	})
	mux.HandleFunc("GET /api/v1/vms/{name}/credentials", s.handleGetVMCredential)
	mux.HandleFunc("PUT /api/v1/vms/{name}/credentials", s.handleSaveVMCredential)
	mux.HandleFunc("DELETE /api/v1/vms/{name}/credentials", func(w http.ResponseWriter, r *http.Request) {
		if err := s.backend.RemoveVMCredential(r.PathValue("name")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// 来宾系统网络配置：通过 PowerShell Direct 切换为 DHCP。
	mux.HandleFunc("POST /api/v1/vms/{name}/network-dhcp", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.backend.SetVMNetworkDHCP(r.PathValue("name"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	// 浏览器内的远程桌面：WebSocket 承载 RDCleanPath 握手 + TLS 之后的 RDP 字节流。
	mux.HandleFunc("GET /api/v1/vms/{name}/console", s.handleVMConsole)
	// 连接前的预检：WebSocket 一旦开始握手就无法再返回结构化错误，
	// 前端先调用这个接口拿到可读原因（关机、没有 IP 等）。
	mux.HandleFunc("GET /api/v1/vms/{name}/console/check", func(w http.ResponseWriter, r *http.Request) {
		address, err := s.backend.ResolveVMRDPAddress(r.PathValue("name"), r.URL.Query().Get("network"))
		if err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
		// 只拿到 IP 不代表 3389 真的在监听：虚拟机可能在启动、远程桌面被关闭，
		// 或者防火墙拦截。先做一次短 TCP 探测，把“握手到一半超时”变成可读原因。
		conn, dialErr := net.DialTimeout("tcp", address, 3*time.Second)
		if dialErr != nil {
			writeError(w, http.StatusConflict, fmt.Errorf(
				"虚拟机正在运行，但远程桌面端口 %s 不可达：%v。请确认虚拟机内的“远程桌面”已开启，且防火墙允许 3389 端口",
				address, dialErr,
			))
			return
		}
		_ = conn.Close()
		writeJSON(w, http.StatusOK, map[string]any{"address": address, "port": 3389})
	})
	// 远程桌面延迟：对虚拟机 3389 做一次短 TCP 连接测量。
	mux.HandleFunc("GET /api/v1/vms/{name}/latency", func(w http.ResponseWriter, r *http.Request) {
		latency, err := s.backend.MeasureVMLatency(r.PathValue("name"), r.URL.Query().Get("network"))
		if err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, latency)
	})
	mux.HandleFunc("POST /api/v1/vms", s.handleCreateVM)
	mux.HandleFunc("POST /api/v1/vms/{name}/clone", s.handleCloneVM)
	mux.HandleFunc("POST /api/v1/vms/{name}/replace-disks", s.handleReplaceDisks)
	mux.HandleFunc("PATCH /api/v1/vms/{name}", s.handleEditVM)
	mux.HandleFunc("DELETE /api/v1/vms/{name}", s.handleDeleteVM)
	mux.HandleFunc("POST /api/v1/vms/{name}/power", s.handlePower)
	// 快照：列表是只读，创建/恢复/删除进任务队列。
	mux.HandleFunc("GET /api/v1/vms/{name}/checkpoints", func(w http.ResponseWriter, r *http.Request) {
		items, err := s.backend.ListCheckpoints(r.PathValue("name"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	mux.HandleFunc("POST /api/v1/vms/{name}/checkpoints", s.handleCheckpoint)

	// ---------- 网络 ----------
	mux.HandleFunc("GET /api/v1/switches", s.handleListSwitches)
	mux.HandleFunc("POST /api/v1/switches", s.handleCreateSwitch)
	mux.HandleFunc("DELETE /api/v1/switches/{name}", s.handleRemoveSwitch)
	mux.HandleFunc("GET /api/v1/host-network-adapters", func(w http.ResponseWriter, r *http.Request) {
		items, err := s.backend.ListHostNetworkAdapters()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})

	// NAT 网络与静态端口映射：桌面端和网页端共用同一套接口。
	mux.HandleFunc("GET /api/v1/nat/dhcp", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.GetDHCPStatus())
	})
	mux.HandleFunc("POST /api/v1/nat/dhcp/refresh", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.RefreshDHCP())
	})
	mux.HandleFunc("GET /api/v1/nat", func(w http.ResponseWriter, r *http.Request) {
		items, err := s.backend.ListNATNetworks()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	mux.HandleFunc("POST /api/v1/nat", func(w http.ResponseWriter, r *http.Request) {
		var req hyperv.CreateNATRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := s.backend.CreateNATNetwork(req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"name": req.Name})
	})
	mux.HandleFunc("DELETE /api/v1/nat/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.backend.RemoveNATNetwork(r.PathValue("name")); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v1/nat/mappings", func(w http.ResponseWriter, r *http.Request) {
		var req hyperv.NATStaticMappingRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := s.backend.AddNATStaticMapping(req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, req)
	})
	mux.HandleFunc("DELETE /api/v1/nat/mappings", func(w http.ResponseWriter, r *http.Request) {
		var req hyperv.RemoveNATStaticMappingRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := s.backend.RemoveNATStaticMapping(req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// ---------- 环境 / 增强会话 ----------
	mux.HandleFunc("GET /api/v1/environment", func(w http.ResponseWriter, r *http.Request) {
		// refresh=1 跳过缓存；页面正常进入走缓存，避免每次 3-8 秒的 PowerShell。
		var (
			status *hyperv.EnvironmentStatus
			err    error
		)
		if r.URL.Query().Get("refresh") == "1" {
			status, err = s.backend.RefreshEnvironmentStatus()
		} else {
			status, err = s.backend.GetEnvironmentStatus()
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("POST /api/v1/environment/install-hyperv", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Restart bool `json:"restart"`
		}
		// 允许空请求体，默认不重启。
		if r.ContentLength > 0 {
			if err := decodeJSON(w, r, &body); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
		}
		result, err := s.backend.InstallHyperV(body.Restart)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /api/v1/enhanced-session", func(w http.ResponseWriter, r *http.Request) {
		status, err := s.backend.GetEnhancedSessionStatus()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("POST /api/v1/enhanced-session", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := decodeJSON(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := s.backend.SetEnhancedSession(body.Enabled); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": body.Enabled})
	})

	// ---------- 任务 ----------
	mux.HandleFunc("GET /api/v1/tasks", s.handleListTasks)
	mux.HandleFunc("GET /api/v1/tasks/stats", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backend.GetTaskStats())
	})
	mux.HandleFunc("POST /api/v1/tasks/clear", func(w http.ResponseWriter, r *http.Request) {
		removed := s.backend.ClearFinishedTasks()
		writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
	})
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.handleGetTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", s.handleCancelTask)

	// ---------- 静态资源 / 网页控制台 ----------
	if s.assets != nil {
		fileServer := http.FileServer(http.FS(s.assets))
		mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Vite 产物文件名带内容哈希，可以放心长期缓存；入口 HTML 每次都要
			// 向服务端确认，否则升级后浏览器会继续打开旧版本。
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
		}))
		mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, errors.New("接口不存在"))
		})
	}

	return mux
}

// ---------- 认证处理 ----------

const maxCaptchaPerMinute = 12

func (s *Server) captchaAllowed(r *http.Request) (time.Duration, bool) {
	ip := loginClientIP(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	// 顺手清理已经过期的 IP 计数，避免长期运行时映射无限增长。
	for addr, item := range s.captchaIssued {
		if now.After(item.Reset) {
			delete(s.captchaIssued, addr)
		}
	}
	bucket := s.captchaIssued[ip]
	if bucket == nil || now.After(bucket.Reset) {
		bucket = &captchaRate{Reset: now.Add(time.Minute)}
		s.captchaIssued[ip] = bucket
	}
	if bucket.Count >= maxCaptchaPerMinute {
		return time.Until(bucket.Reset), false
	}
	bucket.Count++
	return 0, true
}

func (s *Server) handleCaptcha(w http.ResponseWriter, r *http.Request) {
	if wait, allowed := s.captchaAllowed(r); !allowed {
		seconds := int(wait.Seconds() + 0.999)
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("验证码请求过于频繁，请 %d 秒后再试", seconds))
		return
	}
	view, targetX, err := s.captcha.NewChallenge()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.mu.Lock()
	debug := s.cfg.CaptchaDebug
	s.mu.Unlock()

	w.Header().Set("Cache-Control", "no-store")
	payload := map[string]any{
		"id":         view.ID,
		"background": view.Background,
		"piece":      view.Piece,
		"width":      view.Width,
		"height":     view.Height,
		"pieceSize":  view.PieceSize,
		"pieceY":     view.PieceY,
		"expiresIn":  view.ExpiresIn,
	}
	// 仅测试配置会返回正确偏移量，生产环境不会下发。
	if debug {
		payload["debugOffset"] = targetX
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleCaptchaVerify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Offset int    `json:"offset"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	token, err := s.captcha.Verify(body.ID, body.Offset)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if wait, allowed := s.loginAllowed(r); !allowed {
		seconds := int(wait.Seconds() + 0.999)
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("登录失败次数过多，请 %d 秒后再试", seconds))
		return
	}

	var body struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		CaptchaToken string `json:"captchaToken"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// 每次登录都必须携带滑块验证通过后签发的一次性 token。
	// token 在密码校验之前消费，失败后必须重新完成滑块验证。
	if !s.captcha.ConsumeToken(body.CaptchaToken) {
		writeError(w, http.StatusBadRequest, errors.New("请先完成滑块验证"))
		return
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	usernameOK := subtle.ConstantTimeCompare([]byte(body.Username), []byte(cfg.Username)) == 1
	passwordOK := subtle.ConstantTimeCompare([]byte(body.Password), []byte(cfg.Password)) == 1
	if !usernameOK || !passwordOK {
		s.recordLoginFailure(r)
		writeError(w, http.StatusUnauthorized, errors.New("用户名或密码错误"))
		return
	}
	s.clearLoginFailures(r)

	// 访问 token + 刷新 token 都用持久化密钥签名：应用重启后 token 仍然有效，
	// 访问 token 过期时前端用 refresh cookie 静默续期。
	s.issueSessionCookies(w, r, cfg.Username)
	writeJSON(w, http.StatusOK, map[string]any{"username": cfg.Username})
}

// handleRefresh 用 refresh token 换取新的访问 token。
// refresh cookie 只发送到 /api/v1/auth 路径，降低暴露面。
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if err := verifySameOrigin(r); err != nil {
		writeError(w, http.StatusForbidden, err)
		return
	}
	cookie, err := r.Cookie(refreshCookieName)
	if err != nil {
		s.clearSessionCookies(w)
		writeError(w, http.StatusUnauthorized, errors.New("登录状态已失效，请重新登录"))
		return
	}
	claims, ok := s.verifySession(cookie.Value, "refresh")
	if !ok {
		s.clearSessionCookies(w)
		writeError(w, http.StatusUnauthorized, errors.New("登录状态已失效，请重新登录"))
		return
	}
	s.issueSessionCookies(w, r, claims.Username)
	writeJSON(w, http.StatusOK, map[string]any{"username": claims.Username})
}

func loginClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// 反向代理 / 内网穿透（frp 默认从 127.0.0.1 连入）会让所有外部用户
	// 共用同一个限流桶。只有当直连方是本机回环地址时才采信代理写入的
	// 客户端地址，避免公网客户端伪造 X-Forwarded-For 绕过暴力破解限流。
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); first != "" {
				return first
			}
		}
		if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
			return real
		}
	}
	return host
}

func (s *Server) loginAllowed(r *http.Request) (time.Duration, bool) {
	ip := loginClientIP(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for addr, attempt := range s.loginAttempts {
		if now.Sub(attempt.LastFailure) > 30*time.Minute && now.After(attempt.BlockedUntil) {
			delete(s.loginAttempts, addr)
		}
	}
	attempt := s.loginAttempts[ip]
	if attempt == nil || now.After(attempt.BlockedUntil) {
		return 0, true
	}
	return time.Until(attempt.BlockedUntil), false
}

func (s *Server) recordLoginFailure(r *http.Request) {
	ip := loginClientIP(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	attempt := s.loginAttempts[ip]
	if attempt == nil {
		attempt = &loginAttempt{}
		s.loginAttempts[ip] = attempt
	}
	// 距离上次失败超过 10 分钟时重新计数，避免误伤正常用户。
	if now.Sub(attempt.LastFailure) > 10*time.Minute {
		attempt.Failures = 0
	}
	attempt.Failures++
	attempt.LastFailure = now
	if attempt.Failures >= maxLoginFailures {
		attempt.BlockedUntil = now.Add(loginBlockDuration)
		attempt.Failures = 0
	}
}

func (s *Server) clearLoginFailures(r *http.Request) {
	ip := loginClientIP(r)
	s.mu.Lock()
	delete(s.loginAttempts, ip)
	s.mu.Unlock()
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookies(w)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	if info == nil {
		writeError(w, http.StatusUnauthorized, errors.New("未登录"))
		return
	}
	if info.IsWeb {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"kind":          "web",
			"username":      info.Username,
			"permission":    settings.PermissionAdmin,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"kind":          "key",
		"name":          info.Key.Name,
		"permission":    info.Key.Permission,
	})
}

// ---------- 聚合数据 ----------

type bootstrapResponse struct {
	Settings     settings.Settings        `json:"settings"`
	HostInfo     *hyperv.HostInfo         `json:"hostInfo,omitempty"`
	HostError    string                   `json:"hostError,omitempty"`
	VMError      string                   `json:"vmError,omitempty"`
	VMCount      int                      `json:"vmCount"`
	RunningCount int                      `json:"runningCount"`
	IsAdmin      bool                     `json:"isAdmin"`
	DataDir      string                   `json:"dataDir"`
	API          Status                   `json:"api"`
	Tunnel       tunnel.Status            `json:"tunnel"`
	TaskStats    tasks.Stats              `json:"taskStats"`
	Capabilities *hyperv.HostCapabilities `json:"capabilities,omitempty"`
	AppVersion   string                   `json:"appVersion"`
	WailsVersion string                   `json:"wailsVersion"`
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	current, err := s.backend.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	appVersion, wailsVersion := s.backend.GetVersions()
	response := bootstrapResponse{
		Settings:     settings.Masked(*current),
		IsAdmin:      s.backend.IsAdmin(),
		DataDir:      s.backend.GetDataDirectory(),
		API:          s.Status(),
		Tunnel:       s.backend.GetTunnelStatus(),
		TaskStats:    s.backend.GetTaskStats(),
		AppVersion:   appVersion,
		WailsVersion: wailsVersion,
	}
	if info, err := s.backend.GetHostInfo(); err == nil {
		response.HostInfo = info
	} else {
		response.HostError = err.Error()
	}
	response.Capabilities = s.backend.GetCapabilities()
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	current, err := s.backend.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, settings.Masked(*current))
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	var value settings.Settings
	if err := decodeJSON(w, r, &value); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.backend.SaveSettings(value)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, settings.Masked(*saved))
}

// handleApplyWebTLS 为网页控制台申请 Let's Encrypt 证书。
// 证书只写入磁盘，不会立刻切换监听；前端随后保存"启用 HTTPS"再重启服务。
func (s *Server) handleApplyWebTLS(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Domain        string `json:"domain"`
		Email         string `json:"email"`
		DirectoryURL  string `json:"directoryUrl"`
		ChallengePort int    `json:"challengePort"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := s.ObtainCertificate(r.Context(), CertificateRequest{
		Domain:        body.Domain,
		Email:         body.Email,
		DirectoryURL:  body.DirectoryURL,
		ChallengePort: body.ChallengePort,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// ---------- 主机 ----------

// handleListDirectory 列出本机目录，供网页端选择虚拟机目录、镜像和 ISO。
// 只读，不创建或删除任何文件。不传 path 时返回盘符列表，方便选择其他磁盘。
func (s *Server) handleListDirectory(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		IsDir bool   `json:"isDir"`
		Size  int64  `json:"size,omitempty"`
	}

	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"path":    "",
			"parent":  "",
			"entries": listDriveEntries(),
		})
		return
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !info.IsDir() {
		writeError(w, http.StatusBadRequest, errors.New("路径不是目录"))
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	items := make([]entry, 0, len(entries))
	for _, item := range entries {
		child := filepath.Join(path, item.Name())
		size := int64(0)
		if childInfo, statErr := item.Info(); statErr == nil {
			size = childInfo.Size()
		}
		items = append(items, entry{Name: item.Name(), Path: child, IsDir: item.IsDir(), Size: size})
	}
	parent := filepath.Dir(path)
	// 盘符根目录的上一级不再有实际路径，清空让前端禁用“上一级”。
	if parent == path || parent == "." {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    path,
		"parent":  parent,
		"entries": items,
	})
}

// listDriveEntries 返回本机可用盘符，作为网页端目录浏览的起点。
func listDriveEntries() []map[string]any {
	var items []map[string]any
	for code := 'A'; code <= 'Z'; code++ {
		root := string(code) + `:\`
		if _, err := os.Stat(root); err != nil {
			continue
		}
		items = append(items, map[string]any{
			"name":  root,
			"path":  root,
			"isDir": true,
		})
	}
	if items == nil {
		items = []map[string]any{}
	}
	return items
}

func (s *Server) handleSkill(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	base := scheme + "://" + r.Host
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="hyperv-vm-api-skill.md"`)
	_, _ = fmt.Fprintf(w, skillTemplate, base)
}

const skillTemplate = `# Hyper-V 虚拟机管理助手 API 技能包

Base URL: %s
认证头: Authorization: Bearer <API_KEY>
Content-Type: application/json

## 规则

- 应用只管理运行它的这一台 Windows 主机，所有接口都作用于本机，不需要也不支持 hostId。
- 新建、克隆、编辑、删除、电源操作都是异步任务，返回 202 和 task.id；用 GET /api/v1/tasks/{id} 轮询，status 为 queued/running/succeeded/failed/canceled。
- 路径参数中的虚拟机名称需要 URL 编码。
- 目录、镜像、ISO 必须使用本机上的绝对路径。
- 电源 action：start | stop | turnoff | save | pause | resume | restart。
- 删除虚拟机默认只删配置；需要同时删文件时传 deleteFiles=true。
- API Key 权限：read 只能查询；write 可以提交任务；admin 还可以修改设置和 API Key。

## 常用接口

### 查询
- GET /api/v1/health
- GET /api/v1/bootstrap
- GET /api/v1/host
- GET /api/v1/capabilities
- GET /api/v1/capacity
- GET /api/v1/vms?summary=1              轻量列表（轮询/自动刷新用）
- GET /api/v1/vms/{name}
- GET /api/v1/vms/{name}/suggest-clone-path
- GET /api/v1/vms/{name}/console/check 浏览器远程桌面预检，返回虚拟机 RDP 地址
- GET /api/v1/switches
- GET /api/v1/nat
- GET /api/v1/portforwards
- GET /api/v1/tasks?limit=100
- GET /api/v1/tasks/{id}

### 新建虚拟机
POST /api/v1/vms
{
  "name": "win11-test",
  "generation": 2,
  "directory": "D:\VMs",
  "memory": {"startupMB":4096,"dynamic":false,"minimumMB":1024,"maximumMB":8192},
  "cpuCount": 4,
  "switchName": "Default Switch",
  "bandwidthMbps": 100,
  "diskMode": "differencing",
  "diskType": "dynamic",
  "diskDirectory": "",
  "imagePath": "D:\Images\win11.vhdx",
  "diskSizeGB": 60,
  "isoPath": "D:\Images\win11.iso",
  "disableCheckpoints": true,
  "nestedVirtualization": false
}

### 克隆 / 编辑 / 删除 / 电源
- POST /api/v1/vms/{name}/clone
- PATCH /api/v1/vms/{name}
- DELETE /api/v1/vms/{name}?deleteFiles=false
- POST /api/v1/vms/{name}/power  {"action":"start"}

### 快照（检查点）
- GET  /api/v1/vms/{name}/checkpoints            列出快照（按创建时间倒序）
- POST /api/v1/vms/{name}/checkpoints            {"action":"create|restore|delete","name":"clean","description":"可选"}
  创建可在虚拟机运行时执行；恢复会丢弃创建快照后的磁盘改动，需要先关机。

### 虚拟机模板
- GET    /api/v1/templates                          模板列表
- POST   /api/v1/templates                          新增或更新模板（带 id 为更新）
- DELETE /api/v1/templates/{id}                     删除模板
- POST   /api/v1/templates/{id}/deploy              {"count":3,"namePrefix":"web"}
  按模板批量创建，返回 202 与 {"total":3,"tasks":[{"taskId","name"}],"errors":[{"name","reason"}]}。
  count 上限 50；部分失败会在 errors 中逐条说明，不影响其他条目。

### 租期与自动回收
对接付费平台的核心能力：开通即设置到期时间，到期自动停机，宽容期结束后可自动删除。

- POST   /api/v1/provision                 一键开通（建机 + 设置租期）
  请求：{"templateId":"tpl-1","name":"web-001","days":30,"graceDays":3,
         "autoDelete":true,"start":true,"externalId":"ORDER-123"}
  返回 202：{"taskId":"...","vmName":"web-001","lease":{...},"startTaskId":"..."}
  write 权限即可调用；autoDelete 默认 false，需显式开启才会删除磁盘。
- GET    /api/v1/leases                    租期列表（status 按当前时间实时推导）
- POST   /api/v1/leases                    新增或更新租期（管理员权限）
  字段：vmName、expiresAt（RFC3339）、graceDays、autoDelete、externalId、note
- POST   /api/v1/leases/{id}/renew         续费 {"days":30}（管理员权限）
  已过期的记录从当前时间开始计算，不会续完仍然过期。
- DELETE /api/v1/leases/{id}               停止自动管理（不删除虚拟机，管理员权限）
- GET    /api/v1/vms/{name}/lease          按虚拟机查询租期，没有则 404

状态机：active（使用中）→ grace（已到期、已关机、宽容期内）
      → reclaiming（提交删除）→ reclaimed（已删除）。
宽容期内续费可回到 active；autoDelete=false 时停在 grace，由人工处理。

### 资源指标
- GET /api/v1/metrics                  所有虚拟机的最新采样 {"updatedAt","error","items":{"<vm>":{...}}}
- GET /api/v1/vms/{name}/metrics       单机历史采样（最近 10 分钟，5 秒一个点）
  采样来自 Measure-VM；Hyper-V 不可用时 error 给出可读原因，items 为空。

### 环境检查
- GET /api/v1/environment              环境检查（结果缓存 30 秒）
- GET /api/v1/environment?refresh=1    跳过缓存强制重检
- POST /api/v1/environment/install-hyperv  {"restart":false} 启用 Hyper-V（管理员权限）

### 浏览器远程桌面（WebSocket）
- GET /api/v1/vms/{name}/console/check          预检，返回 {"address":"192.168.x.x:3389"}
- GET /api/v1/vms/{name}/console                升级为 WebSocket，承载 RDCleanPath + RDP 字节流
  中转由本服务直连虚拟机 3389，不需要另配端口转发；需要 write 及以上权限。

### 端口转发
- GET /api/v1/portforwards
- POST /api/v1/portforwards
- DELETE /api/v1/portforwards/{id}
- POST /api/v1/portforwards/{id}/restart
- POST /api/v1/portforwards/reconcile

### 任务
- POST /api/v1/tasks/{id}/cancel
- POST /api/v1/tasks/clear

## 推荐工作流

1. GET /api/v1/vms?summary=1 确认名称不冲突，并读取虚拟机网络与磁盘信息。
2. 需要时 GET /api/v1/capabilities 确认宿主机支持嵌套虚拟化、TPM 等高级配置。
3. POST /api/v1/vms 或 /api/v1/vms/{name}/clone 提交任务。
4. 轮询 GET /api/v1/tasks/{id}，直到 succeeded 或 failed；失败时读取 error 与 logs。
`

// ---------- 虚拟机 ----------

func (s *Server) handleListVMs(w http.ResponseWriter, r *http.Request) {
	summary := r.URL.Query().Get("summary")
	wantsSummary := summary == "1" || strings.EqualFold(summary, "true")
	var (
		vms []hyperv.VM
		err error
	)
	if wantsSummary {
		if r.URL.Query().Get("refresh") == "1" {
			vms, err = s.backend.RefreshVMSummaries()
		} else {
			vms, err = s.backend.ListVMSummaries()
		}
	} else {
		vms, err = s.backend.ListVMs()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": vms})
}

func (s *Server) handleSuggestClonePath(w http.ResponseWriter, r *http.Request) {
	dir, err := s.backend.SuggestCloneDirectory(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"directory": dir})
}

// handleVMThumbnail 返回虚拟机当前画面的 PNG。桌面端和网页端共用同一套
// Hyper-V WMI 实现；旧版服务端没有这个方法时返回 501，前端会显示占位图。
func (s *Server) handleVMThumbnail(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.backend.(interface {
		GetVMThumbnail(name string) ([]byte, error)
	})
	if !ok {
		writeError(w, http.StatusNotImplemented, errors.New("当前服务端不支持虚拟机缩略图"))
		return
	}
	data, err := provider.GetVMThumbnail(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleCreateVM(w http.ResponseWriter, r *http.Request) {
	var req hyperv.CreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	task, err := s.backend.SubmitCreate(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

func (s *Server) handleCloneVM(w http.ResponseWriter, r *http.Request) {
	var req hyperv.CloneRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req.SourceName = r.PathValue("name")
	task, err := s.backend.SubmitClone(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

// handleReplaceDisks 用请求体里的源虚拟机硬盘覆盖路径里的目标虚拟机。
func (s *Server) handleReplaceDisks(w http.ResponseWriter, r *http.Request) {
	var req hyperv.ReplaceDisksRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req.TargetName = r.PathValue("name")
	task, err := s.backend.SubmitReplaceDisks(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

func (s *Server) handleEditVM(w http.ResponseWriter, r *http.Request) {
	var req hyperv.EditRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	task, err := s.backend.SubmitEdit(r.PathValue("name"), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

func (s *Server) handleDeleteVM(w http.ResponseWriter, r *http.Request) {
	deleteFiles := false
	if value := r.URL.Query().Get("deleteFiles"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("deleteFiles 必须是 true 或 false"))
			return
		}
		deleteFiles = parsed
	}
	task, err := s.backend.SubmitDelete(r.PathValue("name"), deleteFiles)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

func (s *Server) handlePower(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	task, err := s.backend.SubmitPower(r.PathValue("name"), body.Action)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

func (s *Server) handleSaveTemplate(w http.ResponseWriter, r *http.Request) {
	var item template.Template
	if err := decodeJSON(w, r, &item); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.backend.SaveTemplate(item)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeployTemplate(w http.ResponseWriter, r *http.Request) {
	var req template.DeployRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// 路径参数优先于请求体，避免两者不一致时行为难以预测。
	req.TemplateID = r.PathValue("id")
	result, err := s.backend.DeployTemplate(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// 全部失败时返回 400，让调用方不必解析中文错误发现"一台都没建成"。
	if len(result.Tasks) == 0 && len(result.Errors) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  fmt.Sprintf("全部 %d 台创建失败：%s", len(result.Errors), result.Errors[0].Reason),
			"result": result,
		})
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

// handleCheckpoint 提交快照任务：创建、恢复或删除。
func (s *Server) handleCheckpoint(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action      string `json:"action"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	task, err := s.backend.SubmitCheckpoint(hyperv.CheckpointRequest{
		VMName:      r.PathValue("name"),
		Action:      body.Action,
		Name:        body.Name,
		Description: body.Description,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeAccepted(w, task)
}

// handleGetVMCredential 返回一台虚拟机的完整登录凭据（含密码）。
// 该接口只允许管理员级别的会话或 API Key 访问，响应禁止缓存。
func (s *Server) handleGetVMCredential(w http.ResponseWriter, r *http.Request) {
	secret, err := s.backend.GetVMCredential(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, secret)
}

// handleSaveVMCredential 保存/更新虚拟机登录凭据。
// password 留空表示沿用已保存的密码，只更新用户名或域。
func (s *Server) handleSaveVMCredential(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Domain   string `json:"domain"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	view, err := s.backend.SaveVMCredential(r.PathValue("name"), body.Username, body.Domain, body.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// handleVMConsole 把浏览器的 WebSocket 变成虚拟机 RDP 的字节流通道。
//
// 连接前先解析虚拟机当前 IPv4，固定连接 3389 端口，避免该接口被当作
// 任意端口的中转器。真正的协议握手在 internal/rdp 中完成。
func (s *Server) handleVMConsole(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	networkName := r.URL.Query().Get("network")
	address, err := s.backend.ResolveVMRDPAddress(name, networkName)
	if err != nil {
		applog.Info("远程桌面无法解析 %s 的地址: %v", name, err)
		// WebSocket 握手之前可以直接返回普通 HTTP 错误，前端能读到状态码。
		writeError(w, http.StatusConflict, err)
		return
	}
	target, err := rdp.ParseDestination(address)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// 网页控制台与 API 同源；反向代理可能改写 Host，交由 withAuth 的
		// 会话 Cookie 做鉴权，这里不再按 Origin 二次限制。
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	applog.Info("浏览器远程桌面已连接：%s → %s", name, target.Addr())
	if err := rdp.Relay(conn, target); err != nil {
		applog.Warn("浏览器远程桌面结束（%s）: %v", name, err)
	}
}

// ---------- 网络 ----------

func (s *Server) handleListSwitches(w http.ResponseWriter, r *http.Request) {
	switches, err := s.backend.ListSwitches()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": switches})
}

func (s *Server) handleCreateSwitch(w http.ResponseWriter, r *http.Request) {
	var req hyperv.CreateSwitchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.backend.CreateSwitch(req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"name": req.Name})
}

func (s *Server) handleRemoveSwitch(w http.ResponseWriter, r *http.Request) {
	if err := s.backend.RemoveSwitch(r.PathValue("name")); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- 任务 ----------

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if value := r.URL.Query().Get("limit"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	items, err := s.backend.ListTasks(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.backend.GetTask(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	task, err := s.backend.GetTask(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.backend.CancelTask(task.ID); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
}

// ---------- 通用 ----------

func bearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(header), "bearer ") {
		return strings.TrimSpace(header[7:])
	}
	return ""
}

func randomHex(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// ---------- 端口转发 / 独立穿透配置（网页端） ----------

func (s *Server) handleListAPIKeysWeb(w http.ResponseWriter, r *http.Request) {
	keys, err := s.backend.ListAPIKeysWeb()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

// apiKeyWebBody 是网页端新增/编辑 API Key 的请求体。
// 前端编辑时会带上 id（与桌面端结构一致），这里一并接受并忽略，
// 否则 DisallowUnknownFields 会直接返回 400。
type apiKeyWebBody struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name"`
	Permission string `json:"permission"`
}

func (s *Server) handleCreateAPIKeyWeb(w http.ResponseWriter, r *http.Request) {
	var body apiKeyWebBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	key, err := s.backend.CreateAPIKeyWeb(body.Name, body.Permission)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, key)
}

func (s *Server) handleUpdateAPIKeyWeb(w http.ResponseWriter, r *http.Request) {
	var body apiKeyWebBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	key, err := s.backend.UpdateAPIKeyWeb(r.PathValue("id"), body.Name, body.Permission)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, key)
}

func (s *Server) handleDeleteAPIKeyWeb(w http.ResponseWriter, r *http.Request) {
	if err := s.backend.DeleteAPIKeyWeb(r.PathValue("id")); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRegenerateAPIKeyWeb(w http.ResponseWriter, r *http.Request) {
	key, err := s.backend.RegenerateAPIKeyTokenWeb(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, key)
}

func (s *Server) handleSaveTunnelProfile(w http.ResponseWriter, r *http.Request) {
	var profile settings.TunnelProfile
	if err := decodeJSON(w, r, &profile); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.backend.SaveTunnelProfile(profile)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, settings.Masked(*saved))
}

func (s *Server) handleRemoveTunnelProfile(w http.ResponseWriter, r *http.Request) {
	saved, err := s.backend.RemoveTunnelProfile(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, settings.Masked(*saved))
}

func (s *Server) handleRestartTunnelProfile(w http.ResponseWriter, r *http.Request) {
	status, err := s.backend.RestartTunnelProfile(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleSaveTunnelProxy(w http.ResponseWriter, r *http.Request) {
	var proxy settings.TunnelProfileProxy
	if err := decodeJSON(w, r, &proxy); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.backend.SaveTunnelProfileProxy(r.PathValue("id"), proxy)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, settings.Masked(*saved))
}

func (s *Server) handleRemoveTunnelProxy(w http.ResponseWriter, r *http.Request) {
	saved, err := s.backend.RemoveTunnelProfileProxy(r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, settings.Masked(*saved))
}

func (s *Server) handleParseTunnelConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	parsed, err := s.backend.ParseTunnelConfig(body.Text)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, parsed)
}

func (s *Server) handleProbeTunnelServer(w http.ResponseWriter, r *http.Request) {
	var profile settings.TunnelProfile
	if err := decodeJSON(w, r, &profile); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := s.backend.ProbeTunnelServer(profile)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleSavePortForward(w http.ResponseWriter, r *http.Request) {
	var rule portforward.Rule
	if err := decodeJSON(w, r, &rule); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.backend.SavePortForward(rule)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleRemovePortForward(w http.ResponseWriter, r *http.Request) {
	saved, err := s.backend.RemovePortForward(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleRestartPortForward(w http.ResponseWriter, r *http.Request) {
	saved, err := s.backend.RestartPortForward(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("请求体不是合法的 JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	message := humanizeError(err)
	if message == "" {
		message = "未知错误"
	}
	// 对外只给可读文案，但原文必须进日志：否则用户看到"Hyper-V 命令执行失败"
	// 时，日志里找不到任何对应记录，无法定位是哪个脚本出的问题。
	if err != nil && message != err.Error() {
		applog.Warn("API 错误（对外已美化）%d: %v", status, err)
	}
	writeJSON(w, status, map[string]string{"error": message})
}

// extractQuotedOrWord 从 PowerShell 错误里取出被引用的命令名。
// 兼容中文引号“”和英文引号""、”。
func extractQuotedOrWord(text, after string) string {
	idx := strings.Index(text, after)
	if idx < 0 {
		idx = 0
	}
	segment := []rune(text[idx:])

	// 依次尝试全角引号与半角引号；取最先出现且内容像命令名的那个。
	bestStart := -1
	bestName := ""
	for _, pair := range [][2]rune{
		{'“', '”'},
		{'"', '"'},
	} {
		open := -1
		for i, r := range segment {
			if r == pair[0] {
				open = i
				break
			}
		}
		if open < 0 || open+1 >= len(segment) {
			continue
		}
		close := -1
		for i := open + 1; i < len(segment); i++ {
			if segment[i] == pair[1] {
				close = i
				break
			}
		}
		if close <= open+1 {
			continue
		}
		name := strings.TrimSpace(string(segment[open+1 : close]))
		if name == "" || len(name) > 60 || !looksLikeCmdlet(name) {
			continue
		}
		if bestStart < 0 || open < bestStart {
			bestStart = open
			bestName = name
		}
	}
	return bestName
}

// looksLikeCmdlet 判断字符串是否像 PowerShell 命令名，
// 避免把中文说明文字误当成命令。
func looksLikeCmdlet(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// 用户能理解并据此行动的说明。原始错误仍然通过应用日志保留，
// 这里只负责对外文案。
// isActionableChinese 判断错误信息是否已经是一条可直接展示的中文说明。
//
// 我们自己抛出的业务错误都满足三个特征：含中文、含明确的处置动词
// （请、先、然后、建议、可以等），且不含 PowerShell 的英文报错特征。
// 满足时不应再做关键词改写——改写的结果通常更笼统。
func isActionableChinese(text string) bool {
	hasChinese := false
	for _, r := range text {
		if r >= 0x4e00 && r <= 0x9fff {
			hasChinese = true
			break
		}
	}
	if !hasChinese {
		return false
	}
	// 原始 PowerShell/系统错误在这里会被拦下，交给下面的规则翻译。
	for _, loud := range []string{
		"无法将", "项识别为", "CategoryInfo", "FullyQualifiedErrorId",
		"At line:", "Exception", "exit status", "无法解析 PowerShell",
		"Microsoft-Hyper-V", "Get-", "Set-", "Add-", "Remove-", "Enable-",
		"Install-WindowsFeature", "not recognized", "Access is denied",
		"系统找不到指定的",
	} {
		if strings.Contains(text, loud) {
			return false
		}
	}
	// 已经是给人看的说明：带引导动词或句末标点。
	for _, hint := range []string{
		"请", "先", "然后", "建议", "可以", "需要", "不要", "无法", "必须", "或",
	} {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

// humanizeError 把底层实现细节（os / PowerShell / JSON 解析）翻译成
// 用户能理解并据此行动的说明。原始错误仍然通过应用日志保留，
// 这里只负责对外文案。
func humanizeError(err error) string {
	if err == nil {
		return ""
	}
	raw := strings.TrimSpace(err.Error())
	if raw == "" {
		return ""
	}

	// 我们自己写的业务错误本来就是给人看的中文说明，直接放行。
	// 否则下面的关键词匹配（例如 "Hyper-V 组件"、"找不到"）会把
	// 更具体的指引替换成更笼统的一句话，反而降低可操作性。
	// 判断依据：不含 ASCII 英文句子、且带有中文可操作词汇。
	if isActionableChinese(raw) {
		return raw
	}

	// 文件系统错误：权限和路径是最常见的两类。
	switch {
	case errors.Is(err, os.ErrPermission) ||
		strings.Contains(raw, "Access is denied") ||
		strings.Contains(raw, "拒绝访问"):
		return "没有访问权限。请确认文件或目录可读写，或用管理员身份运行后再试。"
	case errors.Is(err, os.ErrNotExist) ||
		strings.Contains(raw, "系统找不到指定的"):
		return "文件或目录不存在，请检查路径是否正确。"
	}

	// PowerShell 执行失败：区分"命令不存在/模块缺失"和一般执行失败，
	// 这两种情况下用户的处理方式完全不同。
	switch {
	case strings.Contains(raw, "无法将") && strings.Contains(raw, "项识别为"):
		// 例如：无法将“Get-VMNetworkAdapter”项识别为 cmdlet、函数、脚本文件...
		cmd := extractQuotedOrWord(raw, "无法将")
		if cmd != "" {
			return fmt.Sprintf(
				"当前系统缺少 Hyper-V 命令「%s」，通常是 Hyper-V 组件未安装（家庭版不支持），或服务端不是管理员权限。请先在“环境检查”页按提示完成安装并重启。",
				cmd,
			)
		}
		return "当前系统缺少必要的 Hyper-V 命令。通常是 Hyper-V 组件未安装，或服务端不是管理员权限。请在“环境检查”页按提示处理。"
	// 只匹配 PowerShell/DISM 的原始英文报错。不要用 "Hyper-V 组件" 这类
	// 中文短语做判断：我们自己的错误提示里就含有这个词，会被误判成
	// "组件未安装"并覆盖掉原本更具体的说明。
	case strings.Contains(raw, "Microsoft-Hyper-V") ||
		strings.Contains(raw, "Hyper-V Platform") ||
		strings.Contains(raw, "Hyper-V 平台"):
		return "Hyper-V 组件未安装或未启用。请在“环境检查”页按提示启用，然后重启电脑。"
	}

	// PowerShell 执行失败的原始退出码对用户没有意义。
	if strings.Contains(raw, "PowerShell 执行失败") || strings.Contains(raw, "exit status") {
		return "Hyper-V 命令执行失败。请确认 Hyper-V 服务正常运行、当前进程拥有管理员权限，然后重试。"
	}
	if strings.Contains(raw, "无法解析 PowerShell 输出") || strings.Contains(raw, "无法解析") && strings.Contains(raw, "base64") {
		return "Hyper-V 返回了无法识别的数据。请重启 Hyper-V 管理服务（vmms）后重试。"
	}

	// 请求体解析错误暴露的是 Go 的结构体细节。
	if strings.Contains(raw, "json: unknown field") {
		field := raw[strings.Index(raw, "unknown field")+len("unknown field"):]
		field = strings.Trim(field, " \t\"")
		if field != "" {
			return fmt.Sprintf("请求包含无法识别的字段「%s」。请刷新页面后重试；如果仍失败，说明前端与后端版本不一致。", field)
		}
		return "请求包含无法识别的字段，请刷新页面后重试。"
	}
	if strings.Contains(raw, "invalid character") || strings.Contains(raw, "unexpected EOF") ||
		strings.Contains(raw, "cannot unmarshal") {
		return "请求格式不正确，请刷新页面后重试。"
	}
	if strings.Contains(raw, "http: request body too large") {
		return "提交的内容过大，请减少参数后再试。"
	}

	// 网络类错误。
	if strings.Contains(raw, "i/o timeout") || strings.Contains(raw, "context deadline exceeded") {
		return "操作超时。宿主机可能负载较高，请稍后重试。"
	}
	if strings.Contains(raw, "connection refused") || strings.Contains(raw, "no route to host") {
		return "无法连接到目标，请确认目标服务正在运行。"
	}

	return raw
}

func writeAccepted(w http.ResponseWriter, task *tasks.Task) {
	if task == nil {
		writeError(w, http.StatusInternalServerError, errors.New("任务创建失败"))
		return
	}
	w.Header().Set("Location", "/api/v1/tasks/"+task.ID)
	writeJSON(w, http.StatusAccepted, task)
}
