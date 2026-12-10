package service

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"hypervvmmanager/internal/applog"
	"hypervvmmanager/internal/dhcp"
	"hypervvmmanager/internal/httpapi"
	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/lease"
	"hypervvmmanager/internal/portforward"
	"hypervvmmanager/internal/settings"
	"hypervvmmanager/internal/tasks"
	"hypervvmmanager/internal/template"
	"hypervvmmanager/internal/tunnel"
	"hypervvmmanager/internal/vault"
	"hypervvmmanager/internal/webcert"
)

const (
	appVersion   = "0.16.16"
	wailsVersion = "3.1.0"
	// localHostID 是任务历史里用来标识本机的固定值。
	// 应用只管理本机，保留字段是为了兼容旧的任务记录与 API 响应。
	localHostID = "local"
)

// Bootstrap 是前端启动时一次性获取的聚合数据。
type Bootstrap struct {
	Settings     settings.Settings        `json:"settings"`
	HostInfo     *hyperv.HostInfo         `json:"hostInfo,omitempty"`
	HostError    string                   `json:"hostError,omitempty"`
	VMError      string                   `json:"vmError,omitempty"`
	VMCount      int                      `json:"vmCount"`
	RunningCount int                      `json:"runningCount"`
	IsAdmin      bool                     `json:"isAdmin"`
	DataDir      string                   `json:"dataDir"`
	API          httpapi.Status           `json:"api"`
	Tunnel       tunnel.Status            `json:"tunnel"`
	TaskStats    tasks.Stats              `json:"taskStats"`
	Capabilities *hyperv.HostCapabilities `json:"capabilities,omitempty"`
	AppVersion   string                   `json:"appVersion"`
	WailsVersion string                   `json:"wailsVersion"`
}

// HyperVService 是 Wails 绑定门面，同时实现 httpapi.Backend。
type HyperVService struct {
	queue    *tasks.Queue
	settings *settings.Store
	api      *httpapi.Server
	client   *hyperv.Client
	// credentialVault 保存每台虚拟机的远程桌面账号密码（DPAPI 加密）。
	credentialVault *vault.Store

	startOnce sync.Once
	// headless 为 true 表示当前是开机后台服务 / 服务器模式。
	// 这种模式下不能再写当前登录用户的 HKCU 启动项。
	headless   bool
	bootTaskMu sync.Mutex

	capMu        sync.Mutex
	capabilities *hyperv.HostCapabilities
	capReadAt    time.Time

	// 环境检查要跑一段较慢的 PowerShell（读功能状态、磁盘、GPU 等），
	// 缓存起来避免每次页面刷新都重新跑；用户点“重新检查”时强制刷新。
	envMu     sync.Mutex
	envStatus *hyperv.EnvironmentStatus
	envReadAt time.Time

	profileMu      sync.Mutex
	profileRunners map[string]*tunnel.Runner
	profileConfigs map[string]settings.TunnelProfile

	templateStore *template.Store

	// 租期管理：到期停机、宽容期、自动回收。
	leaseStore  *lease.Store
	leaseCancel context.CancelFunc
	leaseWG     sync.WaitGroup

	metrics      *metricStore
	metricCancel context.CancelFunc
	metricWG     sync.WaitGroup

	// 内部 NAT 网络的 DHCP 服务，让虚拟机使用自动获取 IP。
	dhcpManager *dhcp.Manager

	// 远程桌面延迟测量：缓存已解析的虚拟机地址，避免每 3 秒跑一次 PowerShell。
	latencyMu    sync.Mutex
	latencyCache map[string]latencyEntry

	forwardStore    *portforward.Store
	forwardSaveMu   sync.Mutex
	forwardMu       sync.Mutex
	forwardStatuses map[string]portforward.Status
	forwardCancel   context.CancelFunc
	forwardWG       sync.WaitGroup

	// 同一台源虚拟机同时只允许一个克隆在导出，不同源机仍然可以并行。
	cloneLocks sync.Map // map[string]*sync.Mutex

	// 虚拟机摘要列表缓存：多个页面/接口同时读取时只启动一次 PowerShell。
	summaryMu     sync.Mutex
	summaryItems  []hyperv.VM
	summaryAt     time.Time
	summaryFlight *summaryCall

	// 变化不频繁的网络列表做 5 秒缓存，页面来回切换时不重复启动 PowerShell。
	switchCache  ttlCache[[]hyperv.VirtualSwitch]
	adapterCache ttlCache[[]hyperv.HostNetworkAdapter]
	natCache     ttlCache[[]hyperv.NATNetwork]

	// 主机信息在启动、总览和容量计算里都会读取，短时间缓存避免重复查询。
	hostInfoMu sync.Mutex
	hostInfo   *hyperv.HostInfo
	hostInfoAt time.Time

	// 远程桌面缩略图缓存：WMI 取画面不便宜，同一台机器 30 秒内复用。
	thumbnailMu    sync.Mutex
	thumbnailCache map[string]thumbnailEntry
}

type thumbnailEntry struct {
	data []byte
	at   time.Time
}

// summaryCall 用于合并并发的摘要查询；等待者共享同一次 PowerShell 结果。
type summaryCall struct {
	done  chan struct{}
	items []hyperv.VM
	err   error
}

// New 组装服务并注册任务执行器。
func New(queue *tasks.Queue, store *settings.Store) *HyperVService {
	s := &HyperVService{
		queue:           queue,
		settings:        store,
		client:          hyperv.NewClient(),
		profileRunners:  map[string]*tunnel.Runner{},
		profileConfigs:  map[string]settings.TunnelProfile{},
		templateStore:   template.NewStore(filepath.Join(store.DataDir(), "templates.json")),
		leaseStore:      lease.NewStore(filepath.Join(store.DataDir(), "leases.json")),
		metrics:         newMetricStore(filepath.Join(store.DataDir(), "metrics-history.json")),
		forwardStore:    portforward.NewStore(filepath.Join(store.DataDir(), "portforwards.json")),
		forwardStatuses: map[string]portforward.Status{},
		dhcpManager:     &dhcp.Manager{},
		latencyCache:    map[string]latencyEntry{},
		thumbnailCache:  map[string]thumbnailEntry{},
	}
	credentialVault, err := vault.NewStore(filepath.Join(store.DataDir(), "vm-credentials.json"))
	if err != nil {
		// 凭据文件损坏不应该阻止应用启动；记录日志后使用空凭据库。
		applog.Warn("加载虚拟机登录凭据失败: %v", err)
		credentialVault, _ = vault.NewStore(filepath.Join(store.DataDir(), "vm-credentials-empty.json"))
	}
	s.credentialVault = credentialVault
	s.switchCache.ttl = 5 * time.Second
	s.adapterCache.ttl = 5 * time.Second
	s.natCache.ttl = 5 * time.Second
	s.registerHandlers()
	return s
}

// AttachAPI 注入 HTTP API 服务（打破循环依赖）。
func (s *HyperVService) AttachAPI(api *httpapi.Server) {
	s.api = api
}

// currentClient 返回本机 Hyper-V 客户端。
func (s *HyperVService) currentClient() *hyperv.Client {
	return s.client
}

