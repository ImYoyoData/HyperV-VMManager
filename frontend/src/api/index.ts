import { HyperVService as WailsHyperVService } from "../../bindings/hypervvmmanager/internal/service";
import type { Bootstrap } from "../../bindings/hypervvmmanager/internal/service/models";
import type { APIKeyRequest } from "../../bindings/hypervvmmanager/internal/service/models";
import type {
  VM,
  HostInfo,
  HostCapabilities,
  VirtualSwitch,
  HostNetworkAdapter,
  EnhancedSessionStatus,
  EnvironmentStatus,
  EnvironmentCheck,
  HostCapacity,
  CreateRequest,
  CloneRequest,
  ReplaceDisksRequest,
  EditRequest,
  CreateSwitchRequest,
  MemoryOptions,
  NATNetwork,
  NATStaticMapping,
  CreateNATRequest,
  NATStaticMappingRequest,
  RemoveNATStaticMappingRequest,
} from "../../bindings/hypervvmmanager/internal/hyperv/models";
import type { Task, TaskLog, Stats as TaskStats } from "../../bindings/hypervvmmanager/internal/tasks/models";
import type {
  Settings,
  APIKey,
  TunnelProfile,
  TunnelProfileProxy,
} from "../../bindings/hypervvmmanager/internal/settings/models";
import type { Status as APIStatus } from "../../bindings/hypervvmmanager/internal/httpapi/models";
import type { VMMetric } from "../../bindings/hypervvmmanager/internal/hyperv/models";
import type {
  Template as VMTemplate,
  DeployRequest,
  DeployResult,
} from "../../bindings/hypervvmmanager/internal/template/models";
import type { HyperVInstallResult } from "../../bindings/hypervvmmanager/internal/hyperv/models";
import type {
  Lease,
  ProvisionRequest,
  ProvisionResult,
} from "../../bindings/hypervvmmanager/internal/lease/models";
import type {
  Status as TunnelStatus,
  ParsedConfig as TunnelParsedConfig,
  ServerInfo as TunnelServerInfo,
} from "../../bindings/hypervvmmanager/internal/tunnel/models";
import type {
  Rule as PortForwardRule,
  Status as PortForwardStatus,
} from "../../bindings/hypervvmmanager/internal/portforward/models";

export type {
  Bootstrap,
  VM,
  HostInfo,
  HostCapabilities,
  VirtualSwitch,
  HostNetworkAdapter,
  EnhancedSessionStatus,
  EnvironmentStatus,
  EnvironmentCheck,
  HostCapacity,
  Task,
  TaskLog,
  TaskStats,
  Settings,
  APIKey,
  TunnelProfile,
  TunnelProfileProxy,
  APIKeyRequest,
  APIStatus,
  TunnelStatus,
  TunnelParsedConfig,
  TunnelServerInfo,
  PortForwardRule,
  PortForwardStatus,
  CreateRequest,
  CloneRequest,
  ReplaceDisksRequest,
  EditRequest,
  CreateSwitchRequest,
  MemoryOptions,
  NATNetwork,
  NATStaticMapping,
  CreateNATRequest,
  NATStaticMappingRequest,
  RemoveNATStaticMappingRequest,
  VMMetric,
  VMTemplate,
  DeployRequest,
  DeployResult,
  HyperVInstallResult,
  Lease,
  ProvisionRequest,
  ProvisionResult,
};

/** 宿主机资源采样。 */
export interface HostMetric {
  timestamp: string;
  cpuUsagePercent: number;
  logicalProcessors: number;
  memoryTotalMB: number;
  memoryUsedMB: number;
  memoryFreeMB: number;
  memoryUsagePercent: number;
  diskFreeGB: number;
  diskTotalGB: number;
  diskUsagePercent: number;
  vmCount: number;
  runningVmCount: number;
}

/** 宿主机指标响应。 */
export interface HostMetricsResponse {
  updatedAt: string;
  error?: string;
  latest?: HostMetric | null;
  samples?: HostMetric[] | null;
}

