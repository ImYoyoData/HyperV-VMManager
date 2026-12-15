<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useDialog, useMessage } from "naive-ui";
import { Browser } from "@wailsio/runtime";
import {
  AddCircleOutline,
  CopyOutline,
  FolderOutline,
  RefreshOutline,
  TrashOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import HelpTip from "../components/HelpTip.vue";
import ServerPathPicker from "../components/ServerPathPicker.vue";
import { HyperVService, errorMessage, isBrowserMode } from "../api";
import { copyText as clipboardCopy } from "../utils/clipboard";
import type {
  APIKey,
  APIKeyRequest,
  Settings,
  WebCertificateInfo,
} from "../api";
import { useAppStore } from "../stores/app";
import { useThemeStore, type ThemeMode } from "../stores/theme";

const app = useAppStore();
const themes = useThemeStore();
const message = useMessage();
const dialog = useDialog();

const repository = "https://github.com/ImYoyoData/HyperV-VMManager";
const author = "Yoyo";

const saving = ref(false);
const saveError = ref("");
const loadingKeys = ref(false);
const keys = ref<APIKey[]>([]);
const revealedTokens = ref<Set<string>>(new Set());

const showKeyModal = ref(false);
const savingKey = ref(false);
const editingKey = ref<APIKey | null>(null);
const keyForm = reactive({
  name: "",
  permission: "read",
});

const permissionOptions = [
  { label: "只读（查询虚拟机、任务、主机）", value: "read" },
  { label: "读写（含创建、克隆、编辑、删除、电源）", value: "write" },
  { label: "管理员（含主机与设置管理）", value: "admin" },
];

const form = reactive({
  storageRoot: "",
  logDir: "",
  defaultGeneration: 2,
  defaultMemoryStartupMB: 4096,
  defaultDynamicMemory: false,
  defaultMemoryMinimumMB: 1024,
  defaultMemoryMaximumMB: 8192,
  defaultCPUCount: 4,
  defaultBandwidthMbps: 0,
  autoRefreshSeconds: 10,
  theme: "system",
  closeBehavior: "ask",
  autoStart: false,
  bootStart: false,
  web: {
    enabled: true,
    listenAddress: "127.0.0.1",
    port: 17890,
    username: "admin",
    password: "",
    tlsEnabled: false,
    tlsMode: "auto",
    tlsDomain: "",
    tlsEmail: "",
    tlsCertFile: "",
    tlsKeyFile: "",
    tlsDirectoryUrl: "",
    tlsChallengePort: 80,
  },
});

const latestVersion = ref("");
const checkingUpdate = ref(false);

// 网页端没有系统文件对话框，用内置的目录浏览弹窗选择宿主机路径。
const showPicker = ref(false);
const pickerTarget = ref<"storageRoot" | "logDir">("storageRoot");

function onPickerSelect(value: string) {
  if (pickerTarget.value === "storageRoot") {
    form.storageRoot = value;
  } else {
    form.logDir = value;
  }
  void save(false);
}

function copySettings(value: Settings): Settings {
  return {
    ...value,
    web: { ...value.web },
  };
}

let hydrated = false;
let saveTimer: ReturnType<typeof setTimeout> | undefined;
let lastSavedDraft = "";
let lastSavedPassword = "";

function draftSnapshot(): string {
  // 密码只在失焦或点“生成”时保存，避免每敲一个字符就重启网页控制台。
  return JSON.stringify({
    ...form,
    web: { ...form.web, password: "" },
  });
}

watch(
  () => app.settings,
  (settings) => {
    if (!settings || hydrated) return;
    const { apiKeys: _apiKeys, tunnel: _tunnel, ...rest } = copySettings(settings);
    Object.assign(form, rest);
    form.web = { ...settings.web };
    lastSavedDraft = draftSnapshot();
    lastSavedPassword = form.web.password;
    hydrated = true;
  },
  { immediate: true, deep: true }
);

watch(
  () => form.bootStart,
  (enabled) => {
    // 开机后台服务和登录后桌面自启会跑两个实例，开启一个时自动关掉另一个。
    if (enabled) form.autoStart = false;
  }
);

watch(
  () => form.autoStart,
  (enabled) => {
    // 反向也互斥：如果用户主动打开“开机自启动”，就关掉“无需登录”的计划任务。
    // 否则后端保存时仍会按 BootStart 把 AutoStart 强制清掉，用户会以为开关失效。
    if (enabled && form.bootStart) {
      form.bootStart = false;
    }
  }
);

watch(
  form,
  () => {
    if (!hydrated) return;
    // 密码只在失焦或“随机生成”时保存，避免每敲一个字符就重启网页控制台。
    if (draftSnapshot() === lastSavedDraft) return;
    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      // 触发后必须置空，否则外部看到的是一个已经执行过的句柄，
      // clearTimeout 对它无效，后续的"先取消再保存"就失去意义。
      saveTimer = undefined;
      void save(false);
    }, 900);
  },
  { deep: true }
);

