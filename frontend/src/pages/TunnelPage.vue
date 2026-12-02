<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import { NDropdown, useDialog, useMessage, type DropdownOption } from "naive-ui";
import {
  AddCircleOutline,
  ClipboardOutline,
  CloudOutline,
  RefreshOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage } from "../api";
import type {
  PortForwardRule,
  Settings,
  TunnelProfile,
  TunnelProfileProxy,
  TunnelServerInfo,
  TunnelStatus,
} from "../api";
import { useAppStore } from "../stores/app";
import { copyText as clipboardCopy } from "../utils/clipboard";

interface ProfileFormState {
  id: string;
  name: string;
  serverAddr: string;
  serverPort: number;
  apiPort: number;
  user: string;
  token: string;
  protocol: string;
  tlsEnable: boolean;
  disableCustomTLSFirstByte: boolean;
  managed: boolean;
  allowPortStart: number;
  allowPortEnd: number;
}

interface ProxyFormState {
  name: string;
  localIP: string;
  localPort: number;
  remotePort: number | null;
}

type TunnelProfileView = TunnelProfile & { proxies: TunnelProfileProxy[] };

const app = useAppStore();
const message = useMessage();
const dialog = useDialog();

const profileList = ref<TunnelProfileView[]>([]);
const profileStatuses = ref<Record<string, TunnelStatus>>({});
const profileBusy = ref("");

// 自建服务器编辑弹窗
const showServer = ref(false);
const savingServer = ref(false);
const editingProfile = ref<TunnelProfileView | null>(null);
const probeLoading = ref(false);
const probeResult = ref<TunnelServerInfo | null>(null);
const serverForm = reactive<ProfileFormState>({
  id: "",
  name: "",
  serverAddr: "",
  serverPort: 7000,
  apiPort: 7001,
  user: "",
  token: "",
  protocol: "tcp",
  tlsEnable: true,
  disableCustomTLSFirstByte: false,
  managed: true,
  allowPortStart: 0,
  allowPortEnd: 0,
});

// 端口（代理）编辑弹窗
const showProxy = ref(false);
const savingProxy = ref(false);
const proxyProfile = ref<TunnelProfileView | null>(null);
const editingProxyName = ref("");
const proxyForm = reactive<ProxyFormState>({
  name: "",
  localIP: "127.0.0.1",
  localPort: 3389,
  remotePort: null,
});

const portForwards = ref<PortForwardRule[]>([]);
const selectedForward = ref<string | null>(null);

const webPort = ref(17890);
const statusLoading = ref(false);
let tunnelTimer: ReturnType<typeof setInterval> | undefined;

const showDeployGuide = ref(false);
const deployLinuxCmd = `chmod +x hv-tunnelserver-linux-amd64
./hv-tunnelserver-linux-amd64`;
const deployConfig = `# 首次运行自动生成 hvfrps.toml；下面是可以手动修改的字段
bindAddr = "0.0.0.0"       # frpc 连接地址
bindPort = 7000            # 客户端填写的连接端口
apiAddr = "0.0.0.0"
apiPort = 7001             # 客户端检测/随机分配端口，默认 bindPort + 1
token = "首次启动自动生成的随机密钥"  # 客户端填写的认证密钥
allowPorts = "20000-30000" # 允许分配的远程端口范围
logLevel = "info"`;
const deployInspect = `# 查看当前生效配置（包含密钥、端口和允许范围）
./hv-tunnelserver -print-config

# 只生成配置文件并退出
./hv-tunnelserver -init

# 也可以临时覆盖配置
./hv-tunnelserver -bind-port 7000 -api-port 7001 \\
  -allow-ports 20000-30000 -token your-secret`;
const deployWindowsCmd = `# Windows（PowerShell / CMD）
.\\hv-tunnelserver-windows-amd64.exe
.\\hv-tunnelserver-windows-amd64.exe -print-config`;
const deployFirewall = `# Linux（ufw 示例）
ufw allow 7000/tcp
ufw allow 7001/tcp
ufw allow 20000:30000/tcp

# 云服务器还需要在安全组放行同样的端口`;
const deploySystemd = `# /etc/systemd/system/hv-tunnelserver.service
[Unit]
Description=HyperV Tunnel Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/hv-tunnelserver
ExecStart=/opt/hv-tunnelserver/hv-tunnelserver -config /opt/hv-tunnelserver/hvfrps.toml
Restart=always
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target

# systemctl daemon-reload && systemctl enable --now hv-tunnelserver`;

function releaseAsset(name: string) {
  const version = app.appVersion || "0.5.0";
  return `https://github.com/ImYoyoData/HyperV-VMManager/releases/download/v${version}/${name}`;
}

function openDownload(name: string) {
  window.open(releaseAsset(name), "_blank");
}

async function copyDeployText(value: string, label: string) {
  if (await clipboardCopy(value)) {
    message.success(`${label}已复制`);
  } else {
    message.warning("无法访问剪贴板，请手动选择复制");
  }
}

const showImport = ref(false);
const importText = ref("");
const importing = ref(false);
const importPlaceholder = `user = "your-frp-user"
auth.token = "your-frp-token"

serverAddr = "frp.example.com"
serverPort = 7000

transport.tls.enable = false
transport.tls.disableCustomTLSFirstByte = false

[[proxies]]
name = "my-tcp"
type = "tcp"
localIP = "127.0.0.1"
localPort = 5000
remotePort = 20000`;

const tunnelProtocolOptions = [
  { label: "TCP（默认，最稳定）", value: "tcp" },
  { label: "WebSocket（可穿过 HTTP 代理）", value: "websocket" },
  { label: "WSS（WebSocket + TLS）", value: "wss" },
  { label: "KCP（UDP 加速）", value: "kcp" },
  { label: "QUIC（UDP + TLS）", value: "quic" },
];

