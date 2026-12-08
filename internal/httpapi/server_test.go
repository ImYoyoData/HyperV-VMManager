package httpapi_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
)

type fakeBackend struct {
	lastClone       hyperv.CloneRequest
	lastDeleteFiles bool
	summaryCalls    int
	lastNAT         hyperv.CreateNATRequest
	envRefreshes    int
	installCalls    int
}

func (f *fakeBackend) ListVMs() ([]hyperv.VM, error) {
	return []hyperv.VM{{Name: "vm1", State: "Running"}}, nil
}

func (f *fakeBackend) ListVMSummaries() ([]hyperv.VM, error) {
	f.summaryCalls++
	return []hyperv.VM{{Name: "vm1", State: "Running"}}, nil
}

func (f *fakeBackend) RefreshVMSummaries() ([]hyperv.VM, error) {
	return f.ListVMSummaries()
}

func (f *fakeBackend) GetVM(name string) (*hyperv.VM, error) {
	return &hyperv.VM{Name: name, State: "Off"}, nil
}

func (f *fakeBackend) GetHostInfo() (*hyperv.HostInfo, error) {
	return &hyperv.HostInfo{ComputerName: "TEST"}, nil
}

func (f *fakeBackend) GetCapabilities() *hyperv.HostCapabilities {
	return &hyperv.HostCapabilities{
		BuildNumber:          26100,
		NestedVirtualization: true,
		TPM:                  true,
		SecureBoot:           true,
	}
}

func (f *fakeBackend) ListSwitches() ([]hyperv.VirtualSwitch, error) {
	return []hyperv.VirtualSwitch{{Name: "Default Switch", SwitchType: "Internal"}}, nil
}

func (f *fakeBackend) ListHostNetworkAdapters() ([]hyperv.HostNetworkAdapter, error) {
	return nil, nil
}

func (f *fakeBackend) CreateSwitch(req hyperv.CreateSwitchRequest) error { return nil }
func (f *fakeBackend) RemoveSwitch(name string) error                    { return nil }

func (f *fakeBackend) ListVMCredentials() []vault.View {
	return []vault.View{{VMName: "vm1", Username: "Administrator", HasPassword: true}}
}

func (f *fakeBackend) GetVMCredential(vmName string) (*vault.Secret, error) {
	return &vault.Secret{VMName: vmName, Username: "Administrator", Password: "secret"}, nil
}

func (f *fakeBackend) SaveVMCredential(vmName, username, domain, password string) (*vault.View, error) {
	return &vault.View{VMName: vmName, Username: username, Domain: domain, HasPassword: password != ""}, nil
}

func (f *fakeBackend) RemoveVMCredential(vmName string) error { return nil }

func (f *fakeBackend) SetVMNetworkDHCP(vmName string) (*hyperv.GuestDHCPResult, error) {
	return &hyperv.GuestDHCPResult{VMName: vmName}, nil
}

func (f *fakeBackend) MeasureVMLatency(vmName, networkName string) (*hyperv.VMLatency, error) {
	return &hyperv.VMLatency{Address: "127.0.0.1:3389", Milliseconds: 1.2}, nil
}

func (f *fakeBackend) GetDHCPStatus() dhcp.Status { return dhcp.Status{Running: true} }
func (f *fakeBackend) RefreshDHCP() dhcp.Status   { return f.GetDHCPStatus() }

func (f *fakeBackend) SuggestCloneDirectory(sourceName string) (string, error) {
	return `D:\VMs`, nil
}

func (f *fakeBackend) ListNATNetworks() ([]hyperv.NATNetwork, error) {
	return []hyperv.NATNetwork{{Name: "NAT-Internal", Prefix: "192.168.100.0/24"}}, nil
}

func (f *fakeBackend) CreateNATNetwork(req hyperv.CreateNATRequest) error {
	f.lastNAT = req
	return nil
}

func (f *fakeBackend) RemoveNATNetwork(name string) error { return nil }

func (f *fakeBackend) AddNATStaticMapping(req hyperv.NATStaticMappingRequest) error {
	return nil
}

func (f *fakeBackend) RemoveNATStaticMapping(req hyperv.RemoveNATStaticMappingRequest) error {
	return nil
}

func (f *fakeBackend) SubmitCheckpoint(req hyperv.CheckpointRequest) (*tasks.Task, error) {
	if req.Action == "create" && req.Name == "" {
		return nil, errors.New("快照名称不能为空")
	}
	return &tasks.Task{ID: "T-CHECKPOINT", Kind: "checkpoint", Target: req.VMName, Status: "queued"}, nil
}

func (f *fakeBackend) ListCheckpoints(vmName string) ([]hyperv.Checkpoint, error) {
	return []hyperv.Checkpoint{{Name: "clean", ID: "cp-1", IsCurrent: true}}, nil
}

func (f *fakeBackend) ListTemplates() []template.Template {
	return []template.Template{{ID: "tpl-1", Name: "测试模板", Kind: template.KindCreate}}
}

func (f *fakeBackend) SaveTemplate(item template.Template) (*template.Template, error) {
	if strings.TrimSpace(item.Name) == "" {
		return nil, errors.New("模板名称不能为空")
	}
	item.ID = "tpl-saved"
	return &item, nil
}

func (f *fakeBackend) RemoveTemplate(id string) error {
	if id == "missing" {
		return errors.New("模板不存在")
	}
	return nil
}

func (f *fakeBackend) DeployTemplate(req template.DeployRequest) (*template.DeployResult, error) {
	if err := req.ValidateDeploy(); err != nil {
		return nil, err
	}
	result := &template.DeployResult{Total: req.Count}
	for i := 1; i <= req.Count; i++ {
		result.Tasks = append(result.Tasks, template.DeployedTask{
			TaskID: "T-DEPLOY-" + string(rune('0'+i)),
			Name:   req.DeployName(i),
		})
	}
	return result, nil
}