// GetCapabilities 返回宿主机支持的高级能力，并做短时缓存。
// 前端用它决定显示哪些配置项，避免提交后才报“不支持”。
func (s *HyperVService) GetCapabilities() *hyperv.HostCapabilities {
	s.capMu.Lock()
	defer s.capMu.Unlock()
	if s.capabilities != nil && time.Since(s.capReadAt) < 2*time.Minute {
		return s.capabilities
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	caps, err := s.client.Capabilities(ctx)
	if err != nil {
		applog.Warn("读取主机能力失败: %v", err)
		return s.capabilities
	}
	s.capabilities = caps
	s.capReadAt = time.Now()
	return caps
}

// ServiceStartup 由 Wails 在应用启动时调用。
func (s *HyperVService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if app := application.Get(); app != nil {
		s.queue.SetEmitter(func(task tasks.Task) {
			app.Event.Emit("task:update", task)
			// 只在任务开始、结束或失败时写应用日志，进度刷新不重复刷盘。
			if task.Status != tasks.StatusRunning || task.Progress <= 1 || strings.TrimSpace(task.Error) != "" {
				applog.Info("任务 %s [%s] 主机=%s 目标=%s 状态=%s 进度=%d%% 步骤=%s",
					task.ID, task.Kind, task.HostID, task.Target, task.Status, task.Progress, task.Step)
			}
			if strings.TrimSpace(task.Error) != "" {
				applog.Error("任务 %s 失败: %s", task.ID, task.Error)
			}
			if task.Status != tasks.StatusQueued && task.Status != tasks.StatusRunning {
				s.invalidateVMSummaryCache()
				app.Event.Emit("task:finished", task)
			}
		})
	}
	s.startCommon(ctx)
	return nil
}

// StartHeadless 在纯服务器模式下启动任务队列、HTTP API、内网穿透和端口转发，
// 不依赖 Wails 窗口或原生事件循环。
func (s *HyperVService) StartHeadless(ctx context.Context) {
	s.headless = true
	s.startCommon(ctx)
}

func (s *HyperVService) startCommon(ctx context.Context) {
	s.startOnce.Do(func() {
		s.queue.Start(ctx)

		cfg := s.settings.Get()
		_ = applog.Init(cfg.LogDir)
		applog.Info("应用启动，版本 %s，日志目录 %s", appVersion, cfg.LogDir)
		// 已存在的内部 NAT 网络在启动后自动提供 DHCP。
		go s.refreshDHCP()
		s.startDHCPWatcher(ctx)
		// 先恢复端口映射和内网穿透，再启动网页服务：开机后外部入口
		// 可用时，映射目标已经先一步开始对账，避免“网页起来了但映射没起来”。
		applog.Info("正在恢复端口映射和穿透配置")
		s.applyTunnelProfiles(cfg.TunnelProfiles)
		s.startPortForwardWatcher()
		s.startMetricWatcher()
		s.startLeaseWatcher()
		if s.api != nil {
			s.api.Apply(s.webConfig(cfg))
		}
		// 旧版凭据是“当前用户”范围加密的，后台服务（SYSTEM）解不开。
		// 桌面端启动时在后台改成本机范围，确保开机后能自动登录。
		if cfg.BootStart && !s.headless {
			go func() {
				if err := s.applyBootStartIfNeeded(); err != nil {
					applog.Warn("更新开机启动计划任务失败: %v", err)
				}
				s.migrateCredentials()
			}()
		}
	})
}

// GetDataDirectory 返回应用数据目录。
func (s *HyperVService) GetDataDirectory() string {
	return s.settings.DataDir()
}

// OpenLogDir 在资源管理器中打开日志目录。
func (s *HyperVService) OpenLogDir() error {
	dir := s.settings.Get().LogDir
	if strings.TrimSpace(dir) == "" {
		return errors.New("日志目录未配置")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("日志目录无法创建: %w", err)
	}
	cmd := exec.Command("explorer.exe", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd.Start()
}

// GetVersions 返回应用与 Wails 版本。
func (s *HyperVService) GetVersions() (string, string) {
	return appVersion, wailsVersion
}

// ServiceShutdown 由 Wails 在应用关闭时调用。
func (s *HyperVService) ServiceShutdown() error {
	applog.Info("应用退出")
	s.queue.Stop()
	s.stopPortForwardWatcher()
	s.stopMetricWatcher()
	s.stopLeaseWatcher()
	s.stopTunnelProfiles()
	if s.api != nil {
		s.api.Shutdown()
	}
	applog.Close()
	return nil
}

// cloneSourceLock 返回某台源虚拟机对应的克隆锁。
// 同一台源机同时只允许一个 Export-VM；不同源机使用不同的锁，可以并行克隆。
func (s *HyperVService) cloneSourceLock(name string) *sync.Mutex {
	key := strings.ToLower(strings.TrimSpace(name))
	value, _ := s.cloneLocks.LoadOrStore(key, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// lockVMs 按名称排序后锁住多台虚拟机，避免两个操作互相等待对方持有的锁。
func (s *HyperVService) lockVMs(names ...string) func() {
	unique := make(map[string]*sync.Mutex, len(names))
	keys := make([]string, 0, len(names))
	for _, name := range names {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			continue
		}
		if _, ok := unique[key]; ok {
			continue
		}
		unique[key] = s.cloneSourceLock(name)
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		unique[key].Lock()
	}
	return func() {
		for i := len(keys) - 1; i >= 0; i-- {
			unique[keys[i]].Unlock()
		}
	}
}

func (s *HyperVService) registerHandlers() {
	s.queue.Register(tasks.KindClone, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var task cloneTaskPayload
		if err := json.Unmarshal(payload, &task); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		client := s.client
		req := task.Request
		cloneLock := s.cloneSourceLock(req.SourceName)
		if !cloneLock.TryLock() {
			rep.Log("源虚拟机 %s 正在执行另一个克隆任务，等待它完成后再导出", req.SourceName)
			cloneLock.Lock()
		}
		defer cloneLock.Unlock()
		rep.Log("克隆源虚拟机 %s -> %s", req.SourceName, req.NewName)
		if err := client.Clone(ctx, req, rep.Progress); err != nil {
			return nil, err
		}
		if req.CopyCredentials && s.credentialVault != nil {
			copied, copyErr := s.credentialVault.Copy(req.SourceName, req.NewName)
			if copyErr != nil {
				rep.Log("新虚拟机已创建，但复制远程桌面账号密码失败：%v", copyErr)
			} else if copied {
				rep.Log("已复制源虚拟机的远程桌面账号密码")
			}
		}
		return map[string]any{"name": req.NewName, "host": task.HostID}, nil
	})

	s.queue.Register(tasks.KindReplaceDisks, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var req hyperv.ReplaceDisksRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		unlock := s.lockVMs(req.SourceName, req.TargetName)
		defer unlock()
		rep.Log("用 %s 的硬盘覆盖 %s（保留目标机配置）", req.SourceName, req.TargetName)
		if err := s.client.ReplaceDisks(ctx, req, rep.Progress); err != nil {
			return nil, err
		}
		s.invalidateVMSummaryCache()
		return map[string]any{"name": req.TargetName, "source": req.SourceName}, nil
	})

	s.queue.Register(tasks.KindCreate, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var task createTaskPayload
		if err := json.Unmarshal(payload, &task); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		client := s.client
		req := task.Request
		rep.Log("新建虚拟机 %s（第 %d 代）", req.Name, req.Generation)
		if err := client.Create(ctx, req, rep.Progress); err != nil {
			return nil, err
		}
		return map[string]any{"name": req.Name, "host": task.HostID}, nil
	})

	s.queue.Register(tasks.KindEdit, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var req editPayload
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		client := s.client
		rep.Log("编辑虚拟机 %s", req.Name)
		if err := client.Update(ctx, req.Name, req.Request, rep.Progress); err != nil {
			return nil, err
		}
		// 改名成功后，把按名称关联的数据一起迁移：
		// 远程桌面账号密码、租期记录。否则新名称看起来像“密码丢了”，
		// 租期也会和改名后的虚拟机脱钩。
		newName := strings.TrimSpace(req.Request.NewName)
		if newName != "" && !strings.EqualFold(newName, req.Name) {
			if s.credentialVault != nil {
				moved, moveErr := s.credentialVault.Rename(req.Name, newName)
				if moveErr != nil {
					rep.Log("虚拟机已改名，但迁移远程桌面账号密码失败：%v", moveErr)
				} else if moved {
					rep.Log("已把远程桌面账号密码迁移到新名称")
				}
			}
			s.renameLeaseForVM(req.Name, newName)
			req.Name = newName
		}
		return map[string]any{"name": req.Name, "host": req.HostID}, nil
	})

	s.queue.Register(tasks.KindDelete, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var req deletePayload
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		client := s.client
		rep.Log("删除虚拟机 %s", req.Name)
		if err := client.Delete(ctx, req.Name, req.DeleteFiles, rep.Progress); err != nil {
			return nil, err
		}
		// 虚拟机已删除，对应的租期记录也要清掉，否则租期列表会一直挂着
		// 一台不存在的虚拟机。
		s.forgetLeaseForVM(req.Name)
		return map[string]any{"name": req.Name, "deletedFiles": req.DeleteFiles, "host": req.HostID}, nil
	})

	s.queue.Register(tasks.KindPower, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var req powerPayload
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		client := s.client
		action := hyperv.PowerAction(req.Action)
		rep.Log("%s虚拟机 %s", hyperv.PowerActionLabel(action), req.Name)
		if action == hyperv.PowerTurnOff {
			rep.Log("如果虚拟机卡在 Stopping 或 Windows 更新状态，会等待并重试，必要时终止卡住的 Hyper-V 工作进程")
		}
		if err := client.PowerWithProgress(ctx, req.Name, action, rep.Progress); err != nil {
			return nil, err
		}
		return map[string]any{"name": req.Name, "action": req.Action, "host": req.HostID}, nil
	})

	s.queue.Register(tasks.KindCheckpoint, func(ctx context.Context, rep *tasks.Reporter, payload json.RawMessage) (map[string]any, error) {
		var task checkpointPayload
		if err := json.Unmarshal(payload, &task); err != nil {
			return nil, fmt.Errorf("任务参数无效: %w", err)
		}
		req := task.Request
		switch req.Action {
		case "create":
			rep.Log("为 %s 创建快照「%s」", req.VMName, req.Name)
		case "restore":
			rep.Log("把 %s 恢复到快照「%s」", req.VMName, req.Name)
		case "delete":
			rep.Log("删除 %s 的快照「%s」", req.VMName, req.Name)
		}
		if err := s.client.ApplyCheckpoint(ctx, req); err != nil {
			return nil, err
		}
		return map[string]any{
			"name":     req.VMName,
			"action":   req.Action,
			"snapshot": req.Name,
		}, nil
	})
}

