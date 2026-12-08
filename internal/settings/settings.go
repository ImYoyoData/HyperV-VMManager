package settings

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// API Key 权限等级。
const (
	PermissionRead  = "read"
	PermissionWrite = "write"
	PermissionAdmin = "admin"
)

// settingsVersion 记录配置结构版本，用于一次性迁移旧默认值。
const settingsVersion = 1

// APIConfig 是旧版单 Token API 配置，仅用于配置迁移。
type APIConfig struct {
	Enabled       bool   `json:"enabled"`
	ListenAddress string `json:"listenAddress"`
	Port          int    `json:"port"`
	Token         string `json:"token"`
}

// WebConfig 是内置网页控制台 / HTTP API 的配置。
type WebConfig struct {
	Enabled       bool   `json:"enabled"`
	ListenAddress string `json:"listenAddress"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	// TLS 相关配置。TLSMode 为 auto 时使用 Let's Encrypt 自动申请，
	// 为 manual 时读取 TLSCertFile / TLSKeyFile。TLSEnabled 只表示
	// 用户希望启用 HTTPS，证书配置失败时服务端会退回 HTTP 并在状态里说明。
	TLSEnabled      bool   `json:"tlsEnabled"`
	TLSMode         string `json:"tlsMode"`
	TLSDomain       string `json:"tlsDomain"`
	TLSEmail        string `json:"tlsEmail"`
	TLSCertFile     string `json:"tlsCertFile"`
	TLSKeyFile      string `json:"tlsKeyFile"`
	TLSDirectoryURL string `json:"tlsDirectoryUrl"`
	// TLSChallengePort 是本机 HTTP-01 验证端口，默认 80。
	// 通过内网穿透暴露时，把公网 80 映射到本机这个端口即可。
	TLSChallengePort int `json:"tlsChallengePort"`
}

// TunnelConfig 是内置 frp 客户端（内网穿透）的配置。
// frp 以 Go 库的形式编译进应用，不需要额外安装 frpc.exe。
type TunnelConfig struct {
	Enabled    bool   `json:"enabled"`
	ServerAddr string `json:"serverAddr"`
	ServerPort int    `json:"serverPort"`
	User       string `json:"user,omitempty"`
	Token      string `json:"token"`
	Protocol   string `json:"protocol"` // tcp | kcp | quic | websocket | wss
	ProxyName  string `json:"proxyName"`
	RemotePort int    `json:"remotePort"` // 网页控制台在 frps 上的端口，0 表示随机
	// DisableWebProxy 为 true 时只使用 Mappings 中的代理，不再自动暴露网页控制台。
	DisableWebProxy bool `json:"disableWebProxy,omitempty"`
	// TLSEnable 对应 frpc 的 transport.tls.enable；nil 表示使用 frp 默认值（开启）。
	TLSEnable *bool `json:"tlsEnable,omitempty"`
	// DisableCustomTLSFirstByte 对应 transport.tls.disableCustomTLSFirstByte；
	// nil 表示使用 frp 默认值（禁用自定义首字节）。
	DisableCustomTLSFirstByte *bool           `json:"disableCustomTLSFirstByte,omitempty"`
	Mappings                  []TunnelMapping `json:"mappings,omitempty"`
}

// TunnelMapping 是一条额外的 TCP 端口映射，可指向虚拟机内的服务端口。
type TunnelMapping struct {
	ID         string `json:"id,omitempty"`
	Enabled    bool   `json:"enabled"`
	Name       string `json:"name"`
	LocalIP    string `json:"localIP"` // 目标 IP，默认 127.0.0.1
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"` // 0 表示由 frps 随机分配
}

// TunnelProfileProxy 是独立穿透配置中的单个代理。
type TunnelProfileProxy struct {
	Name       string `json:"name"`
	Type       string `json:"type"` // 当前仅支持 tcp
	LocalIP    string `json:"localIP"`
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"`
}