func (f *fakeBackend) InstallHyperV(restart bool) (*hyperv.HyperVInstallResult, error) {
	f.installCalls++
	return &hyperv.HyperVInstallResult{Ok: true, NeedsReboot: !restart, Message: "已安装"}, nil
}

// ---------- 租期 ----------

func (f *fakeBackend) ListLeases() []lease.Lease {
	return []lease.Lease{{
		ID:        "lease-1",
		VMName:    "vm-1",
		ExpiresAt: "2026-12-31T23:59:59Z",
		GraceDays: 3,
		Status:    lease.StatusActive,
	}}
}

func (f *fakeBackend) SaveLease(item lease.Lease) (*lease.Lease, error) {
	if strings.TrimSpace(item.VMName) == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	if item.ID == "" {
		item.ID = "lease-saved"
	}
	return &item, nil
}

func (f *fakeBackend) RemoveLease(id string) error {
	if id == "missing" {
		return errors.New("租期记录不存在")
	}
	return nil
}

func (f *fakeBackend) RenewLease(id string, days int) (*lease.Lease, error) {
	if id == "missing" {
		return nil, errors.New("租期记录不存在，可能已被删除")
	}
	if days < 1 || days > 3650 {
		return nil, errors.New("续费天数必须在 1 到 3650 之间")
	}
	return &lease.Lease{ID: id, VMName: "vm-1", Status: lease.StatusActive}, nil
}

func (f *fakeBackend) GetLeaseByVM(vmName string) (*lease.Lease, bool) {
	if vmName == "vm-1" {
		return &lease.Lease{ID: "lease-1", VMName: vmName, Status: lease.StatusActive}, true
	}
	return nil, false
}

func (f *fakeBackend) GetLeaseHealth() string { return "" }

func (f *fakeBackend) Provision(req lease.ProvisionRequest) (*lease.ProvisionResult, error) {
	if strings.TrimSpace(req.TemplateID) == "" {
		return nil, errors.New("缺少模板 ID")
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, errors.New("虚拟机名称无效: 名称不能为空")
	}
	if req.Days < 1 || req.Days > 3650 {
		return nil, errors.New("租期天数必须在 1 到 3650 之间")
	}
	return &lease.ProvisionResult{
		TaskID: "T-PROVISION",
		VMName: req.Name,
		Lease:  lease.Lease{ID: "lease-new", VMName: req.Name, Status: lease.StatusActive},
	}, nil
}

func (f *fakeBackend) GetVMMetrics(name string) []hyperv.VMMetric {
	return []hyperv.VMMetric{{Timestamp: "2026-12-06T10:00:00Z", CPUUsagePercent: 12.5}}
}

func (f *fakeBackend) GetAllVMMetrics() map[string]hyperv.VMMetric {
	return map[string]hyperv.VMMetric{
		"vm1": {Timestamp: "2026-12-06T10:00:00Z", CPUUsagePercent: 12.5, State: "Running"},
	}
}

func (f *fakeBackend) GetHostMetrics() []hyperv.HostMetric {
	return []hyperv.HostMetric{
		{Timestamp: "2026-12-06T10:00:00Z", CPUUsagePercent: 20, MemoryTotalMB: 32768, MemoryUsedMB: 8192},
	}
}

func (f *fakeBackend) GetLatestHostMetric() *hyperv.HostMetric {
	return &hyperv.HostMetric{Timestamp: "2026-12-06T10:00:00Z", CPUUsagePercent: 20}
}

func (f *fakeBackend) GetMetricsStatus() (string, string) {
	return "2026-12-06T10:00:00Z", ""
}

func (f *fakeBackend) RefreshEnvironmentStatus() (*hyperv.EnvironmentStatus, error) {
	f.envRefreshes++
	return f.GetEnvironmentStatus()
}

func (f *fakeBackend) ResolveVMRDPAddress(vmName, networkName string) (string, error) {
	if vmName == "offline" {
		return "", errors.New("虚拟机当前是「Off」")
	}
	return "10.0.0.5:3389", nil
}

func (f *fakeBackend) SubmitCreate(req hyperv.CreateRequest) (*tasks.Task, error) {
	return &tasks.Task{ID: "T-CREATE", Kind: "create", Target: req.Name, Status: "queued"}, nil
}

func (f *fakeBackend) SubmitClone(req hyperv.CloneRequest) (*tasks.Task, error) {
	f.lastClone = req
	return &tasks.Task{ID: "T-CLONE", Kind: "clone", Target: req.NewName, Status: "queued"}, nil
}

func (f *fakeBackend) SubmitReplaceDisks(req hyperv.ReplaceDisksRequest) (*tasks.Task, error) {
	return &tasks.Task{ID: "T-REPLACE-DISKS", Kind: "replace-disks", Target: req.TargetName, Status: "queued"}, nil
}

func (f *fakeBackend) SubmitEdit(name string, req hyperv.EditRequest) (*tasks.Task, error) {
	return &tasks.Task{ID: "T-EDIT", Kind: "edit", Target: name, Status: "queued"}, nil
}

func (f *fakeBackend) SubmitDelete(name string, deleteFiles bool) (*tasks.Task, error) {
	f.lastDeleteFiles = deleteFiles
	return &tasks.Task{ID: "T-DELETE", Kind: "delete", Target: name, Status: "queued"}, nil
}

func (f *fakeBackend) SubmitPower(name string, action string) (*tasks.Task, error) {
	switch action {
	case "start", "stop", "turnoff", "save", "pause", "resume", "restart":
	default:
		return nil, errors.New("未知的电源操作")
	}
	return &tasks.Task{ID: "T-POWER", Kind: "power", Target: name, Status: "queued"}, nil
}

func (f *fakeBackend) ListTasks(limit int) ([]tasks.Task, error) {
	return []tasks.Task{{ID: "T1", Status: "running", Progress: 42}}, nil
}