type cloneTaskPayload struct {
	HostID  string              `json:"hostID"`
	Request hyperv.CloneRequest `json:"request"`
}

type createTaskPayload struct {
	HostID  string               `json:"hostID"`
	Request hyperv.CreateRequest `json:"request"`
}

type editPayload struct {
	HostID  string             `json:"hostID"`
	Name    string             `json:"name"`
	Request hyperv.EditRequest `json:"request"`
}

type deletePayload struct {
	HostID      string `json:"hostID"`
	Name        string `json:"name"`
	DeleteFiles bool   `json:"deleteFiles"`
	// ByLease 表示这次删除是租期回收触发的。
	// 回收要保留租期记录以展示 reclaimed 状态，手工删除才清理记录。
	ByLease bool `json:"byLease,omitempty"`
}

type powerPayload struct {
	HostID string `json:"hostID"`
	Name   string `json:"name"`
	Action string `json:"action"`
}

type checkpointPayload struct {
	Request hyperv.CheckpointRequest `json:"request"`
}

// GetBootstrap 返回首屏聚合数据。
func (s *HyperVService) GetBootstrap() (*Bootstrap, error) {
	current := s.settings.Get()
	bootstrap := &Bootstrap{
		Settings:     current,
		IsAdmin:      hyperv.IsAdmin(),
		DataDir:      s.settings.DataDir(),
		Tunnel:       s.GetTunnelStatus(),
		TaskStats:    s.queue.Stats(),
		AppVersion:   appVersion,
		WailsVersion: wailsVersion,
	}
	if s.api != nil {
		bootstrap.API = s.api.Status()
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		bootstrap.Capabilities = s.GetCapabilities()
	}()
	go func() {
		defer wg.Done()
		info, err := s.GetHostInfo()
		if err != nil {
			bootstrap.HostError = err.Error()
			return
		}
		bootstrap.HostInfo = info
	}()
	go func() {
		defer wg.Done()
		vms, err := s.ListVMSummaries()
		if err != nil {
			bootstrap.VMError = err.Error()
			return
		}
		bootstrap.VMCount = len(vms)
		for _, vm := range vms {
			if vm.State == "Running" {
				bootstrap.RunningCount++
			}
		}
	}()
	wg.Wait()
	return bootstrap, nil
}

