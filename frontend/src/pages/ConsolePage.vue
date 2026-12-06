<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useMessage } from "naive-ui";
import {
  ExpandOutline,
  LogOutOutline,
  RefreshOutline,
  SendOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage, isBrowserMode } from "../api";
import type { VM } from "../api";
import { useVMStore } from "../stores/vms";
import { bindInput, connectRdp, sendClipboard, type RdpSessionHandle } from "../utils/rdpConsole";
import { copyText } from "../utils/clipboard";

const route = useRoute();
const router = useRouter();
const message = useMessage();
const vmStore = useVMStore();

// 浏览器远程桌面依赖网页服务端的中转端点，桌面端没有对应绑定。
// 这个路由在两端都注册了，桌面端直接访问会因缺少 CheckVMConsole 而报错，
// 所以这里显式拦下并引导用户改用 VMConnect。
const desktopMode = !isBrowserMode;
const vmName = computed(() => String(route.query.vm ?? ""));
const networkName = computed(() => {
  const value = route.query.network;
  return typeof value === "string" ? value : undefined;
});

// 从侧边栏直接进入时没有 vm 参数，先让用户选一台虚拟机。
const pickerOptions = computed(() =>
  vmStore.items.map((item) => ({
    label: `${item.name}（${stateLabel(item.state)}）`,
    value: item.name,
  }))
);

function stateLabel(state: string): string {
  switch (state) {
    case "Running":
      return "运行中";
    case "Off":
      return "已关机";
    case "Saved":
      return "已保存";
    case "Paused":
      return "已暂停";
    default:
      return state;
  }
}

function pickVM(name: string) {
  if (!name) return;
  router.replace({ name: "console", query: { vm: name } });
}

const vm = ref<VM | null>(null);
const loading = ref(true);
const loadError = ref("");

const canvas = ref<HTMLCanvasElement | null>(null);
const stage = ref<HTMLElement | null>(null);
const sessionRef = ref<RdpSessionHandle | null>(null);
const connecting = ref(false);
const connected = ref(false);
const statusText = ref("未连接");
const connectError = ref("");
let unbindInput: (() => void) | null = null;
let resizeTimer: ReturnType<typeof setTimeout> | undefined;
let resizeObserver: ResizeObserver | undefined;

const username = ref("");
const password = ref("");
const domain = ref("");
const remember = ref(false);

const STORAGE_KEY = "hvvm-rdp-credentials";

onMounted(async () => {
  // 桌面端没有浏览器远程桌面的中转端点，直接提示改用 VMConnect。
  if (desktopMode) {
    loading.value = false;
    return;
  }
  if (!vmName.value) {
    loading.value = false;
    void vmStore.fetch();
    return;
  }
  restoreCredentials();
  await loadVM();
  loading.value = false;
  window.addEventListener("resize", onViewportResize);
  document.addEventListener("fullscreenchange", onFullscreenChange);
  resizeObserver = new ResizeObserver(onViewportResize);
  if (stageWrap.value) resizeObserver.observe(stageWrap.value);
});

// 从选择器切换虚拟机时重新加载状态。
watch(vmName, async (value) => {
  if (!value) return;
  restoreCredentials();
  await loadVM();
});

onBeforeUnmount(() => {
  disconnect();
  if (resizeTimer) clearTimeout(resizeTimer);
  window.removeEventListener("resize", onViewportResize);
  document.removeEventListener("fullscreenchange", onFullscreenChange);
  resizeObserver?.disconnect();
});

watch(connected, () => {
  void nextTick(() => canvas.value?.focus());
});

function restoreCredentials() {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return;
    const saved = JSON.parse(raw) as { username?: string; domain?: string };
    username.value = saved.username ?? "";
    domain.value = saved.domain ?? "";
    remember.value = Boolean(saved.username);
  } catch {
    // 忽略损坏的本地存储。
  }
}

function persistCredentials() {
  if (!remember.value) {
    localStorage.removeItem(STORAGE_KEY);
    return;
  }
  localStorage.setItem(
    STORAGE_KEY,
    JSON.stringify({ username: username.value, domain: domain.value })
  );
}