func (f *fakeBackend) GetTask(id string) (*tasks.Task, error) {
	if id == "missing" {
		return nil, errors.New("任务不存在")
	}
	return &tasks.Task{ID: id, Status: "running", Progress: 42}, nil
}

func (f *fakeBackend) CancelTask(id string) error { return nil }

func (f *fakeBackend) GetEnvironmentStatus() (*hyperv.EnvironmentStatus, error) {
	return &hyperv.EnvironmentStatus{Ready: true}, nil
}

func (f *fakeBackend) GetHostCapacity() (*hyperv.HostCapacity, error) {
	return &hyperv.HostCapacity{HostID: "local", LogicalProcessors: 16, AvailableCPU: 12}, nil
}

func (f *fakeBackend) GetTunnelStatus() tunnel.Status {
	return tunnel.Status{Enabled: false}
}

func (f *fakeBackend) GetTunnelProfileStatuses() map[string]tunnel.Status {
	return map[string]tunnel.Status{}
}

func (f *fakeBackend) SaveTunnelProfile(profile settings.TunnelProfile) (*settings.Settings, error) {
	value := settings.Defaults()
	value.TunnelProfiles = []settings.TunnelProfile{profile}
	return &value, nil
}

func (f *fakeBackend) RemoveTunnelProfile(id string) (*settings.Settings, error) {
	value := settings.Defaults()
	return &value, nil
}

func (f *fakeBackend) RestartTunnelProfile(id string) (tunnel.Status, error) {
	return tunnel.Status{}, nil
}

func (f *fakeBackend) SaveTunnelProfileProxy(profileID string, proxy settings.TunnelProfileProxy) (*settings.Settings, error) {
	value := settings.Defaults()
	return &value, nil
}

func (f *fakeBackend) RemoveTunnelProfileProxy(profileID, proxyName string) (*settings.Settings, error) {
	value := settings.Defaults()
	return &value, nil
}

func (f *fakeBackend) ParseTunnelConfig(text string) (*tunnel.ParsedConfig, error) {
	return &tunnel.ParsedConfig{}, nil
}

func (f *fakeBackend) ProbeTunnelServer(profile settings.TunnelProfile) (*tunnel.ServerInfo, error) {
	return &tunnel.ServerInfo{Reachable: true}, nil
}

func (f *fakeBackend) ListAPIKeysWeb() ([]settings.APIKey, error) {
	return []settings.APIKey{}, nil
}

func (f *fakeBackend) CreateAPIKeyWeb(name, permission string) (*settings.APIKey, error) {
	return &settings.APIKey{ID: "key-test", Name: name, Permission: permission}, nil
}

func (f *fakeBackend) UpdateAPIKeyWeb(id, name, permission string) (*settings.APIKey, error) {
	return &settings.APIKey{ID: id, Name: name, Permission: permission}, nil
}

func (f *fakeBackend) DeleteAPIKeyWeb(id string) error { return nil }

func (f *fakeBackend) RegenerateAPIKeyTokenWeb(id string) (*settings.APIKey, error) {
	return &settings.APIKey{ID: id, Token: "new-token"}, nil
}

func (f *fakeBackend) ListPortForwards() []portforward.Rule {
	return []portforward.Rule{}
}

func (f *fakeBackend) GetPortForwardStatuses() map[string]portforward.Status {
	return map[string]portforward.Status{}
}

func (f *fakeBackend) ReconcilePortForwards() map[string]portforward.Status {
	return map[string]portforward.Status{}
}

func (f *fakeBackend) SavePortForward(rule portforward.Rule) ([]portforward.Rule, error) {
	return []portforward.Rule{rule}, nil
}

func (f *fakeBackend) RemovePortForward(id string) ([]portforward.Rule, error) {
	return []portforward.Rule{}, nil
}

func (f *fakeBackend) RestartPortForward(id string) ([]portforward.Rule, error) {
	return []portforward.Rule{}, nil
}

func (f *fakeBackend) GetEnhancedSessionStatus() (*hyperv.EnhancedSessionStatus, error) {
	return &hyperv.EnhancedSessionStatus{Supported: true}, nil
}

func (f *fakeBackend) SetEnhancedSession(enabled bool) error { return nil }

func (f *fakeBackend) ClearFinishedTasks() int { return 0 }

func (f *fakeBackend) GetTaskStats() tasks.Stats { return tasks.Stats{Total: 1, Running: 1} }

func (f *fakeBackend) GetSettings() (*settings.Settings, error) {
	value := settings.Defaults()
	return &value, nil
}

func (f *fakeBackend) SaveSettings(value settings.Settings) (*settings.Settings, error) {
	return &value, nil
}

func (f *fakeBackend) GetDataDirectory() string { return `C:\data` }

func (f *fakeBackend) GetVersions() (string, string) { return "0.6.0", "3.1.0" }

func (f *fakeBackend) IsAdmin() bool { return true }

func startServer(t *testing.T) (*fakeBackend, string, func()) {
	t.Helper()
	backend := &fakeBackend{}
	server := httpapi.New(backend, nil)
	status := server.Apply(httpapi.Config{
		Enabled:       true,
		ListenAddress: "127.0.0.1",
		Port:          0,
		Username:      "admin",
		Password:      "secret",
		APIKeys: []settings.APIKey{{
			ID: "key-test", Name: "test", Token: "secret-token", Permission: settings.PermissionAdmin,
		}},
		CaptchaDebug: true,
	})
	if !status.Running {
		t.Fatalf("API 启动失败: %s", status.Error)
	}
	return backend, "http://" + status.Address, server.Shutdown
}

func doRequest(t *testing.T, method, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	return response, data
}