// GetHostInfo 读取主机信息。
func (s *HyperVService) GetHostInfo() (*hyperv.HostInfo, error) {
	s.hostInfoMu.Lock()
	defer s.hostInfoMu.Unlock()
	if s.hostInfo != nil && time.Since(s.hostInfoAt) < 3*time.Second {
		return s.hostInfo, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	info, err := s.currentClient().HostInfo(ctx)
	if err != nil {
		return nil, err
	}
	s.hostInfo = info
	s.hostInfoAt = time.Now()
	return info, nil
}

// environmentCacheTTL 是环境检查结果的缓存时长。
// 环境变化（装组件、改 BIOS）本身需要重启，长时间缓存不会掩盖问题。
// 网页端登录后直接复用桌面端启动时的检查结果，避免每次登录都跑 3-8 秒的
// PowerShell；需要重新检测时走 ?refresh=1（环境检查页有按钮）。
const environmentCacheTTL = 12 * time.Hour

// GetEnvironmentStatus 检查 Windows 版本、虚拟化、Hyper-V 组件与增强会话。
// 结果会缓存 30 秒，避免每次进入页面都跑一遍较慢的 PowerShell。
func (s *HyperVService) GetEnvironmentStatus() (*hyperv.EnvironmentStatus, error) {
	s.envMu.Lock()
	defer s.envMu.Unlock()
	if s.envStatus != nil && time.Since(s.envReadAt) < environmentCacheTTL {
		return s.envStatus, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	status, err := s.currentClient().EnvironmentStatus(ctx)
	if err != nil {
		return nil, err
	}
	s.envStatus = status
	s.envReadAt = time.Now()
	return status, nil
}

// RefreshEnvironmentStatus 跳过缓存重新检查，供“重新检查”按钮调用。
func (s *HyperVService) RefreshEnvironmentStatus() (*hyperv.EnvironmentStatus, error) {
	s.envMu.Lock()
	s.envStatus = nil
	s.envMu.Unlock()
	return s.GetEnvironmentStatus()
}

// ListVMs 返回虚拟机列表。
func (s *HyperVService) ListVMs() ([]hyperv.VM, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return s.currentClient().ListVMs(ctx)
}

// ListVMSummaries 返回轻量虚拟机列表，供自动刷新和仪表盘统计使用。
//
// 多个页面（虚拟机列表、总览、克隆页、端口转发、主机容量）经常同时读取，
// 这里做一次很短的缓存并合并并发请求：一次 Get-VM 调用就能服务所有页面，
// 不会因为页面多就重复启动 PowerShell。任务结束后会主动失效。
func (s *HyperVService) ListVMSummaries() ([]hyperv.VM, error) {
	s.summaryMu.Lock()
	if s.summaryItems != nil && time.Since(s.summaryAt) < 3*time.Second {
		items := append([]hyperv.VM(nil), s.summaryItems...)
		s.summaryMu.Unlock()
		return items, nil
	}
	if s.summaryFlight != nil {
		call := s.summaryFlight
		s.summaryMu.Unlock()
		<-call.done
		return call.items, call.err
	}
	call := &summaryCall{done: make(chan struct{})}
	s.summaryFlight = call
	s.summaryMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	items, err := s.currentClient().ListVMSummaries(ctx)
	cancel()
	if items == nil {
		items = []hyperv.VM{}
	}

	s.summaryMu.Lock()
	if err == nil {
		s.summaryItems = items
		s.summaryAt = time.Now()
	}
	call.items = items
	call.err = err
	s.summaryFlight = nil
	close(call.done)
	s.summaryMu.Unlock()

	return items, err
}

// RefreshVMSummaries 清掉摘要缓存后重新读取，供用户点“刷新”时强制更新。
func (s *HyperVService) RefreshVMSummaries() ([]hyperv.VM, error) {
	s.invalidateVMSummaryCache()
	return s.ListVMSummaries()
}

// invalidateVMSummaryCache 在任务结束后清掉摘要缓存，让下一次读取拿到新状态。
func (s *HyperVService) invalidateVMSummaryCache() {
	s.summaryMu.Lock()
	s.summaryItems = nil
	s.summaryAt = time.Time{}
	s.summaryMu.Unlock()
}

// GetHostCapacity 汇总本机的 CPU / 内存 / 磁盘分配与剩余情况。
func (s *HyperVService) GetHostCapacity() (*hyperv.HostCapacity, error) {
	client := s.client
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// 主机信息、虚拟机列表和磁盘容量互不依赖，并行读取可把等待时间
	// 从三次 PowerShell 启动之和缩短到最慢的一次。
	var (
		wg       sync.WaitGroup
		info     *hyperv.HostInfo
		vms      []hyperv.VM
		disks    []hyperv.DiskSpace
		infoErr  error
		vmsError error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		info, infoErr = s.GetHostInfo()
	}()
	go func() {
		defer wg.Done()
		vms, vmsError = s.ListVMSummaries()
	}()
	go func() {
		defer wg.Done()
		disks, _ = client.DiskSpaces(ctx)
	}()
	wg.Wait()

	if infoErr != nil {
		return nil, infoErr
	}
	if vmsError != nil {
		return nil, vmsError
	}
	capacity := &hyperv.HostCapacity{
		HostID:            localHostID,
		Name:              info.ComputerName,
		IsLocal:           true,
		LogicalProcessors: info.LogicalProcessors,
		TotalMemoryMB:     info.TotalMemoryMB,
	}
	for _, vm := range vms {
		capacity.AllocatedCPU += vm.ProcessorCount
		capacity.AllocatedMemoryMB += vm.MemoryStartupMB
	}
	capacity.AvailableCPU = capacity.LogicalProcessors - capacity.AllocatedCPU
	capacity.ReservedMemoryMB = capacity.TotalMemoryMB / 5
	if capacity.ReservedMemoryMB < 2048 {
		capacity.ReservedMemoryMB = 2048
	}
	if capacity.ReservedMemoryMB > capacity.TotalMemoryMB {
		capacity.ReservedMemoryMB = capacity.TotalMemoryMB / 2
	}
	capacity.AvailableMemoryMB = capacity.TotalMemoryMB - capacity.ReservedMemoryMB - capacity.AllocatedMemoryMB
	if disks == nil {
		disks = []hyperv.DiskSpace{}
	}
	capacity.Disks = disks
	return capacity, nil
}

// GetVM 返回单个虚拟机详情。
func (s *HyperVService) GetVM(name string) (*hyperv.VM, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return s.currentClient().GetVM(ctx, name)
}

// GetVMThumbnail 返回虚拟机当前画面的 PNG 缩略图。
// 结果缓存 30 秒，网页端每 60 秒刷新一次，避免频繁调用 Hyper-V WMI。
func (s *HyperVService) GetVMThumbnail(name string) ([]byte, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	s.thumbnailMu.Lock()
	if entry, ok := s.thumbnailCache[name]; ok && time.Since(entry.at) < 30*time.Second {
		data := append([]byte(nil), entry.data...)
		s.thumbnailMu.Unlock()
		return data, nil
	}
	s.thumbnailMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	data, err := s.currentClient().VMThumbnail(ctx, name, 256, 256)
	if err != nil {
		return nil, err
	}
	s.thumbnailMu.Lock()
	s.thumbnailCache[name] = thumbnailEntry{data: data, at: time.Now()}
	s.thumbnailMu.Unlock()
	return data, nil
}

// SuggestCloneDirectory 返回适合存放克隆机的目录（源虚拟机的同级目录）。
// 不能返回源虚拟机自己的目录，否则克隆会落在源机目录内部，出现“套娃”。
func (s *HyperVService) SuggestCloneDirectory(sourceName string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	vm, err := s.currentClient().GetVM(ctx, sourceName)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(vm.Path) == "" {
		return "", errors.New("无法获取源虚拟机路径")
	}
	root := hyperv.VMRoot(vm.Path)
	if root != "" && strings.EqualFold(filepath.Base(root), strings.TrimSpace(sourceName)) {
		return filepath.Dir(root), nil
	}
	// 目录名与虚拟机名不一致（默认配置目录、导入的虚拟机）时，使用应用默认
	// 存储目录，避免把克隆机放进 Hyper-V 的共享配置目录。
	if storage := strings.TrimSpace(s.settings.Get().StorageRoot); storage != "" {
		return storage, nil
	}
	return filepath.Dir(root), nil
}

// SubmitClone 提交克隆任务。
func (s *HyperVService) SubmitClone(req hyperv.CloneRequest) (*tasks.Task, error) {
	req.SourceName = strings.TrimSpace(req.SourceName)
	req.NewName = strings.TrimSpace(req.NewName)
	req.TargetDirectory = strings.TrimSpace(req.TargetDirectory)
	if req.SourceName == "" {
		return nil, errors.New("请选择源虚拟机")
	}
	if err := hyperv.ValidateName(req.NewName); err != nil {
		return nil, fmt.Errorf("新名称无效: %w", err)
	}
	if strings.EqualFold(req.SourceName, req.NewName) {
		return nil, errors.New("新名称不能与源虚拟机名称相同")
	}
	if err := hyperv.ValidateAbsoluteDirectory(req.TargetDirectory); err != nil {
		return nil, err
	}
	// 提交前就拦住宿主目录套娃，而不是等任务跑到一半才失败。
	// 页面会把列表摘要里的源机路径一起提交，避免这里再跑一次 Get-VM；
	// 直接调用 API 没带路径时才回退到查询。
	if sourcePath := strings.TrimSpace(req.SourcePath); sourcePath != "" {
		if err := hyperv.ValidateCloneTarget(sourcePath, req.TargetDirectory); err != nil {
			return nil, err
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		sourceVM, err := s.currentClient().GetVM(ctx, req.SourceName)
		cancel()
		if err != nil {
			return nil, err
		}
		if err := hyperv.ValidateCloneTarget(sourceVM.Path, req.TargetDirectory); err != nil {
			return nil, err
		}
	}
	if err := hyperv.ValidateMemory(req.Memory); err != nil {
		return nil, err
	}
	if err := hyperv.ValidateCPU(req.CPUCount); err != nil {
		return nil, err
	}
	if err := hyperv.ValidateBandwidth(req.BandwidthMbps); err != nil {
		return nil, err
	}
	if req.DiskMode == "" {
		req.DiskMode = "copy"
	}
	switch req.DiskMode {
	case "copy", "differencing":
	default:
		return nil, errors.New("克隆磁盘方式必须是 copy 或 differencing")
	}
	req.ExportDirectory = strings.TrimSpace(req.ExportDirectory)
	if req.ExportDirectory != "" {
		if err := hyperv.ValidateAbsoluteDirectory(req.ExportDirectory); err != nil {
			return nil, fmt.Errorf("临时导出目录无效: %w", err)
		}
	}
	// 检查与入队在队列锁内原子完成，避免连点导致重复提交同名任务。
	return s.queue.SubmitUnique(localHostID, tasks.KindClone, req.NewName, cloneTaskPayload{HostID: localHostID, Request: req})
}

// SubmitReplaceDisks 提交“用源虚拟机的硬盘覆盖目标虚拟机”的任务。
func (s *HyperVService) SubmitReplaceDisks(req hyperv.ReplaceDisksRequest) (*tasks.Task, error) {
	req.SourceName = strings.TrimSpace(req.SourceName)
	req.TargetName = strings.TrimSpace(req.TargetName)
	if req.SourceName == "" {
		return nil, errors.New("请选择源虚拟机")
	}
	if req.TargetName == "" {
		return nil, errors.New("目标虚拟机不能为空")
	}
	if err := hyperv.ValidateName(req.SourceName); err != nil {
		return nil, fmt.Errorf("源虚拟机名称无效: %w", err)
	}
	if err := hyperv.ValidateName(req.TargetName); err != nil {
		return nil, fmt.Errorf("目标虚拟机名称无效: %w", err)
	}
	if strings.EqualFold(req.SourceName, req.TargetName) {
		return nil, errors.New("源虚拟机和目标虚拟机不能是同一台")
	}
	return s.queue.SubmitUnique(localHostID, tasks.KindReplaceDisks, req.TargetName, req)
}

// SubmitCreate 提交新建任务。
func (s *HyperVService) SubmitCreate(req hyperv.CreateRequest) (*tasks.Task, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.Directory = strings.TrimSpace(req.Directory)
	req.ImagePath = strings.TrimSpace(req.ImagePath)
	req.ISOPath = strings.TrimSpace(req.ISOPath)
	if err := hyperv.ValidateName(req.Name); err != nil {
		return nil, fmt.Errorf("虚拟机名称无效: %w", err)
	}
	if err := hyperv.ValidateAbsoluteDirectory(req.Directory); err != nil {
		return nil, err
	}
	if req.Generation != 1 && req.Generation != 2 {
		return nil, errors.New("虚拟机代数必须是 1 或 2")
	}
	if err := hyperv.ValidateMemory(req.Memory); err != nil {
		return nil, err
	}
	if err := hyperv.ValidateCPU(req.CPUCount); err != nil {
		return nil, err
	}
	if err := hyperv.ValidateBandwidth(req.BandwidthMbps); err != nil {
		return nil, err
	}
	if req.DiskMode == "" {
		req.DiskMode = "new"
	}
	switch req.DiskMode {
	case "new":
		if req.DiskSizeGB < 1 {
			return nil, errors.New("空硬盘大小至少 1 GB")
		}
	case "differencing", "copy":
		if strings.TrimSpace(req.ImagePath) == "" {
			return nil, errors.New("请选择系统镜像")
		}
	default:
		return nil, errors.New("未知的磁盘方式")
	}
	req.DiskType = strings.TrimSpace(req.DiskType)
	if req.DiskType == "" {
		req.DiskType = "dynamic"
	}
	switch req.DiskType {
	case "dynamic", "fixed":
	default:
		return nil, errors.New("磁盘类型必须是 dynamic 或 fixed")
	}
	req.DiskDirectory = strings.TrimSpace(req.DiskDirectory)
	if req.DiskDirectory != "" {
		if err := hyperv.ValidateAbsoluteDirectory(req.DiskDirectory); err != nil {
			return nil, fmt.Errorf("虚拟硬盘目录无效: %w", err)
		}
	}
	return s.queue.SubmitUnique(localHostID, tasks.KindCreate, req.Name, createTaskPayload{HostID: localHostID, Request: req})
}

// SubmitEdit 提交编辑任务。
func (s *HyperVService) SubmitEdit(name string, req hyperv.EditRequest) (*tasks.Task, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	req.NewName = strings.TrimSpace(req.NewName)
	if req.NewName != "" && !strings.EqualFold(req.NewName, name) {
		if err := hyperv.ValidateName(req.NewName); err != nil {
			return nil, fmt.Errorf("新名称无效: %w", err)
		}
	}
	if req.Memory != nil {
		if err := hyperv.ValidateMemory(*req.Memory); err != nil {
			return nil, err
		}
	}
	if req.CPUCount != nil {
		if err := hyperv.ValidateCPU(*req.CPUCount); err != nil {
			return nil, err
		}
	}
	if req.BandwidthMbps != nil {
		if err := hyperv.ValidateBandwidth(*req.BandwidthMbps); err != nil {
			return nil, err
		}
	}
	if len(req.Disks) > 0 {
		seen := map[string]bool{}
		for _, disk := range req.Disks {
			if strings.TrimSpace(disk.Path) == "" || disk.SizeBytes <= 0 {
				return nil, errors.New("硬盘路径和容量不能为空")
			}
			if seen[disk.Path] {
				return nil, errors.New("同一块硬盘不能重复调整")
			}
			seen[disk.Path] = true
		}
	}
	if req.NewName == "" && req.Memory == nil && req.CPUCount == nil && req.SwitchName == nil && req.BandwidthMbps == nil && req.CheckpointsEnabled == nil && req.NestedVirtualization == nil && len(req.Disks) == 0 &&
		req.ISOPath == nil && req.Notes == nil && req.AutomaticStartAction == nil && req.AutomaticStartDelay == nil && req.AutomaticStopAction == nil && req.AutomaticCheckpoints == nil &&
		req.ProcessorReserve == nil && req.ProcessorMaximum == nil && req.ProcessorWeight == nil && req.ProcessorMigration == nil && req.HwThreadsPerCore == nil &&
		req.MemoryBuffer == nil && req.MemoryPriority == nil && len(req.NetworkAdapters) == 0 && req.Security == nil && len(req.IntegrationServices) == 0 {
		return nil, errors.New("没有需要修改的内容")
	}
	return s.queue.SubmitUnique(localHostID, tasks.KindEdit, name, editPayload{HostID: localHostID, Name: name, Request: req})
}

// SubmitDelete 提交删除任务。
func (s *HyperVService) SubmitDelete(name string, deleteFiles bool) (*tasks.Task, error) {
	return s.submitDelete(name, deleteFiles, false)
}

// submitDelete 提交删除任务。byLease 标记删除来源，用于决定是否清理租期记录。
func (s *HyperVService) submitDelete(name string, deleteFiles bool, byLease bool) (*tasks.Task, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	return s.queue.SubmitUnique(localHostID, tasks.KindDelete, name, deletePayload{
		HostID:      localHostID,
		Name:        name,
		DeleteFiles: deleteFiles,
		ByLease:     byLease,
	})
}

// SubmitPower 提交电源任务。
func (s *HyperVService) SubmitPower(name string, action string) (*tasks.Task, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	switch hyperv.PowerAction(action) {
	case hyperv.PowerStart, hyperv.PowerStop, hyperv.PowerTurnOff, hyperv.PowerSave, hyperv.PowerPause, hyperv.PowerResume, hyperv.PowerRestart:
	default:
		return nil, fmt.Errorf("未知的电源操作: %s", action)
	}
	return s.queue.SubmitUnique(localHostID, tasks.KindPower, name, powerPayload{HostID: localHostID, Name: name, Action: action})
}

// SubmitCheckpoint 提交快照任务（创建 / 恢复 / 删除）。
func (s *HyperVService) SubmitCheckpoint(req hyperv.CheckpointRequest) (*tasks.Task, error) {
	req.VMName = strings.TrimSpace(req.VMName)
	req.Name = strings.TrimSpace(req.Name)
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	if req.VMName == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	switch req.Action {
	case "create":
		if req.Name == "" {
			return nil, errors.New("快照名称不能为空")
		}
		if len(req.Name) > 100 {
			return nil, errors.New("快照名称不能超过 100 个字符")
		}
	case "restore", "delete":
		if req.Name == "" {
			return nil, errors.New("请选择要操作的快照")
		}
	default:
		return nil, fmt.Errorf("未知的快照操作: %s", req.Action)
	}
	// 快照操作会改动虚拟机磁盘状态，与同机的其他写操作串行执行即可，
	// 这里只挡住同目标正在执行的快照任务，避免两个恢复操作互相覆盖。
	return s.queue.SubmitUnique(localHostID, tasks.KindCheckpoint, req.VMName, checkpointPayload{
		Request: req,
	})
}

// ListCheckpoints 返回虚拟机的全部快照。
func (s *HyperVService) ListCheckpoints(vmName string) ([]hyperv.Checkpoint, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return s.currentClient().ListCheckpoints(ctx, vmName)
}

// ListTasks 返回任务列表。
func (s *HyperVService) ListTasks(limit int) ([]tasks.Task, error) {
	return s.queue.List(limit), nil
}

// GetTask 按 ID 查询任务。
func (s *HyperVService) GetTask(id string) (*tasks.Task, error) {
	return s.queue.Get(id)
}

// CancelTask 取消任务。
func (s *HyperVService) CancelTask(id string) error {
	return s.queue.Cancel(id)
}

// ClearFinishedTasks 清理已完成任务。
func (s *HyperVService) ClearFinishedTasks() int {
	return s.queue.ClearFinished()
}

// GetTaskStats 返回任务统计。
func (s *HyperVService) GetTaskStats() tasks.Stats {
	return s.queue.Stats()
}

// ListSwitches 返回虚拟交换机列表。
func (s *HyperVService) ListSwitches() ([]hyperv.VirtualSwitch, error) {
	return s.switchCache.get(func() ([]hyperv.VirtualSwitch, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return s.currentClient().ListSwitches(ctx)
	})
}

// ListHostNetworkAdapters 返回可用于外部交换机的物理网卡。
func (s *HyperVService) ListHostNetworkAdapters() ([]hyperv.HostNetworkAdapter, error) {
	return s.adapterCache.get(func() ([]hyperv.HostNetworkAdapter, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		return s.currentClient().ListHostNetworkAdapters(ctx)
	})
}

// CreateSwitch 创建虚拟交换机。
func (s *HyperVService) CreateSwitch(req hyperv.CreateSwitchRequest) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := s.currentClient().CreateSwitch(ctx, req); err != nil {
		return err
	}
	s.switchCache.invalidate()
	return nil
}

// RemoveSwitch 删除虚拟交换机。
func (s *HyperVService) RemoveSwitch(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.currentClient().RemoveSwitch(ctx, name); err != nil {
		return err
	}
	s.switchCache.invalidate()
	return nil
}

// ListNATNetworks 返回主机上的 Windows NAT 实例和端口转发规则。
func (s *HyperVService) ListNATNetworks() ([]hyperv.NATNetwork, error) {
	return s.natCache.get(func() ([]hyperv.NATNetwork, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		return s.currentClient().ListNATNetworks(ctx)
	})
}

// CreateNATNetwork 创建内部交换机 + 自建 NAT。
func (s *HyperVService) CreateNATNetwork(req hyperv.CreateNATRequest) error {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	if err := s.currentClient().CreateNATNetwork(ctx, req); err != nil {
		return err
	}
	s.natCache.invalidate()
	s.switchCache.invalidate()
	// NAT 建好后立即拉起 DHCP，让新虚拟机可以直接“自动获取 IP”。
	go s.refreshDHCP()
	return nil
}

// RemoveNATNetwork 删除 NAT 实例，保留内部交换机和主机 IP。
func (s *HyperVService) RemoveNATNetwork(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.currentClient().RemoveNATNetwork(ctx, name); err != nil {
		return err
	}
	s.natCache.invalidate()
	go s.refreshDHCP()
	return nil
}

// AddNATStaticMapping 新增 NAT 端口转发。
func (s *HyperVService) AddNATStaticMapping(req hyperv.NATStaticMappingRequest) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.currentClient().AddNATStaticMapping(ctx, req); err != nil {
		return err
	}
	s.natCache.invalidate()
	return nil
}

// RemoveNATStaticMapping 删除 NAT 端口转发。
func (s *HyperVService) RemoveNATStaticMapping(req hyperv.RemoveNATStaticMappingRequest) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.currentClient().RemoveNATStaticMapping(ctx, req); err != nil {
		return err
	}
	s.natCache.invalidate()
	return nil
}