/** 单机指标历史响应（HTTP 接口专有，绑定里没有对应类型）。 */
export interface VMMetricHistory {
  name: string;
  updatedAt: string;
  error?: string;
  samples: VMMetric[] | null;
}

/** 全机最新采样响应。 */
export interface MetricsStatus {
  updatedAt: string;
  error?: string;
  items?: Record<string, VMMetric>;
}

export interface DirectoryEntry {
  name: string;
  path: string;
  isDir: boolean;
  size?: number;
}

export interface DirectoryListing {
  path: string;
  parent: string;
  entries: DirectoryEntry[];
}

/** 虚拟机快照（检查点）。 */
export interface Checkpoint {
  name: string;
  id: string;
  description?: string;
  parentName?: string;
  createdAt?: string;
  isCurrent: boolean;
}

export interface CaptchaChallenge {
  id: string;
  background: string;
  piece: string;
  width: number;
  height: number;
  pieceSize: number;
  pieceY: number;
  expiresIn: number;
  /** 仅测试模式返回，生产环境没有这个字段。 */
  debugOffset?: number;
}

/** 「一键申请证书」的结果（不含私钥）。 */
export interface WebCertificateInfo {
  domain: string;
  notAfter: string;
  issuer: string;
}

/** 已保存的虚拟机凭据摘要（不含密码）。 */
export interface VMCredentialView {
  vmName: string;
  username: string;
  domain?: string;
  hasPassword: boolean;
  updatedAt?: string;
}

/** 自动登录时返回的完整凭据。 */
export interface VMCredentialSecret {
  vmName: string;
  username: string;
  domain?: string;
  password?: string;
}

/** 内部 NAT 网络 DHCP 租约。 */
export interface DHCPLease {
  ip: string;
  mac: string;
  hostName?: string;
  expiresAt: string;
}

/** 内部 NAT 网络 DHCP 状态。 */
export interface DHCPStatus {
  running: boolean;
  natName?: string;
  switchName?: string;
  interfaceName?: string;
  hostIP?: string;
  prefix?: string;
  rangeStart?: string;
  rangeEnd?: string;
  error?: string;
  leases?: DHCPLease[];
}

/** 远程桌面端口延迟测量结果。 */
export interface VMLatency {
  address: string;
  milliseconds: number;
}

/** 虚拟机内切换 DHCP 后读到的地址。 */
export interface GuestDHCPAddress {
  interfaceAlias: string;
  ip: string;
}

export interface GuestDHCPResult {
  vmName: string;
  addresses: GuestDHCPAddress[];
}


// Wails 桌面端使用 WebView2 / WKWebView / WebKitGTK；普通浏览器没有这些原生桥接。
// 注意：@wailsio/runtime 在普通浏览器里也会创建 window._wails 对象，
// 而且控制台套壳同样用 WebView2 / WKWebView 打开远程网页，页面里也会出现
// window.chrome.webview / window.wails，因此不能只看这些对象。
// 桌面端的页面由 Wails 内嵌资源服务器提供（Windows 是 http://wails.localhost，
// macOS 是 wails://localhost），用页面来源判断最可靠；套壳代理的页面来源是
// http://127.0.0.1:<端口>，会继续走网页模式（HTTP + Cookie）。
function hasNativeWebview(): boolean {
  if (typeof window === "undefined") return false;
  const location = window.location;
  return location.protocol === "wails:" || location.hostname === "wails.localhost";
}

// Wails v3 server 模式会额外加载 /wails/ 运行时脚本；自定义网页控制台没有。
function hasWailsRuntimeScript(): boolean {
  if (typeof document === "undefined") return false;
  return Array.from(document.scripts).some((script) =>
    (script.src || "").includes("/wails/")
  );
}

// 独立网页控制台（HTTP API）走 webService；Wails server 模式仍然使用 Wails 绑定。
export const isWebMode =
  typeof window !== "undefined" && !hasNativeWebview() && !hasWailsRuntimeScript();