func TestHTTPAPIAuth(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, _ := doRequest(t, http.MethodGet, base+"/api/v1/vms", "", nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未带 Token 应返回 401，实际 %d", response.StatusCode)
	}

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/vms", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("带 Token 请求应返回 200，实际 %d：%s", response.StatusCode, body)
	}

	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/health", "", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("健康检查应公开访问，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPILocalCapabilities(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/capabilities", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("能力接口应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if !strings.Contains(string(body), `"nestedVirtualization":true`) {
		t.Fatalf("能力接口内容不正确: %s", body)
	}

	response, body = doRequest(t, http.MethodGet, base+"/api/v1/capacity", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("资源接口应返回 200，实际 %d：%s", response.StatusCode, body)
	}

	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/hosts", "secret-token", nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("主机切换接口应已移除，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPINAT(t *testing.T) {
	backend, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/nat", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("NAT 列表应返回 200，实际 %d：%s", response.StatusCode, body)
	}

	response, body = doRequest(t, http.MethodPost, base+"/api/v1/nat", "secret-token", map[string]any{
		"name": "NAT-Test", "switchName": "NAT-Test", "hostIP": "192.168.120.1", "prefixLength": 24,
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("创建 NAT 应返回 201，实际 %d：%s", response.StatusCode, body)
	}
	if backend.lastNAT.Name != "NAT-Test" {
		t.Fatalf("NAT 请求未传给后端: %+v", backend.lastNAT)
	}
}

func TestHTTPAPIPortForwardReconcile(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodPost, base+"/api/v1/portforwards/reconcile", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("重算端口转发应返回 200，实际 %d：%s", response.StatusCode, body)
	}
}