// GetEnhancedSessionStatus 读取增强会话状态。
func (s *HyperVService) GetEnhancedSessionStatus() (*hyperv.EnhancedSessionStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return s.currentClient().EnhancedSessionStatus(ctx)
}

// SetEnhancedSession 开启或关闭增强会话。
func (s *HyperVService) SetEnhancedSession(enabled bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	return s.currentClient().SetEnhancedSession(ctx, enabled)
}

// OpenTool 打开系统管理工具。
func (s *HyperVService) OpenTool(tool string) error {
	return s.currentClient().OpenTool(tool)
}

// ConnectVM 打开 VMConnect 控制台。
func (s *HyperVService) ConnectVM(name string) error {
	return s.currentClient().ConnectVM(name)
}

// IsAdmin 返回当前是否具备管理员权限。
func (s *HyperVService) IsAdmin() bool {
	return hyperv.IsAdmin()
}

// GetSettings 返回当前设置。
func (s *HyperVService) GetSettings() (*settings.Settings, error) {
	current := s.settings.Get()
	return &current, nil
}

// SaveSettings 保存设置，并按需重启 HTTP API。
func (s *HyperVService) SaveSettings(value settings.Settings) (*settings.Settings, error) {
	if strings.TrimSpace(value.StorageRoot) == "" {
		return nil, errors.New("默认存储目录不能为空")
	}
	if strings.TrimSpace(value.LogDir) == "" {
		return nil, errors.New("日志目录不能为空")
	}
	if err := os.MkdirAll(value.LogDir, 0o755); err != nil {
		return nil, fmt.Errorf("日志目录无法创建: %w", err)
	}
	if err := hyperv.ValidateAbsoluteDirectory(value.StorageRoot); err != nil {
		return nil, fmt.Errorf("默认存储目录无效: %w", err)
	}
	memory := hyperv.MemoryOptions{
		StartupMB: value.DefaultMemoryStartupMB,
		Dynamic:   value.DefaultDynamicMemory,
		MinimumMB: value.DefaultMemoryMinimumMB,
		MaximumMB: value.DefaultMemoryMaximumMB,
	}
	if err := hyperv.ValidateMemory(memory); err != nil {
		return nil, err
	}
	if err := hyperv.ValidateCPU(value.DefaultCPUCount); err != nil {
		return nil, err
	}
	if err := hyperv.ValidateBandwidth(value.DefaultBandwidthMbps); err != nil {
		return nil, err
	}
	if value.Web.Port < 1 || value.Web.Port > 65535 {
		return nil, errors.New("网页控制台端口必须在 1 到 65535 之间")
	}
	if value.BootStart && !value.Web.Enabled {
		return nil, errors.New("开启“开机启动（无需登录）”前，请先启用网页服务端；否则开机后没有可用的管理入口")
	}
	if strings.TrimSpace(value.Web.Username) == "" {
		return nil, errors.New("网页控制台用户名不能为空")
	}
	if value.Web.Password != "" && len(value.Web.Password) < 6 {
		return nil, errors.New("网页控制台密码至少 6 位；留空表示保持不变")
	}
	if value.Web.TLSEnabled {
		if !value.Web.Enabled {
			return nil, errors.New("启用 HTTPS 前请先启用网页服务端")
		}
		if strings.ToLower(strings.TrimSpace(value.Web.TLSMode)) == "manual" {
			certFile := strings.TrimSpace(value.Web.TLSCertFile)
			keyFile := strings.TrimSpace(value.Web.TLSKeyFile)
			if certFile == "" || keyFile == "" {
				return nil, errors.New("手动证书需要填写证书文件和私钥文件路径")
			}
			if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
				return nil, fmt.Errorf("证书或私钥无法读取: %w", err)
			}
			value.Web.TLSCertFile = certFile
			value.Web.TLSKeyFile = keyFile
		} else {
			domain, err := webcert.NormalizeDomain(value.Web.TLSDomain)
			if err != nil {
				return nil, err
			}
			value.Web.TLSDomain = domain
		}
	}
	for _, rule := range s.forwardStore.List() {
		if rule.Enabled && rule.ExternalPort == value.Web.Port {
			return nil, fmt.Errorf("网页控制台端口 %d 已被端口转发规则「%s」占用，请先修改该规则", value.Web.Port, rule.Name)
		}
	}
	previous := s.settings.Get()
	// 开机后台服务和“登录后自动启动桌面程序”同时开启会启动两个实例，
	// 端口映射、穿透和 DHCP 会互相冲突，因此开启开机启动时关闭登录自启。
	if value.BootStart {
		value.AutoStart = false
	}
	if value.BootStart != previous.BootStart {
		if err := s.applyBootStart(value.BootStart); err != nil {
			return nil, fmt.Errorf("设置未保存：%w", err)
		}
		if value.BootStart && !s.headless {
			// 让已保存的虚拟机密码也能被开机后台服务解密。
			s.migrateCredentials()
		}
	}
	saved, err := s.settings.Save(value)
	if err != nil {
		return nil, err
	}
	_ = applog.Init(saved.LogDir)
	applog.Info("设置已保存，日志目录 %s", saved.LogDir)
	// 只有网页控制台配置真正变化时才重启 HTTP 服务；否则网页端保存
	// 主题等普通设置会因为会话被清空而被迫重新登录。
	if !webEndpointEqual(previous, saved) {
		s.applyWebConfig(saved)
	} else if !webAuthEqual(previous, saved) {
		s.applyWebAuth(saved)
	}
	if !reflect.DeepEqual(previous.TunnelProfiles, saved.TunnelProfiles) {
		s.applyTunnelProfiles(saved.TunnelProfiles)
	}
	s.applyAutoStart(saved.AutoStart)
	return &saved, nil
}