function applySettings(settings: Settings | null) {
  if (!settings) return;
  webPort.value = settings.web.port;
  profileList.value = (settings.tunnelProfiles ?? []).map((profile) => ({
    ...profile,
    proxies: (profile.proxies ?? []).map((proxy) => ({ ...proxy })),
  }));
}

watch(() => app.settings, applySettings, { immediate: true, deep: true });

// ---------- 独立穿透配置 ----------

function profileStatus(id: string): TunnelStatus | null {
  return profileStatuses.value[id] ?? null;
}

function profileStatusText(id: string): string {
  const profile = profileList.value.find((item) => item.id === id);
  if (!profile?.enabled) return "未启用";
  if ((profile.proxies?.length ?? 0) === 0) return "待添加端口";
  const status = profileStatus(id);
  if (!status) return "连接中";
  if (status.error) return "连接异常";
  if (status.connected) return "已连接";
  if (status.running) return "连接中";
  return "未运行";
}

function profileStatusType(id: string): "default" | "success" | "warning" | "error" {
  const profile = profileList.value.find((item) => item.id === id);
  if (!profile?.enabled) return "default";
  if ((profile.proxies?.length ?? 0) === 0) return "default";
  const status = profileStatus(id);
  if (!status) return "warning";
  if (status.error) return "error";
  if (status.connected) return "success";
  return "warning";
}

function proxyStatus(profileId: string, name: string) {
  const status = profileStatus(profileId);
  return status?.proxies?.find((proxy) => proxy.name === name) ?? null;
}

function proxyStatusText(profile: TunnelProfileView, proxy: TunnelProfileProxy): string {
  if (!profile.enabled) return "未启用";
  if (profile.proxies.length === 0) return "待添加端口";
  const profileState = profileStatus(profile.id);
  if (profileState && !profileState.running) {
    return profileState.error ? "失败" : "未运行";
  }
  const status = proxyStatus(profile.id, proxy.name);
  if (!status) return "连接中";
  switch (status.phase) {
    case "running":
      return "已生效";
    case "start error":
    case "check failed":
      return "失败";
    default:
      return "连接中";
  }
}

function proxyStatusType(
  profile: TunnelProfileView,
  proxy: TunnelProfileProxy
): "default" | "success" | "warning" | "error" {
  if (!profile.enabled) return "default";
  const profileState = profileStatus(profile.id);
  if (profileState && !profileState.running) {
    return profileState.error ? "error" : "default";
  }
  const status = proxyStatus(profile.id, proxy.name);
  if (!status) return "warning";
  switch (status.phase) {
    case "running":
      return "success";
    case "start error":
    case "check failed":
      return "error";
    default:
      return "warning";
  }
}

function remotePortOf(address: string | undefined): string {
  if (!address) return "";
  const index = address.lastIndexOf(":");
  if (index < 0) return address;
  return address.slice(index + 1);
}

function proxyRemoteText(profile: TunnelProfileView, proxy: TunnelProfileProxy): string {
  const status = proxyStatus(profile.id, proxy.name);
  if (status?.remoteAddr) {
    return `公网端口 ${remotePortOf(status.remoteAddr)}`;
  }
  if (proxy.remotePort > 0) {
    return `公网端口 ${proxy.remotePort}`;
  }
  return "公网端口：随机分配";
}

function profileSummary(profile: TunnelProfileView): string {
  if (profile.managed) {
    const range =
      (profile.allowPortStart ?? 0) > 0
        ? ` · 允许端口 ${profile.allowPortStart}-${profile.allowPortEnd}`
        : "";
    return `自建 · 检测端口 ${profile.apiPort || profile.serverPort + 1}${range}`;
  }
  return "第三方 frps";
}

async function loadProfileStatuses() {
  try {
    profileStatuses.value = ((await HyperVService.GetTunnelProfileStatuses()) ??
      {}) as Record<string, TunnelStatus>;
  } catch {
    // 状态查询失败不打断页面
  }
}

function openCreateServer() {
  editingProfile.value = null;
  serverForm.id = "";
  serverForm.name = "";
  serverForm.serverAddr = "";
  serverForm.serverPort = 7000;
  serverForm.apiPort = 7001;
  serverForm.user = "";
  serverForm.token = "";
  serverForm.protocol = "tcp";
  serverForm.tlsEnable = true;
  serverForm.disableCustomTLSFirstByte = false;
  serverForm.managed = true;
  serverForm.allowPortStart = 0;
  serverForm.allowPortEnd = 0;
  probeResult.value = null;
  showServer.value = true;
}

function openEditServer(profile: TunnelProfileView) {
  editingProfile.value = profile;
  serverForm.id = profile.id;
  serverForm.name = profile.name;
  serverForm.serverAddr = profile.serverAddr;
  serverForm.serverPort = profile.serverPort;
  serverForm.apiPort = profile.apiPort || profile.serverPort + 1;
  serverForm.user = profile.user || "";
  serverForm.token = "";
  serverForm.protocol = profile.protocol || "tcp";
  serverForm.tlsEnable = profile.tlsEnable !== false;
  serverForm.disableCustomTLSFirstByte = profile.disableCustomTLSFirstByte === true;
  serverForm.managed = profile.managed === true;
  serverForm.allowPortStart = profile.allowPortStart || 0;
  serverForm.allowPortEnd = profile.allowPortEnd || 0;
  probeResult.value = null;
  showServer.value = true;
}