func TestHTTPAPIResources(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/vms", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("虚拟机列表应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	var list struct {
		Items []hyperv.VM `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("虚拟机列表内容不正确: %v %s", err, body)
	}

	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/vms/vm1", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("虚拟机详情应返回 200，实际 %d", response.StatusCode)
	}

	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/vms/vm1/suggest-clone-path", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("建议目录接口应返回 200，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPISubmitClone(t *testing.T) {
	backend, base, shutdown := startServer(t)
	defer shutdown()

	request := map[string]any{
		"newName":             "clone-1",
		"targetDirectory":     `D:\VMs`,
		"stopSourceIfRunning": true,
		"memory": map[string]any{
			"startupMB": 4096,
			"dynamic":   false,
			"minimumMB": 1024,
			"maximumMB": 8192,
		},
		"cpuCount":      4,
		"switchName":    "",
		"bandwidthMbps": 100,
	}

	response, body := doRequest(t, http.MethodPost, base+"/api/v1/vms/win11/clone", "secret-token", request)
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("克隆提交应返回 202，实际 %d：%s", response.StatusCode, body)
	}
	if location := response.Header.Get("Location"); location != "/api/v1/tasks/T-CLONE" {
		t.Fatalf("Location 头不正确: %s", location)
	}
	if backend.lastClone.SourceName != "win11" {
		t.Fatalf("路径中的源虚拟机名称未传给后端: %+v", backend.lastClone)
	}
	if backend.lastClone.NewName != "clone-1" {
		t.Fatalf("请求体解析不正确: %+v", backend.lastClone)
	}
}

func TestHTTPAPIDeleteAndPower(t *testing.T) {
	backend, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodDelete, base+"/api/v1/vms/vm1?deleteFiles=true", "secret-token", nil)
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("删除提交应返回 202，实际 %d：%s", response.StatusCode, body)
	}
	if !backend.lastDeleteFiles {
		t.Fatal("deleteFiles 查询参数未传递")
	}

	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/vms/vm1/power", "secret-token", map[string]string{"action": "start"})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("电源提交应返回 202，实际 %d", response.StatusCode)
	}

	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/vms/vm1/power", "secret-token", map[string]string{"action": "invalid"})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法电源操作应返回 400，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPITasks(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/tasks", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("任务列表应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if !strings.Contains(string(body), `"progress":42`) {
		t.Fatalf("任务列表内容不正确: %s", body)
	}

	response, body = doRequest(t, http.MethodGet, base+"/api/v1/tasks/T1", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("任务详情应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	var task tasks.Task
	if err := json.Unmarshal(body, &task); err != nil || task.Progress != 42 {
		t.Fatalf("任务详情解析不正确: %v %s", err, body)
	}

	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/tasks/missing", "secret-token", nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在的任务应返回 404，实际 %d", response.StatusCode)
	}

	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/tasks/T1/cancel", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("取消任务应返回 200，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPIInvalidBody(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	request, _ := http.NewRequest(http.MethodPost, base+"/api/v1/vms", strings.NewReader("{not json"))
	request.Header.Set("Authorization", "Bearer secret-token")
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应返回 400，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPISummaryList(t *testing.T) {
	backend, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/vms?summary=1", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("轻量列表应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if backend.summaryCalls != 1 {
		t.Fatalf("summary=1 应使用轻量接口，实际调用 %d 次", backend.summaryCalls)
	}
}

func TestHTTPAPILoginRateLimit(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	bad := func() map[string]string {
		return map[string]string{
			"username":     "admin",
			"password":     "wrong",
			"captchaToken": solveCaptcha(t, base),
		}
	}
	for i := 0; i < 5; i++ {
		response, body := doRequest(t, http.MethodPost, base+"/api/v1/auth/login", "", bad())
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("第 %d 次错误密码应返回 401，实际 %d：%s", i+1, response.StatusCode, body)
		}
	}
	response, body := doRequest(t, http.MethodPost, base+"/api/v1/auth/login", "", bad())
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("连续失败后应返回 429，实际 %d：%s", response.StatusCode, body)
	}
	if response.Header.Get("Retry-After") == "" {
		t.Fatal("429 响应应包含 Retry-After")
	}
}

// solveCaptcha 在测试模式下读取 debugOffset 并完成一次滑块验证。
func solveCaptcha(t *testing.T, base string) string {
	t.Helper()
	response, body := doRequest(t, http.MethodPost, base+"/api/v1/auth/captcha", "", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("获取验证码失败: %d %s", response.StatusCode, body)
	}
	var challenge struct {
		ID          string `json:"id"`
		DebugOffset int    `json:"debugOffset"`
	}
	if err := json.Unmarshal(body, &challenge); err != nil || challenge.ID == "" {
		t.Fatalf("验证码响应不正确: %v %s", err, body)
	}
	response, body = doRequest(t, http.MethodPost, base+"/api/v1/auth/captcha/verify", "", map[string]any{
		"id": challenge.ID, "offset": challenge.DebugOffset,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("滑块验证失败: %d %s", response.StatusCode, body)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &result); err != nil || result.Token == "" {
		t.Fatalf("验证 token 不正确: %v %s", err, body)
	}
	return result.Token
}

func TestHTTPAPICaptchaRequired(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	// 不带滑块 token 的登录必须被拒绝。
	response, body := doRequest(t, http.MethodPost, base+"/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "secret",
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺少滑块验证应返回 400，实际 %d：%s", response.StatusCode, body)
	}

	// 错误位置会消耗挑战，不能重复尝试。
	response, body = doRequest(t, http.MethodPost, base+"/api/v1/auth/captcha", "", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("获取验证码失败: %d %s", response.StatusCode, body)
	}
	var challenge struct {
		ID          string `json:"id"`
		DebugOffset int    `json:"debugOffset"`
	}
	if err := json.Unmarshal(body, &challenge); err != nil {
		t.Fatal(err)
	}
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/auth/captcha/verify", "", map[string]any{
		"id": challenge.ID, "offset": challenge.DebugOffset + 80,
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("错误位置应返回 400，实际 %d", response.StatusCode)
	}
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/auth/captcha/verify", "", map[string]any{
		"id": challenge.ID, "offset": challenge.DebugOffset,
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("挑战应只能尝试一次，实际 %d", response.StatusCode)
	}

	// 正确完成后可以登录，token 只能使用一次。
	token := solveCaptcha(t, base)
	response, body = doRequest(t, http.MethodPost, base+"/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "secret", "captchaToken": token,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("完成滑块后登录应成功，实际 %d：%s", response.StatusCode, body)
	}
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "secret", "captchaToken": token,
	})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("replay 的滑块 token 应被拒绝，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPIVMConsoleRequiresRunningVM(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	// 关机状态：在 WebSocket 握手之前返回 409，让前端能显示可读原因。
	response, body := doRequest(t, http.MethodGet, base+"/api/v1/vms/offline/console", "secret-token", nil)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("关机虚拟机应返回 409，实际 %d：%s", response.StatusCode, body)
	}
	if !strings.Contains(string(body), "error") {
		t.Fatalf("错误响应缺少 error 字段: %s", body)
	}
}

func TestHTTPAPIVMConsoleRequiresAuth(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, _ := doRequest(t, http.MethodGet, base+"/api/v1/vms/vm1/console", "", nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录访问远程桌面应返回 401，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPIRejectsCrossSiteWrite(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	// 带正确 Token 的跨站写请求也必须被拒绝。
	request, err := http.NewRequest(http.MethodPost, base+"/api/v1/tasks/clear", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret-token")
	request.Header.Set("Origin", "https://evil.example.com")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("跨站写请求应返回 403，实际 %d", response.StatusCode)
	}

	// 同源写请求正常放行。
	request, err = http.NewRequest(http.MethodPost, base+"/api/v1/tasks/clear", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret-token")
	request.Header.Set("Origin", base)
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("同源写请求应返回 200，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPISecFetchSiteCrossSiteRejected(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	request, err := http.NewRequest(http.MethodPost, base+"/api/v1/vms", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret-token")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("Sec-Fetch-Site: cross-site 应返回 403，实际 %d", response.StatusCode)
	}
}

func TestVerifySameOriginAllowsProxyForwardedHost(t *testing.T) {
	// 反向代理会改写 Host 并把原始域名放在 X-Forwarded-Host；
	// 此时 Origin 与 X-Forwarded-Host 一致也应放行，否则穿透后无法保存任何设置。
	backend := &fakeBackend{}
	server := httpapi.New(backend, nil)
	status := server.Apply(httpapi.Config{
		Enabled: true, ListenAddress: "127.0.0.1", Port: 0,
		Username: "admin", Password: "secret",
		APIKeys: []settings.APIKey{{ID: "k", Name: "k", Token: "secret-token", Permission: settings.PermissionAdmin}},
	})
	defer server.Shutdown()
	if !status.Running {
		t.Fatalf("启动失败: %s", status.Error)
	}
	base := "http://" + status.Address

	request, err := http.NewRequest(http.MethodPost, base+"/api/v1/tasks/clear", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret-token")
	request.Header.Set("Origin", "https://hv.example.com")
	request.Header.Set("X-Forwarded-Host", "hv.example.com")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("反代场景下同源写请求应放行，实际 %d", response.StatusCode)
	}
}

func TestHumanizeErrorMapsImplementationDetails(t *testing.T) {
	cases := []struct {
		in       error
		contains string
	}{
		{errors.New("PowerShell 执行失败: exit status 1"), "Hyper-V 命令执行失败"},
		{errors.New(`json: unknown field "foo"`), "无法识别的字段"},
		{errors.New("invalid character 'x' looking for beginning of value"), "请求格式不正确"},
		{os.ErrPermission, "访问权限"},
		{os.ErrNotExist, "不存在"},
		{errors.New("普通业务错误：端口重复"), "端口重复"},
	}
	for _, tc := range cases {
		got := httpapi.HumanizeErrorForTest(tc.in)
		if !strings.Contains(got, tc.contains) {
			t.Fatalf("%v → %q，期望包含 %q", tc.in, got, tc.contains)
		}
	}
}

func TestHumanizeErrorRecognizesMissingCmdlet(t *testing.T) {
	raw := errors.New(`无法将“Get-VMNetworkAdapter”项识别为 cmdlet、函数、脚本文件或可运行程序的名称。请检查名称的拼写，如果包括路径，请确保路径正确，然后再试一次。`)
	got := httpapi.HumanizeErrorForTest(raw)
	if !strings.Contains(got, "Hyper-V 命令") || !strings.Contains(got, "Get-VMNetworkAdapter") {
		t.Fatalf("缺少命令的错误应转成可读提示，实际 %q", got)
	}
	if strings.Contains(got, "请检查名称的拼写") {
		t.Fatalf("不应把原始 PowerShell 文本透给用户: %q", got)
	}
}

func TestExtractCmdletNameFromPowerShellError(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"无法将“Get-VM”项识别为 cmdlet、函数、脚本文件或可运行程序的名称。", "Get-VM"},
		{"无法将\"Set-VMMemory\"项识别为 cmdlet、函数、脚本文件或可运行程序的名称。", "Set-VMMemory"},
		{"无法将“项识别为”项识别为 cmdlet", ""},
	}
	for _, tc := range cases {
		got := httpapi.HumanizeErrorForTest(errors.New(tc.raw))
		if tc.want == "" {
			// 不应把中文说明当成命令名。
			if strings.Contains(got, "「项识别为」") {
				t.Fatalf("把说明文字误当成命令名: %q", got)
			}
			continue
		}
		if !strings.Contains(got, tc.want) {
			t.Fatalf("%q 应包含命令名 %q，实际 %q", tc.raw, tc.want, got)
		}
	}
}

func TestHTTPAPIEnvironmentRefreshSkipsCache(t *testing.T) {
	backend, base, shutdown := startServer(t)
	defer shutdown()

	// 普通请求走缓存路径，不触发刷新。
	response, body := doRequest(t, http.MethodGet, base+"/api/v1/environment", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("环境检查应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if backend.envRefreshes != 0 {
		t.Fatalf("普通请求不应触发强制刷新，实际 %d 次", backend.envRefreshes)
	}

	// refresh=1 必须绕过缓存。
	response, body = doRequest(t, http.MethodGet, base+"/api/v1/environment?refresh=1", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("强制刷新应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if backend.envRefreshes != 1 {
		t.Fatalf("refresh=1 应触发一次强制刷新，实际 %d 次", backend.envRefreshes)
	}
}

func TestHTTPAPITemplates(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	// 列表
	response, body := doRequest(t, http.MethodGet, base+"/api/v1/templates", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("模板列表应返回 200，实际 %d：%s", response.StatusCode, body)
	}

	// 保存
	response, body = doRequest(t, http.MethodPost, base+"/api/v1/templates", "secret-token",
		map[string]any{"name": "新模板", "kind": "create"})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("保存模板应返回 200，实际 %d：%s", response.StatusCode, body)
	}

	// 空名称应拒绝
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/templates", "secret-token",
		map[string]any{"name": "", "kind": "create"})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("空名称应返回 400，实际 %d", response.StatusCode)
	}

	// 删除不存在
	response, _ = doRequest(t, http.MethodDelete, base+"/api/v1/templates/missing", "secret-token", nil)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("删除不存在的模板应返回 400，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPIDeployTemplate(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodPost, base+"/api/v1/templates/tpl-1/deploy", "secret-token",
		map[string]any{"count": 3, "namePrefix": "web"})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("部署应返回 202，实际 %d：%s", response.StatusCode, body)
	}
	var result struct {
		Total int `json:"total"`
		Tasks []struct {
			Name string `json:"name"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("解析部署结果失败: %v", err)
	}
	if result.Total != 3 || len(result.Tasks) != 3 {
		t.Fatalf("部署结果 = %+v", result)
	}
	if result.Tasks[0].Name != "web-001" {
		t.Fatalf("首个名称 = %q", result.Tasks[0].Name)
	}

	// 数量超限应拒绝
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/templates/tpl-1/deploy", "secret-token",
		map[string]any{"count": 999, "namePrefix": "web"})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("超限数量应返回 400，实际 %d", response.StatusCode)
	}
}