async function save(notify = false) {
  if (!app.settings) {
    message.warning("设置尚未加载");
    return;
  }
  const missing: string[] = [];
  if (!form.storageRoot.trim()) missing.push("存储目录");
  if (!form.logDir.trim()) missing.push("日志目录");
  if (!form.web.username.trim()) missing.push("登录用户名");
  if (missing.length > 0) {
    // 之前这里静默返回，用户以为已保存但实际没写入。
    saveError.value = `${missing.join("、")}不能为空，设置未保存`;
    if (notify) message.warning(saveError.value);
    return;
  }
  const snapshot = draftSnapshot();
  const passwordChanged = form.web.password !== lastSavedPassword;
  if (snapshot === lastSavedDraft && !passwordChanged) {
    return;
  }
  const bootStartChanged = form.bootStart !== Boolean(app.settings?.bootStart);
  if (saveTimer) {
    clearTimeout(saveTimer);
    saveTimer = undefined;
  }
  saving.value = true;
  saveError.value = "";
  try {
    const value: Settings = {
      storageRoot: form.storageRoot,
      logDir: form.logDir,
      defaultGeneration: form.defaultGeneration,
      defaultMemoryStartupMB: form.defaultMemoryStartupMB,
      defaultDynamicMemory: form.defaultDynamicMemory,
      defaultMemoryMinimumMB: form.defaultMemoryMinimumMB,
      defaultMemoryMaximumMB: form.defaultMemoryMaximumMB,
      defaultCPUCount: form.defaultCPUCount,
      defaultBandwidthMbps: form.defaultBandwidthMbps,
      autoRefreshSeconds: form.autoRefreshSeconds,
      theme: form.theme,
      // 网页端看不到关闭行为与开机自启（属于桌面进程设置），
      // 这里沿用服务端当前值，避免浏览器保存任何设置时把它们重置成默认值。
      closeBehavior: isBrowserMode ? (app.settings?.closeBehavior ?? form.closeBehavior) : form.closeBehavior,
      autoStart: isBrowserMode ? (app.settings?.autoStart ?? form.autoStart) : form.autoStart,
      bootStart: form.bootStart,
      web: { ...form.web },
      // 穿透配置在独立页面管理，这里原样保留，避免设置页覆盖。
      tunnel: app.settings.tunnel,
      tunnelProfiles: app.settings.tunnelProfiles,
    };
    await app.saveSettings(value);
    themes.setMode(form.theme as ThemeMode);
    lastSavedDraft = snapshot;
    lastSavedPassword = form.web.password;
    if (notify) {
      message.success("设置已保存");
    }
    if (bootStartChanged) {
      message.success(
        form.bootStart
          ? "已创建开机启动计划任务：开机后会自动启动后台网页服务、端口映射和内网穿透"
          : "已删除开机启动计划任务"
      );
    }
  } catch (err) {
    saveError.value = errorMessage(err);
    message.error(saveError.value);
    if (bootStartChanged) {
      // 计划任务没创建/删除成功时，把开关恢复到服务端实际状态。
      form.bootStart = Boolean(app.settings?.bootStart);
    }
  } finally {
    saving.value = false;
  }
}

async function browseStorageRoot() {
  if (isBrowserMode) {
    pickerTarget.value = "storageRoot";
    showPicker.value = true;
    return;
  }
  try {
    const directory = await HyperVService.PickDirectoryIn(
      "选择默认虚拟机存储目录",
      form.storageRoot
    );
    if (directory) form.storageRoot = directory;
  } catch (err) {
    message.error(errorMessage(err));
  }
}

async function browseLogDir() {
  if (isBrowserMode) {
    pickerTarget.value = "logDir";
    showPicker.value = true;
    return;
  }
  try {
    const directory = await HyperVService.PickDirectoryIn(
      "选择日志与任务历史目录",
      form.logDir
    );
    if (directory) form.logDir = directory;
  } catch (err) {
    message.error(errorMessage(err));
  }
}

async function openLogDir() {
  try {
    await HyperVService.OpenLogDir();
  } catch (err) {
    message.error(errorMessage(err));
  }
}

const webRunning = computed(() => app.api?.running === true);
const applyingCert = ref(false);
const certResult = ref<WebCertificateInfo | null>(null);
const certError = ref("");

function webAddress(): string {
  const address = app.api?.address || `${form.web.listenAddress}:${form.web.port}`;
  return address.replace("0.0.0.0", "127.0.0.1").replace("[::]", "127.0.0.1");
}

function httpsURL(domain: string): string {
  const port = Number(form.web.port) || 443;
  return port === 443 ? `https://${domain}` : `https://${domain}:${port}`;
}

/** 当前网页控制台地址；启用 HTTPS 后优先用证书域名展示。 */
function webURL(): string {
  if (app.api?.tls && form.web.tlsMode === "auto" && form.web.tlsDomain.trim()) {
    return httpsURL(form.web.tlsDomain.trim());
  }
  const scheme = app.api?.tls ? "https" : "http";
  return `${scheme}://${webAddress()}`;
}