function profileFromForm(): TunnelProfile {
  return {
    id: serverForm.id,
    name: serverForm.name.trim() || serverForm.serverAddr.trim(),
    enabled: editingProfile.value?.enabled ?? true,
    managed: serverForm.managed,
    apiPort: Number(serverForm.apiPort) || 0,
    allowPortStart: Number(serverForm.allowPortStart) || 0,
    allowPortEnd: Number(serverForm.allowPortEnd) || 0,
    serverAddr: serverForm.serverAddr.trim(),
    serverPort: Number(serverForm.serverPort),
    user: serverForm.user.trim(),
    token: serverForm.token,
    protocol: serverForm.protocol,
    tlsEnable: serverForm.tlsEnable,
    disableCustomTLSFirstByte: serverForm.disableCustomTLSFirstByte,
    proxies: editingProfile.value?.proxies ?? [],
  };
}

async function probeServer() {
  if (!serverForm.serverAddr.trim()) {
    message.warning("请先填写服务器地址");
    return;
  }
  probeLoading.value = true;
  probeResult.value = null;
  try {
    const info = await HyperVService.ProbeTunnelServer(profileFromForm());
    if (!info) {
      message.warning("没有收到检测结果");
      return;
    }
    probeResult.value = info;
    if (info.managed) {
      serverForm.managed = true;
      if (info.apiPort) serverForm.apiPort = info.apiPort;
      if (info.allowStart) serverForm.allowPortStart = info.allowStart;
      if (info.allowEnd) serverForm.allowPortEnd = info.allowEnd;
      message.success(`已连接 ${info.version || "自建穿透服务端"}，端口范围 ${info.allowStart}-${info.allowEnd}`);
    } else {
      message.warning(info.message || "连接端口已开放，但没有检测到自建服务端接口");
    }
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    probeLoading.value = false;
  }
}

async function saveServer() {
  if (!serverForm.serverAddr.trim()) {
    message.warning("请填写服务器地址");
    return;
  }
  if (serverForm.serverPort < 1 || serverForm.serverPort > 65535) {
    message.warning("连接端口必须在 1 到 65535 之间");
    return;
  }
  if (serverForm.managed && (serverForm.apiPort < 1 || serverForm.apiPort > 65535)) {
    message.warning("检测端口必须在 1 到 65535 之间");
    return;
  }
  savingServer.value = true;
  try {
    const saved = await HyperVService.SaveTunnelProfile(profileFromForm());
    if (saved) {
      app.settings = saved;
    }
    showServer.value = false;
    message.success(editingProfile.value ? "服务器配置已更新" : "自建服务器已添加");
    window.setTimeout(() => void loadProfileStatuses(), 1000);
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    savingServer.value = false;
  }
}

const profileActionOptions: DropdownOption[] = [
  { label: "编辑服务器", key: "edit" },
  { type: "divider", key: "profile-action-divider" },
  { label: "删除配置", key: "delete" },
];

function onProfileAction(key: string, profile: TunnelProfileView) {
  if (key === "edit") {
    openEditServer(profile);
    return;
  }
  if (key === "delete") {
    removeProfile(profile);
  }
}

function openAddProxy(profile: TunnelProfileView) {
  proxyProfile.value = profile;
  editingProxyName.value = "";
  proxyForm.name = "";
  proxyForm.localIP = "127.0.0.1";
  proxyForm.localPort = 3389;
  proxyForm.remotePort = null;
  selectedForward.value = null;
  showProxy.value = true;
}

function openEditProxy(profile: TunnelProfileView, proxy: TunnelProfileProxy) {
  proxyProfile.value = profile;
  editingProxyName.value = proxy.name;
  proxyForm.name = proxy.name;
  proxyForm.localIP = proxy.localIP || "127.0.0.1";
  proxyForm.localPort = proxy.localPort;
  proxyForm.remotePort = proxy.remotePort > 0 ? proxy.remotePort : null;
  selectedForward.value = null;
  showProxy.value = true;
}

function nextProxyName(profile: TunnelProfileView, localPort: number, remotePort: number | null): string {
  const base = `tcp-${remotePort && remotePort > 0 ? remotePort : localPort}`;
  const used = new Set((profile.proxies ?? []).map((proxy) => proxy.name));
  if (!used.has(base)) return base;
  let suffix = 2;
  while (used.has(`${base}-${suffix}`)) suffix++;
  return `${base}-${suffix}`;
}

function applyForwardTarget(value: string | null) {
  const rule = portForwards.value.find((item) => item.id === value);
  if (!rule) return;
  proxyForm.localIP = "127.0.0.1";
  proxyForm.localPort = rule.externalPort;
  if (!proxyForm.name) {
    proxyForm.name = `tcp-${rule.externalPort}`;
  }
  selectedForward.value = null;
}