func TestHTTPAPIMetrics(t *testing.T) {
	_, base, shutdown := startServer(t)
	defer shutdown()

	response, body := doRequest(t, http.MethodGet, base+"/api/v1/metrics", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("指标列表应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if !strings.Contains(string(body), "updatedAt") {
		t.Fatalf("指标响应缺少 updatedAt: %s", body)
	}

	response, body = doRequest(t, http.MethodGet, base+"/api/v1/vms/vm1/metrics", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("单机指标应返回 200，实际 %d：%s", response.StatusCode, body)
	}
	if !strings.Contains(string(body), "samples") {
		t.Fatalf("单机指标缺少 samples: %s", body)
	}
}

func TestHTTPAPIInstallHyperVRequiresAdmin(t *testing.T) {
	// 单独起一个带只读 Key 的服务，验证权限拦截。
	backend := &fakeBackend{}
	server := httpapi.New(backend, nil)
	status := server.Apply(httpapi.Config{
		Enabled: true, ListenAddress: "127.0.0.1", Port: 0,
		Username: "admin", Password: "secret",
		APIKeys: []settings.APIKey{
			{ID: "admin-key", Name: "admin", Token: "secret-token", Permission: settings.PermissionAdmin},
			{ID: "read-key", Name: "readonly", Token: "read-token", Permission: settings.PermissionRead},
		},
	})
	defer server.Shutdown()
	if !status.Running {
		t.Fatalf("启动失败: %s", status.Error)
	}
	base := "http://" + status.Address

	// 只读 Key 不允许启用 Hyper-V（会改动操作系统）。
	request, err := http.NewRequest(http.MethodPost, base+"/api/v1/environment/install-hyperv", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer read-token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("只读 Key 应被拒绝，实际 %d", response.StatusCode)
	}
	if backend.installCalls != 0 {
		t.Fatal("被拒绝的请求不应执行安装")
	}

	// admin Key 可以通过（fake 返回成功）。
	response, body := doRequest(t, http.MethodPost, base+"/api/v1/environment/install-hyperv", "secret-token",
		map[string]any{"restart": false})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("管理员应能启用，实际 %d：%s", response.StatusCode, body)
	}
	if backend.installCalls != 1 {
		t.Fatalf("应执行一次安装，实际 %d", backend.installCalls)
	}
}