export const isServerMode =
  typeof window !== "undefined" && !hasNativeWebview() && hasWailsRuntimeScript();

// 只要是用浏览器打开的界面，就不应该显示“网页控制台”自身的监听配置，
// 也不能启动 VMConnect、系统工具等桌面进程。
export const isBrowserMode = isWebMode || isServerMode;

interface WebRequestOptions {
  silent?: boolean;
  /** 内部使用：刷新 token 本身或登录失败时不要再触发刷新。 */
  skipRefresh?: boolean;
}

let refreshPromise: Promise<boolean> | null = null;

/** 用 refresh cookie 换取新的访问 token；并发请求共用一次刷新。 */
function refreshWebSession(): Promise<boolean> {
  if (!refreshPromise) {
    refreshPromise = (async () => {
      try {
        const response = await fetch("/api/v1/auth/refresh", {
          method: "POST",
          credentials: "same-origin",
        });
        return response.ok;
      } catch {
        return false;
      }
    })().finally(() => {
      refreshPromise = null;
    });
  }
  return refreshPromise;
}

async function webFetch<T>(
  path: string,
  init: RequestInit = {},
  options: WebRequestOptions = {}
): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const canRefresh =
    !options.skipRefresh &&
    !path.startsWith("/auth/login") &&
    !path.startsWith("/auth/captcha") &&
    !path.startsWith("/auth/logout") &&
    !path.startsWith("/auth/refresh");

  // 401 时先用 refresh token 静默续期，再重试一次原请求。
  for (let attempt = 0; attempt < 2; attempt++) {
    // 请求超时：宿主机执行 PowerShell 可能较慢，但超过 30 秒仍然没有响应时
    // 应该明确告诉用户，而不是让按钮一直转圈。
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 30000);
    let response: Response;
    try {
      response = await fetch(`/api/v1${path}`, {
        credentials: "same-origin",
        signal: controller.signal,
        ...init,
        headers,
      });
    } catch (err) {
      // fetch 本身失败（服务未启动、网络断开）时浏览器只抛英文 TypeError，
      // 这里替换成可执行的中文提示。
      if ((err as Error)?.name === "AbortError") {
        throw new Error("请求超时：管理服务 30 秒内没有响应，请稍后重试或查看服务端日志。");
      }
      throw new Error("无法连接到管理服务，请确认服务仍在运行后重试。");
    } finally {
      clearTimeout(timeout);
    }

    const text = await response.text();
    let data: unknown = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = text;
      }
    }
    if (!response.ok) {
      if (response.status === 401 && attempt === 0 && canRefresh) {
        if (await refreshWebSession()) {
          continue;
        }
      }
      if (response.status === 401 && !options.silent) {
        window.dispatchEvent(new CustomEvent("hvvm:unauthorized"));
      }
      let message = defaultStatusMessage(response.status);
      if (data && typeof data === "object" && "error" in data) {
        const error = String((data as Record<string, unknown>).error).trim();
        if (error) message = error;
      }
      throw new Error(message);
    }
    return data as T;
  }
  throw new Error(defaultStatusMessage(401));
}

/** 服务端没给出具体原因时的兜底文案，说清楚发生了什么以及该做什么。 */
function defaultStatusMessage(status: number): string {
  if (status === 401) return "登录状态已失效，请重新登录。";
  if (status === 403) return "当前账号没有执行该操作的权限。";
  if (status === 404) return "请求的对象不存在，可能已被删除，请刷新页面后重试。";
  if (status === 409) return "该操作与当前状态冲突，可能已有正在进行的任务。";
  if (status === 429) return "操作过于频繁，请稍后再试。";
  if (status >= 500) return "管理服务处理请求时出错，请稍后重试；若持续出现请查看服务端日志。";
  return `请求失败（HTTP ${status}）。`;
}