/** 一键申请免费证书（Let's Encrypt），成功后自动启用 HTTPS。 */
async function applyCertificate() {
  const domain = form.web.tlsDomain.trim();
  if (!domain) {
    message.warning("请先填写证书域名");
    return;
  }
  applyingCert.value = true;
  certError.value = "";
  certResult.value = null;
  try {
    const info = await HyperVService.ApplyWebCertificate(
      domain,
      form.web.tlsEmail.trim(),
      (form.web.tlsDirectoryUrl ?? "").trim(),
      Number(form.web.tlsChallengePort) || 80
    );
    if (!info) throw new Error("证书申请没有返回结果");
    certResult.value = info;
    form.web.tlsDomain = info.domain;
    form.web.tlsEnabled = true;
    await save(true);
    // 服务端延迟 250ms 重启监听，稍后再刷新一次状态。
    window.setTimeout(() => {
      void app.refreshAPIStatus();
    }, 900);
    message.success(
      `证书已签发（有效期至 ${new Date(info.notAfter).toLocaleString()}），正在切换到 HTTPS`,
      { duration: 8000 }
    );
    if (isBrowserMode) {
      message.info(`请改用 ${httpsURL(info.domain)} 访问，当前 HTTP 页面会断开`, {
        duration: 15000,
      });
    }
  } catch (err) {
    certError.value = errorMessage(err);
    message.error(certError.value);
  } finally {
    applyingCert.value = false;
  }
}

async function pickTLSFile(kind: "cert" | "key") {
  if (isBrowserMode) {
    message.info("网页端没有文件对话框，请直接填写宿主机上的证书路径");
    return;
  }
  try {
    const file = await HyperVService.PickFile(
      kind === "cert" ? "选择证书文件" : "选择私钥文件",
      "证书或私钥",
      "*.pem;*.crt;*.cer;*.key"
    );
    if (!file) return;
    if (kind === "cert") {
      form.web.tlsCertFile = file;
    } else {
      form.web.tlsKeyFile = file;
    }
  } catch (err) {
    message.error(errorMessage(err));
  }
}

async function openWebConsole() {
  const url = webURL();
  try {
    await Browser.OpenURL(url);
  } catch {
    window.open(url, "_blank");
  }
}

async function toggleServer() {
  if (!app.settings) return;
  const enabled = !webRunning.value;
  form.web.enabled = enabled;
  try {
    // 先把设置页里尚未自动保存的改动（尤其是开机自启）写入，
    // 避免旧快照在启动服务端时把它们覆盖掉。
    await save(false);
    await app.setWebServerEnabled(enabled);
    message.success(enabled ? "网页服务端已启动" : "网页服务端已停止");
  } catch (err) {
    form.web.enabled = webRunning.value;
    message.error(errorMessage(err));
  }
}

async function copyWebAddress() {
  await copyText(webURL(), "服务端地址");
}

async function copyText(value: string, label = "内容") {
  if (await clipboardCopy(value)) {
    message.success(`${label}已复制`);
  } else {
    message.warning("无法访问剪贴板，请手动选择复制");
  }
}

// ---------- 修改网页密码 ----------
const showPasswordDialog = ref(false);
const newPassword = ref("");
const confirmPassword = ref("");
const passwordBusy = ref(false);
/** 输入框显示的掩码文本，只是视觉占位，不暴露真实密码。 */
const passwordMaskText = computed(() => (form.web.username ? "••••••••" : ""));

/** 监听地址是否暴露到本机以外的网络。 */
const listenOnAllInterfaces = computed(() => {
  const addr = String(form.web.listenAddress ?? "").trim().toLowerCase();
  return addr === "0.0.0.0" || addr === "[::]" || addr === "::" || addr === "*";
});

function openPasswordDialog() {
  newPassword.value = "";
  confirmPassword.value = "";
  showPasswordDialog.value = true;
}

function generatePassword() {
  const bytes = new Uint8Array(12);
  crypto.getRandomValues(bytes);
  const value = Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
  newPassword.value = value;
  confirmPassword.value = value;
}

const passwordValid = computed(
  () =>
    newPassword.value.length >= 6 &&
    newPassword.value === confirmPassword.value
);

const passwordHint = computed(() => {
  if (!newPassword.value) return "";
  if (newPassword.value.length < 6) return "密码至少 6 位";
  if (confirmPassword.value && newPassword.value !== confirmPassword.value)
    return "两次输入的密码不一致";
  return "";
});

async function submitPassword() {
  if (!passwordValid.value) return;
  passwordBusy.value = true;
  try {
    form.web.password = newPassword.value;
    await save(false);
    showPasswordDialog.value = false;
    message.success("密码已更新，所有浏览器会话已退出，请用新密码重新登录");
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    passwordBusy.value = false;
  }
}

function changeTheme(mode: ThemeMode) {
  form.theme = mode;
  themes.setMode(mode);
}

async function loadKeys() {
  loadingKeys.value = true;
  try {
    keys.value = (await HyperVService.ListAPIKeys()) ?? [];
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    loadingKeys.value = false;
  }
}

function openCreateKey() {
  editingKey.value = null;
  keyForm.name = "";
  keyForm.permission = "read";
  showKeyModal.value = true;
}

function openEditKey(key: APIKey) {
  editingKey.value = key;
  keyForm.name = key.name;
  keyForm.permission = key.permission;
  showKeyModal.value = true;
}