async function saveProxy() {
  if (!proxyProfile.value) return;
  if (proxyForm.localPort < 1 || proxyForm.localPort > 65535) {
    message.warning("本地端口必须在 1 到 65535 之间");
    return;
  }
  if (proxyForm.remotePort !== null && (proxyForm.remotePort < 1 || proxyForm.remotePort > 65535)) {
    message.warning("远程端口必须在 1 到 65535 之间，留空表示随机分配");
    return;
  }
  const actualName =
    editingProxyName.value ||
    proxyForm.name.trim() ||
    nextProxyName(proxyProfile.value, Number(proxyForm.localPort), proxyForm.remotePort);
  if (
    !editingProxyName.value &&
    (proxyProfile.value.proxies ?? []).some((proxy) => proxy.name === actualName)
  ) {
    message.warning(`端口名称「${actualName}」已存在，请换一个名称`);
    return;
  }
  savingProxy.value = true;
  try {
    const saved = await HyperVService.SaveTunnelProfileProxy(proxyProfile.value.id, {
      name: actualName,
      type: "tcp",
      localIP: proxyForm.localIP.trim() || "127.0.0.1",
      localPort: Number(proxyForm.localPort),
      remotePort: proxyForm.remotePort === null ? 0 : Number(proxyForm.remotePort),
    });
    if (saved) {
      app.settings = saved;
      const updated = saved.tunnelProfiles?.find((item) => item.id === proxyProfile.value?.id);
      const updatedProxies = updated?.proxies ?? [];
      const proxy = updatedProxies.find((item) => item.name === actualName);
      if (proxy && proxy.remotePort > 0) {
        message.success(`端口已添加，公网端口 ${proxy.remotePort}`);
      } else {
        message.success("端口已添加并正在连接");
      }
    }
    showProxy.value = false;
    window.setTimeout(() => void loadProfileStatuses(), 1000);
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    savingProxy.value = false;
  }
}