async function loadVM() {
  loadError.value = "";
  try {
    const detail = await HyperVService.GetVM(vmName.value);
    vm.value = detail;
    // 多网卡时默认选第一块已连接交换机的网卡，端口转发规则也按交换机筛选。
    if (!networkName.value && detail) {
      const adapter = (detail.networks ?? []).find((item) => item.switchName);
      if (adapter?.switchName) {
        networkHint.value = adapter.switchName;
      }
    }
  } catch (err) {
    loadError.value = errorMessage(err);
  }
}

const networkHint = ref<string | undefined>(undefined);
const effectiveNetwork = computed(() => networkName.value ?? networkHint.value);

const canConnect = computed(
  () =>
    !connecting.value &&
    username.value.trim() !== "" &&
    password.value !== "" &&
    vm.value?.state === "Running"
);

const stateHint = computed(() => {
  if (!vm.value) return "";
  if (vm.value.state === "Running") return "";
  return `虚拟机当前是「${stateLabel(vm.value.state)}」，需要先启动并登录系统。`;
});

/** 按画布实际可用区域决定分辨率，而不是固定 70% 窗口宽度。 */
const stageWrap = ref<HTMLElement | null>(null);

function preferredDesktopSize(): { width: number; height: number } {
  const box = stageWrap.value?.getBoundingClientRect();
  const width = Math.max(1024, Math.round(box?.width || window.innerWidth * 0.8));
  const height = Math.max(640, Math.round(box?.height || window.innerHeight * 0.7));
  return { width, height };
}

async function connect() {
  if (desktopMode) {
    // 桌面端没有 CheckVMConsole 绑定，走到这里会抛 TypeError 并白屏。
    connectError.value = "浏览器远程桌面只能在网页端使用，桌面端请点「连接控制台」打开 VMConnect。";
    return;
  }
  if (!canvas.value || !vm.value) return;
  connectError.value = "";
  connecting.value = true;
  statusText.value = "正在准备连接…";
  persistCredentials();

  const unbind = bindInput(canvas.value, () => sessionRef.value);
  unbindInput = unbind;
  try {
    // 先做一次普通 HTTP 预检：WebSocket 开始握手后错误只能以关闭帧返回，
    // 关机的虚拟机需要在这里给出明确原因。
    await HyperVService.CheckVMConsole(vm.value.name, effectiveNetwork.value);

    const { width, height } = preferredDesktopSize();
    const handle = await connectRdp({
      vmName: vm.value.name,
      destination: `${vm.value.name}:3389`,
      username: username.value.trim(),
      password: password.value,
      domain: domain.value.trim() || undefined,
      network: effectiveNetwork.value,
      width,
      height,
      canvas: canvas.value,
      onStatus: (text) => {
        statusText.value = text;
      },
      onClipboardText: (text) => {
        // 尽量同步到本地剪贴板，失败也不影响使用。
        void copyText(text);
      },
    });
    sessionRef.value = handle;
    connected.value = true;
    statusText.value = "已连接";
    message.success("已连接到虚拟机桌面");

    handle.session
      .run()
      .then(() => {
        // 用户主动断开时状态已由 disconnect() 设置，不要覆盖。
        if (sessionRef.value === handle) statusText.value = "会话已结束";
      })
      .catch((err: unknown) => {
        if (sessionRef.value !== handle) return;
        statusText.value = "会话异常结束";
        connectError.value = describeRdpError(err);
      })
      .finally(() => {
        if (sessionRef.value !== handle) return;
        connected.value = false;
        sessionRef.value = null;
        unbindInput?.();
        unbindInput = null;
      });
  } catch (err) {
    connectError.value = describeRdpError(err);
    statusText.value = "连接失败";
    unbind();
    unbindInput = null;
  } finally {
    connecting.value = false;
  }
}

/** 会话结束后一键重连，不用回到表单重新填写。 */
async function reconnect() {
  disconnect();
  await connect();
}

// 全屏或窗口尺寸变化时同步远端分辨率，避免把画面硬拉伸成模糊的大图。
function onViewportResize() {
  const handle = sessionRef.value;
  if (!handle) return;
  if (resizeTimer) clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => {
    const { width, height } = preferredDesktopSize();
    if (width < 640 || height < 400) return;
    handle.resize(width, height);
    void nextTick(() => {
      const size = handle.session.desktopSize();
      if (canvas.value && size.width > 0 && size.height > 0) {
        canvas.value.width = size.width;
        canvas.value.height = size.height;
      }
    });
  }, 260);
}