func webEndpointEqual(a, b settings.Settings) bool {
	if a.Web.Enabled != b.Web.Enabled ||
		a.Web.ListenAddress != b.Web.ListenAddress ||
		a.Web.Port != b.Web.Port {
		return false
	}
	// TLS 关闭时编辑域名、证书路径等不应触发监听重启；
	// 只有真正在 HTTP/HTTPS 之间切换时才需要重新监听。
	if !a.Web.TLSEnabled && !b.Web.TLSEnabled {
		return true
	}
	return webTLSEqual(a.Web, b.Web)
}

// webTLSEqual 比较 HTTPS 相关配置；任何一项变化都需要重启监听。
func webTLSEqual(a, b settings.WebConfig) bool {
	return a.TLSEnabled == b.TLSEnabled &&
		a.TLSMode == b.TLSMode &&
		a.TLSDomain == b.TLSDomain &&
		a.TLSEmail == b.TLSEmail &&
		a.TLSCertFile == b.TLSCertFile &&
		a.TLSKeyFile == b.TLSKeyFile &&
		a.TLSDirectoryURL == b.TLSDirectoryURL &&
		a.TLSChallengePort == b.TLSChallengePort
}

func webAuthEqual(a, b settings.Settings) bool {
	return a.Web.Username == b.Web.Username &&
		a.Web.Password == b.Web.Password &&
		reflect.DeepEqual(a.APIKeys, b.APIKeys)
}