// TunnelProfile 是一条独立的 frpc 客户端配置。
// 每条配置拥有自己的 frps 地址、user、token、TLS 和代理，
// 多个 TunnelProfile 可以同时运行，互不影响。
// Managed 表示这条配置由用户在“自建服务器”里手动创建，
// 允许暂时没有任何代理，稍后再逐个添加端口。
type TunnelProfile struct {
	ID                        string               `json:"id"`
	Name                      string               `json:"name"`
	Enabled                   bool                 `json:"enabled"`
	Managed                   bool                 `json:"managed,omitempty"`
	APIPort                   int                  `json:"apiPort,omitempty"`
	AllowPortStart            int                  `json:"allowPortStart,omitempty"`
	AllowPortEnd              int                  `json:"allowPortEnd,omitempty"`
	ServerAddr                string               `json:"serverAddr"`
	ServerPort                int                  `json:"serverPort"`
	User                      string               `json:"user,omitempty"`
	Token                     string               `json:"token"`
	Protocol                  string               `json:"protocol"`
	TLSEnable                 *bool                `json:"tlsEnable,omitempty"`
	DisableCustomTLSFirstByte *bool                `json:"disableCustomTLSFirstByte,omitempty"`
	Proxies                   []TunnelProfileProxy `json:"proxies"`
}