function onFullscreenChange() {
  onViewportResize();
}

function describeRdpError(err: unknown): string {
  const text = errorMessage(err);
  if (/未登录|401/i.test(text)) {
    return "登录状态已失效，请刷新页面重新登录。";
  }
  if (/Conflict|虚拟机当前|409/i.test(text)) {
    return `${text}。请先启动虚拟机并在系统里登录。`;
  }
  if (/Failed to connect|WebSocket|proxy/i.test(text)) {
    return "无法通过管理服务建立远程桌面通道，请确认服务端仍在运行。";
  }
  return text;
}

function disconnect() {
  const handle = sessionRef.value;
  sessionRef.value = null;
  connected.value = false;
  if (handle) {
    handle.releaseInputs();
    handle.close();
  }
  unbindInput?.();
  unbindInput = null;
  statusText.value = "已断开";
}

async function toggleFullscreen() {
  const element = stage.value;
  if (!element) return;
  try {
    if (document.fullscreenElement) {
      await document.exitFullscreen();
    } else {
      await element.requestFullscreen();
    }
  } catch (err) {
    message.warning(errorMessage(err));
  }
}

async function pushClipboard() {
  const ok = await sendClipboard(sessionRef.value);
  if (ok) {
    message.success("已把本机剪贴板发送到虚拟机");
  } else {
    message.warning("读取剪贴板失败，请允许浏览器访问剪贴板");
  }
}

function backToList() {
  router.push("/vms");
}
</script>