func (s *HyperVService) applyAutoStart(enabled bool) {
	// 开机后台服务以 SYSTEM 运行时，HKCU 是系统账户的配置单元，
	// 写进去不会让当前用户登录后启动桌面程序。
	if s.headless {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		return
	}
	const key = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	const name = "HyperV-VMManager"
	if enabled {
		// 路径可能包含空格（例如 Program Files），必须加引号，
		// 否则登录时 Windows 会按空格截断命令并启动失败。
		quoted := `"` + executable + `"`
		_ = exec.Command("reg", "add", key, "/v", name, "/t", "REG_SZ", "/d", quoted, "/f").Run()
		return
	}
	_ = exec.Command("reg", "delete", key, "/v", name, "/f").Run()
}

// APIKeyRequest 是新增/编辑 API Key 的输入。
type APIKeyRequest struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name"`
	Permission string `json:"permission"`
}

// ListAPIKeys 返回所有 API Key（包含 Token，仅桌面端使用）。
func (s *HyperVService) ListAPIKeys() ([]settings.APIKey, error) {
	current := s.settings.Get()
	return current.APIKeys, nil
}

// CreateAPIKey 新建 API Key。
func (s *HyperVService) CreateAPIKey(request APIKeyRequest) (*settings.APIKey, error) {
	if err := s.validateAPIKeyRequest(request); err != nil {
		return nil, err
	}
	key := settings.APIKey{
		ID:         "key-" + randomHex(4),
		Name:       strings.TrimSpace(request.Name),
		Token:      randomHex(16),
		Permission: request.Permission,
		CreatedAt:  time.Now().Format(time.RFC3339),
	}
	saved, err := s.settings.Update(func(current *settings.Settings) {
		current.APIKeys = append(current.APIKeys, key)
	})
	if err != nil {
		return nil, err
	}
	s.applyWebAuth(saved)
	return &key, nil
}