function postJSON<T>(path: string, body?: unknown): Promise<T> {
  return webFetch<T>(path, {
    method: "POST",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

function segment(value: string): string {
  return encodeURIComponent(value);
}

async function listItems<T>(path: string): Promise<T[]> {
  const result = await webFetch<{ items: T[] | null }>(path);
  return result.items ?? [];
}

async function getWebBootstrap(): Promise<Bootstrap> {
  return webFetch<Bootstrap>("/bootstrap");
}

/** 获取服务端滑块验证挑战。 */
export async function getCaptchaChallenge(): Promise<CaptchaChallenge> {
  return webFetch<CaptchaChallenge>(
    "/auth/captcha",
    { method: "POST" },
    { silent: true }
  );
}

/** 提交滑块位置，服务端校验通过后返回一次性登录 token。 */
export async function verifyCaptcha(id: string, offset: number): Promise<string> {
  const result = await webFetch<{ token: string }>(
    "/auth/captcha/verify",
    {
      method: "POST",
      body: JSON.stringify({ id, offset }),
    },
    { silent: true }
  );
  return result.token;
}

/** 网页登录：成功后服务端写入 HttpOnly Cookie。 */
export async function webLogin(
  username: string,
  password: string,
  captchaToken: string
): Promise<void> {
  await webFetch(
    "/auth/login",
    {
      method: "POST",
      body: JSON.stringify({ username, password, captchaToken }),
    },
    { silent: true }
  );
  markWebAuthenticated();
}

let webAuthCheck: Promise<boolean> | null = null;

/** 检查当前浏览器会话是否已登录；结果在页面生命周期内缓存。 */
export function checkWebAuth(): Promise<boolean> {
  if (!isWebMode) return Promise.resolve(true);
  if (!webAuthCheck) {
    webAuthCheck = webMe()
      .then((result) => Boolean(result?.authenticated))
      .catch(() => false);
  }
  return webAuthCheck;
}

/** 登录成功后标记会话有效，避免路由守卫再次请求 /auth/me。 */
function markWebAuthenticated() {
  webAuthCheck = Promise.resolve(true);
}

/** 退出登录或会话失效时清掉缓存，下一次进入受保护页面会重新检查。 */
export function resetWebAuth() {
  webAuthCheck = null;
}

/** 网页退出登录。 */
export async function webLogout(): Promise<void> {
  resetWebAuth();
  try {
    await webFetch("/auth/logout", { method: "POST" }, { silent: true });
  } catch {
    // 忽略退出失败
  }
}

/** 检查网页登录状态。 */
export async function webMe(): Promise<{ authenticated: boolean; username?: string }> {
  return webFetch("/auth/me", {}, { silent: true });
}

// ---------- 虚拟机远程桌面凭据 ----------
// 凭据只保存在管理服务端（密码用 Windows DPAPI 加密）。
// 桌面端没有浏览器远程桌面，但同样可以录入账号密码，网页端打开时会自动登录。

/** 读取所有已保存的凭据摘要。 */
export async function listVMCredentials(): Promise<VMCredentialView[]> {
  if (isWebMode) {
    const result = await webFetch<{ items: VMCredentialView[] | null }>("/credentials");
    return result.items ?? [];
  }
  const items = await WailsHyperVService.ListVMCredentials();
  return (items ?? []) as VMCredentialView[];
}

/** 读取一台虚拟机的完整凭据（含密码），用于自动登录。 */
export async function getVMCredential(vmName: string): Promise<VMCredentialSecret> {
  if (isWebMode) {
    return webFetch<VMCredentialSecret>(`/vms/${segment(vmName)}/credentials`, {}, { silent: true });
  }
  const secret = await WailsHyperVService.GetVMCredential(vmName);
  if (!secret) throw new Error("该虚拟机还没有保存账号密码");
  return secret as VMCredentialSecret;
}

/** 保存一台虚拟机的凭据；password 留空表示沿用已保存的密码。 */
export async function saveVMCredential(
  vmName: string,
  value: { username: string; domain?: string; password?: string }
): Promise<VMCredentialView> {
  if (isWebMode) {
    return webFetch<VMCredentialView>(`/vms/${segment(vmName)}/credentials`, {
      method: "PUT",
      body: JSON.stringify(value),
    });
  }
  const view = await WailsHyperVService.SaveVMCredential(
    vmName,
    value.username,
    value.domain ?? "",
    value.password ?? ""
  );
  if (!view) throw new Error("保存账号密码失败");
  return view as VMCredentialView;
}

/** 删除一台虚拟机的凭据。 */
export async function removeVMCredential(vmName: string): Promise<void> {
  if (isWebMode) {
    await webFetch(`/vms/${segment(vmName)}/credentials`, { method: "DELETE" });
    return;
  }
  await WailsHyperVService.RemoveVMCredential(vmName);
}

/** 内部 NAT 网络 DHCP 运行状态与租约。 */
export async function getDHCPStatus(): Promise<DHCPStatus> {
  if (!isWebMode) {
    return { running: false };
  }
  return webFetch<DHCPStatus>("/nat/dhcp");
}

/** 重新同步 DHCP（新建/删除 NAT 后调用）。 */
export async function refreshDHCP(): Promise<DHCPStatus> {
  if (!isWebMode) {
    return { running: false };
  }
  return webFetch<DHCPStatus>("/nat/dhcp/refresh", { method: "POST" });
}

/** 测量管理服务到虚拟机 3389 端口的连接耗时。 */
export async function getVMLatency(vmName: string, network?: string): Promise<VMLatency> {
  if (!isWebMode) {
    throw new Error("远程桌面延迟只在网页端可用");
  }
  const query = network ? `?network=${encodeURIComponent(network)}` : "";
  return webFetch<VMLatency>(`/vms/${segment(vmName)}/latency${query}`, {}, { silent: true });
}

/**
 * 通过 PowerShell Direct 把虚拟机内网卡切换为自动获取 IP。
 * 使用管理服务里已保存的虚拟机账号密码，适合克隆后仍保留源机静态 IP 的场景。
 */
export async function setVMNetworkDHCP(vmName: string): Promise<GuestDHCPResult> {
  const fn = (
    HyperVService as unknown as {
      SetVMNetworkDHCP?: (name: string) => Promise<GuestDHCPResult>;
    }
  ).SetVMNetworkDHCP;
  if (!fn) {
    throw new Error("当前版本不支持自动配置虚拟机网络");
  }
  return fn(vmName);
}

const webService = {
  GetBootstrap: () => getWebBootstrap(),
  GetHostInfo: () => webFetch<HostInfo>("/host"),
  GetCapabilities: () => webFetch<HostCapabilities>("/capabilities"),
  GetEnvironmentStatus: () => webFetch<EnvironmentStatus>("/environment"),
  RefreshEnvironmentStatus: () => webFetch<EnvironmentStatus>("/environment?refresh=1"),
  GetHostCapacity: () => webFetch<HostCapacity>("/capacity"),
  GetEnhancedSessionStatus: () => webFetch<EnhancedSessionStatus>("/enhanced-session"),
  SetEnhancedSession: (enabled: boolean) => postJSON("/enhanced-session", { enabled }),

  ListVMs: () => listItems<VM>("/vms"),
  ListVMSummaries: () => listItems<VM>("/vms?summary=1"),
  RefreshVMSummaries: () => listItems<VM>("/vms?summary=1&refresh=1"),
  GetVM: (name: string) => webFetch<VM>(`/vms/${segment(name)}`),
  CheckVMConsole: (name: string, network?: string) =>
    webFetch<{ address: string; port: number }>(
      `/vms/${segment(name)}/console/check${network ? `?network=${encodeURIComponent(network)}` : ""}`
    ),
  SetVMNetworkDHCP: (name: string) =>
    webFetch<GuestDHCPResult>(`/vms/${segment(name)}/network-dhcp`, { method: "POST" }),
  GetAllMetrics: () => webFetch<MetricsStatus>("/metrics"),
  // 与 Wails 绑定保持一致：只返回采样数组。
  GetHostMetrics: async (): Promise<HostMetric[]> => {
    const data = await webFetch<HostMetricsResponse>("/host/metrics");
    return data.samples ?? [];
  },
  // 与 Wails 绑定保持一致：只返回采样数组，状态信息用 GetMetricsStatus 单独取。
  GetVMMetrics: async (name: string) => {
    const result = await webFetch<VMMetricHistory>(`/vms/${segment(name)}/metrics`);
    return result.samples ?? [];
  },

  ListTemplates: () => listItems<VMTemplate>("/templates"),
  SaveTemplate: (item: VMTemplate) => postJSON<VMTemplate>("/templates", item),
  RemoveTemplate: (id: string) =>
    webFetch(`/templates/${segment(id)}`, { method: "DELETE" }),
  DeployTemplate: (req: DeployRequest) =>
    postJSON<DeployResult>(`/templates/${segment(req.templateId)}/deploy`, req),

  // ---------- 租期与自动回收 ----------
  ListLeases: () => listItems<Lease>("/leases"),
  SaveLease: (item: Lease) => postJSON<Lease>("/leases", item),
  RemoveLease: (id: string) =>
    webFetch(`/leases/${segment(id)}`, { method: "DELETE" }),
  RenewLease: (id: string, days: number) =>
    postJSON<Lease>(`/leases/${segment(id)}/renew`, { days }),
  GetLeaseByVM: (vmName: string) =>
    webFetch<Lease>(`/vms/${segment(vmName)}/lease`),
  Provision: (req: ProvisionRequest) =>
    postJSON<ProvisionResult>("/provision", req),
  // 巡检整体健康状况：非空表示自动回收暂不可用。
  GetLeaseHealth: async () => {
    const response = await webFetch<{ items?: Lease[]; health?: string }>("/leases");
    return response.health ?? "";
  },

  InstallHyperV: (restart: boolean) =>
    postJSON<HyperVInstallResult>("/environment/install-hyperv", { restart }),

  ListCheckpoints: async (name: string) => {
    const result = await webFetch<{ items: Checkpoint[] | null }>(
      `/vms/${segment(name)}/checkpoints`
    );
    return result.items ?? [];
  },
  SubmitCheckpoint: (name: string, body: { action: string; name?: string; description?: string }) =>
    webFetch<Task>(`/vms/${segment(name)}/checkpoints`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  ListSwitches: () => listItems<VirtualSwitch>("/switches"),
  ListHostNetworkAdapters: () => listItems<HostNetworkAdapter>("/host-network-adapters"),
  CreateSwitch: (req: CreateSwitchRequest) => postJSON("/switches", req),
  RemoveSwitch: (name: string) =>
    webFetch(`/switches/${segment(name)}`, { method: "DELETE" }),

  // NAT 与端口映射桌面端 / 网页端共用同一套 HTTP 接口。
  ListNATNetworks: () => listItems<NATNetwork>("/nat"),
  CreateNATNetwork: (req: CreateNATRequest) => postJSON("/nat", req),
  RemoveNATNetwork: (name: string) =>
    webFetch(`/nat/${segment(name)}`, { method: "DELETE" }),
  AddNATStaticMapping: (req: NATStaticMappingRequest) => postJSON("/nat/mappings", req),
  RemoveNATStaticMapping: (req: RemoveNATStaticMappingRequest) =>
    webFetch("/nat/mappings", {
      method: "DELETE",
      body: JSON.stringify(req),
    }),

  SuggestCloneDirectory: (sourceName: string) =>
    webFetch<{ directory: string }>(
      `/vms/${segment(sourceName)}/suggest-clone-path`
    ).then((result) => result.directory),

  SubmitCreate: (req: CreateRequest) =>
    webFetch<Task>("/vms", {
      method: "POST",
      body: JSON.stringify(req),
    }),
  SubmitClone: (req: CloneRequest) =>
    webFetch<Task>(`/vms/${segment(req.sourceName)}/clone`, {
      method: "POST",
      body: JSON.stringify(req),
    }),
  SubmitReplaceDisks: (req: ReplaceDisksRequest) =>
    webFetch<Task>(`/vms/${segment(req.targetName)}/replace-disks`, {
      method: "POST",
      body: JSON.stringify(req),
    }),
  SubmitEdit: (name: string, req: EditRequest) =>
    webFetch<Task>(`/vms/${segment(name)}`, {
      method: "PATCH",
      body: JSON.stringify(req),
    }),
  SubmitDelete: (name: string, deleteFiles: boolean) =>
    webFetch<Task>(`/vms/${segment(name)}?deleteFiles=${deleteFiles ? "true" : "false"}`, {
      method: "DELETE",
    }),
  SubmitPower: (name: string, action: string) =>
    postJSON<Task>(`/vms/${segment(name)}/power`, { action }),

  ListTasks: (limit: number) => listItems<Task>(`/tasks?limit=${limit}`),
  GetTask: (id: string) => webFetch<Task>(`/tasks/${segment(id)}`),
  CancelTask: (id: string) => postJSON(`/tasks/${segment(id)}/cancel`),
  ClearFinishedTasks: () =>
    postJSON<{ removed: number }>("/tasks/clear").then((result) => result.removed),
  GetTaskStats: () => webFetch<TaskStats>("/tasks/stats"),

  GetSettings: () => webFetch<Settings>("/settings"),
  SaveSettings: (value: Settings) =>
    webFetch<Settings>("/settings", {
      method: "PUT",
      body: JSON.stringify(value),
    }),
  // 一键申请免费证书（Let's Encrypt）。证书只写入服务端缓存，
  // 之后保存"启用 HTTPS"才会切换监听。
  ApplyWebCertificate: (domain: string, email: string, directoryURL: string, challengePort: number) =>
    postJSON<WebCertificateInfo>("/web/tls/apply", {
      domain,
      email,
      directoryUrl: directoryURL,
      challengePort,
    }),

  ListAPIKeys: () => webFetch<APIKey[]>("/apikeys"),
  CreateAPIKey: (request: APIKeyRequest) => postJSON<APIKey>("/apikeys", request),
  UpdateAPIKey: (request: APIKeyRequest) =>
    webFetch<APIKey>(`/apikeys/${segment(request.id ?? "")}`, {
      method: "PATCH",
      body: JSON.stringify(request),
    }),
  DeleteAPIKey: (id: string) =>
    webFetch<{ ok: boolean }>(`/apikeys/${segment(id)}`, { method: "DELETE" }).then(
      () => undefined
    ),
  RegenerateAPIKeyToken: (id: string) =>
    postJSON<APIKey>(`/apikeys/${segment(id)}/regenerate`),

  IsAdmin: () => getWebBootstrap().then((value) => value.isAdmin),
  GetAPIStatus: () => getWebBootstrap().then((value) => value.api),

  GetTunnelStatus: () => webFetch<TunnelStatus>("/tunnel"),
  GetTunnelProfileStatuses: () =>
    webFetch<Record<string, TunnelStatus>>("/tunnel/profiles/statuses"),
  ProbeTunnelServer: (profile: TunnelProfile) =>
    postJSON<TunnelServerInfo>("/tunnel/probe", profile),
  SaveTunnelProfile: (profile: TunnelProfile) =>
    postJSON<Settings>("/tunnel/profiles", profile),
  RemoveTunnelProfile: (id: string) =>
    webFetch<Settings>(`/tunnel/profiles/${segment(id)}`, { method: "DELETE" }),
  SaveTunnelProfileProxy: (profileID: string, proxy: TunnelProfileProxy) =>
    postJSON<Settings>(`/tunnel/profiles/${segment(profileID)}/proxies`, proxy),
  RemoveTunnelProfileProxy: (profileID: string, proxyName: string) =>
    webFetch<Settings>(
      `/tunnel/profiles/${segment(profileID)}/proxies/${segment(proxyName)}`,
      { method: "DELETE" }
    ),
  ParseTunnelConfig: (text: string) =>
    postJSON<TunnelParsedConfig>("/tunnel/parse", { text }),
  RestartTunnelProfile: (id: string) =>
    postJSON<TunnelStatus>(`/tunnel/profiles/${segment(id)}/restart`),

  // 端口转发在宿主机执行 netsh，网页端通过本地 HTTP API 调用。
  ListPortForwards: () => webFetch<PortForwardRule[]>("/portforwards"),
  GetPortForwardStatuses: () =>
    webFetch<Record<string, PortForwardStatus>>("/portforwards/statuses"),
  ReconcilePortForwards: () =>
    postJSON<Record<string, PortForwardStatus>>("/portforwards/reconcile"),
  SavePortForward: (rule: PortForwardRule) =>
    postJSON<PortForwardRule[]>("/portforwards", rule),
  RemovePortForward: (id: string) =>
    webFetch<PortForwardRule[]>(`/portforwards/${segment(id)}`, { method: "DELETE" }),
  RestartPortForward: (id: string) =>
    postJSON<PortForwardRule[]>(`/portforwards/${segment(id)}/restart`),

  // 网页端使用只读目录浏览接口代替操作系统文件对话框。
  PickFile: () =>
    Promise.reject(new Error("网页端请使用路径浏览选择文件")),
  PickFileIn: () =>
    Promise.reject(new Error("网页端请使用路径浏览选择文件")),
  PickDirectory: () =>
    Promise.reject(new Error("网页端请使用路径浏览选择目录")),
  PickDirectoryIn: () =>
    Promise.reject(new Error("网页端请使用路径浏览选择目录")),
  ListDirectory: (path: string) =>
    webFetch<DirectoryListing>(`/fs/list?path=${encodeURIComponent(path)}`),
  OpenLogDir: () =>
    Promise.reject(new Error("网页控制台不能打开宿主机日志目录")),
  OpenTool: () => Promise.reject(new Error("网页控制台不能打开宿主机管理工具")),
  ConnectVM: () => Promise.reject(new Error("VMConnect 只能在桌面端启动")),
  RestartElevated: () => Promise.reject(new Error("网页控制台不能重启桌面应用")),
};

// 桌面端使用 Wails 绑定；普通浏览器使用 HTTP + Cookie。
export const HyperVService = (
  isWebMode ? webService : WailsHyperVService
) as unknown as typeof WailsHyperVService & {
  ListDirectory(path: string): Promise<DirectoryListing>;
  CheckVMConsole(name: string, network?: string): Promise<{ address: string; port: number }>;
  RefreshEnvironmentStatus(): Promise<EnvironmentStatus>;
  GetAllMetrics(): Promise<MetricsStatus>;
  ListCheckpoints(name: string): Promise<Checkpoint[]>;
  SubmitCheckpoint(
    name: string,
    body: { action: string; name?: string; description?: string }
  ): Promise<Task>;
};

/** 网页端才能使用的目录浏览；桌面端返回 null，由原生对话框处理。 */
export async function listDirectory(path: string): Promise<DirectoryListing | null> {
  if (!isWebMode) return null;
  return webService.ListDirectory(path);
}

export function errorMessage(err: unknown): string {
  if (typeof err === "string") return err;
  if (err instanceof Error) return err.message;
  if (err && typeof err === "object") {
    const record = err as Record<string, unknown>;
    const message = record.message ?? record.error;
    if (typeof message === "string" && message.trim() !== "") {
      return message;
    }
    try {
      return JSON.stringify(err);
    } catch {
      return String(err);
    }
  }
  return String(err);
}

export function defaultMemory(settings: Settings): MemoryOptions {
  return {
    startupMB: settings.defaultMemoryStartupMB,
    dynamic: settings.defaultDynamicMemory,
    minimumMB: settings.defaultMemoryMinimumMB,
    maximumMB: settings.defaultMemoryMaximumMB,
  };
}
