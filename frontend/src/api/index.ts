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
  EditRequest,
  CreateSwitchRequest,
  MemoryOptions,
  NATNetwork,
  NATStaticMapping,
  CreateNATRequest,
  NATStaticMappingRequest,
  RemoveNATStaticMappingRequest,
};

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

// Wails 桌面端使用 WebView2 / WKWebView / WebKitGTK；普通浏览器没有这些原生桥接。
// 注意：@wailsio/runtime 在普通浏览器里也会创建 window._wails 对象，
// 因此不能用 _wails 是否存在来判断运行模式。
function hasNativeWebview(): boolean {
  if (typeof window === "undefined") return false;
  const w = window as unknown as {
    chrome?: { webview?: unknown };
    wails?: unknown;
    webkit?: { messageHandlers?: { external?: unknown } };
  };
  return !!w.chrome?.webview || !!w.wails || !!w.webkit?.messageHandlers?.external;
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
  const response = await fetch(`/api/v1${path}`, {
    credentials: "same-origin",
    ...init,
    headers,
  });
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
    if (response.status === 401 && !options.silent) {
      window.dispatchEvent(new CustomEvent("hvvm:unauthorized"));
    }
    let message = `请求失败（${response.status}）`;
    if (data && typeof data === "object" && "error" in data) {
      message = String((data as Record<string, unknown>).error);
    }
    throw new Error(message);
  }
  return data as T;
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
}

/** 网页退出登录。 */
export async function webLogout(): Promise<void> {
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

const webService = {
  GetBootstrap: () => getWebBootstrap(),
  GetHostInfo: () => webFetch<HostInfo>("/host"),
  GetCapabilities: () => webFetch<HostCapabilities>("/capabilities"),
  GetEnvironmentStatus: () => webFetch<EnvironmentStatus>("/environment"),
  GetHostCapacity: () => webFetch<HostCapacity>("/capacity"),
  GetEnhancedSessionStatus: () => webFetch<EnhancedSessionStatus>("/enhanced-session"),
  SetEnhancedSession: (enabled: boolean) => postJSON("/enhanced-session", { enabled }),

  ListVMs: () => listItems<VM>("/vms"),
  ListVMSummaries: () => listItems<VM>("/vms?summary=1"),
  GetVM: (name: string) => webFetch<VM>(`/vms/${segment(name)}`),
  CheckVMConsole: (name: string, network?: string) =>
    webFetch<{ address: string; port: number }>(
      `/vms/${segment(name)}/console/check${network ? `?network=${encodeURIComponent(network)}` : ""}`
    ),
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