// 租期接口的完整路径：列表、保存、续费、按虚拟机查询、开通。
func TestHTTPAPILeases(t *testing.T) {
	backend := &fakeBackend{}
	server := httpapi.New(backend, nil)
	status := server.Apply(httpapi.Config{
		Enabled: true, ListenAddress: "127.0.0.1", Port: 0,
		Username: "admin", Password: "secret",
		APIKeys: []settings.APIKey{
			{ID: "admin-key", Name: "admin", Token: "secret-token", Permission: settings.PermissionAdmin},
			{ID: "write-key", Name: "writer", Token: "write-token", Permission: settings.PermissionWrite},
		},
	})
	defer server.Shutdown()
	if !status.Running {
		t.Fatalf("启动失败: %s", status.Error)
	}
	base := "http://" + status.Address

	// 列表
	response, body := doRequest(t, http.MethodGet, base+"/api/v1/leases", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("列表应返回 200，实际 %d: %s", response.StatusCode, body)
	}
	var list struct {
		Items []lease.Lease `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].VMName != "vm-1" {
		t.Fatalf("列表内容不正确: %+v", list.Items)
	}

	// 保存：缺少 VMName 应 400
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/leases", "secret-token", map[string]any{})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法请求应返回 400，实际 %d", response.StatusCode)
	}

	// 保存合法记录
	response, body = doRequest(t, http.MethodPost, base+"/api/v1/leases", "secret-token", map[string]any{
		"vmName": "vm-2", "expiresAt": "2026-12-31T23:59:59Z", "graceDays": 7,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("保存应返回 200，实际 %d: %s", response.StatusCode, body)
	}

	// 续费：非法天数
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/leases/lease-1/renew", "secret-token", map[string]any{"days": 0})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法续费天数应返回 400，实际 %d", response.StatusCode)
	}
	// 续费：记录不存在
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/leases/missing/renew", "secret-token", map[string]any{"days": 30})
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("不存在的租期应返回 400，实际 %d", response.StatusCode)
	}
	// 续费成功
	response, body = doRequest(t, http.MethodPost, base+"/api/v1/leases/lease-1/renew", "secret-token", map[string]any{"days": 30})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("续费应返回 200，实际 %d: %s", response.StatusCode, body)
	}

	// 按虚拟机查询：有记录 / 无记录
	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/vms/vm-1/lease", "secret-token", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("已有租期应返回 200，实际 %d", response.StatusCode)
	}
	response, _ = doRequest(t, http.MethodGet, base+"/api/v1/vms/vm-9/lease", "secret-token", nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("没有租期应返回 404，实际 %d", response.StatusCode)
	}

	// 删除记录
	response, _ = doRequest(t, http.MethodDelete, base+"/api/v1/leases/lease-1", "secret-token", nil)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("删除应返回 204，实际 %d", response.StatusCode)
	}

	// write 级 Key 不能改租期：到期会自动删虚拟机，属于不可逆操作。
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/leases", "write-token", map[string]any{
		"vmName": "vm-3", "expiresAt": "2026-12-31T23:59:59Z",
	})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("write Key 改租期应被拒绝，实际 %d", response.StatusCode)
	}
}

// 开通接口：一次调用完成建机 + 设租期。
func TestHTTPAPIProvision(t *testing.T) {
	backend := &fakeBackend{}
	server := httpapi.New(backend, nil)
	status := server.Apply(httpapi.Config{
		Enabled: true, ListenAddress: "127.0.0.1", Port: 0,
		Username: "admin", Password: "secret",
		APIKeys: []settings.APIKey{
			{ID: "admin-key", Name: "admin", Token: "secret-token", Permission: settings.PermissionAdmin},
			{ID: "write-key", Name: "writer", Token: "write-token", Permission: settings.PermissionWrite},
			{ID: "read-key", Name: "reader", Token: "read-token", Permission: settings.PermissionRead},
		},
	})
	defer server.Shutdown()
	if !status.Running {
		t.Fatalf("启动失败: %s", status.Error)
	}
	base := "http://" + status.Address

	// 付费平台用 write Key 即可开通（不需要 admin）。
	response, body := doRequest(t, http.MethodPost, base+"/api/v1/provision", "write-token", map[string]any{
		"templateId": "tpl-1", "name": "web-001", "days": 30, "graceDays": 3, "autoDelete": true,
	})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("开通应返回 202，实际 %d: %s", response.StatusCode, body)
	}
	var result lease.ProvisionResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.TaskID == "" || result.VMName != "web-001" {
		t.Fatalf("开通结果不完整: %+v", result)
	}

	// 参数校验
	bad := []map[string]any{
		{"templateId": "", "name": "a", "days": 30},
		{"templateId": "tpl-1", "name": "", "days": 30},
		{"templateId": "tpl-1", "name": "a", "days": 0},
		{"templateId": "tpl-1", "name": "a", "days": 4000},
	}
	for i, payload := range bad {
		response, _ := doRequest(t, http.MethodPost, base+"/api/v1/provision", "write-token", payload)
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("第 %d 个非法请求应返回 400，实际 %d", i, response.StatusCode)
		}
	}

	// 只读 Key 不能开通
	response, _ = doRequest(t, http.MethodPost, base+"/api/v1/provision", "read-token", map[string]any{
		"templateId": "tpl-1", "name": "web-002", "days": 30,
	})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("只读 Key 开通应被拒绝，实际 %d", response.StatusCode)
	}
}

// writeTestCertificate 生成一张自签名测试证书，返回 PEM 文件路径。
func writeTestCertificate(t *testing.T) (certFile string, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.test"},
		DNSNames:     []string{"example.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("编码私钥失败: %v", err)
	}
	dir := t.TempDir()
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("写入证书失败: %v", err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("写入私钥失败: %v", err)
	}
	return certFile, keyFile
}

func TestServerServesHTTPSWithManualCertificate(t *testing.T) {
	certFile, keyFile := writeTestCertificate(t)
	server := httpapi.New(&fakeBackend{}, nil)
	status := server.Apply(httpapi.Config{
		Enabled:       true,
		ListenAddress: "127.0.0.1",
		Port:          0,
		Username:      "admin",
		Password:      "secret",
		TLS: httpapi.TLSConfig{
			Enabled:  true,
			Mode:     "manual",
			Domain:   "example.test",
			CertFile: certFile,
			KeyFile:  keyFile,
		},
	})
	defer server.Shutdown()

	if !status.Running {
		t.Fatalf("HTTPS 服务未启动: %s", status.Error)
	}
	if !status.TLS || status.Scheme != "https" {
		t.Fatalf("状态应为 HTTPS，实际 tls=%v scheme=%q warning=%q", status.TLS, status.Scheme, status.TLSWarning)
	}

	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // 测试自签名证书
	}}
	response, err := client.Get("https://" + status.Address + "/api/v1/health")
	if err != nil {
		t.Fatalf("访问 HTTPS 失败: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health 状态 = %d", response.StatusCode)
	}
}

func TestServerFallsBackToHTTPWhenAutoCertificateMissing(t *testing.T) {
	server := httpapi.New(&fakeBackend{}, nil)
	status := server.Apply(httpapi.Config{
		Enabled:       true,
		ListenAddress: "127.0.0.1",
		Port:          0,
		Username:      "admin",
		Password:      "secret",
		TLS: httpapi.TLSConfig{
			Enabled:  true,
			Mode:     "auto",
			Domain:   "example.test",
			CacheDir: t.TempDir(),
		},
	})
	defer server.Shutdown()

	if !status.Running {
		t.Fatalf("回退后的 HTTP 服务未启动: %s", status.Error)
	}
	if status.TLS || status.Scheme != "http" {
		t.Fatalf("没有证书时不应切到 HTTPS，实际 tls=%v scheme=%q", status.TLS, status.Scheme)
	}
	if status.TLSWarning == "" {
		t.Fatal("回退 HTTP 时应说明原因")
	}
}

func cookieValue(cookies []*http.Cookie, name string) string {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	return ""
}

func requestWithCookie(method, url, name, value string) (*http.Response, []byte) {
	request, _ := http.NewRequest(method, url, nil)
	if name != "" {
		request.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return &http.Response{StatusCode: 0}, []byte(err.Error())
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response, body
}

func TestSessionAndRefreshTokenSurviveRestart(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	newServer := func() (*httpapi.Server, string, func()) {
		server := httpapi.New(&fakeBackend{}, nil)
		status := server.Apply(httpapi.Config{
			Enabled:       true,
			ListenAddress: "127.0.0.1",
			Port:          0,
			Username:      "admin",
			Password:      "secret",
			AuthKey:       key,
			CaptchaDebug:  true,
		})
		if !status.Running {
			t.Fatalf("API 启动失败: %s", status.Error)
		}
		return server, "http://" + status.Address, server.Shutdown
	}

	server, base, _ := newServer()
	captchaToken := solveCaptcha(t, base)
	response, body := doRequest(t, http.MethodPost, base+"/api/v1/auth/login", "", map[string]string{
		"username": "admin", "password": "secret", "captchaToken": captchaToken,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("登录失败: %d %s", response.StatusCode, body)
	}
	access := cookieValue(response.Cookies(), "hvvm_session")
	refresh := cookieValue(response.Cookies(), "hvvm_refresh")
	if access == "" || refresh == "" {
		t.Fatalf("登录应同时签发访问与刷新 token，实际 access=%q refresh=%q", access, refresh)
	}

	// 模拟应用重启：换一个监听端口，但使用同一份持久化签名密钥。
	server.Shutdown()
	server2, base2, shutdown2 := newServer()
	defer shutdown2()

	me, meBody := requestWithCookie(http.MethodGet, base2+"/api/v1/auth/me", "hvvm_session", access)
	if me.StatusCode != http.StatusOK {
		t.Fatalf("重启后访问 token 应仍然有效，实际 %d: %s", me.StatusCode, meBody)
	}

	refreshResponse, refreshBody := requestWithCookie(http.MethodPost, base2+"/api/v1/auth/refresh", "hvvm_refresh", refresh)
	if refreshResponse.StatusCode != http.StatusOK {
		t.Fatalf("重启后 refresh token 应仍然有效，实际 %d: %s", refreshResponse.StatusCode, refreshBody)
	}
	if cookieValue(refreshResponse.Cookies(), "hvvm_session") == "" {
		t.Fatal("refresh 应返回新的访问 token")
	}

	// 改密码后旧 token 必须失效。
	server2.UpdateAuth(httpapi.Config{
		Enabled:  true,
		Username: "admin",
		Password: "newsecret",
		AuthKey:  key,
	})
	me, _ = requestWithCookie(http.MethodGet, base2+"/api/v1/auth/me", "hvvm_session", access)
	if me.StatusCode != http.StatusUnauthorized {
		t.Fatalf("改密码后旧访问 token 应失效，实际 %d", me.StatusCode)
	}
}