// APIKey 是供自动化脚本使用的 API Key。
type APIKey struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Token      string `json:"token"`
	Permission string `json:"permission"` // read | write | admin
	CreatedAt  string `json:"createdAt,omitempty"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
}

// Settings 是应用级配置，对应原 TUI 脚本的 $defaults。
type Settings struct {
	// SettingsVersion 用于一次性迁移旧版默认值；旧配置文件里没有这个字段。
	SettingsVersion        int    `json:"settingsVersion,omitempty"`
	StorageRoot            string `json:"storageRoot"`
	LogDir                 string `json:"logDir"`
	DefaultGeneration      int    `json:"defaultGeneration"`
	DefaultMemoryStartupMB int64  `json:"defaultMemoryStartupMB"`
	DefaultDynamicMemory   bool   `json:"defaultDynamicMemory"`
	DefaultMemoryMinimumMB int64  `json:"defaultMemoryMinimumMB"`
	DefaultMemoryMaximumMB int64  `json:"defaultMemoryMaximumMB"`
	DefaultCPUCount        int    `json:"defaultCPUCount"`
	DefaultBandwidthMbps   int    `json:"defaultBandwidthMbps"`
	AutoRefreshSeconds     int    `json:"autoRefreshSeconds"`
	Theme                  string `json:"theme"`         // system | light | dark
	CloseBehavior          string `json:"closeBehavior"` // ask | close | tray
	AutoStart              bool   `json:"autoStart"`
	// BootStart 开启后由应用自动创建 Windows 计划任务，在开机时（登录前）
	// 以 SYSTEM 运行后台网页服务；桌面窗口仍然需要登录后才能显示。
	BootStart      bool            `json:"bootStart"`
	Web            WebConfig       `json:"web"`
	Tunnel         TunnelConfig    `json:"tunnel"`
	TunnelProfiles []TunnelProfile `json:"tunnelProfiles,omitempty"`
	APIKeys        []APIKey        `json:"apiKeys,omitempty"`
	API            APIConfig       `json:"api,omitempty"` // 旧版字段，仅迁移使用
}

// Defaults 返回默认配置。网页控制台默认开启，账号 admin，密码随机生成。
func Defaults() Settings {
	return Settings{
		SettingsVersion:        1,
		StorageRoot:            `D:\VMs`,
		DefaultGeneration:      2,
		DefaultMemoryStartupMB: 4096,
		DefaultDynamicMemory:   false,
		DefaultMemoryMinimumMB: 1024,
		DefaultMemoryMaximumMB: 8192,
		DefaultCPUCount:        4,
		DefaultBandwidthMbps:   0,
		AutoRefreshSeconds:     10,
		Theme:                  "system",
		CloseBehavior:          "ask",
		AutoStart:              false,
		Web: WebConfig{
			Enabled:       true,
			ListenAddress: "127.0.0.1",
			Port:          17890,
			Username:      "admin",
			Password:      newSecret(),
		},
		Tunnel: TunnelConfig{
			Enabled:    false,
			ServerPort: 7000,
			Protocol:   "tcp",
			ProxyName:  "hvvm-web",
			RemotePort: 17890,
		},
		APIKeys: []APIKey{defaultAPIKey()},
	}
}

func defaultAPIKey() APIKey {
	return APIKey{
		ID:         newKeyID(),
		Name:       "默认管理员 Key",
		Token:      newToken(),
		Permission: PermissionAdmin,
		CreatedAt:  time.Now().Format(time.RFC3339),
	}
}

func newToken() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func newSecret() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func newKeyID() string {
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return "key-" + hex.EncodeToString(buf)
}

// Store 负责设置的加载与保存。
type Store struct {
	mu       sync.RWMutex
	path     string
	dataDir  string
	settings Settings
}

// dataDirOverride 由 -data-dir 命令行参数设置。
// 开机计划任务以 SYSTEM 运行时，用它可以继续读写当前用户的数据目录，
// 从而恢复端口映射、穿透配置和已保存的账号。
var dataDirOverride string

// SetDataDirOverride 指定应用数据目录。空字符串表示使用默认的
// %AppData%\HyperV-VMManager。
func SetDataDirOverride(dir string) {
	dataDirOverride = strings.TrimSpace(dir)
}

// NewStore 打开（或创建）设置文件。
func NewStore() (*Store, error) {
	dataDir := strings.TrimSpace(dataDirOverride)
	if dataDir == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dataDir = filepath.Join(configDir, "HyperV-VMManager")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	store := &Store{
		path:     filepath.Join(dataDir, "settings.json"),
		dataDir:  dataDir,
		settings: Defaults(),
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	// 日志与任务历史优先放到非系统盘；只有 C 盘时退回 AppData。
	if strings.TrimSpace(store.settings.LogDir) == "" {
		store.settings.LogDir = defaultLogDir(dataDir)
		if err := store.persist(); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(store.settings.LogDir, 0o755); err != nil {
		store.settings.LogDir = filepath.Join(dataDir, "logs")
		if err := os.MkdirAll(store.settings.LogDir, 0o755); err != nil {
			return nil, err
		}
		if err := store.persist(); err != nil {
			return nil, err
		}
	}
	// 旧版本的任务历史原来放在 AppData，首次迁移到新的日志目录。
	legacyTasks := filepath.Join(dataDir, "tasks.json")
	newTasks := filepath.Join(store.settings.LogDir, "tasks.json")
	if _, err := os.Stat(newTasks); os.IsNotExist(err) {
		if data, readErr := os.ReadFile(legacyTasks); readErr == nil {
			_ = os.WriteFile(newTasks, data, 0o600)
		}
	}
	return store, nil
}

// defaultLogDir 选择第一个可写的非系统盘；没有其他盘时使用 AppData\logs。
func defaultLogDir(dataDir string) string {
	for _, letter := range []string{"D", "E", "F", "G", "H", "I", "J"} {
		root := letter + ":\\"
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		dir := filepath.Join(root, "HyperV-VMManager", "logs")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			return dir
		}
	}
	dir := filepath.Join(dataDir, "logs")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s.persist()
		}
		return err
	}

	// 旧版字段检测，用于把单个 API Token 迁移成默认 Key、沿用端口。
	var legacy struct {
		API     *APIConfig `json:"api"`
		Web     *WebConfig `json:"web"`
		APIKeys *[]APIKey  `json:"apiKeys"`
	}
	_ = json.Unmarshal(data, &legacy)

	loaded := Defaults()
	if err := json.Unmarshal(data, &loaded); err != nil {
		_ = os.Rename(s.path, s.path+".corrupt")
		return s.persist()
	}

	// 旧版没有 settingsVersion 字段：把当时的默认带宽 100 Mbps 迁移为
	// 0（不限制）。用户主动设置的其他值保持不变。
	var meta struct {
		SettingsVersion      *int `json:"settingsVersion"`
		DefaultBandwidthMbps *int `json:"defaultBandwidthMbps"`
	}
	_ = json.Unmarshal(data, &meta)
	if meta.SettingsVersion == nil {
		if meta.DefaultBandwidthMbps != nil && *meta.DefaultBandwidthMbps == 100 {
			loaded.DefaultBandwidthMbps = 0
		}
		loaded.SettingsVersion = settingsVersion
	}

	if legacy.Web == nil && legacy.API != nil {
		loaded.Web.Enabled = true
		if strings.TrimSpace(legacy.API.ListenAddress) != "" {
			loaded.Web.ListenAddress = legacy.API.ListenAddress
		}
		if legacy.API.Port > 0 {
			loaded.Web.Port = legacy.API.Port
		}
		if legacy.APIKeys == nil && strings.TrimSpace(legacy.API.Token) != "" {
			key := defaultAPIKey()
			key.Name = "默认管理员 Key"
			key.Token = strings.TrimSpace(legacy.API.Token)
			loaded.APIKeys = []APIKey{key}
		}
	}
	loaded.API = APIConfig{}

	loaded = normalize(loaded)
	s.settings = loaded
	return s.persist()
}

// Get 返回当前设置的副本。
func (s *Store) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.settings
	cp.APIKeys = append([]APIKey(nil), s.settings.APIKeys...)
	cp.TunnelProfiles = cloneTunnelProfiles(s.settings.TunnelProfiles)
	return cp
}

// Save 规范化并保存设置。
// 网页端提交的脱敏设置不会携带密码和 API Key，这里会用当前值补齐，
// 避免普通设置保存操作把密钥清空。
func (s *Store) Save(value Settings) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(value.Web.Password) == "" {
		value.Web.Password = s.settings.Web.Password
	}
	if strings.TrimSpace(value.LogDir) == "" {
		value.LogDir = s.settings.LogDir
	}
	if strings.TrimSpace(value.Tunnel.Token) == "" {
		value.Tunnel.Token = s.settings.Tunnel.Token
	}
	if value.TunnelProfiles == nil {
		value.TunnelProfiles = s.settings.TunnelProfiles
	} else {
		// 网页端拿到的配置是脱敏的（Token 为空），保存时按 ID 补回原 Token，
		// 避免管理端口或修改服务器地址时把密钥清空。
		for i := range value.TunnelProfiles {
			if strings.TrimSpace(value.TunnelProfiles[i].Token) != "" {
				continue
			}
			for _, existing := range s.settings.TunnelProfiles {
				if existing.ID == value.TunnelProfiles[i].ID {
					value.TunnelProfiles[i].Token = existing.Token
					break
				}
			}
		}
	}
	if value.APIKeys == nil {
		value.APIKeys = s.settings.APIKeys
	}
	if value.API.Token == "" {
		value.API.Token = s.settings.API.Token
	}

	value = normalize(value)
	previous := s.settings
	s.settings = value
	if err := s.persistLocked(); err != nil {
		// 写盘失败时回滚内存，避免接口报错但运行中的进程已经用上新配置
		// （例如改了网页密码却没落盘，下次启动又变回去）。
		s.settings = previous
		return Settings{}, err
	}
	return s.GetLockedCopy(), nil
}

// Update 在当前设置上做原子修改（用于 API Key 管理）。
func (s *Store) Update(mutate func(*Settings)) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current := s.settings
	mutate(&current)
	current = normalize(current)
	previous := s.settings
	s.settings = current
	if err := s.persistLocked(); err != nil {
		s.settings = previous
		return Settings{}, err
	}
	return s.GetLockedCopy(), nil
}

func (s *Store) GetLockedCopy() Settings {
	cp := s.settings
	cp.APIKeys = append([]APIKey(nil), s.settings.APIKeys...)
	cp.TunnelProfiles = cloneTunnelProfiles(s.settings.TunnelProfiles)
	return cp
}

// DataDir 返回应用数据目录。
func (s *Store) DataDir() string { return s.dataDir }

// Path 返回设置文件路径。
func (s *Store) Path() string { return s.path }

// TasksPath 返回任务历史文件路径（优先放在日志目录/非系统盘）。
func (s *Store) TasksPath() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dir := s.settings.LogDir
	if strings.TrimSpace(dir) == "" {
		dir = s.dataDir
	}
	return filepath.Join(dir, "tasks.json")
}

func (s *Store) persist() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistLocked()
}

func (s *Store) persistLocked() error {
	data, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func normalize(value Settings) Settings {
	if value.SettingsVersion < settingsVersion {
		value.SettingsVersion = settingsVersion
	}
	value.StorageRoot = strings.TrimSpace(value.StorageRoot)
	value.LogDir = strings.TrimSpace(value.LogDir)
	if value.DefaultGeneration != 1 && value.DefaultGeneration != 2 {
		value.DefaultGeneration = 2
	}
	if value.DefaultMemoryStartupMB < 256 {
		value.DefaultMemoryStartupMB = 4096
	}
	if value.DefaultMemoryMinimumMB < 256 {
		value.DefaultMemoryMinimumMB = 1024
	}
	if value.DefaultMemoryMaximumMB < value.DefaultMemoryStartupMB {
		value.DefaultMemoryMaximumMB = 8192
	}
	if value.DefaultCPUCount < 1 || value.DefaultCPUCount > 128 {
		value.DefaultCPUCount = 4
	}
	if value.DefaultBandwidthMbps < 0 {
		value.DefaultBandwidthMbps = 0
	}
	// 开机后台服务和登录后桌面自启不能同时开启。
	if value.BootStart {
		value.AutoStart = false
	}
	if value.AutoRefreshSeconds < 2 || value.AutoRefreshSeconds > 300 {
		value.AutoRefreshSeconds = 10
	}
	value.Theme = strings.ToLower(strings.TrimSpace(value.Theme))
	switch value.Theme {
	case "system", "light", "dark":
	default:
		value.Theme = "system"
	}
	value.CloseBehavior = strings.ToLower(strings.TrimSpace(value.CloseBehavior))
	switch value.CloseBehavior {
	case "ask", "close", "tray":
	default:
		value.CloseBehavior = "ask"
	}

	value.Web.ListenAddress = strings.TrimSpace(value.Web.ListenAddress)
	if value.Web.ListenAddress == "" {
		value.Web.ListenAddress = "127.0.0.1"
	}
	if value.Web.Port < 1 || value.Web.Port > 65535 {
		value.Web.Port = 17890
	}
	value.Web.Username = strings.TrimSpace(value.Web.Username)
	if value.Web.Username == "" {
		value.Web.Username = "admin"
	}
	value.Web.Password = strings.TrimSpace(value.Web.Password)
	if value.Web.Password == "" {
		value.Web.Password = newSecret()
	}
	value.Web.TLSMode = strings.ToLower(strings.TrimSpace(value.Web.TLSMode))
	if value.Web.TLSMode != "manual" {
		value.Web.TLSMode = "auto"
	}
	value.Web.TLSDomain = strings.TrimSpace(value.Web.TLSDomain)
	value.Web.TLSEmail = strings.TrimSpace(value.Web.TLSEmail)
	value.Web.TLSCertFile = strings.TrimSpace(value.Web.TLSCertFile)
	value.Web.TLSKeyFile = strings.TrimSpace(value.Web.TLSKeyFile)
	value.Web.TLSDirectoryURL = strings.TrimSpace(value.Web.TLSDirectoryURL)
	if value.Web.TLSChallengePort < 1 || value.Web.TLSChallengePort > 65535 {
		value.Web.TLSChallengePort = 80
	}

	value.Tunnel.ServerAddr = strings.TrimSpace(value.Tunnel.ServerAddr)
	value.Tunnel.User = strings.TrimSpace(value.Tunnel.User)
	value.Tunnel.Token = strings.TrimSpace(value.Tunnel.Token)
	if value.Tunnel.ServerPort < 1 || value.Tunnel.ServerPort > 65535 {
		value.Tunnel.ServerPort = 7000
	}
	value.Tunnel.Protocol = strings.ToLower(strings.TrimSpace(value.Tunnel.Protocol))
	switch value.Tunnel.Protocol {
	case "tcp", "kcp", "quic", "websocket", "wss":
	default:
		value.Tunnel.Protocol = "tcp"
	}
	value.Tunnel.ProxyName = strings.TrimSpace(value.Tunnel.ProxyName)
	if value.Tunnel.ProxyName == "" {
		value.Tunnel.ProxyName = "hvvm-web"
	}
	if value.Tunnel.RemotePort < 0 || value.Tunnel.RemotePort > 65535 {
		value.Tunnel.RemotePort = 0
	}

	// 旧版本的“默认 frps 连接”现在统一迁移成独立穿透配置：
	// 网页控制台代理变成一条普通端口，自定义映射逐条转换。
	// 迁移后旧字段全部清空，界面上只保留可管理的连通配置。
	if value.Tunnel.Enabled && strings.TrimSpace(value.Tunnel.ServerAddr) != "" {
		proxies := make([]TunnelProfileProxy, 0, len(value.Tunnel.Mappings)+1)
		if value.Web.Enabled && !value.Tunnel.DisableWebProxy {
			name := NormalizeProxyName(value.Tunnel.ProxyName)
			if name == "" {
				name = "hvvm-web"
			}
			proxies = append(proxies, TunnelProfileProxy{
				Name:       name,
				Type:       "tcp",
				LocalIP:    "127.0.0.1",
				LocalPort:  value.Web.Port,
				RemotePort: value.Tunnel.RemotePort,
			})
		}
		for _, mapping := range value.Tunnel.Mappings {
			if !mapping.Enabled || mapping.LocalPort < 1 || mapping.LocalPort > 65535 {
				continue
			}
			if mapping.RemotePort < 0 || mapping.RemotePort > 65535 {
				continue
			}
			name := NormalizeProxyName(mapping.Name)
			if name == "" {
				name = fmt.Sprintf("proxy-%d", len(proxies)+1)
			}
			localIP := strings.TrimSpace(mapping.LocalIP)
			if localIP == "" {
				localIP = "127.0.0.1"
			}
			proxies = append(proxies, TunnelProfileProxy{
				Name:       name,
				Type:       "tcp",
				LocalIP:    localIP,
				LocalPort:  mapping.LocalPort,
				RemotePort: mapping.RemotePort,
			})
		}
		if len(proxies) > 0 {
			exists := false
			for _, profile := range value.TunnelProfiles {
				if strings.EqualFold(profile.ServerAddr, value.Tunnel.ServerAddr) &&
					profile.ServerPort == value.Tunnel.ServerPort &&
					profile.Token == value.Tunnel.Token {
					exists = true
					break
				}
			}
			if !exists {
				value.TunnelProfiles = append(value.TunnelProfiles, TunnelProfile{
					ID:                        newTunnelProfileID(),
					Name:                      proxies[0].Name,
					Enabled:                   true,
					ServerAddr:                value.Tunnel.ServerAddr,
					ServerPort:                value.Tunnel.ServerPort,
					User:                      value.Tunnel.User,
					Token:                     value.Tunnel.Token,
					Protocol:                  value.Tunnel.Protocol,
					TLSEnable:                 value.Tunnel.TLSEnable,
					DisableCustomTLSFirstByte: value.Tunnel.DisableCustomTLSFirstByte,
					Proxies:                   proxies,
				})
			}
		}
		value.Tunnel.Enabled = false
		value.Tunnel.ServerAddr = ""
		value.Tunnel.User = ""
		value.Tunnel.Token = ""
		value.Tunnel.DisableWebProxy = false
		value.Tunnel.Mappings = nil
		value.Tunnel.TLSEnable = nil
		value.Tunnel.DisableCustomTLSFirstByte = nil
	}

	mappings := make([]TunnelMapping, 0, len(value.Tunnel.Mappings))
	seenMappings := map[string]bool{}
	for _, mapping := range value.Tunnel.Mappings {
		mapping.Name = strings.TrimSpace(mapping.Name)
		mapping.LocalIP = strings.TrimSpace(mapping.LocalIP)
		if mapping.LocalIP == "" {
			mapping.LocalIP = "127.0.0.1"
		}
		if mapping.LocalPort < 1 || mapping.LocalPort > 65535 {
			continue
		}
		if mapping.RemotePort < 0 || mapping.RemotePort > 65535 {
			continue
		}
		if mapping.Name == "" {
			mapping.Name = fmt.Sprintf("map-%d", len(mappings)+1)
		}
		if seenMappings[mapping.Name] {
			continue
		}
		if mapping.ID == "" {
			mapping.ID = fmt.Sprintf("map-%d-%d", time.Now().UnixNano(), len(mappings))
		}
		seenMappings[mapping.Name] = true
		mappings = append(mappings, mapping)
	}
	value.Tunnel.Mappings = mappings
	value.TunnelProfiles = normalizeTunnelProfiles(value.TunnelProfiles)

	seen := map[string]bool{}
	keys := make([]APIKey, 0, len(value.APIKeys))
	for _, key := range value.APIKeys {
		key.ID = strings.TrimSpace(key.ID)
		if key.ID == "" {
			key.ID = newKeyID()
		}
		if seen[key.ID] {
			continue
		}
		seen[key.ID] = true
		key.Name = strings.TrimSpace(key.Name)
		if key.Name == "" {
			key.Name = "API Key"
		}
		key.Token = strings.TrimSpace(key.Token)
		if key.Token == "" {
			key.Token = newToken()
		}
		key.Permission = strings.ToLower(strings.TrimSpace(key.Permission))
		switch key.Permission {
		case PermissionRead, PermissionWrite, PermissionAdmin:
		default:
			key.Permission = PermissionRead
		}
		key.CreatedAt = strings.TrimSpace(key.CreatedAt)
		if key.CreatedAt == "" {
			key.CreatedAt = time.Now().Format(time.RFC3339)
		}
		keys = append(keys, key)
	}
	value.APIKeys = keys
	return value
}

func normalizeTunnelProfiles(profiles []TunnelProfile) []TunnelProfile {
	result := make([]TunnelProfile, 0, len(profiles))
	seenIDs := map[string]bool{}
	for _, profile := range profiles {
		profile.ID = strings.TrimSpace(profile.ID)
		if profile.ID == "" || seenIDs[profile.ID] {
			profile.ID = newTunnelProfileID()
		}
		for seenIDs[profile.ID] {
			profile.ID = newTunnelProfileID()
		}
		seenIDs[profile.ID] = true

		profile.ServerAddr = strings.TrimSpace(profile.ServerAddr)
		if profile.ServerAddr == "" {
			continue
		}
		if profile.ServerPort < 1 || profile.ServerPort > 65535 {
			profile.ServerPort = 7000
		}
		if profile.Managed {
			if profile.APIPort <= 0 || profile.APIPort > 65535 {
				if profile.ServerPort < 65535 {
					profile.APIPort = profile.ServerPort + 1
				} else {
					profile.APIPort = 0
				}
			}
			if profile.AllowPortStart < 1 || profile.AllowPortEnd > 65535 || profile.AllowPortStart > profile.AllowPortEnd {
				profile.AllowPortStart = 0
				profile.AllowPortEnd = 0
			}
		} else {
			profile.APIPort = 0
			profile.AllowPortStart = 0
			profile.AllowPortEnd = 0
		}
		profile.User = strings.TrimSpace(profile.User)
		profile.Token = strings.TrimSpace(profile.Token)
		profile.Protocol = strings.ToLower(strings.TrimSpace(profile.Protocol))
		switch profile.Protocol {
		case "tcp", "kcp", "quic", "websocket", "wss":
		default:
			profile.Protocol = "tcp"
		}
		profile.Name = strings.TrimSpace(profile.Name)
		if profile.Name == "" {
			if len(profile.Proxies) > 0 {
				profile.Name = strings.TrimSpace(profile.Proxies[0].Name)
			}
			if profile.Name == "" {
				profile.Name = profile.ServerAddr
			}
		}

		proxies := make([]TunnelProfileProxy, 0, len(profile.Proxies))
		seenNames := map[string]bool{}
		for i, proxy := range profile.Proxies {
			proxy.Type = strings.ToLower(strings.TrimSpace(proxy.Type))
			if proxy.Type == "" {
				proxy.Type = "tcp"
			}
			if proxy.Type != "tcp" {
				continue
			}
			proxy.LocalIP = strings.TrimSpace(proxy.LocalIP)
			if proxy.LocalIP == "" {
				proxy.LocalIP = "127.0.0.1"
			}
			if proxy.LocalPort < 1 || proxy.LocalPort > 65535 {
				continue
			}
			if proxy.RemotePort < 0 || proxy.RemotePort > 65535 {
				continue
			}
			proxy.Name = NormalizeProxyName(proxy.Name)
			if proxy.Name == "" {
				proxy.Name = fmt.Sprintf("proxy-%d", i+1)
			}
			if seenNames[proxy.Name] {
				base := proxy.Name
				for suffix := 2; ; suffix++ {
					candidate := fmt.Sprintf("%s-%d", base, suffix)
					if !seenNames[candidate] {
						proxy.Name = candidate
						break
					}
				}
			}
			seenNames[proxy.Name] = true
			proxies = append(proxies, proxy)
		}
		// 自建服务器允许先保存服务器信息、稍后再添加端口；
		// 第三方粘贴的配置如果没有有效 TCP 代理则直接丢弃。
		if len(proxies) == 0 && !profile.Managed {
			continue
		}
		profile.Proxies = proxies
		result = append(result, profile)
	}
	return result
}

// NormalizeProxyName 把代理名限制为 frp 允许的字符集与长度。
func NormalizeProxyName(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		return ""
	}
	runes := []rune(name)
	if len(runes) > 64 {
		name = string(runes[:64])
	}
	return name
}

func newTunnelProfileID() string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return "tp-" + hex.EncodeToString(buf)
}

func cloneTunnelProfiles(input []TunnelProfile) []TunnelProfile {
	if input == nil {
		return nil
	}
	result := make([]TunnelProfile, len(input))
	for i, profile := range input {
		cp := profile
		cp.Proxies = append([]TunnelProfileProxy(nil), profile.Proxies...)
		if profile.TLSEnable != nil {
			value := *profile.TLSEnable
			cp.TLSEnable = &value
		}
		if profile.DisableCustomTLSFirstByte != nil {
			value := *profile.DisableCustomTLSFirstByte
			cp.DisableCustomTLSFirstByte = &value
		}
		result[i] = cp
	}
	return result
}

// Masked 返回可安全暴露给网页前端的设置副本。
func Masked(value Settings) Settings {
	cp := value
	cp.Web.Password = ""
	cp.Tunnel.Token = ""
	// 网页端需要看到穿透配置列表，但 Token 必须隐藏；
	// 保存时 Save 会按配置 ID 补回原来的 Token。
	cp.TunnelProfiles = cloneTunnelProfiles(value.TunnelProfiles)
	for i := range cp.TunnelProfiles {
		cp.TunnelProfiles[i].Token = ""
	}
	cp.APIKeys = nil
	cp.API = APIConfig{}
	return cp
}