// UpdateAPIKey 修改名称和权限。
func (s *HyperVService) UpdateAPIKey(request APIKeyRequest) (*settings.APIKey, error) {
	if strings.TrimSpace(request.ID) == "" {
		return nil, errors.New("API Key ID 不能为空")
	}
	if err := s.validateAPIKeyRequest(request); err != nil {
		return nil, err
	}
	var updated settings.APIKey
	found := false
	saved, err := s.settings.Update(func(current *settings.Settings) {
		for i := range current.APIKeys {
			if current.APIKeys[i].ID != request.ID {
				continue
			}
			current.APIKeys[i].Name = strings.TrimSpace(request.Name)
			current.APIKeys[i].Permission = request.Permission
			updated = current.APIKeys[i]
			found = true
			return
		}
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("API Key 不存在")
	}
	s.applyWebAuth(saved)
	return &updated, nil
}

// DeleteAPIKey 删除 API Key。
func (s *HyperVService) DeleteAPIKey(id string) error {
	found := false
	saved, err := s.settings.Update(func(current *settings.Settings) {
		keys := make([]settings.APIKey, 0, len(current.APIKeys))
		for _, key := range current.APIKeys {
			if key.ID == id {
				found = true
				continue
			}
			keys = append(keys, key)
		}
		current.APIKeys = keys
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("API Key 不存在")
	}
	s.applyWebAuth(saved)
	return nil
}

// RegenerateAPIKeyToken 重新生成 API Key 的 Token。
func (s *HyperVService) RegenerateAPIKeyToken(id string) (*settings.APIKey, error) {
	var updated settings.APIKey
	found := false
	saved, err := s.settings.Update(func(current *settings.Settings) {
		for i := range current.APIKeys {
			if current.APIKeys[i].ID != id {
				continue
			}
			current.APIKeys[i].Token = randomHex(16)
			updated = current.APIKeys[i]
			found = true
			return
		}
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("API Key 不存在")
	}
	s.applyWebAuth(saved)
	return &updated, nil
}

func (s *HyperVService) validateAPIKeyRequest(request APIKeyRequest) error {
	if strings.TrimSpace(request.Name) == "" {
		return errors.New("请输入 API Key 名称")
	}
	switch request.Permission {
	case settings.PermissionRead, settings.PermissionWrite, settings.PermissionAdmin:
	default:
		return errors.New("权限必须是 read、write 或 admin")
	}
	return nil
}

// webAuthKey 返回网页登录 token 的持久化 HMAC 密钥。
// 密钥第一次生成后保存在数据目录，应用/服务重启不会让已登录的浏览器失效。
func (s *HyperVService) webAuthKey() []byte {
	path := filepath.Join(s.settings.DataDir(), "web-auth.key")
	if data, err := os.ReadFile(path); err == nil && len(data) >= 32 {
		return data
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		applog.Warn("生成网页登录密钥失败: %v", err)
		return nil
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		applog.Warn("保存网页登录密钥失败（重启后需要重新登录）: %v", err)
	}
	return key
}

// webConfig 把设置映射成网页服务的运行时配置。启动、保存和更新凭据
// 共用同一份映射，避免漏掉 HTTPS 等字段。
func (s *HyperVService) webConfig(value settings.Settings) httpapi.Config {
	return httpapi.Config{
		Enabled:       value.Web.Enabled,
		ListenAddress: value.Web.ListenAddress,
		Port:          value.Web.Port,
		Username:      value.Web.Username,
		Password:      value.Web.Password,
		APIKeys:       value.APIKeys,
		AuthKey:       s.webAuthKey(),
		TLS: httpapi.TLSConfig{
			Enabled:       value.Web.TLSEnabled,
			Mode:          value.Web.TLSMode,
			Domain:        value.Web.TLSDomain,
			Email:         value.Web.TLSEmail,
			CertFile:      value.Web.TLSCertFile,
			KeyFile:       value.Web.TLSKeyFile,
			DirectoryURL:  value.Web.TLSDirectoryURL,
			CacheDir:      filepath.Join(s.settings.DataDir(), "certs"),
			ChallengePort: value.Web.TLSChallengePort,
		},
	}
}

func (s *HyperVService) applyWebConfig(value settings.Settings) {
	if s.api == nil {
		return
	}
	cfg := s.webConfig(value)
	// 延迟重启，避免当前 HTTP 请求被 Shutdown 截断。
	go func() {
		time.Sleep(250 * time.Millisecond)
		s.api.Apply(cfg)
	}()
}

// applyWebAuth 只更新登录凭据与 API Key，不重启监听，
// 因此不会让网页控制台已有的登录会话失效。
func (s *HyperVService) applyWebAuth(value settings.Settings) {
	if s.api == nil {
		return
	}
	s.api.UpdateAuth(s.webConfig(value))
}

// GetTunnelStatus 返回内网穿透的整体状态。
//
// 多配置模型下每条穿透配置有独立的 runner（见 GetTunnelProfileStatuses），
// 这个接口把它们的整体情况汇总成一个状态，供只需要"是否在运行"的调用方使用。
// 之前这里直接返回一个从未 Apply 过的全局 runner，导致接口恒为未启用。
func (s *HyperVService) GetTunnelStatus() tunnel.Status {
	statuses := s.GetTunnelProfileStatuses()
	if len(statuses) == 0 {
		return tunnel.Status{}
	}
	aggregate := tunnel.Status{}
	var firstError string
	for _, status := range statuses {
		if status.Enabled {
			aggregate.Enabled = true
		}
		if status.Running {
			aggregate.Running = true
		}
		if status.Connected {
			aggregate.Connected = true
			// 展示第一条已连接配置的地址，便于快速确认。
			if aggregate.ServerAddr == "" {
				aggregate.ServerAddr = status.ServerAddr
				aggregate.RemoteAddr = status.RemoteAddr
			}
		}
		if status.Error != "" && firstError == "" {
			firstError = status.Error
		}
		aggregate.Proxies = append(aggregate.Proxies, status.Proxies...)
	}
	aggregate.Error = firstError
	return aggregate
}

func randomHex(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// GetAPIStatus 返回 HTTP API 状态。
func (s *HyperVService) GetAPIStatus() httpapi.Status {
	if s.api == nil {
		return httpapi.Status{}
	}
	return s.api.Status()
}

// WebCertificateInfo 是「一键申请证书」的结果，供桌面端设置页展示。
type WebCertificateInfo struct {
	Domain   string `json:"domain"`
	NotAfter string `json:"notAfter"`
	Issuer   string `json:"issuer"`
}

// ApplyWebCertificate 为网页控制台申请/续期 Let's Encrypt 证书。
// 只申请并保存证书，不会自动切换监听；调用方保存设置后才启用 HTTPS。
func (s *HyperVService) ApplyWebCertificate(domain, email, directoryURL string, challengePort int) (*WebCertificateInfo, error) {
	if s.api == nil {
		return nil, errors.New("网页服务未初始化")
	}
	info, err := s.api.ObtainCertificate(context.Background(), httpapi.CertificateRequest{
		Domain:        domain,
		Email:         email,
		DirectoryURL:  directoryURL,
		ChallengePort: challengePort,
		CacheDir:      filepath.Join(s.settings.DataDir(), "certs"),
	})
	if err != nil {
		return nil, err
	}
	return &WebCertificateInfo{Domain: info.Domain, NotAfter: info.NotAfter, Issuer: info.Issuer}, nil
}

// PickFile 打开文件选择器，返回绝对路径；取消时返回空字符串。
func (s *HyperVService) PickFile(title string, filterName string, filterPattern string) (string, error) {
	return s.PickFileIn(title, filterName, filterPattern, "")
}

// PickFileIn 与 PickFile 相同，但会从指定目录开始浏览。
func (s *HyperVService) PickFileIn(title string, filterName string, filterPattern string, directory string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", errors.New("应用尚未启动")
	}
	dialog := app.Dialog.OpenFile().SetTitle(title).CanChooseFiles(true).CanChooseDirectories(false)
	if filterName != "" && filterPattern != "" {
		dialog.AddFilter(filterName, filterPattern)
	}
	if strings.TrimSpace(directory) != "" {
		dialog.SetDirectory(directory)
	}
	return dialog.PromptForSingleSelection()
}

// PickDirectory 打开目录选择器，返回绝对路径；取消时返回空字符串。
func (s *HyperVService) PickDirectory(title string) (string, error) {
	return s.PickDirectoryIn(title, "")
}

// PickDirectoryIn 与 PickDirectory 相同，但会从指定目录开始浏览。
func (s *HyperVService) PickDirectoryIn(title string, directory string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", errors.New("应用尚未启动")
	}
	dialog := app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true)
	if strings.TrimSpace(directory) != "" {
		dialog.SetDirectory(directory)
	}
	return dialog.PromptForSingleSelection()
}

// RestartElevated 以管理员身份重新启动应用。
func (s *HyperVService) RestartElevated() error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法获取程序路径: %w", err)
	}
	escaped := strings.ReplaceAll(executable, "'", "''")
	command := fmt.Sprintf("Start-Process -FilePath '%s' -Verb RunAs", escaped)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("提权启动失败: %w", err)
	}
	if app := application.Get(); app != nil {
		go func() {
			time.Sleep(700 * time.Millisecond)
			app.Quit()
		}()
	}
	return nil
}

// ---------- 网页端 API Key 管理（避免 httpapi 依赖 service 的请求结构体） ----------

func (s *HyperVService) ListAPIKeysWeb() ([]settings.APIKey, error) {
	return s.ListAPIKeys()
}

func (s *HyperVService) CreateAPIKeyWeb(name, permission string) (*settings.APIKey, error) {
	return s.CreateAPIKey(APIKeyRequest{Name: name, Permission: permission})
}

func (s *HyperVService) UpdateAPIKeyWeb(id, name, permission string) (*settings.APIKey, error) {
	return s.UpdateAPIKey(APIKeyRequest{ID: id, Name: name, Permission: permission})
}

func (s *HyperVService) DeleteAPIKeyWeb(id string) error {
	return s.DeleteAPIKey(id)
}

func (s *HyperVService) RegenerateAPIKeyTokenWeb(id string) (*settings.APIKey, error) {
	return s.RegenerateAPIKeyToken(id)
}