<template>
  <div class="console-page">
    <div v-if="desktopMode" class="panel">
      <div class="card-title">浏览器远程桌面仅在网页端可用</div>
      <p class="form-hint" style="margin-top: 8px; line-height: 1.8">
        桌面应用请使用「连接控制台」打开 VMConnect，它支持剪贴板、驱动器重定向和高分辨率。
        如果希望不安装客户端就能操作虚拟机，请用浏览器打开网页控制台（默认地址
        http://127.0.0.1:17890 ），登录后进入「远程桌面」。
      </p>
      <n-button size="small" style="margin-top: 14px" @click="backToList">
        返回虚拟机列表
      </n-button>
    </div>
    <PageHeader
      v-if="!desktopMode"
      :title="vmName ? `远程桌面 · ${vmName}` : '远程桌面'"
      subtitle="直接在浏览器里操作虚拟机桌面，无需安装远程桌面客户端"
    >
      <n-button size="small" @click="backToList">返回列表</n-button>
      <n-button v-if="connected" size="small" @click="disconnect">
        <template #icon><LogOutOutline /></template>
        断开
      </n-button>
    </PageHeader>

    <n-alert v-if="loadError" type="error" :show-icon="true" style="margin-bottom: 12px">
      {{ loadError }}
    </n-alert>
    <n-alert v-else-if="stateHint" type="warning" :show-icon="true" style="margin-bottom: 12px">
      {{ stateHint }}
    </n-alert>

    <div v-if="!vmName" class="console-form card">
      <div class="form-title">选择虚拟机</div>
      <div class="form-hint" style="margin-bottom: 10px">
        选择一台运行中的虚拟机，输入系统账号后即可在浏览器里打开桌面。
      </div>
      <n-select
        filterable
        :loading="vmStore.loading"
        :options="pickerOptions"
        placeholder="搜索并选择虚拟机"
        @update:value="pickVM"
      />
      <div v-if="vmStore.error" class="form-error">读取虚拟机列表失败：{{ vmStore.error }}</div>
      <div v-else-if="!vmStore.loading && pickerOptions.length === 0" class="form-hint">
        还没有虚拟机。可以先去
        <n-button text type="primary" size="tiny" @click="router.push('/create')">
          新建一台
        </n-button>
        。
      </div>
    </div>

    <div v-if="!connected && vmName" class="console-form card">
      <div class="form-title">连接参数</div>
      <n-form label-placement="top" size="small" :disabled="connecting">
        <div class="form-grid">
          <n-form-item label="用户名">
            <n-input v-model:value="username" placeholder="虚拟机里的 Windows 账号" />
          </n-form-item>
          <n-form-item label="密码">
            <n-input
              v-model:value="password"
              type="password"
              show-password-on="click"
              placeholder="账号密码"
              @keyup.enter="connect"
            />
          </n-form-item>
          <n-form-item label="域（可选）">
            <n-input v-model:value="domain" placeholder="本地账号留空；域账号填域名称" />
          </n-form-item>
          <n-form-item label="记住用户名">
            <div class="remember-row">
              <n-switch v-model:value="remember" />
              <span class="form-hint">只保存用户名与域，不保存密码</span>
            </div>
          </n-form-item>
        </div>
      </n-form>
      <div class="form-hint">
        密码只用于这一次 RDP 登录，不会保存到服务器。
      </div>
      <div class="form-actions">
        <n-button
          type="primary"
          :loading="connecting"
          :disabled="!canConnect"
          @click="connect"
        >
          {{ connecting ? "正在连接…" : "连接桌面" }}
        </n-button>
        <n-button quaternary @click="loadVM">
          <template #icon><RefreshOutline /></template>
          刷新虚拟机状态
        </n-button>
      </div>
      <n-alert v-if="connectError" type="error" :show-icon="true" style="margin-top: 12px">
        {{ connectError }}
      </n-alert>
      <div class="form-hint" style="margin-top: 12px">
        前提条件：虚拟机内已开启「远程桌面」、账号有远程登录权限，并且虚拟机能获取到 IP。
        宿主机需要能访问该虚拟机地址（内部交换机 + NAT 或外部交换机都可以）。
      </div>
    </div>

    <div ref="stage" class="console-stage" :class="{ active: connected }">
      <div class="console-toolbar">
        <span class="console-status">{{ statusText }}</span>
        <div class="console-tools">
          <n-button v-if="!connected" size="tiny" :disabled="connecting" @click="reconnect">
            <template #icon><RefreshOutline /></template>
            重新连接
          </n-button>
          <n-button v-if="connected" size="tiny" @click="pushClipboard">
            <template #icon><SendOutline /></template>
            发送剪贴板
          </n-button>
          <n-button size="tiny" :disabled="!connected" @click="toggleFullscreen">
            <template #icon><ExpandOutline /></template>
            全屏
          </n-button>
          <n-button v-if="connected" size="tiny" @click="disconnect">
            <template #icon><LogOutOutline /></template>
            断开
          </n-button>
        </div>
      </div>
      <div v-show="connected" ref="stageWrap" class="canvas-wrap">
        <canvas ref="canvas" class="rdp-canvas"></canvas>
      </div>
      <div v-if="!connected" class="canvas-placeholder">
        <div>连接成功后，虚拟机桌面会显示在这里</div>
        <div class="placeholder-hint">
          支持键盘、鼠标、滚轮与文字剪贴板；全屏后按 Esc 退出。
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.console-page {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.console-form {
  padding: 16px 18px;
}

.form-title {
  font-size: 13px;
  font-weight: 600;
  margin-bottom: 12px;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 12px;
}

.form-hint {
  font-size: 12px;
  color: var(--muted);
  line-height: 1.6;
}

.form-actions {
  display: flex;
  gap: 10px;
  margin-top: 12px;
}

.form-error {
  margin-top: 8px;
  font-size: 12px;
  color: var(--danger);
}

.remember-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.console-stage {
  position: relative;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: #05070a;
  min-height: 420px;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.console-stage.active {
  min-height: 0;
}

.console-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 10px;
  border-bottom: 1px solid var(--border);
  background: var(--panel);
}

.console-status {
  font-size: 12px;
  color: var(--muted);
}

.console-tools {
  display: flex;
  gap: 6px;
}

.canvas-wrap {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: auto;
  min-height: 0;
  padding: 8px;
}

.rdp-canvas {
  max-width: 100%;
  max-height: calc(100vh - 260px);
  outline: none;
  background: #000;
  image-rendering: auto;
}

.canvas-placeholder {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--muted);
  font-size: 13px;
  min-height: 380px;
}

.placeholder-hint {
  font-size: 12px;
  opacity: 0.7;
}

.console-stage:fullscreen {
  border-radius: 0;
  border: none;
}

.console-stage:fullscreen .rdp-canvas {
  max-height: calc(100vh - 44px);
}
</style>