async function saveKey() {
  if (!keyForm.name.trim()) {
    message.warning("请输入 Key 名称");
    return;
  }
  savingKey.value = true;
  try {
    const request: APIKeyRequest = {
      id: editingKey.value?.id,
      name: keyForm.name.trim(),
      permission: keyForm.permission,
    };
    if (editingKey.value) {
      await HyperVService.UpdateAPIKey(request);
      message.success("API Key 已更新");
    } else {
      const created = await HyperVService.CreateAPIKey(request);
      if (created?.token) {
        await copyText(created.token, "新 Key 的 Token");
      }
      message.success("API Key 已创建");
    }
    showKeyModal.value = false;
    await loadKeys();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    savingKey.value = false;
  }
}

function confirmDeleteKey(key: APIKey) {
  dialog.warning({
    title: "删除 API Key",
    content: `确定删除「${key.name}」吗？使用该 Key 的自动化脚本会立即失效。`,
    positiveText: "删除",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        await HyperVService.DeleteAPIKey(key.id);
        message.success("API Key 已删除");
        await loadKeys();
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

function confirmRegenerateToken(key: APIKey) {
  dialog.warning({
    title: "重新生成 Token",
    content: `重新生成「${key.name}」的 Token 后，旧 Token 会立即失效。`,
    positiveText: "重新生成",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        const updated = await HyperVService.RegenerateAPIKeyToken(key.id);
        if (updated?.token) {
          await copyText(updated.token, "新 Token");
        }
        message.success("Token 已重新生成");
        await loadKeys();
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

function toggleToken(id: string) {
  const next = new Set(revealedTokens.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  revealedTokens.value = next;
}

function maskedToken(token: string): string {
  if (token.length <= 8) return "••••••••";
  return `${token.slice(0, 4)}••••••••${token.slice(-4)}`;
}

function permissionLabel(permission: string): string {
  switch (permission) {
    case "admin":
      return "管理员";
    case "write":
      return "读写";
    default:
      return "只读";
  }
}

function permissionType(permission: string): "default" | "info" | "warning" | "success" | "error" {
  switch (permission) {
    case "admin":
      return "error";
    case "write":
      return "warning";
    default:
      return "default";
  }
}

async function checkUpdate() {
  checkingUpdate.value = true;
  try {
    const response = await fetch(
      "https://api.github.com/repos/ImYoyoData/HyperV-VMManager/releases/latest",
      { headers: { Accept: "application/vnd.github+json" } }
    );
    if (!response.ok) {
      throw new Error(`GitHub 返回 ${response.status}`);
    }
    const data = (await response.json()) as { tag_name?: string; html_url?: string };
    const tag = data.tag_name ?? "";
    latestVersion.value = tag;
    const normalize = (value: string) => value.replace(/^v/i, "").trim();
    if (tag && normalize(tag) !== normalize(app.appVersion)) {
      message.info(`发现新版本 ${tag}`);
    } else {
      message.success("当前已是最新版本");
    }
  } catch (err) {
    message.error(`检查更新失败：${errorMessage(err)}`);
  } finally {
    checkingUpdate.value = false;
  }
}

function openRepository() {
  window.open(repository, "_blank");
}

onMounted(() => {
  void loadKeys();
});
</script>

<template>
  <PageHeader title="设置" subtitle="默认硬件参数、网页控制台、API Key 与关于">
    <n-tag
      size="small"
      :bordered="false"
      :type="saveError ? 'error' : saving ? 'warning' : 'success'"
    >
      {{ saveError ? "保存失败" : saving ? "保存中…" : "修改后自动保存" }}
    </n-tag>
    <n-button v-if="saveError" size="small" type="error" ghost @click="save(true)">
      重试保存
    </n-button>
    <n-button size="small" @click="$router.push('/tunnel')">内网穿透设置</n-button>
  </PageHeader>

  <div class="dashboard-grid">
    <div class="panel">
      <div class="panel-header">
        <div>
          <div class="card-title">默认虚拟机配置</div>
          <div class="card-subtitle">新建与克隆向导使用的初始硬件参数</div>
        </div>
      </div>

      <n-form label-placement="top" size="small">
        <n-form-item label="默认存储根目录">
          <div class="input-with-button">
            <n-input
              v-model:value="form.storageRoot"
              placeholder="例如 D:\VMs"
              @blur="save(true)"
            />
            <n-button size="small" @click="browseStorageRoot">
              <template #icon>
                <n-icon :component="FolderOutline" />
  <n-modal
    v-model:show="showPasswordDialog"
    preset="card"
    title="修改网页登录密码"
    style="width: 460px"
    :mask-closable="!passwordBusy"
  >
    <n-alert type="warning" :show-icon="true" style="margin-bottom: 14px">
      修改后所有已登录的浏览器会话会立即退出，需要重新用新密码登录。
      桌面端不受影响。
    </n-alert>
    <n-form label-placement="top" size="small">
      <n-form-item label="新密码">
        <n-input
          v-model:value="newPassword"
          type="password"
          show-password-on="click"
          placeholder="至少 6 位"
        />
      </n-form-item>
      <n-form-item label="确认新密码">
        <n-input
          v-model:value="confirmPassword"
          type="password"
          show-password-on="click"
          placeholder="再输入一次"
          @keyup.enter="submitPassword"
        />
      </n-form-item>
    </n-form>
    <div v-if="passwordHint" class="form-hint" style="color: var(--danger)">
      {{ passwordHint }}
    </div>
    <div class="form-hint">
      建议使用 12 位以上的随机字符；暴露到局域网时尤其重要。
    </div>
    <template #footer>
      <n-space justify="space-between" style="width: 100%">
        <n-button size="small" quaternary @click="generatePassword">随机生成</n-button>
        <n-space>
          <n-button size="small" :disabled="passwordBusy" @click="showPasswordDialog = false">
            取消
          </n-button>
          <n-button
            size="small"
            type="primary"
            :loading="passwordBusy"
            :disabled="!passwordValid"
            @click="submitPassword"
          >
            保存新密码
          </n-button>
        </n-space>
      </n-space>
    </template>
  </n-modal>


              </template>
              浏览
            </n-button>
          </div>
        </n-form-item>

        <n-form-item label="日志与任务队列目录">
          <div class="input-with-button">
            <n-input
              v-model:value="form.logDir"
              placeholder="例如 D:\HyperV-VMManager\logs"
              @blur="save(true)"
            />
            <n-button size="small" @click="browseLogDir">
              <template #icon>
                <n-icon :component="FolderOutline" />
              </template>
              浏览
            </n-button>
            <n-button v-if="!isBrowserMode" size="small" @click="openLogDir">打开</n-button>
          </div>
        </n-form-item>
        <div class="form-hint" style="margin: -4px 0 10px">
          应用配置保存在系统用户目录（%AppData%\HyperV-VMManager）。
          日志和任务历史默认优先写入 D/E/F 等非系统盘；只有 C 盘时自动放回 AppData。
        </div>

        <div class="form-grid">
          <n-form-item label="默认代数">
            <n-radio-group v-model:value="form.defaultGeneration">
              <n-radio-button :value="2">第 2 代</n-radio-button>
              <n-radio-button :value="1">第 1 代</n-radio-button>
            </n-radio-group>
          </n-form-item>
          <n-form-item label="默认 CPU 核数">
            <n-input-number v-model:value="form.defaultCPUCount" :min="1" :max="128" style="width: 100%" />
          </n-form-item>
          <n-form-item label="默认启动内存（MB）">
            <n-input-number v-model:value="form.defaultMemoryStartupMB" :min="256" :step="512" style="width: 100%" />
          </n-form-item>
          <n-form-item label="默认动态内存">
            <n-switch v-model:value="form.defaultDynamicMemory" />
          </n-form-item>
          <n-form-item v-if="form.defaultDynamicMemory" label="动态内存最小值（MB）">
            <n-input-number v-model:value="form.defaultMemoryMinimumMB" :min="256" :step="512" style="width: 100%" />
          </n-form-item>
          <n-form-item v-if="form.defaultDynamicMemory" label="动态内存最大值（MB）">
            <n-input-number v-model:value="form.defaultMemoryMaximumMB" :min="256" :step="512" style="width: 100%" />
          </n-form-item>
          <n-form-item label="默认带宽上限（Mbps，0 = 不限）">
            <n-input-number v-model:value="form.defaultBandwidthMbps" :min="0" :max="100000" style="width: 100%" />
          </n-form-item>
          <n-form-item label="虚拟机列表自动刷新（秒）">
            <n-input-number v-model:value="form.autoRefreshSeconds" :min="2" :max="300" style="width: 100%" />
          </n-form-item>
        </div>
      </n-form>

      <div class="form-hint">
        应用数据目录：<span class="mono-text">{{ app.dataDir || "—" }}</span>
      </div>
    </div>

    <div class="panel">
      <div class="panel-header">
        <div>
          <div class="card-title">外观与关闭行为</div>
          <div class="card-subtitle">主题默认跟随系统；关闭行为、登录自启和开机后台服务都在这里配置</div>
        </div>
      </div>

      <n-form label-placement="top" size="small">
        <n-form-item label="主题">
          <n-radio-group :value="form.theme" @update:value="changeTheme">
            <n-radio-button value="system">跟随系统</n-radio-button>
            <n-radio-button value="light">浅色</n-radio-button>
            <n-radio-button value="dark">暗色</n-radio-button>
          </n-radio-group>
        </n-form-item>
          <n-form-item v-if="!isBrowserMode">
            <template #label>
              关闭窗口时
            <HelpTip>
              <p><strong>每次询问</strong>：第一次关闭时弹窗选择，选择后会记住。</p>
              <p><strong>最小化到托盘</strong>：关闭按钮只隐藏窗口，应用继续在托盘运行。</p>
              <p><strong>直接关闭</strong>：关闭窗口即退出应用。</p>
            </HelpTip>
          </template>
          <n-select
            v-model:value="form.closeBehavior"
            :options="[
              { label: '每次询问（首次关闭时选择）', value: 'ask' },
              { label: '最小化到系统托盘', value: 'tray' },
              { label: '直接关闭并退出', value: 'close' },
            ]"
          />
        </n-form-item>
        <n-form-item v-if="!isBrowserMode">
          <template #label>
            开机自启动
            <HelpTip>
              <p>开启后会把当前程序路径写入当前用户的 Windows 启动项。</p>
              <p>移动程序文件后需要重新保存一次设置，或关闭再开启此选项。</p>
              <p>开启后会关闭“开机启动（无需登录）”，避免两个实例冲突。</p>
            </HelpTip>
          </template>
          <n-switch v-model:value="form.autoStart" />
        </n-form-item>
        <n-form-item>
          <template #label>
            开机启动（无需登录）
            <HelpTip>
              <p>开启后，软件会自动创建一个 Windows 计划任务，开机时以 SYSTEM 身份运行后台网页服务。</p>
              <p>这样在登录 Windows 之前，网页控制台、端口映射和内网穿透就会开始恢复。</p>
              <p>桌面窗口本身仍然需要登录后才能显示；开启后会关闭“登录后自动启动桌面程序”，避免两个实例冲突。</p>
              <p>后台服务运行期间，再打开桌面程序会提示“已经在运行”，请直接使用网页控制台；需要桌面窗口时先关闭此选项并重启电脑。</p>
              <p>计划任务会使用当前用户的数据目录，因此网页密码、端口转发规则和穿透配置与现在保持一致。</p>
              <p>建议在桌面端开启此选项，软件会同时移除旧的“登录后自动启动”注册表项，避免登录时又弹一次“程序已在运行”。</p>
              <p>如果之前手动配过计划任务，请先删除旧的，避免开机时启动两个实例。</p>
              <p>关闭开关只会删除计划任务；当前正在运行的后台服务会继续工作，直到重启电脑或手动结束进程。</p>
              <p>如果移动了程序文件，请重新保存一次此设置，让计划任务指向新的路径。</p>
              <p>升级到新版本目录后，先打开旧版本的网页控制台关闭开机启动，再在新版本里重新开启即可完成切换。</p>
            </HelpTip>
          </template>
          <div class="boot-start-row">
            <n-switch v-model:value="form.bootStart" :disabled="!form.web.enabled && !form.bootStart" />
            <span class="form-hint">
              登录前启动后台网页服务、端口映射和内网穿透
              <template v-if="!form.web.enabled">（需要先启用网页服务端）</template>
            </span>
          </div>
        </n-form-item>

      </n-form>
    </div>
  </div>

  <div class="panel">
    <div class="panel-header">
      <div>
        <div class="card-title">网页服务端</div>
        <div class="card-subtitle">
          桌面端与网页端共用同一个任务队列和配置，可以同时打开使用
        </div>
      </div>
      <div class="spacer"></div>
      <n-tag
        size="small"
        :type="webRunning ? 'success' : app.api?.enabled ? 'warning' : 'default'"
        :bordered="false"
      >
        {{ webRunning ? "运行中" : app.api?.enabled ? "未运行" : "已停止" }}
      </n-tag>
      <!-- 启停服务端只能在桌面端做：浏览器里停掉服务端会把自己断线。 -->
      <n-button v-if="!isBrowserMode" size="small" :loading="saving" @click="toggleServer">
        {{ webRunning ? "停止服务端" : "启动服务端" }}
      </n-button>
      <n-button
        v-if="!isBrowserMode"
        size="small"
        type="primary"
        ghost
        :disabled="!webRunning"
        @click="openWebConsole"
      >
        在浏览器打开
      </n-button>
    </div>
    <n-form label-placement="top" size="small">
        <div class="form-grid">
          <n-form-item label="启用网页服务端">
            <n-switch v-model:value="form.web.enabled" />
          </n-form-item>
          <n-form-item label="监听地址">
            <n-input v-model:value="form.web.listenAddress" placeholder="127.0.0.1" />
          </n-form-item>
          <n-form-item label="端口">
            <n-input-number v-model:value="form.web.port" :min="1" :max="65535" style="width: 100%" />
          </n-form-item>
          <n-form-item label="登录用户名">
            <n-input v-model:value="form.web.username" placeholder="admin" />
          </n-form-item>
        </div>
        <n-form-item label="登录密码">
          <div class="input-with-button">
            <n-input
              :value="passwordMaskText"
              readonly
              type="password"
              show-password-on="click"
            />
            <n-button size="small" type="primary" ghost @click="openPasswordDialog">
              修改密码
            </n-button>
          </div>
          <div class="form-hint">
            出于安全考虑不直接显示当前密码。修改密码后，所有已登录的浏览器会话会立即失效。
          </div>
        </n-form-item>

        <n-alert
          :type="listenOnAllInterfaces ? 'warning' : 'info'"
          :show-icon="true"
        >
          <template v-if="listenOnAllInterfaces">
            <strong>当前监听 {{ form.web.listenAddress }}，局域网内任何设备都能访问。</strong>
            <template v-if="app.api?.tls">
              已启用 HTTPS，密码和远程桌面画面都会加密传输；仍建议使用强密码。
            </template>
            <template v-else>
              网页控制台是明文 HTTP，同一网络里的人可以嗅探到密码和桌面画面。
              建议在下方启用 HTTPS，或放在支持 TLS 的反向代理之后。
            </template>
          </template>
          <template v-else>
            浏览器和桌面端共用同一台 Hyper-V 与同一个任务队列；网页端修改设置也会同步到桌面端。
            默认只监听 127.0.0.1，只有改成 0.0.0.0 或 [::] 才允许手机、平板等其他设备访问。
          </template>
        </n-alert>
        <div v-if="app.api?.error" class="form-hint" style="color: var(--danger)">
          {{ app.api.error }}
        </div>
        <div v-if="webRunning" class="form-hint" style="display: flex; align-items: center; gap: 8px">
          <span>地址：<span class="mono-text">{{ webURL() }}</span></span>
          <n-button size="tiny" quaternary @click="copyWebAddress">复制地址</n-button>
        </div>

        <n-divider />
        <div class="card-title" style="font-size: 13px; margin-bottom: 8px">HTTPS 证书</div>
        <div class="form-grid">
          <n-form-item label="启用 HTTPS">
            <n-switch v-model:value="form.web.tlsEnabled" />
          </n-form-item>
          <n-form-item label="证书方式">
            <n-radio-group v-model:value="form.web.tlsMode" size="small">
              <n-radio value="auto">自动申请（免费）</n-radio>
              <n-radio value="manual">已有证书文件</n-radio>
            </n-radio-group>
          </n-form-item>
        </div>

        <template v-if="form.web.tlsMode === 'auto'">
          <div class="form-grid">
            <n-form-item label="域名">
              <n-input v-model:value="form.web.tlsDomain" placeholder="例如 vmm.example.com" />
            </n-form-item>
            <n-form-item label="邮箱（可选）">
              <n-input v-model:value="form.web.tlsEmail" placeholder="接收证书到期提醒" />
            </n-form-item>
            <n-form-item label="本机验证端口">
              <n-input-number
                v-model:value="form.web.tlsChallengePort"
                :min="1"
                :max="65535"
                style="width: 100%"
              />
              <div class="form-hint">公网 80 端口映射到本机这个端口，默认 80。</div>
            </n-form-item>
          </div>
          <n-form-item label="ACME 服务地址（可选）">
            <n-input
              v-model:value="form.web.tlsDirectoryUrl"
              placeholder="留空使用 Let's Encrypt 正式环境"
            />
          </n-form-item>
          <n-alert type="info" :show-icon="true">
            一键申请使用 Let's Encrypt，免费 90 天并自动续期。证书只和域名绑定，
            和网页控制台使用哪个端口（包括内网穿透的其他端口）无关；申请时只需要让
            公网 80 端口能从外部访问到本机的“验证端口”。如果是 frp/路由器暴露，
            增加一条“公网 80 → 本机验证端口”的映射即可；公网 80 被占用时可以改用手动证书。
          </n-alert>
          <div class="input-with-button" style="align-items: center">
            <n-button type="primary" :loading="applyingCert" @click="applyCertificate">
              一键申请证书
            </n-button>
            <span v-if="certResult" class="form-hint">
              已签发：{{ certResult.domain }}，有效期至
              {{ new Date(certResult.notAfter).toLocaleString() }}
            </span>
          </div>
          <n-alert v-if="certError" type="error" :show-icon="true" style="margin-top: 8px">
            {{ certError }}
          </n-alert>
        </template>

        <template v-else>
          <n-form-item label="证书文件（PEM / CRT）">
            <div class="input-with-button">
              <n-input v-model:value="form.web.tlsCertFile" placeholder="C:\certs\fullchain.pem" />
              <n-button size="small" @click="pickTLSFile('cert')">选择文件</n-button>
            </div>
          </n-form-item>
          <n-form-item label="私钥文件（PEM / KEY）">
            <div class="input-with-button">
              <n-input v-model:value="form.web.tlsKeyFile" placeholder="C:\certs\privkey.pem" />
              <n-button size="small" @click="pickTLSFile('key')">选择文件</n-button>
            </div>
          </n-form-item>
          <n-alert type="info" :show-icon="true">
            可以从任意免费证书网站申请，下载 Nginx/Apache 格式的证书链和私钥，选择 PEM 文件即可。
          </n-alert>
        </template>

        <n-alert v-if="app.api?.tlsWarning" type="warning" :show-icon="true" style="margin-top: 8px">
          {{ app.api.tlsWarning }}
        </n-alert>
    </n-form>
  </div>

  <div class="panel">
    <div class="panel-header">
      <div>
        <div class="card-title">API 访问</div>
        <div class="card-subtitle">
          供自动化脚本使用。每个 Key 可以单独设置只读、读写或管理员权限。
        </div>
      </div>
      <div class="spacer"></div>
      <n-button size="small" @click="loadKeys" :loading="loadingKeys">
        <template #icon>
          <n-icon :component="RefreshOutline" />
        </template>
        刷新
      </n-button>
      <n-button size="small" type="primary" @click="openCreateKey">
        <template #icon>
          <n-icon :component="AddCircleOutline" />
        </template>
        新建 API Key
      </n-button>
    </div>

    <div class="key-list">
      <div v-if="keys.length === 0 && !loadingKeys" class="empty-hint">
        还没有 API Key。
      </div>
      <div v-for="key in keys" :key="key.id" class="key-row">
        <div class="key-main">
          <div class="key-name">{{ key.name }}</div>
          <div class="key-meta">
            <n-tag size="tiny" :type="permissionType(key.permission)" :bordered="false">
              {{ permissionLabel(key.permission) }}
            </n-tag>
            <span class="cell-muted" v-if="key.createdAt">创建：{{ key.createdAt }}</span>
          </div>
        </div>
        <div class="key-token">
          <span class="mono-text">
            {{ revealedTokens.has(key.id) ? key.token : maskedToken(key.token) }}
          </span>
          <n-button size="tiny" quaternary @click="toggleToken(key.id)">
            {{ revealedTokens.has(key.id) ? "隐藏" : "显示" }}
          </n-button>
          <n-button size="tiny" quaternary @click="copyText(key.token, 'Token')">
            <template #icon>
              <n-icon :component="CopyOutline" />
            </template>
          </n-button>
        </div>
        <div class="key-actions">
          <n-button size="tiny" quaternary @click="openEditKey(key)">编辑</n-button>
          <n-button size="tiny" quaternary @click="confirmRegenerateToken(key)">重新生成</n-button>
          <n-button size="tiny" quaternary type="error" @click="confirmDeleteKey(key)">
            <template #icon>
              <n-icon :component="TrashOutline" />
            </template>
          </n-button>
        </div>
      </div>
    </div>

    <div class="form-hint" style="margin-top: 10px">
      权限：只读 = GET 查询；读写 = 还可创建/克隆/编辑/删除/电源；管理员 = 还可修改设置和 API Key。
    </div>
  </div>

  <div class="panel">
    <div class="panel-header">
      <div>
        <div class="card-title">关于</div>
        <div class="card-subtitle">Hyper-V VM Assistant</div>
      </div>
    </div>
    <div class="about-layout">
      <img src="/logo.svg" alt="Hyper-V VM Assistant" class="about-logo" />
      <div class="about-body">
        <div class="about-title">Hyper-V VM Assistant</div>
        <div class="about-desc">
          为云电脑、AI Agent 云端运行场景打造的 Hyper-V 可视化管理工具。
          固定管理当前这台电脑上的 Hyper-V，支持虚拟机创建/克隆/编辑/删除、任务队列、网页控制台与自动化 API。
        </div>
        <div class="about-meta">
          <span>版本：v{{ app.appVersion || "0.1.1" }}</span>
          <span>Wails {{ app.wailsVersion || "3.1.0" }}</span>
          <span>作者：{{ author }}</span>
          <span>
            仓库：
            <a :href="repository" target="_blank" rel="noreferrer">{{ repository }}</a>
          </span>
        </div>
        <div class="settings-actions">
          <n-button size="small" @click="openRepository">打开 GitHub 仓库</n-button>
          <n-button size="small" :loading="checkingUpdate" @click="checkUpdate">
            检查更新
          </n-button>
          <span v-if="latestVersion" class="cell-muted">最新 Release：{{ latestVersion }}</span>
        </div>
      </div>
    </div>
  </div>

  <n-modal v-model:show="showKeyModal" preset="card" :title="editingKey ? '编辑 API Key' : '新建 API Key'" style="width: 560px">
    <n-form label-placement="top" size="small">
      <n-form-item label="名称">
        <n-input v-model:value="keyForm.name" placeholder="例如 计费系统 / 运维脚本" />
      </n-form-item>
      <n-form-item label="权限">
        <n-select v-model:value="keyForm.permission" :options="permissionOptions" />
      </n-form-item>
      <n-alert type="warning" :show-icon="true">
        Token 只在创建或重新生成时完整显示一次，请立即复制保存。列表中的 Token 默认为掩码显示。
      </n-alert>
    </n-form>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showKeyModal = false">取消</n-button>
        <n-button size="small" type="primary" :loading="savingKey" @click="saveKey">
          {{ editingKey ? "保存" : "创建" }}
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <ServerPathPicker
    v-model:show="showPicker"
    :title="pickerTarget === 'storageRoot' ? '选择默认虚拟机存储目录' : '选择日志与任务历史目录'"
    mode="directory"
    :initial-path="pickerTarget === 'storageRoot'
      ? (form.storageRoot || 'C:\\\\')
      : (form.logDir || 'C:\\\\')"
    @select="onPickerSelect"
  />

</template>

<style scoped>
.input-with-button {
  display: flex;
  gap: 8px;
  width: 100%;
}

.input-with-button :deep(.n-input) {
  flex: 1;
}

.key-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.key-row {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 12px 14px;
  border: 1px solid var(--border-soft);
  border-radius: 9px;
  background: var(--panel-strong);
  flex-wrap: wrap;
}

.key-main {
  flex: 1;
  min-width: 220px;
}

.key-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
}

.key-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 4px;
  flex-wrap: wrap;
  font-size: 11.5px;
}

.key-token {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  color: var(--text-soft);
  word-break: break-all;
}

.key-actions {
  display: flex;
  align-items: center;
  gap: 2px;
}

.about-layout {
  display: flex;
  gap: 22px;
  align-items: flex-start;
}

.about-logo {
  width: 96px;
  height: 96px;
  flex: 0 0 96px;
  border-radius: 18px;
}

.about-body {
  flex: 1;
  min-width: 0;
}

.about-title {
  font-size: 18px;
  font-weight: 600;
  color: var(--text-strong);
}

.about-desc {
  margin-top: 6px;
  max-width: 720px;
  font-size: 12.5px;
  line-height: 1.8;
  color: var(--text-soft);
}

.about-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 20px;
  margin-top: 12px;
  font-size: 12px;
  color: var(--muted);
}

.about-meta a {
  color: var(--primary);
}

.boot-start-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

@media (max-width: 900px) {
  .about-layout {
    flex-direction: column;
  }
}
</style>