function removeProxy(profile: TunnelProfileView, proxy: TunnelProfileProxy) {
  dialog.warning({
    title: "删除端口映射",
    content: `确定删除「${proxy.name}」吗？对应的公网端口会立即停止转发。`,
    positiveText: "删除",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        const saved = await HyperVService.RemoveTunnelProfileProxy(profile.id, proxy.name);
        if (saved) {
          app.settings = saved;
        }
        message.success("端口已删除");
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

async function toggleProfile(profile: TunnelProfileView, enabled: boolean) {
  const previous = profile.enabled;
  profile.enabled = enabled;
  profileBusy.value = `toggle:${profile.id}`;
  try {
    const saved = await HyperVService.SaveTunnelProfile({ ...profile, enabled });
    if (saved) {
      app.settings = saved;
    }
    window.setTimeout(() => void loadProfileStatuses(), 800);
  } catch (err) {
    profile.enabled = previous;
    message.error(errorMessage(err));
  } finally {
    profileBusy.value = "";
  }
}

function removeProfile(profile: TunnelProfileView) {
  dialog.warning({
    title: "删除穿透配置",
    content: `确定删除「${profile.name}」吗？对应的 frpc 连接和端口会立即停止。`,
    positiveText: "删除",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        const saved = await HyperVService.RemoveTunnelProfile(profile.id);
        if (saved) {
          app.settings = saved;
        }
        message.success("穿透配置已删除");
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

async function restartProfile(profile: TunnelProfileView) {
  profileBusy.value = `restart:${profile.id}`;
  try {
    const status = await HyperVService.RestartTunnelProfile(profile.id);
    profileStatuses.value = { ...profileStatuses.value, [profile.id]: status };
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    profileBusy.value = "";
  }
}

// ---------- 粘贴 frpc 配置 ----------

function openImport() {
  importText.value = "";
  showImport.value = true;
}

function sanitizeProxyName(value: string, fallback: string): string {
  let name = (value || "").trim().replace(/[^A-Za-z0-9_.-]/g, "-");
  if (!name) name = fallback;
  if (name.length > 64) name = name.slice(0, 64);
  return name;
}

async function parseImport() {
  if (!importText.value.trim()) {
    message.warning("请先粘贴 frpc 配置");
    return;
  }
  importing.value = true;
  try {
    const parsed = await HyperVService.ParseTunnelConfig(importText.value);
    if (!parsed) {
      throw new Error("没有返回解析结果");
    }
    const allProxies = parsed.proxies ?? [];
    const tcpProxies = allProxies.filter(
      (proxy) => (proxy.type || "tcp").toLowerCase() === "tcp"
    );
    if (tcpProxies.length === 0) {
      message.error("配置中没有 TCP 代理，当前版本只支持 TCP 映射");
      return;
    }
    const proxies: TunnelProfileProxy[] = [];
    const usedNames = new Set<string>();
    tcpProxies.forEach((proxy, index) => {
      let name = sanitizeProxyName(proxy.name, `proxy-${index + 1}`);
      if (usedNames.has(name)) {
        let suffix = 2;
        while (usedNames.has(`${name}-${suffix}`)) suffix++;
        name = `${name}-${suffix}`;
      }
      usedNames.add(name);
      proxies.push({
        name,
        type: "tcp",
        localIP: proxy.localIP || "127.0.0.1",
        localPort: proxy.localPort,
        remotePort: proxy.remotePort,
      });
    });

    const saved = await HyperVService.SaveTunnelProfile({
      id: "",
      name: sanitizeProxyName(tcpProxies[0]?.name || parsed.serverAddr, "frp"),
      enabled: true,
      managed: false,
      serverAddr: parsed.serverAddr,
      serverPort: parsed.serverPort,
      user: parsed.user || "",
      token: parsed.token || "",
      protocol: parsed.protocol || "tcp",
      tlsEnable: parsed.tlsEnable ?? null,
      disableCustomTLSFirstByte: parsed.disableCustomTLSFirstByte ?? null,
      proxies,
    });
    if (saved) {
      app.settings = saved;
    }
    const ignored = allProxies.length - tcpProxies.length;
    message.success(
      `已添加独立穿透配置：${parsed.serverAddr}:${parsed.serverPort}（${proxies.length} 条映射${
        ignored > 0 ? `，忽略 ${ignored} 个非 TCP 代理` : ""
      }）`
    );
    importText.value = "";
    showImport.value = false;
    const created = saved?.tunnelProfiles?.[saved.tunnelProfiles.length - 1];
    if (created) {
      window.setTimeout(() => void loadProfileStatuses(), 1200);
    }
  } catch (err) {
    message.error(`解析失败：${errorMessage(err)}`);
  } finally {
    importing.value = false;
  }
}

async function loadPortForwards() {
  try {
    portForwards.value = (await HyperVService.ListPortForwards()) ?? [];
  } catch {
    portForwards.value = [];
  }
}

const forwardOptions = computed(() =>
  portForwards.value
    .filter((rule) => rule.enabled)
    .map((rule) => ({
      label: `${rule.name || rule.externalPort} · 127.0.0.1:${rule.externalPort}`,
      value: rule.id,
    }))
);

async function refreshStatuses() {
  statusLoading.value = true;
  try {
    await loadProfileStatuses();
    await loadPortForwards();
  } finally {
    statusLoading.value = false;
  }
}

onMounted(() => {
  void loadProfileStatuses();
  void loadPortForwards();
  tunnelTimer = setInterval(() => {
    if (document.hidden) return;
    void loadProfileStatuses();
  }, 5000);
});

onUnmounted(() => {
  if (tunnelTimer) clearInterval(tunnelTimer);
});
</script>

<template>
  <PageHeader title="内网穿透" subtitle="自建服务端配一次，多个端口随加随用；第三方 frpc 配置可整段粘贴">
    <n-button size="small" :loading="statusLoading" @click="refreshStatuses">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      刷新状态
    </n-button>
    <n-button size="small" @click="showDeployGuide = true">
      部署向导
    </n-button>
    <n-button size="small" @click="openImport">
      <template #icon>
        <n-icon :component="ClipboardOutline" />
      </template>
      粘贴 frpc 配置
    </n-button>
    <n-button size="small" type="primary" @click="openCreateServer">
      <template #icon>
        <n-icon :component="AddCircleOutline" />
      </template>
      新建自建服务器
    </n-button>
  </PageHeader>

  <div class="panel usage-panel">
    <div class="usage-grid">
      <div class="usage-item">
        <div class="usage-title">
          <n-icon :component="CloudOutline" />
          自建服务器（推荐）
        </div>
        <div class="usage-desc">
          在 Linux 或 Windows 上运行附带的 hv-tunnelserver，填一次地址和密钥，
          之后每个端口都能单独添加。服务端会帮忙检测端口占用，留空时自动分配可用端口。
        </div>
      </div>
      <div class="usage-item">
        <div class="usage-title">
          <n-icon :component="ClipboardOutline" />
          第三方服务商
        </div>
        <div class="usage-desc">
          直接粘贴服务商给的整段 frpc TOML。一条配置里的所有 TCP 代理会作为一个配置导入，
          每条代理对应一个公网端口，互不影响。
        </div>
      </div>
    </div>
  </div>

  <div class="panel profile-panel">
    <div class="panel-header">
      <div>
        <div class="card-title">穿透配置</div>
        <div class="card-subtitle">
          每条配置独立连接自己的 frps。自建配置可以直接添加多个端口，每个端口单独检测和启停。
        </div>
      </div>
      <div class="spacer"></div>
      <n-tag size="small" :bordered="false">{{ profileList.length }} 条配置</n-tag>
    </div>

    <div v-if="profileList.length === 0" class="empty-hint">
      <div>还没有穿透配置。先配置自己的服务端，或直接粘贴服务商配置。</div>
      <n-space justify="center" style="margin-top: 12px">
        <n-button size="small" type="primary" @click="openCreateServer">新建自建服务器</n-button>
        <n-button size="small" @click="openImport">粘贴 frpc 配置</n-button>
      </n-space>
    </div>

    <div v-for="profile in profileList" :key="profile.id" class="profile-card">
      <div class="profile-head">
        <div class="profile-title">
          <span class="vm-name">{{ profile.name }}</span>
          <n-tag size="tiny" :bordered="false" :type="profile.managed ? 'info' : 'default'">
            {{ profile.managed ? "自建" : "第三方" }}
          </n-tag>
          <n-tag size="tiny" :type="profileStatusType(profile.id)" :bordered="false">
            {{ profileStatusText(profile.id) }}
          </n-tag>
          <n-tag v-if="!profile.enabled" size="tiny" :bordered="false">已停用</n-tag>
        </div>
        <div class="profile-actions">
          <n-switch
            :value="profile.enabled"
            :loading="profileBusy === `toggle:${profile.id}`"
            @update:value="(value: boolean) => toggleProfile(profile, value)"
          />
          <n-button
            size="tiny"
            :loading="profileBusy === `restart:${profile.id}`"
            :disabled="!profile.enabled"
            @click="restartProfile(profile)"
          >
            重连
          </n-button>
          <n-button size="tiny" type="primary" @click="openAddProxy(profile)">添加端口</n-button>
          <n-dropdown
            trigger="click"
            placement="bottom-end"
            :options="profileActionOptions"
            @select="(key: string | number) => onProfileAction(String(key), profile)"
          >
            <n-button size="tiny" quaternary>更多</n-button>
          </n-dropdown>
        </div>
      </div>
      <div class="profile-meta">
        <span class="mono-text">{{ profile.serverAddr }}:{{ profile.serverPort }}</span>
        <span v-if="profile.user">user：{{ profile.user }}</span>
        <span>{{ profileSummary(profile) }}</span>
        <span>TLS：{{ profile.tlsEnable === false ? "关闭" : "开启" }}</span>
        <span class="profile-token">Token：已配置（已隐藏）</span>
      </div>

      <div v-if="profile.proxies.length > 0" class="proxy-list">
        <div v-for="proxy in profile.proxies" :key="proxy.name" class="proxy-row">
          <div class="proxy-main">
            <div class="proxy-name-line">
              <span class="proxy-name">{{ proxy.name }}</span>
              <n-tag size="tiny" :type="proxyStatusType(profile, proxy)" :bordered="false">
                {{ proxyStatusText(profile, proxy) }}
              </n-tag>
            </div>
            <div class="proxy-meta">
              <span class="mono-text">{{ proxy.localIP }}:{{ proxy.localPort }}</span>
              <span class="mapping-arrow">→</span>
              <span class="mono-text">{{ proxyRemoteText(profile, proxy) }}</span>
              <span v-if="proxyStatus(profile.id, proxy.name)?.error" class="proxy-error">
                {{ proxyStatus(profile.id, proxy.name)?.error }}
              </span>
            </div>
          </div>
          <div class="proxy-actions">
            <n-button size="tiny" quaternary @click="openEditProxy(profile, proxy)">编辑</n-button>
            <n-button size="tiny" quaternary type="error" @click="removeProxy(profile, proxy)">删除</n-button>
          </div>
        </div>
      </div>
      <div v-else class="empty-inline">
        还没有端口。点“添加端口”把本机或虚拟机的服务映射到公网。
      </div>

      <n-alert
        v-if="profileStatus(profile.id)?.error"
        type="error"
        :show-icon="true"
        style="margin-top: 8px"
      >
        {{ profileStatus(profile.id)?.error }}
      </n-alert>
    </div>
  </div>



  <!-- 自建服务器编辑 -->
  <n-modal
    v-model:show="showServer"
    preset="card"
    :title="editingProfile ? '编辑服务器配置' : '新建自建服务器'"
    style="width: 720px"
  >
    <n-alert type="info" :show-icon="true" style="margin-bottom: 12px">
      在服务器上运行附带的 hv-tunnelserver（支持 Linux / Windows），首次启动会生成随机密钥；
      在这里填服务器地址、连接端口和密钥即可。检测端口默认是连接端口 +1。
    </n-alert>
    <n-form label-placement="top" size="small">
      <div class="form-grid">
        <n-form-item label="名称（可选）">
          <n-input v-model:value="serverForm.name" placeholder="例如：我的穿透服务器" />
        </n-form-item>
        <n-form-item label="服务器地址">
          <n-input v-model:value="serverForm.serverAddr" placeholder="公网 IP 或域名" />
        </n-form-item>
        <n-form-item label="连接端口">
          <n-input-number
            v-model:value="serverForm.serverPort"
            :min="1"
            :max="65535"
            style="width: 100%"
          />
        </n-form-item>
        <n-form-item label="检测端口">
          <div class="range-row" style="flex-wrap: nowrap; width: 100%">
            <n-input-number
              v-model:value="serverForm.apiPort"
              :min="1"
              :max="65535"
              style="flex: 1"
              :disabled="!serverForm.managed"
            />
            <n-button
              size="tiny"
              :disabled="!serverForm.managed"
              @click="serverForm.apiPort = serverForm.serverPort + 1"
            >
              连接端口 +1
            </n-button>
          </div>
        </n-form-item>
        <n-form-item label="认证密钥">
          <n-input
            v-model:value="serverForm.token"
            type="password"
            show-password-on="click"
            :placeholder="editingProfile ? '留空表示保持原有密钥' : '服务端启动时打印的 token'"
          />
        </n-form-item>
        <n-form-item label="传输协议">
          <n-select v-model:value="serverForm.protocol" :options="tunnelProtocolOptions" />
        </n-form-item>
      </div>

      <div class="switch-row">
        <div class="switch-item">
          <span>启用 TLS</span>
          <n-switch v-model:value="serverForm.tlsEnable" />
        </div>
        <div class="switch-item">
          <span>禁用自定义 TLS 首字节</span>
          <n-switch v-model:value="serverForm.disableCustomTLSFirstByte" />
        </div>
        <div class="switch-item">
          <span>自建 hv-tunnelserver</span>
          <n-switch v-model:value="serverForm.managed" />
        </div>
      </div>

      <n-form-item v-if="serverForm.managed" label="允许端口范围（可选）">
        <div class="range-row">
          <n-input-number
            v-model:value="serverForm.allowPortStart"
            :min="0"
            :max="65535"
            placeholder="起始"
          />
          <span class="mapping-arrow">-</span>
          <n-input-number
            v-model:value="serverForm.allowPortEnd"
            :min="0"
            :max="65535"
            placeholder="结束"
          />
          <span class="form-hint">留 0 表示不限制；添加端口时会优先从这里随机分配。</span>
        </div>
      </n-form-item>

      <div class="probe-box">
        <n-button size="small" :loading="probeLoading" @click="probeServer">
          检测服务器
        </n-button>
        <div v-if="probeResult" class="probe-result">
          <n-tag size="tiny" :type="probeResult.managed ? 'success' : 'warning'" :bordered="false">
            {{ probeResult.managed ? "自建服务端" : "第三方 frps" }}
          </n-tag>
          <span v-if="probeResult.version">版本 {{ probeResult.version }}</span>
          <span v-if="probeResult.allowStart">
            允许端口 {{ probeResult.allowStart }}-{{ probeResult.allowEnd }}
          </span>
          <span v-if="probeResult.message">{{ probeResult.message }}</span>
        </div>
      </div>
    </n-form>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showServer = false">取消</n-button>
        <n-button size="small" type="primary" :loading="savingServer" @click="saveServer">
          保存
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <!-- 添加 / 编辑端口 -->
  <n-modal
    v-model:show="showProxy"
    preset="card"
    :title="editingProxyName ? '编辑端口映射' : '添加端口映射'"
    style="width: 620px"
  >
    <n-form label-placement="top" size="small">
      <n-form-item v-if="forwardOptions.length > 0" label="从端口转发快速填入">
        <n-select
          v-model:value="selectedForward"
          :options="forwardOptions"
          placeholder="选择“端口转发”页面里的规则，自动填本地目标"
          clearable
          @update:value="applyForwardTarget"
        />
      </n-form-item>

      <div class="form-grid">
        <n-form-item label="名称">
          <n-input
            v-model:value="proxyForm.name"
            :disabled="Boolean(editingProxyName)"
            placeholder="留空自动生成，例如 tcp-20363"
          />
        </n-form-item>
        <n-form-item label="本地 IP">
          <n-input v-model:value="proxyForm.localIP" placeholder="127.0.0.1" />
        </n-form-item>
        <n-form-item label="本地端口">
          <n-input-number
            v-model:value="proxyForm.localPort"
            :min="1"
            :max="65535"
            style="width: 100%"
          />
        </n-form-item>
        <n-form-item label="公网端口（留空随机）">
          <n-input-number
            v-model:value="proxyForm.remotePort"
            :min="1"
            :max="65535"
            clearable
            placeholder="留空由服务端分配"
            style="width: 100%"
          />
        </n-form-item>
      </div>

      <n-alert type="info" :show-icon="true">
        保存时会实际连接 frps 检测端口：端口已被占用或不在允许范围内会直接拒绝，并自动回滚。
        <template v-if="proxyProfile?.managed">
          自建服务端会在允许范围内随机分配可用端口。
        </template>
        本地目标可以先在“端口转发”页面创建，宿主机 127.0.0.1:外部端口 会保持不变。
        需要公网访问本应用网页控制台时，本地端口填 {{ webPort }} 即可。
      </n-alert>
    </n-form>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showProxy = false">取消</n-button>
        <n-button size="small" type="primary" :loading="savingProxy" @click="saveProxy">
          检测并保存
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <!-- 粘贴 frpc 配置 -->
  <n-modal v-model:show="showImport" preset="card" title="粘贴 frpc 配置" style="width: 760px">
    <n-alert type="info" :show-icon="true" style="margin-bottom: 12px">
      支持 frpc TOML 配置，自动识别 user、auth.token、serverAddr/serverPort、transport.tls.*
      和 [[proxies]]。一条配置里的所有 TCP 代理会归入同一条穿透配置，每条代理对应一个公网端口。
      解析成功后输入框会自动清空，Token 不会显示在界面上。
    </n-alert>
    <n-input
      v-model:value="importText"
      type="textarea"
      :autosize="{ minRows: 14, maxRows: 24 }"
      :placeholder="importPlaceholder"
      class="import-textarea"
    />
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showImport = false">取消</n-button>
        <n-button size="small" type="primary" :loading="importing" @click="parseImport">
          解析并添加
        </n-button>
      </n-space>
    </template>
  </n-modal>
  <n-modal
    v-model:show="showDeployGuide"
    preset="card"
    title="部署内网穿透服务端"
    style="width: 860px"
  >
    <n-alert type="info" :show-icon="true">
      服务端程序已经随 Release 提供，支持 Linux（amd64/arm64）和 Windows（amd64/arm64）。
      首次运行会自动生成随机密钥和配置文件，不需要手动编译 frps。
      服务端与客户端使用同一套 frp 版本，已通过固定端口和随机端口映射测试。
    </n-alert>

    <div class="deploy-downloads">
      <n-button size="small" @click="openDownload('hv-tunnelserver-linux-amd64')">下载 Linux amd64</n-button>
      <n-button size="small" @click="openDownload('hv-tunnelserver-linux-arm64')">下载 Linux arm64</n-button>
      <n-button size="small" @click="openDownload('hv-tunnelserver-windows-amd64.exe')">下载 Windows amd64</n-button>
      <n-button size="small" @click="openDownload('hv-tunnelserver-windows-arm64.exe')">下载 Windows arm64</n-button>
      <n-button size="small" quaternary @click="copyDeployText(releaseAsset('hv-tunnelserver-linux-amd64'), '下载地址')">
        复制下载地址
      </n-button>
    </div>

    <div class="deploy-step">
      <div class="deploy-step-title"><span class="deploy-index">1</span> 上传并首次启动</div>
      <div class="form-hint">
        上传到服务器后执行。第一次启动会生成 <span class="mono-text">hvfrps.toml</span>，
        并在终端打印连接端口、检测端口、允许端口范围和随机密钥。
      </div>
      <pre class="deploy-code">{{ deployLinuxCmd }}</pre>
      <n-button size="tiny" @click="copyDeployText(deployLinuxCmd, '启动命令')">复制命令</n-button>
    </div>

    <div class="deploy-step">
      <div class="deploy-step-title"><span class="deploy-index">2</span> 配置文件与密钥</div>
      <div class="form-hint">
        配置文件是程序同目录的 <span class="mono-text">hvfrps.toml</span>。
        密钥在 <span class="mono-text">token</span> 字段；客户端“认证密钥”必须和它完全一致。
      </div>
      <div class="deploy-kv">
        <div><span>连接端口</span><span class="mono-text">bindPort（默认 7000）</span></div>
        <div><span>检测端口</span><span class="mono-text">apiPort（默认 7001）</span></div>
        <div><span>允许分配端口</span><span class="mono-text">allowPorts（默认 20000-30000）</span></div>
        <div><span>认证密钥</span><span class="mono-text">token（首次启动自动生成）</span></div>
        <div><span>配置文件</span><span class="mono-text">程序同目录/hvfrps.toml</span></div>
      </div>
      <pre class="deploy-code">{{ deployConfig }}</pre>
      <n-button size="tiny" @click="copyDeployText(deployConfig, '配置示例')">复制配置</n-button>
      <pre class="deploy-code">{{ deployInspect }}</pre>
      <n-button size="tiny" @click="copyDeployText(deployInspect, '查看配置命令')">复制查看命令</n-button>
    </div>

    <div class="deploy-step">
      <div class="deploy-step-title"><span class="deploy-index">3</span> 放行端口</div>
      <div class="form-hint">
        至少放行连接端口、检测端口和允许分配范围；否则客户端能检测到服务端，但端口无法从公网访问。
      </div>
      <pre class="deploy-code">{{ deployFirewall }}</pre>
      <n-button size="tiny" @click="copyDeployText(deployFirewall, '防火墙命令')">复制命令</n-button>
    </div>

    <div class="deploy-step">
      <div class="deploy-step-title"><span class="deploy-index">4</span> 在客户端连接</div>
      <div class="form-hint">
        回到本页点“新建自建服务器”，填写公网 IP/域名、7000、7001 和密钥。
        点“检测服务器”确认在线后，直接“添加端口”。指定端口会先检测占用；留空会由服务端随机分配可用端口。
      </div>
    </div>

    <n-collapse style="margin-top: 12px">
      <n-collapse-item title="Linux systemd 常驻运行" name="systemd">
        <pre class="deploy-code">{{ deploySystemd }}</pre>
        <n-button size="tiny" @click="copyDeployText(deploySystemd, 'systemd 配置')">复制配置</n-button>
      </n-collapse-item>
      <n-collapse-item title="Windows 运行说明" name="windows">
        <div class="form-hint">
          直接双击 <span class="mono-text">hv-tunnelserver-windows-amd64.exe</span> 运行，
          首次启动会在同目录生成 <span class="mono-text">hvfrps.toml</span>。
          用 <span class="mono-text">-print-config</span> 可以随时查看密钥和端口。
          在 Windows 防火墙中放行连接端口、检测端口和允许端口范围即可。
        </div>
        <pre class="deploy-code">{{ deployWindowsCmd }}</pre>
        <n-button size="tiny" @click="copyDeployText(deployWindowsCmd, 'Windows 命令')">复制命令</n-button>
      </n-collapse-item>
    </n-collapse>
  </n-modal>

</template>

<style scoped>
.usage-panel {
  padding: 14px 16px;
}

.usage-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
  gap: 14px;
}

.usage-item {
  padding: 12px 14px;
  border: 1px solid var(--border-soft);
  border-radius: 9px;
  background: var(--surface-inset);
}

.usage-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
}

.usage-desc {
  margin-top: 5px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--text-3);
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 0 14px;
}

.panel-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 4px;
}

.profile-card {
  margin-top: 12px;
  padding: 12px 14px;
  border: 1px solid var(--border-soft);
  border-radius: 9px;
  background: var(--surface-inset);
}

.profile-head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  justify-content: space-between;
}

.profile-title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.profile-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  justify-content: flex-end;
}

.profile-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  margin-top: 7px;
  font-size: 11.5px;
  color: var(--text-3);
}

.profile-token {
  color: var(--muted);
}

.proxy-list {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px dashed var(--border-soft);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.proxy-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 9px;
  border-radius: 7px;
  background: var(--panel);
  border: 1px solid var(--border-soft);
}

.proxy-main {
  flex: 1;
  min-width: 0;
}

.proxy-name-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.proxy-name {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-2);
}

.proxy-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin-top: 3px;
  font-size: 11.5px;
  color: var(--text-3);
}

.proxy-error {
  color: var(--error);
}

.proxy-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: 0 0 auto;
}

.empty-inline {
  margin-top: 8px;
  padding: 12px;
  border: 1px dashed var(--border-soft);
  border-radius: 8px;
  text-align: center;
  font-size: 12px;
  color: var(--text-3);
}

.switch-row {
  display: flex;
  flex-wrap: wrap;
  gap: 14px;
  margin-bottom: 12px;
}

.switch-item {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: var(--text-2);
}

.range-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.probe-box {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding-top: 4px;
}

.probe-result {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 11.5px;
  color: var(--text-3);
}

.import-textarea :deep(.n-input__textarea-el) {
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11.5px;
  line-height: 1.65;
}

.tunnel-section {
  margin-top: 18px;
}

.tunnel-section-head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  justify-content: space-between;
  margin-bottom: 10px;
}

.tunnel-section-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
}

.mapping-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding: 8px 0;
}

.mapping-arrow {
  color: var(--text-3);
}

.tunnel-status {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.tunnel-status-row {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  font-size: 12px;
  color: var(--text-2);
}

.tunnel-status-key {
  flex: 0 0 120px;
  color: var(--text-3);
}

.deploy-downloads {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 14px 0 6px;
}

.deploy-step {
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px dashed var(--border-soft);
}

.deploy-step-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
}

.deploy-index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  flex: 0 0 22px;
  border-radius: 999px;
  background: var(--icon-bg);
  color: var(--icon-fg);
  font-size: 11px;
}

.deploy-kv {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 6px 16px;
  margin: 10px 0;
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
  font-size: 11.5px;
}

.deploy-kv > div {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  color: var(--muted);
}

.deploy-kv .mono-text {
  color: var(--text-2);
  text-align: right;
}

.deploy-code {
  margin: 8px 0;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--border-soft);
  background: var(--code-bg);
  color: var(--text-3);
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11.5px;
  line-height: 1.7;
  white-space: pre-wrap;
  word-break: break-all;
}

</style>
