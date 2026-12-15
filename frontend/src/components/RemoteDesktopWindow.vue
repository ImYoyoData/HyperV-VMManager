<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useMessage } from "naive-ui";
import {
  CloseOutline,
  CopyOutline,
  DesktopOutline,
  ExpandOutline,
  RemoveOutline,
  SendOutline,
  SpeedometerOutline,
  SquareOutline,
  VolumeHighOutline,
  VolumeMuteOutline,
} from "@vicons/ionicons5";
import { HyperVService, errorMessage, getVMCredential, getVMLatency, removeVMCredential, saveVMCredential } from "../api";
import type { VM, VMCredentialView } from "../api";
import { useRdpSessionStore } from "../stores/rdpSessions";
import {
  bindInput,
  connectRdp,
  getWasmProgress,
  onWasmProgress,
  prepareWasm,
  scancodeFor,
  sendClipboardText,
  sendKeyCombo,
  sendPasteShortcut,
  describeIronError,
  type RdpQuality,
  type RdpSessionHandle,
} from "../utils/rdpConsole";
import { copyText, readText } from "../utils/clipboard";
import { RdpAudioPlayer } from "../utils/rdpAudio";

const props = defineProps<{
  vm: VM;
  saved?: VMCredentialView;
  initial: { x: number; y: number; width: number; height: number };
  zIndex: number;
  minimized: boolean;
}>();

const emit = defineEmits<{
  close: [];
  focus: [];
  connected: [name: string];
  minimize: [];
  restore: [];
  status: [{ connected: boolean; text: string }];
}>();

const message = useMessage();
const sessionStore = useRdpSessionStore();
const audioPlayer = new RdpAudioPlayer();

const AUDIO_ENABLED_KEY = "hvvm.rdp.audio.enabled";
const LEGACY_AUDIO_MUTED_KEY = "hvvm.rdp.audio.muted";
const AUDIO_VOLUME_KEY = "hvvm.rdp.audio.volume";
const QUALITY_KEY = "hvvm.rdp.quality";

// 默认关闭声音：远程播放会占用额外带宽，也避免浏览器自动播放策略弹提示。
function readAudioEnabled(): boolean {
  try {
    const stored = localStorage.getItem(AUDIO_ENABLED_KEY);
    if (stored === "1") return true;
    if (stored === "0") return false;
    // 兼容上一版“静音”开关：muted=0 表示用户主动开过声音。
    return localStorage.getItem(LEGACY_AUDIO_MUTED_KEY) === "0";
  } catch {
    return false;
  }
}

function readAudioVolume(): number {
  try {
    const value = Number(localStorage.getItem(AUDIO_VOLUME_KEY));
    return Number.isFinite(value) && value >= 0 && value <= 100 ? value : 70;
  } catch {
    return 70;
  }
}

type QualityMode = "auto" | RdpQuality;

const QUALITY_LABELS: Record<RdpQuality, string> = {
  smooth: "流畅",
  high: "高清",
  ultra: "超清",
};

function qualityLabel(value: RdpQuality): string {
  return QUALITY_LABELS[value];
}

function readQuality(): QualityMode {
  try {
    const value = localStorage.getItem(QUALITY_KEY);
    if (value === "smooth" || value === "high" || value === "ultra" || value === "auto") {
      return value;
    }
    return "auto";
  } catch {
    return "auto";
  }
}

const MAXIMIZED_KEY_PREFIX = "hvvm.rdp.maximized.";

/** 每台虚拟机单独记住远程桌面窗口是否最大化过，下次打开默认最大化。 */
function readMaximized(vmName: string): boolean {
  try {
    return localStorage.getItem(MAXIMIZED_KEY_PREFIX + vmName) === "1";
  } catch {
    return false;
  }
}

function persistMaximized(vmName: string, value: boolean): void {
  try {
    if (value) {
      localStorage.setItem(MAXIMIZED_KEY_PREFIX + vmName, "1");
    } else {
      localStorage.removeItem(MAXIMIZED_KEY_PREFIX + vmName);
    }
  } catch {
    // 隐私模式下 localStorage 可能不可用。
  }
}

const audioEnabled = ref(readAudioEnabled());
const audioVolume = ref(readAudioVolume());
// 默认自动：连接时按实测网络延迟推荐流畅/高清/超清。
const quality = ref<QualityMode>(readQuality());
// 本次会话实际使用的档位；自动模式下由连接前测得的延迟决定。
const effectiveQuality = ref<RdpQuality>("high");

const rootEl = ref<HTMLElement | null>(null);
const stageWrap = ref<HTMLElement | null>(null);
const canvas = ref<HTMLCanvasElement | null>(null);
const fileInput = ref<HTMLInputElement | null>(null);

const x = ref(props.initial.x);
const y = ref(props.initial.y);
const width = ref(props.initial.width);
const height = ref(props.initial.height);
const minimized = computed(() => props.minimized);
const pageHidden = ref(typeof document !== "undefined" && document.visibilityState === "hidden");
const maximized = ref(readMaximized(props.vm.name));
const isFullscreen = ref(false);
const dragOver = ref(false);

const connected = ref(false);
const connecting = ref(false);
const statusText = ref("未连接");
const connectError = ref("");
const autoConnecting = ref(false);
const latency = ref<number | null>(null);
const activeNetwork = ref<string | undefined>(undefined);
// firstFrame 用于区分“协议已连上”和“真正收到桌面画面”：
// 连接成功后先显示等待动画，检测到画布有内容才露出桌面，避免一片黑屏。
const firstFrame = ref(false);
const waitingTooLong = ref(false);
const sessionEnded = ref(false);
const showCredentialForm = ref(true);
// 组合键面板：Windows 键、Alt+Tab、Ctrl+Alt+Del 会被本机系统截获，
// 只能由页面主动把完整组合序列发送给虚拟机。
const showComboPanel = ref(false);
const winComboArmed = ref(false);
// 远程桌面 WASM 组件的下载进度；窗口一打开就开始后台预载。
const wasmRatio = ref(getWasmProgress());

const username = ref(props.saved?.username ?? "");
const domain = ref(props.saved?.domain ?? "");
const password = ref("");
const remember = ref(true);
const savedPassword = ref("");
// 仅保存在内存里的上一次密码：即使没勾选“记住”，画质切换或手动重连
// 也不需要重新输入；关闭窗口后自然丢失。
const lastPassword = ref("");
const hasSavedPassword = ref(Boolean(props.saved?.hasPassword));

const clipboardSync = ref(readClipboardPreference());
const clipboardReadable = computed(
  () =>
    typeof navigator !== "undefined" &&
    Boolean(navigator.clipboard?.readText) &&
    (typeof window === "undefined" || window.isSecureContext)
);

let session: RdpSessionHandle | null = null;
// 本次会话是否已经协商了远程音频通道。声音开关变化时需要重连才能
// 建立/移除 RDPSND 通道；关闭时不应让虚拟机继续发送音频数据。
let audioNegotiated = false;
// 最近一次发给服务器的目标分辨率（像素尺寸@缩放百分比）。
// ResizeObserver 在最小化恢复、返回窗口时可能以相同尺寸再次触发，
// 重复发送 session.resize 会让远端重新切换分辨率，屏幕闪一下。
let lastResizeKey = "";
let unbindInput: (() => void) | null = null;
// 拖入/发送文件后，虚拟机剪贴板里是文件列表：下一次 Ctrl+V 要原样送进虚拟机，
// 而不是被页面的本机剪贴板粘贴逻辑吞掉。
const rdpPasteState = { forwardNextPaste: false };
// 等待 paste 事件的兜底转发，以及文件列表的自动粘贴定时器。
let pasteFallbackTimer: ReturnType<typeof setTimeout> | undefined;
let autoPasteTimer: ReturnType<typeof setTimeout> | undefined;
let unsubscribeWasmProgress: (() => void) | null = null;
let resizeTimer: ReturnType<typeof setTimeout> | undefined;
let clipboardTimer: ReturnType<typeof setInterval> | undefined;
let latencyTimer: ReturnType<typeof setInterval> | undefined;
let frameTimer: ReturnType<typeof setInterval> | undefined;
let frameSampleCanvas: HTMLCanvasElement | null = null;
let thumbnailTimer: ReturnType<typeof setInterval> | undefined;
let thumbnailCanvas: HTMLCanvasElement | null = null;
let stageObserver: ResizeObserver | undefined;
let lastLocalText = "";
let lastRemoteText = "";

const watchName = computed(() => props.vm.name);

const latencyClass = computed(() => {
  if (latency.value === null) return "latency-unknown";
  if (latency.value <= 60) return "latency-good";
  if (latency.value <= 120) return "latency-ok";
  return "latency-bad";
});

const qualityTitle = computed(() => {
  if (quality.value === "auto") {
    return `画质：自动（推荐${qualityLabel(effectiveQuality.value)}）`;
  }
  return `画质：${qualityLabel(quality.value)}`;
});

const showCredentialOverlay = computed(
  () =>
    !connected.value &&
    !connecting.value &&
    !autoConnecting.value &&
    !sessionEnded.value &&
    (!connectError.value || showCredentialForm.value)
);

const showStateSpinner = computed(
  () =>
    connecting.value ||
    autoConnecting.value ||
    (connected.value && !firstFrame.value)
);

const showStateOverlay = computed(() => {
  if (connecting.value || autoConnecting.value) return true;
  if (connected.value && !firstFrame.value) return true;
  if (connected.value || sessionEnded.value) {
    return sessionEnded.value;
  }
  return Boolean(connectError.value) && !showCredentialForm.value;
});

const stateTitle = computed(() => {
  if (connecting.value || autoConnecting.value) {
    // 加载 WASM、检查虚拟机、连 3389 是不同阶段，直接显示实时状态，
    // 让用户知道现在卡在哪一步，而不是一直显示同一句话。
    return statusText.value === "正在连接…" ? "正在连接虚拟机…" : statusText.value;
  }
  if (connected.value && !firstFrame.value) {
    return waitingTooLong.value ? "已连接，但还没有收到画面" : "已连接，正在接收桌面画面…";
  }
  if (sessionEnded.value) return "远程桌面已断开";
  if (connectError.value) return "连接失败";
  return statusText.value;
});

const stateHint = computed(() => {
  if (connecting.value || autoConnecting.value) {
    if (statusText.value.includes("加载远程桌面组件")) {
      return "首次使用需要下载约 4MB 的远程桌面组件，完成后浏览器会缓存，下次打开会快很多。";
    }
    return "正在与虚拟机建立远程桌面连接，请稍候。";
  }
  if (connected.value && !firstFrame.value) {
    return waitingTooLong.value
      ? "如果一直是黑屏，请点“重新连接”；也可能是虚拟机内桌面没有登录，或显示驱动没有输出画面。"
      : "正在等待虚拟机发送第一帧画面…";
  }
  if (sessionEnded.value) {
    return "会话已经结束，可以点击“重新连接”继续操作。";
  }
  if (connectError.value) {
    return connectError.value;
  }
  return "";
});

const canReconnect = computed(() => !connecting.value && !autoConnecting.value);

watch(
  [connected, statusText],
  () => {
    emit("status", { connected: connected.value, text: statusText.value });
  },
  { immediate: true }
);

watch(clipboardSync, (enabled) => {
  try {
    localStorage.setItem("hvvm-clipboard-sync", enabled ? "1" : "0");
  } catch {
    // 忽略隐私模式下的存储失败。
  }
  if (!enabled) {
    stopClipboardSync();
    return;
  }
  if (connected.value) {
    startClipboardSync();
  }
});

function readClipboardPreference(): boolean {
  try {
    return localStorage.getItem("hvvm-clipboard-sync") !== "0";
  } catch {
    return true;
  }
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), max);
}

function focusWindow(event?: PointerEvent) {
  emit("focus");
  if (!connected.value || !event) return;
  // 用户回到/点击远程桌面窗口时立即刷新一次延迟，不用等 5 秒定时器。
  pollLatencyFromInteraction();
  // 多开窗口时，点击哪个窗口就把键盘焦点交给它的画布，
  // 否则键盘输入可能仍然发给上一个窗口。
  const target = event.target as HTMLElement | null;
  if (target?.closest("button, input, textarea, select, .n-switch, .n-input, .n-base-selection")) {
    return;
  }
  focusCanvas();
}

async function loadSavedCredential() {
  // 先把卡片上的用户名填上，避免凭据读取失败时表单是空的。
  if (props.saved?.username) {
    username.value = props.saved.username;
    domain.value = props.saved.domain ?? "";
  }
  if (props.saved?.hasPassword) {
    autoConnecting.value = true;
    showCredentialForm.value = false;
  }
  // 即使摘要还没加载到，也直接向服务端确认一次，保证第一次点开就能自动登录。
  try {
    const secret = await getVMCredential(props.vm.name);
    username.value = secret.username || username.value;
    domain.value = secret.domain ?? "";
    savedPassword.value = secret.password ?? "";
    hasSavedPassword.value = Boolean(savedPassword.value);
    if (savedPassword.value) {
      autoConnecting.value = true;
      showCredentialForm.value = false;
      await connect();
    } else {
      autoConnecting.value = false;
      showCredentialForm.value = true;
    }
  } catch {
    // 没有保存过凭据，或凭据文件损坏；保留手工输入表单。
    hasSavedPassword.value = false;
    autoConnecting.value = false;
    showCredentialForm.value = true;
  }
}

async function connect() {
  if (connecting.value || connected.value) return;
  const pwd = password.value || savedPassword.value || lastPassword.value;
  if (!username.value.trim()) {
    connectError.value = "请输入虚拟机里的 Windows 用户名";
    autoConnecting.value = false;
    return;
  }
  if (!pwd) {
    connectError.value = "请输入密码，或先保存这台虚拟机的账号密码";
    autoConnecting.value = false;
    return;
  }
  if (!canvas.value) {
    autoConnecting.value = false;
    return;
  }

  connecting.value = true;
  connectError.value = "";
  sessionEnded.value = false;
  firstFrame.value = false;
  waitingTooLong.value = false;
  showCredentialForm.value = false;
  stopFrameWatcher();
  statusText.value = "正在连接…";

  unbindInput?.();
  rdpPasteState.forwardNextPaste = false;
  cancelPasteFallback();
  cancelAutoPaste();
  unbindInput = bindInput(
    canvas.value,
    () => session,
    () => {
      if (rdpPasteState.forwardNextPaste) {
        // 用户手动按 Ctrl+V 时优先走手动粘贴，取消已经排队的自动粘贴，避免粘贴两次。
        rdpPasteState.forwardNextPaste = false;
        cancelAutoPaste();
        return true;
      }
      if (!clipboardSync.value) return true;
      // 非 HTTPS/localhost 读不到本机剪贴板，页面里的 paste 事件无法可靠区分
      // “本机内容”和“虚拟机自己复制的内容”。这时直接把 Ctrl+V 交给虚拟机，
      // 保证虚拟机内部的复制粘贴可用；本机→虚拟机的文字同步需要 HTTPS。
      return !clipboardReadable.value;
    },
    schedulePasteFallback
  );

  try {
    if (minimized.value) emit("restore");
    // 每次连接都重新读取虚拟机状态与网卡，避免使用过期的列表数据。
    const detail = await HyperVService.GetVM(watchName.value);
    if (!detail || detail.state !== "Running") {
      throw new Error("虚拟机当前不在运行状态，请先启动并登录系统");
    }
    const network = (detail.networks ?? []).find((item) => item.switchName)?.switchName;
    await HyperVService.CheckVMConsole(watchName.value, network);
    activeNetwork.value = network;

    // 自动画质必须在 stageSize() 之前定下来：高分屏的设备像素倍率
    // 会依赖最终档位。
    if (quality.value === "auto") {
      statusText.value = "正在检测网络质量…";
      effectiveQuality.value = recommendQuality(await measureQualityLatency());
    } else {
      effectiveQuality.value = quality.value;
    }

    const size = stageSize();
    const handle = await connectRdp({
      vmName: watchName.value,
      destination: `${watchName.value}:3389`,
      username: username.value.trim(),
      password: pwd,
      domain: domain.value.trim() || undefined,
      network,
      width: size.width,
      height: size.height,
      quality: effectiveQuality.value,
      audio: audioEnabled.value,
      desktopScale: size.scale,
      canvas: canvas.value,
      shouldSyncClipboard: () => clipboardSync.value,
      onStatus: (text) => {
        statusText.value = text;
      },
      onClipboardText: (text) => {
        onRemoteClipboard(text);
      },
      onAudio: (audioMessage) => {
        audioPlayer.handle(audioMessage);
      },
    });
    session = handle;
    connected.value = true;
    autoConnecting.value = false;
    connectError.value = "";
    statusText.value = "已连接";
    audioNegotiated = audioEnabled.value;
    // 如果服务器协商出来的尺寸就是请求值，首帧后的 ResizeObserver /
    // 补发 resize 都不需要再发一次，避免连接完成时屏幕闪一下。
    lastResizeKey =
      handle.desktopWidth === size.width && handle.desktopHeight === size.height
        ? `${size.width}x${size.height}@${size.scale}`
        : "";
    // 记住本次实际使用的密码，供“重新连接”和切换画质时复用。
    lastPassword.value = pwd;
    emit("connected", watchName.value);
    startFrameWatcher();
    startClipboardSync();
    startLatencyPolling();
    applyAudioSettings();
    // 连接期间窗口可能已经最小化或页面在后台：先暂停画面更新，
    // 恢复时由 displayUpdates(true) 触发整屏重绘。
    displayUpdatesPaused = false;
    syncDisplayUpdates();

    // 先启动 RDP 渲染循环，再异步保存凭据；凭据保存慢或失败不能影响桌面。
    handle.session
      .run()
      .then(() => {
        if (session === handle) statusText.value = "会话已结束";
      })
      .catch((err: unknown) => {
        if (session !== handle) return;
        statusText.value = "会话异常结束";
        connectError.value = describeRdpError(err);
      })
      .finally(() => {
        if (session !== handle) return;
        if (firstFrame.value) captureThumbnail();
        connected.value = false;
        session = null;
        audioNegotiated = false;
        lastResizeKey = "";
        unbindInput?.();
        unbindInput = null;
        stopClipboardSync();
        stopLatencyPolling();
        stopFrameWatcher();
        firstFrame.value = false;
        displayUpdatesPaused = false;
        showCredentialForm.value = false;
        // 异常结束保留 connectError，让界面显示“连接失败”；
        // 正常结束或用户主动断开则显示“远程桌面已断开”。
        sessionEnded.value = !connectError.value;
      });

    // 连接成功后保存账号；密码可能留空（表示沿用已保存的密码，
    // 只更新用户名或域），服务端会保留原密码。
    if (remember.value) {
      const usernameToSave = username.value.trim();
      const domainToSave = domain.value.trim();
      const passwordToSave = password.value;
      void (async () => {
        try {
          const view = await saveVMCredential(watchName.value, {
            username: usernameToSave,
            domain: domainToSave,
            password: passwordToSave,
          });
          hasSavedPassword.value = view.hasPassword;
          if (passwordToSave) savedPassword.value = passwordToSave;
        } catch (err) {
          message.warning(`账号已用于本次连接，但保存失败：${errorMessage(err)}`);
        }
      })();
    }
    password.value = "";
  } catch (err) {
    connectError.value = describeRdpError(err);
    statusText.value = "连接失败";
    unbindInput?.();
    unbindInput = null;
    autoConnecting.value = false;
  } finally {
    connecting.value = false;
    void nextTick(() => focusCanvas());
  }
}

function describeRdpError(err: unknown): string {
  const text = errorMessage(err);
  // wasm-bindgen 的 IronError 直接 JSON.stringify 会得到 {"__wbg_ptr":...}，
  // 这种对象要交给 describeIronError 读取 kind()/backtrace()。
  if (/__wbg_ptr|\[object Object\]/i.test(text)) {
    return describeIronError(err);
  }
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

function applyAudioSettings() {
  audioPlayer.setVolume(audioVolume.value / 100);
  // 默认关闭：只有用户主动打开时才创建 AudioContext 并播放远端声音。
  audioPlayer.setEnabled(connected.value && audioEnabled.value);
  try {
    localStorage.setItem(AUDIO_ENABLED_KEY, audioEnabled.value ? "1" : "0");
    localStorage.setItem(AUDIO_VOLUME_KEY, String(audioVolume.value));
  } catch {
    // 隐私模式下 localStorage 可能不可用。
  }
}

function applyQuality(value: string | number | boolean) {
  const mode: QualityMode =
    value === "smooth" || value === "high" || value === "ultra" || value === "auto"
      ? value
      : "auto";
  if (quality.value === mode) return;
  quality.value = mode;
  try {
    localStorage.setItem(QUALITY_KEY, mode);
  } catch {
    // 忽略隐私模式下的存储失败。
  }
  // 色深和性能标志在 RDP 握手时协商，切换后必须重连才能生效。
  if (connected.value) {
    message.info("画质已切换，正在按新档位重新连接…");
    void reconnect();
  }
}

// 声音开关变化时，只有当前会话的音频通道状态不一致才重连：
// 关闭状态连上的会话不会注册 audio_playback，虚拟机不会发送声音数据；
// 打开声音后重连一次，才会真正建立 RDPSND 通道。
watch(audioEnabled, (enabled) => {
  applyAudioSettings();
  if (!connected.value) return;
  if (enabled === audioNegotiated) return;
  message.info(
    enabled ? "正在重新连接以启用远程声音…" : "正在重新连接以停止传输远程声音…"
  );
  void reconnect();
});

// ---------- 最小化/后台时暂停画面 ----------
// RDP 的 Suppress Output PDU 可以让服务器停止发送画面；窗口最小化或
// 页面切到后台时暂停，能明显降低 CPU 和带宽占用，恢复时自动整屏重绘。
let displayUpdatesPaused = false;

function syncDisplayUpdates() {
  if (!session) return;
  const shouldPause = minimized.value || pageHidden.value;
  if (displayUpdatesPaused === shouldPause) return;
  displayUpdatesPaused = shouldPause;
  session.setDisplayUpdates(!shouldPause);
  if (!shouldPause) {
    // 恢复画面时顺手刷新一次延迟和剪贴板，不用等下一个轮询周期。
    void pollLatency();
    void syncLocalClipboard(true);
  }
  // 在后台停留超过首帧检测的超时时间时，检测器已经停了；
  // 恢复画面时重新启动，确保整屏重绘后能正确结束“等待画面”状态。
  if (!shouldPause && !firstFrame.value) {
    startFrameWatcher();
  }
}

function onVisibilityChange() {
  pageHidden.value = document.visibilityState === "hidden";
  syncDisplayUpdates();
}

watch([minimized, pageHidden], () => {
  syncDisplayUpdates();
});

function disconnect() {
  audioPlayer.reset();
  const handle = session;
  session = null;
  connected.value = false;
  rdpPasteState.forwardNextPaste = false;
  cancelPasteFallback();
  cancelAutoPaste();
  if (handle) {
    handle.releaseInputs();
    handle.close();
  }
  unbindInput?.();
  unbindInput = null;
  showComboPanel.value = false;
  winComboArmed.value = false;
  audioNegotiated = false;
  lastResizeKey = "";
  stopClipboardSync();
  stopLatencyPolling();
  statusText.value = "已断开";
  sessionEnded.value = true;
  firstFrame.value = false;
  waitingTooLong.value = false;
  showCredentialForm.value = false;
  displayUpdatesPaused = false;
  stopFrameWatcher();
}

async function reconnect() {
  disconnect();
  await connect();
}

/** 高分屏下按设备像素渲染的缩放百分比。高清最高 150%，超清最高 200%。 */
function renderScale(): number {
  if (effectiveQuality.value === "smooth") return 100;
  const dpr = window.devicePixelRatio || 1;
  const cap = effectiveQuality.value === "ultra" ? 200 : 150;
  return Math.max(100, Math.min(cap, Math.round(dpr * 100)));
}

function stageSize(): { width: number; height: number; scale: number } {
  const box = stageWrap.value?.getBoundingClientRect();
  const cssWidth = Math.max(800, Math.round(box?.width || window.innerWidth * 0.7));
  const cssHeight = Math.max(600, Math.round(box?.height || window.innerHeight * 0.65));
  // width/height 是设备像素：配合 desktopScaleFactor，高分屏下画布按 1:1
  // 映射到物理像素，文字更锐利；100% 屏幕上结果与原来一致。
  const scale = renderScale();
  return {
    width: Math.round((cssWidth * scale) / 100),
    height: Math.round((cssHeight * scale) / 100),
    scale,
  };
}

function resizeRemote() {
  if (!session || minimized.value || !firstFrame.value) return;
  if (resizeTimer) clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => {
    if (!session || !firstFrame.value) return;
    const size = stageSize();
    const key = `${size.width}x${size.height}@${size.scale}`;
    // 尺寸和缩放都没变时不要重复请求远端切换分辨率。最小化恢复、
    // 返回窗口、ResizeObserver 抖动都可能以相同尺寸触发这里，重发会让屏幕闪。
    if (key === lastResizeKey) return;
    lastResizeKey = key;
    // 只让 WASM 客户端处理分辨率变化；不要再手动改 canvas.width/height，
    // 那样会清空画布，静态桌面会变成一片黑屏。
    session.resize(size.width, size.height, size.scale);
  }, 260);
}

function onFullscreenChange() {
  isFullscreen.value = document.fullscreenElement === rootEl.value;
  if (isFullscreen.value) {
    maximized.value = false;
  } else if (minimized.value) {
    // 从全屏退出时如果窗口已最小化，不再做一次无意义的远端分辨率调整。
    return;
  }
  // 全屏切换后布局需要一帧才稳定，分两次校正远端分辨率。
  setTimeout(resizeRemote, 60);
  setTimeout(resizeRemote, 420);
}

async function toggleFullscreen() {
  const element = rootEl.value;
  if (!element) return;
  try {
    if (document.fullscreenElement === element) {
      await document.exitFullscreen();
    } else {
      if (minimized.value) emit("restore");
      await element.requestFullscreen();
    }
  } catch (err) {
    message.warning(errorMessage(err));
  }
}

function toggleMaximize() {
  maximized.value = !maximized.value;
  // 按虚拟机记住最大化偏好，下次再打开/连接这台虚拟机时默认最大化。
  persistMaximized(watchName.value, maximized.value);
  if (maximized.value && minimized.value) emit("restore");
  // 最大化/还原后按窗口实际尺寸调整远端分辨率；窗口布局需要一帧稳定。
  void nextTick(resizeRemote);
  setTimeout(resizeRemote, 300);
}

function toggleMinimize() {
  if (minimized.value) {
    emit("restore");
  } else {
    // 最小化前保存一次当前画面，之后暂停截图。
    if (connected.value && firstFrame.value) captureThumbnail();
    emit("minimize");
  }
}

// ---------- 剪贴板同步 ----------
function startClipboardSync() {
  stopClipboardSync();
  if (!clipboardSync.value || !connected.value) return;
  // 先推一次当前剪贴板，之后轮询本机变化。1.5 秒足够及时，
  // 也能减少读取系统剪贴板对渲染线程的打扰。
  void syncLocalClipboard(true);
  clipboardTimer = setInterval(() => {
    void syncLocalClipboard(false);
  }, 1500);
}

function stopClipboardSync() {
  if (clipboardTimer) {
    clearInterval(clipboardTimer);
    clipboardTimer = undefined;
  }
}

async function syncLocalClipboard(force: boolean) {
  if (!clipboardSync.value || !session || !connected.value) return;
  // 窗口最小化或页面在后台时不需要同步剪贴板。
  if (minimized.value || pageHidden.value) return;
  if (!force && !document.hasFocus()) return;
  const text = await readText();
  if (!text) return;
  if (text === lastLocalText || text === lastRemoteText) return;
  lastLocalText = text;
  // 本机文本已同步到虚拟机剪贴板，文件列表已被覆盖。
  rdpPasteState.forwardNextPaste = false;
  await sendClipboardText(session, text);
}

function onRemoteClipboard(text: string) {
  if (!text || !clipboardSync.value) return;
  if (text === lastLocalText || text === lastRemoteText) return;
  lastRemoteText = text;
  void copyText(text);
}

// ---------- 延迟测量 ----------
// 通过管理服务对虚拟机 3389 做一次 TCP 连接测量，再加上浏览器到管理
// 服务的这一圈耗时，近似得到"这台远程桌面现在有多卡"。
// 5 秒采样一次，并在重新进入窗口时立即补测一次；每次测量都会对 3389
// 建一条短连接，频率不宜再高。
const LATENCY_POLL_MS = 5000;
const MANAGEMENT_RTT_TTL_MS = 30000;

function startLatencyPolling() {
  stopLatencyPolling();
  void pollLatency();
  latencyTimer = setInterval(() => {
    void pollLatency();
  }, LATENCY_POLL_MS);
}

function stopLatencyPolling() {
  if (latencyTimer) {
    clearInterval(latencyTimer);
    latencyTimer = undefined;
  }
  latency.value = null;
}

async function pollLatency() {
  if (!connected.value || minimized.value || pageHidden.value) return;
  const [vmResult] = await Promise.allSettled([
    getVMLatency(watchName.value, activeNetwork.value),
    refreshManagementRTT(),
  ]);
  const vmMs =
    vmResult.status === "fulfilled" && Number.isFinite(vmResult.value.milliseconds)
      ? vmResult.value.milliseconds
      : 0;
  latency.value = managementRTT > 0 ? Math.max(1, Math.round(managementRTT + vmMs)) : null;
}

// 点击/返回窗口时立即补测，但 2 秒内只触发一次，避免连续点击把 3389 打满。
let lastInteractiveLatencyPollAt = 0;
function pollLatencyFromInteraction() {
  const now = Date.now();
  if (now - lastInteractiveLatencyPollAt < 2000) return;
  lastInteractiveLatencyPollAt = now;
  void pollLatency();
}

function onWindowFocus() {
  if (connected.value) pollLatencyFromInteraction();
}

/** 按连接前的实测延迟推荐画质。60ms 内超清，150ms 内高清，再高用流畅。 */
function recommendQuality(latencyMs: number | null): RdpQuality {
  if (latencyMs === null || !Number.isFinite(latencyMs)) return "high";
  if (latencyMs <= 60) return "ultra";
  if (latencyMs <= 150) return "high";
  return "smooth";
}

/**
 * 连接前测一次浏览器→管理服务→虚拟机 3389 的近似延迟。
 * 失败时返回 null，由 recommendQuality 退回高清。
 */
async function measureQualityLatency(): Promise<number | null> {
  const [vmResult] = await Promise.allSettled([
    getVMLatency(watchName.value, activeNetwork.value),
    refreshManagementRTT(),
  ]);
  const vmMs =
    vmResult.status === "fulfilled" && Number.isFinite(vmResult.value.milliseconds)
      ? vmResult.value.milliseconds
      : 0;
  const total = managementRTT > 0 ? Math.max(1, Math.round(managementRTT + vmMs)) : vmMs;
  if (total > 0) {
    latency.value = total;
    return total;
  }
  return null;
}

// ---------- 首帧检测 ----------
// 协议连接成功不代表画面已经出来：如果画布还是全黑，继续显示“正在接收画面”，
// 超过几秒仍然没有内容就给出重新连接入口，而不是让用户对着一块黑屏。
function startFrameWatcher() {
  stopFrameWatcher();
  firstFrame.value = false;
  waitingTooLong.value = false;
  const startedAt = Date.now();
  frameTimer = setInterval(() => {
    if (!connected.value) {
      stopFrameWatcher();
      return;
    }
    if (canvasHasPixels()) {
      firstFrame.value = true;
      captureThumbnail();
      stopFrameWatcher();
      // 连接时窗口可能已经是最大化/全屏，或者 RDP 服务端先协商了默认小分辨率。
      // 首帧到达后再按当前可见区域同步一次，避免必须“还原 → 再最大化”才生效。
      setTimeout(resizeRemote, 350);
      setTimeout(resizeRemote, 1000);
      return;
    }
    if (Date.now() - startedAt > 4000) {
      waitingTooLong.value = true;
    }
    if (Date.now() - startedAt > 15000) {
      stopFrameWatcher();
    }
  }, 350);
}

function stopFrameWatcher() {
  if (frameTimer) {
    clearInterval(frameTimer);
    frameTimer = undefined;
  }
}

/**
 * 把当前远程桌面画面裁成正方形并保存为最后一帧缩略图。
 * 只画到 256×256 的离屏画布，JPEG 压缩后通常只有十几 KB。
 */
function captureThumbnail() {
  const element = canvas.value;
  if (!element || element.width <= 0 || element.height <= 0) return;
  try {
    if (!thumbnailCanvas) {
      thumbnailCanvas = document.createElement("canvas");
      thumbnailCanvas.width = 256;
      thumbnailCanvas.height = 256;
    }
    const context = thumbnailCanvas.getContext("2d");
    if (!context) return;
    const side = Math.min(element.width, element.height);
    const sx = (element.width - side) / 2;
    const sy = (element.height - side) / 2;
    context.clearRect(0, 0, 256, 256);
    context.drawImage(element, sx, sy, side, side, 0, 0, 256, 256);
    const data = thumbnailCanvas.toDataURL("image/jpeg", 0.72);
    if (data && data.length > 64) {
      sessionStore.setThumbnail(watchName.value, data);
    }
  } catch {
    // 画布无法导出时忽略；远程桌面本身不受影响。
  }
}

function canvasHasPixels(): boolean {
  const element = canvas.value;
  if (!element || element.width <= 0 || element.height <= 0) return false;
  try {
    // 不直接读原画布的 context：WASM 可能使用 2D、bitmaprenderer 或 WebGL。
    // 缩放画到一张 32×32 的临时画布上再读像素，任何上下文类型都能检测。
    if (!frameSampleCanvas) {
      frameSampleCanvas = document.createElement("canvas");
      frameSampleCanvas.width = 32;
      frameSampleCanvas.height = 32;
    }
    const context = frameSampleCanvas.getContext("2d", { willReadFrequently: true });
    if (!context) return true;
    context.clearRect(0, 0, 32, 32);
    context.drawImage(element, 0, 0, 32, 32);
    const data = context.getImageData(0, 0, 32, 32).data;
    for (let i = 0; i < data.length; i += 4) {
      if (data[i + 3] !== 0 && (data[i] !== 0 || data[i + 1] !== 0 || data[i + 2] !== 0)) {
        return true;
      }
    }
  } catch {
    // 无法读取时不要卡住用户，按已出画面处理。
    return true;
  }
  return false;
}

let managementRTT = 0;
let managementRTTAt = 0;

async function refreshManagementRTT(): Promise<void> {
  // 到管理服务的往返时间变化不大，30 秒刷新一次即可，避免每次测延迟
  // 都额外打一条 HTTP 请求。
  if (managementRTTAt > 0 && Date.now() - managementRTTAt < MANAGEMENT_RTT_TTL_MS) {
    return;
  }
  await pingManagementServer();
}

async function pingManagementServer(): Promise<void> {
  const started = performance.now();
  try {
    await fetch("/api/v1/health", { cache: "no-store", credentials: "same-origin" });
    managementRTT = Math.max(0, performance.now() - started);
  } catch {
    managementRTT = 0;
  }
  managementRTTAt = Date.now();
}

// ---------- 文件传输 ----------
function schedulePasteFallback() {
  if (pasteFallbackTimer) clearTimeout(pasteFallbackTimer);
  const target = session;
  if (!target) return;
  // 浏览器会先触发 paste 事件：本机有内容时由 onPaste 处理并取消这里；
  // 如果本机剪贴板为空（比如在虚拟机里复制后再粘贴），160ms 后把 Ctrl+V
  // 补发给虚拟机，让虚拟机使用它自己的剪贴板。
  pasteFallbackTimer = window.setTimeout(() => {
    pasteFallbackTimer = undefined;
    if (session === target) sendPasteShortcut(target);
  }, 160);
}

function cancelPasteFallback() {
  if (pasteFallbackTimer) {
    clearTimeout(pasteFallbackTimer);
    pasteFallbackTimer = undefined;
  }
}

function cancelAutoPaste() {
  if (autoPasteTimer) {
    clearTimeout(autoPasteTimer);
    autoPasteTimer = undefined;
  }
}

function uploadFiles(files: File[], fromLocalPaste = false) {
  if (!files.length) return;
  if (!session) {
    message.warning("请先连接虚拟机桌面，再拖入文件");
    return;
  }
  try {
    const target = session;
    const count = target.sendFiles(files);
    // 文件已经通过 CLIPRDR 放进虚拟机剪贴板；下一次 Ctrl+V 必须交给虚拟机，
    // 否则快捷键会被本机剪贴板逻辑吞掉，只能右键粘贴。
    rdpPasteState.forwardNextPaste = true;
    message.success(
      `已发送 ${count} 个文件到虚拟机，正在粘贴到当前窗口；如果焦点不在目标文件夹，请在虚拟机里按 Ctrl+V。`,
      { duration: 6000 }
    );
    // 文件列表走 CLIPRDR，需要一点时间让虚拟机更新剪贴板；随后自动补发
    // Ctrl+V，让“拖进去松手”直接粘贴到虚拟机当前焦点。用户手动按 Ctrl+V
    // 会取消这次自动粘贴，避免粘贴两次。
    cancelAutoPaste();
    autoPasteTimer = window.setTimeout(() => {
      autoPasteTimer = undefined;
      rdpPasteState.forwardNextPaste = false;
      if (session === target) sendPasteShortcut(target);
    }, fromLocalPaste ? 150 : 350);
  } catch (err) {
    message.error(`文件传输失败：${errorMessage(err)}`);
  }
}

function preferredDropEffect(event: DragEvent): "copy" | "move" | "link" {
  const allowed = event.dataTransfer?.effectAllowed ?? "all";
  // 拖拽源只允许 move/link 时，坚持用 copy 会被浏览器显示成禁止光标。
  if (allowed === "move") return "move";
  if (allowed === "link") return "link";
  return "copy";
}

function dragHasFiles(event: DragEvent): boolean {
  // 拖拽过程中 dataTransfer.files 可能为空，但 types 里会包含 Files。
  const types = event.dataTransfer?.types;
  if (!types) return false;
  return Array.from(types).includes("Files");
}

// 用捕获阶段的全局监听接管拖拽：即使指针落在画布、遮罩或某个阻止冒泡的
// 子元素上，也能正确显示复制光标并接收 drop。
function onGlobalDragEnter(event: DragEvent) {
  if (!session || !rootEl.value) return;
  const target = event.target as Node | null;
  if (!target || !rootEl.value.contains(target) || !dragHasFiles(event)) return;
  event.preventDefault();
  if (event.dataTransfer) {
    event.dataTransfer.dropEffect = preferredDropEffect(event);
  }
  dragOver.value = true;
}

function onGlobalDragOver(event: DragEvent) {
  if (!session || !rootEl.value) return;
  const target = event.target as Node | null;
  if (!target || !rootEl.value.contains(target) || !dragHasFiles(event)) return;
  event.preventDefault();
  event.stopPropagation();
  if (event.dataTransfer) {
    event.dataTransfer.dropEffect = preferredDropEffect(event);
  }
  dragOver.value = true;
}

function onGlobalDragLeave(event: DragEvent) {
  const target = event.target as Node | null;
  if (rootEl.value && target && rootEl.value.contains(target)) {
    const related = event.relatedTarget as Node | null;
    if (!related || !rootEl.value.contains(related)) {
      dragOver.value = false;
    }
  }
}

function onGlobalDrop(event: DragEvent) {
  if (!session || !rootEl.value) return;
  const target = event.target as Node | null;
  if (!target || !rootEl.value.contains(target)) return;
  const files = Array.from(event.dataTransfer?.files ?? []);
  if (!files.length) return;
  event.preventDefault();
  event.stopPropagation();
  dragOver.value = false;
  uploadFiles(files);
}

function onGlobalDragEnd() {
  dragOver.value = false;
}

function onPaste(event: ClipboardEvent) {
  const files = Array.from(event.clipboardData?.files ?? []);
  if (files.length) {
    event.preventDefault();
    cancelPasteFallback();
    uploadFiles(files, true);
    return;
  }
  // 文字粘贴：显式把这次粘贴的内容送进虚拟机，再发送 Ctrl+V。
  // 这样即使浏览器不允许后台读取剪贴板（http 局域网地址），Ctrl+V 也能用。
  const text = event.clipboardData?.getData("text/plain") ?? "";
  if (!text || !session) return;
  event.preventDefault();
  cancelPasteFallback();
  // 本机文本即将覆盖虚拟机剪贴板，之后 Ctrl+V 不再走文件列表。
  rdpPasteState.forwardNextPaste = false;
  const target = session;
  void (async () => {
    await sendClipboardText(target, text);
    sendPasteShortcut(target);
  })();
}

function pickFiles() {
  fileInput.value?.click();
}

function onFilePicked(event: Event) {
  const input = event.target as HTMLInputElement;
  const files = Array.from(input.files ?? []);
  input.value = "";
  uploadFiles(files);
}

// ---------- 窗口拖动/缩放 ----------
function startDrag(event: PointerEvent) {
  if (maximized.value || isFullscreen.value) return;
  // 点在按钮上时不拖动。
  const target = event.target as HTMLElement;
  if (target.closest("button")) return;
  const startX = event.clientX;
  const startY = event.clientY;
  const originX = x.value;
  const originY = y.value;
  const move = (ev: PointerEvent) => {
    x.value = clamp(originX + ev.clientX - startX, -width.value + 120, window.innerWidth - 120);
    y.value = clamp(originY + ev.clientY - startY, 0, window.innerHeight - 44);
  };
  const up = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
}

function startResize(event: PointerEvent) {
  if (maximized.value || isFullscreen.value) return;
  event.preventDefault();
  const startX = event.clientX;
  const startY = event.clientY;
  const originWidth = width.value;
  const originHeight = height.value;
  const move = (ev: PointerEvent) => {
    width.value = clamp(originWidth + ev.clientX - startX, 720, window.innerWidth - x.value - 8);
    height.value = clamp(originHeight + ev.clientY - startY, 480, window.innerHeight - y.value - 8);
  };
  const up = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
}

function requestClose() {
  disconnect();
  emit("close");
}

async function forgetCredential() {
  try {
    await removeVMCredential(watchName.value);
    savedPassword.value = "";
    lastPassword.value = "";
    hasSavedPassword.value = false;
    password.value = "";
    message.success("已删除保存的账号密码");
  } catch (err) {
    message.error(errorMessage(err));
  }
}

function changeAccount() {
  autoConnecting.value = false;
  showCredentialForm.value = true;
  connectError.value = "";
  void nextTick(() => {
    // 让用户可以直接输入新密码。
    const input = rootEl.value?.querySelector<HTMLInputElement>("input[type=password]");
    input?.focus();
  });
}

// ---------- 键盘组合键 ----------
// 浏览器/Windows 会先截获 Win、Alt+Tab、Ctrl+Alt+Del 等系统快捷键，
// 页面收不到这些按键。这里由用户点选组合键，直接把完整按下/松开序列
// 通过 RDP 输入通道发送给虚拟机。
function focusCanvas() {
  if (!connected.value) return;
  canvas.value?.focus({ preventScroll: true });
}

function toggleComboPanel() {
  if (!connected.value) return;
  showComboPanel.value = !showComboPanel.value;
  if (showComboPanel.value) {
    session?.releaseInputs();
  } else {
    void nextTick(() => focusCanvas());
  }
}

function closeComboPanel() {
  showComboPanel.value = false;
  void nextTick(() => canvas.value?.focus());
}

function sendCombo(codes: number[]) {
  if (!session) return;
  sendKeyCombo(session, codes);
  closeComboPanel();
}

function armWinCombo() {
  showComboPanel.value = false;
  winComboArmed.value = true;
  session?.releaseInputs();
  void nextTick(() => canvas.value?.focus());
  message.info("请按下一个按键，将发送 Windows + 该键 到虚拟机；按 Esc 取消");
}

function onGlobalKeyDown(event: KeyboardEvent) {
  if (winComboArmed.value) {
    event.preventDefault();
    event.stopPropagation();
    if (event.code === "Escape") {
      winComboArmed.value = false;
      return;
    }
    const scancode = scancodeFor(event.code);
    if (scancode !== undefined) {
      sendKeyCombo(session, [0xe05b, scancode]);
    }
    winComboArmed.value = false;
    return;
  }
  // 全屏时窗口工具栏是隐藏的，用一个不容易和虚拟机冲突的快捷键打开组合键面板。
  if (event.ctrlKey && event.altKey && event.shiftKey && event.code === "KeyK") {
    const active = document.activeElement;
    if (!canvas.value?.matches(":focus") && !(active instanceof Node && rootEl.value?.contains(active))) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    toggleComboPanel();
    return;
  }
  if (showComboPanel.value && event.code === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    closeComboPanel();
  }
}

onMounted(() => {
  document.addEventListener("fullscreenchange", onFullscreenChange);
  document.addEventListener("visibilitychange", onVisibilityChange);
  window.addEventListener("focus", onWindowFocus);
  // 捕获阶段监听整个页面，但只处理落在远程桌面窗口内的文件拖拽。
  // 这样不会依赖某个子元素是否阻止冒泡，也能覆盖 WASM 画布。
  window.addEventListener("dragenter", onGlobalDragEnter, true);
  window.addEventListener("dragover", onGlobalDragOver, true);
  window.addEventListener("dragleave", onGlobalDragLeave, true);
  window.addEventListener("drop", onGlobalDrop, true);
  window.addEventListener("dragend", onGlobalDragEnd, true);
  window.addEventListener("keydown", onGlobalKeyDown, true);
  // 打开窗口就开始预下载 WASM 组件，避免点“连接”后才开始等组件加载；
  // 同一个页面里多个窗口会共用这次下载和编译结果。
  unsubscribeWasmProgress = onWasmProgress((ratio) => {
    wasmRatio.value = ratio;
  });
  void prepareWasm().catch(() => {
    // 预加载失败不在这里报错，用户点连接时会看到具体原因。
  });
  void loadSavedCredential();
  // 窗口最大化、全屏、浏览器缩放都会改变 stage 尺寸；连接成功后自动同步远端分辨率，
  // 不需要用户手动还原再最大化。
  if (typeof ResizeObserver !== "undefined" && stageWrap.value) {
    stageObserver = new ResizeObserver(() => {
      if (connected.value && firstFrame.value) resizeRemote();
    });
    stageObserver.observe(stageWrap.value);
  }
  // 每隔两分钟刷新一次最后一帧，供“远程桌面”列表显示正方形缩略图；
  // 最小化或页面在后台时不截图，避免无意义的画布读取和 JPEG 编码。
  thumbnailTimer = setInterval(() => {
    if (connected.value && firstFrame.value && !minimized.value && !pageHidden.value) {
      captureThumbnail();
    }
  }, 120000);
});

onBeforeUnmount(() => {
  stageObserver?.disconnect();
  stageObserver = undefined;
  audioPlayer.dispose();
  if (thumbnailTimer) {
    clearInterval(thumbnailTimer);
    thumbnailTimer = undefined;
  }
  if (connected.value && firstFrame.value) captureThumbnail();
  disconnect();
  cancelPasteFallback();
  cancelAutoPaste();
  window.removeEventListener("dragenter", onGlobalDragEnter, true);
  window.removeEventListener("dragover", onGlobalDragOver, true);
  window.removeEventListener("dragleave", onGlobalDragLeave, true);
  window.removeEventListener("drop", onGlobalDrop, true);
  window.removeEventListener("dragend", onGlobalDragEnd, true);
  window.removeEventListener("keydown", onGlobalKeyDown, true);
  unsubscribeWasmProgress?.();
  unsubscribeWasmProgress = null;
  if (resizeTimer) clearTimeout(resizeTimer);
  document.removeEventListener("fullscreenchange", onFullscreenChange);
  document.removeEventListener("visibilitychange", onVisibilityChange);
  window.removeEventListener("focus", onWindowFocus);
});
</script>

<template>
  <Teleport to="body">
    <div
      ref="rootEl"
      class="rdp-window"
      :class="{
        maximized,
        minimized,
        fullscreen: isFullscreen,
        'file-drag': dragOver,
      }"
      :style="
        maximized || isFullscreen
          ? { zIndex: props.zIndex }
          : {
              left: `${x}px`,
              top: `${y}px`,
              width: `${width}px`,
              height: `${height}px`,
              zIndex: props.zIndex,
            }
      "
      @pointerdown="focusWindow"
      @paste="onPaste"
    >
      <div class="window-header" @pointerdown="startDrag" @dblclick="toggleMaximize">
        <span class="window-state" :class="vm.state"></span>
        <span class="window-title">{{ vm.name }}</span>
        <span class="window-status">{{ statusText }}</span>
        <span class="latency header-latency" :class="latencyClass" title="远程桌面延迟（每 5 秒采样，回到窗口时立即刷新）">
          <i class="latency-dot"></i>
          {{ latency === null ? "--" : latency }} ms
        </span>
        <div class="window-actions">
          <button type="button" class="win-btn" title="全屏" @click.stop="toggleFullscreen">
            <n-icon :component="ExpandOutline" />
          </button>
          <button
            type="button"
            class="win-btn"
            :title="minimized ? '还原' : '最小化'"
            @click.stop="toggleMinimize"
          >
            <n-icon :component="RemoveOutline" />
          </button>
          <button
            type="button"
            class="win-btn"
            :title="maximized ? '还原窗口' : '最大化'"
            @click.stop="toggleMaximize"
          >
            <n-icon :component="maximized ? CopyOutline : SquareOutline" />
          </button>
          <button type="button" class="win-btn close" title="关闭" @click.stop="requestClose">
            <n-icon :component="CloseOutline" />
          </button>
        </div>
      </div>

      <div v-if="showComboPanel" class="combo-panel" @pointerdown.stop @click.stop>
        <div class="combo-title">发送组合键</div>
        <div class="combo-grid">
          <button type="button" @click="sendCombo([0xe05b])">Windows 键</button>
          <button type="button" @click="sendCombo([0xe05b, 0x13])">Win + R</button>
          <button type="button" @click="sendCombo([0xe05b, 0x12])">Win + E</button>
          <button type="button" @click="sendCombo([0xe05b, 0x20])">Win + D</button>
          <button type="button" @click="sendCombo([0xe05b, 0x17])">Win + I</button>
          <button type="button" @click="sendCombo([0xe05b, 0x2d])">Win + X</button>
          <button type="button" @click="sendCombo([0xe05b, 0x26])">Win + L</button>
          <button type="button" @click="sendCombo([0xe05b, 0x2f])">Win + V</button>
          <button type="button" @click="sendCombo([0xe05b, 0x2a, 0x1f])">Win + Shift + S</button>
          <button type="button" @click="sendCombo([0x1d, 0x38, 0xe053])">Ctrl + Alt + Del</button>
          <button type="button" @click="sendCombo([0x1d, 0x2a, 0x01])">Ctrl + Shift + Esc</button>
          <button type="button" @click="sendCombo([0x38, 0x0f])">Alt + Tab</button>
          <button type="button" @click="sendCombo([0x38, 0x3e])">Alt + F4</button>
        </div>
        <button type="button" class="combo-arm" @click="armWinCombo">
          下一个按键作为 Win 组合键…
        </button>
        <div class="combo-tip">
          Windows 键、Alt+Tab、Ctrl+Alt+Del 会被本机系统截获，请用这里发送。全屏时按
          Ctrl+Alt+Shift+K 打开。
        </div>
      </div>

      <div v-if="winComboArmed" class="combo-armed-hint">
        请按下一个键发送 Windows 组合键（Esc 取消）
      </div>

      <div v-if="!isFullscreen" v-show="!minimized" class="window-toolbar">
          <div class="toolbar-left">
            <span class="toolbar-label">剪贴板同步</span>
            <n-switch v-model:value="clipboardSync" size="small" />
            <span
              v-if="!clipboardReadable"
              class="toolbar-hint"
              title="当前地址不是 HTTPS 或 localhost，浏览器禁止网页读取系统剪贴板"
            >
              需要 HTTPS/localhost
            </span>
          </div>
          <div class="toolbar-right">
            <n-popover trigger="click" placement="bottom-end">
              <template #trigger>
                <n-button
                  size="tiny"
                  quaternary
                  :title="qualityTitle"
                >
                  <template #icon>
                    <n-icon :component="SpeedometerOutline" />
                  </template>
                  画质
                </n-button>
              </template>
              <div class="quality-panel">
                <div class="quality-title">画质</div>
                <n-radio-group
                  :value="quality"
                  size="small"
                  :disabled="connecting || autoConnecting"
                  @update:value="applyQuality"
                >
                  <n-radio value="auto">
                    <div class="quality-text">
                      <span class="quality-name">自动（推荐）</span>
                      <span class="quality-hint">
                        连接时检测：≤60ms 超清，≤150ms 高清，否则流畅
                      </span>
                    </div>
                  </n-radio>
                  <n-radio value="smooth">
                    <div class="quality-text">
                      <span class="quality-name">流畅</span>
                      <span class="quality-hint">16 位色并关闭壁纸和动画，适合弱网</span>
                    </div>
                  </n-radio>
                  <n-radio value="high">
                    <div class="quality-text">
                      <span class="quality-name">高清</span>
                      <span class="quality-hint">32 位色、字体平滑，高分屏最高 150% 渲染</span>
                    </div>
                  </n-radio>
                  <n-radio value="ultra">
                    <div class="quality-text">
                      <span class="quality-name">超清</span>
                      <span class="quality-hint">32 位色、完整效果，高分屏最高 200% 渲染</span>
                    </div>
                  </n-radio>
                </n-radio-group>
                <div class="audio-hint">切换后会自动重新连接。</div>
              </div>
            </n-popover>
            <n-popover trigger="click" placement="bottom-end">
              <template #trigger>
                <n-button
                  size="tiny"
                  quaternary
                  :title="audioEnabled ? '远程声音已打开' : '远程声音已关闭（默认）'"
                >
                  <template #icon>
                    <n-icon :component="audioEnabled ? VolumeHighOutline : VolumeMuteOutline" />
                  </template>
                </n-button>
              </template>
              <div class="audio-panel">
                <div class="audio-row">
                  <span>远程声音</span>
                  <n-switch
                    v-model:value="audioEnabled"
                    size="small"
                    :disabled="connecting || autoConnecting"
                  />
                </div>
                <div class="audio-row">
                  <span>音量</span>
                  <n-slider
                    v-model:value="audioVolume"
                    :min="0"
                    :max="100"
                    style="width: 120px"
                    @update:value="applyAudioSettings"
                  />
                </div>
                <div class="audio-hint">
                  默认关闭；关闭时不建立音频通道、不传输声音数据。切换会短暂重连。
                </div>
              </div>
            </n-popover>
            <n-button
              size="tiny"
              :disabled="!connected"
              title="Windows 键、Alt+Tab、Ctrl+Alt+Del 等系统快捷键请从这里发送；全屏时按 Ctrl+Alt+Shift+K"
              @click="toggleComboPanel"
            >
              组合键
            </n-button>
            <n-button
              size="tiny"
              :disabled="!connected"
              title="拖拽显示禁止图标时，用这里选择文件发送到虚拟机"
              @click="pickFiles"
            >
              <template #icon><SendOutline /></template>
              发送文件
            </n-button>
            <n-button v-if="connected" size="tiny" @click="disconnect">
              <template #icon><CloseOutline /></template>
              断开
            </n-button>
            <n-button v-else size="tiny" :loading="connecting" @click="connect">
              <template #icon><DesktopOutline /></template>
              重新连接
            </n-button>
          </div>
        </div>

        <div
          v-show="!minimized"
          ref="stageWrap"
          class="window-body"
        >
          <canvas ref="canvas" class="rdp-canvas" tabindex="0" @mouseenter="focusCanvas"></canvas>

          <div v-if="showCredentialOverlay" class="connect-overlay">
            <div class="connect-card">
              <div class="connect-title">
                <n-icon :component="DesktopOutline" />
                连接 {{ vm.name }}
              </div>
              <div v-if="autoConnecting" class="auto-login">
                <n-spin size="small" />
                <span>正在使用已保存的账号自动登录…</span>
              </div>
              <template v-else>
                <div class="connect-field">
                  <span>用户名</span>
                  <n-input
                    v-model:value="username"
                    size="small"
                    placeholder="虚拟机里的 Windows 账号"
                    :disabled="connecting"
                    @keyup.enter="connect"
                  />
                </div>
                <div class="connect-field">
                  <span>密码</span>
                  <n-input
                    v-model:value="password"
                    type="password"
                    show-password-on="click"
                    size="small"
                    :placeholder="hasSavedPassword ? '已保存，留空继续使用' : '账号密码'"
                    :disabled="connecting"
                    @keyup.enter="connect"
                  />
                </div>
                <div class="connect-field">
                  <span>域（可选）</span>
                  <n-input
                    v-model:value="domain"
                    size="small"
                    placeholder="本地账号留空"
                    :disabled="connecting"
                    @keyup.enter="connect"
                  />
                </div>
                <div class="remember-row">
                  <n-switch v-model:value="remember" size="small" />
                  <span>记住这台虚拟机的账号密码，下次自动登录</span>
                </div>
                <div v-if="hasSavedPassword" class="saved-row">
                  <span>已保存账号密码</span>
                  <n-button text type="primary" size="tiny" @click="forgetCredential">
                    删除
                  </n-button>
                </div>
                <n-alert
                  v-if="connectError"
                  type="error"
                  :show-icon="true"
                  style="margin-top: 10px"
                >
                  {{ connectError }}
                </n-alert>
                <div v-if="wasmRatio > 0 && wasmRatio < 1" class="connect-progress">
                  <n-progress
                    type="line"
                    :percentage="100"
                    :height="6"
                    :show-indicator="false"
                    status="info"
                    processing
                    style="width: 100%"
                  />
                  <span>正在加载远程桌面组件…（首次约 4MB，之后会使用浏览器缓存）</span>
                </div>
                <div class="connect-actions">
                  <n-button type="primary" size="small" :loading="connecting" @click="connect">
                    {{ connecting ? "正在连接…" : "连接桌面" }}
                  </n-button>
                  <n-button
                    v-if="hasSavedPassword && autoConnecting === false"
                    size="small"
                    quaternary
                    @click="changeAccount"
                  >
                    更换账号
                  </n-button>
                </div>
                <div class="connect-hint">
                  支持键盘、鼠标、滚轮；可直接拖入或粘贴文件，然后在虚拟机里 Ctrl+V 粘贴保存。
                </div>
              </template>
            </div>
          </div>

          <div v-if="showStateOverlay" class="state-overlay">
            <div class="state-card">
              <n-spin v-if="showStateSpinner" size="small" />
              <div class="state-title">{{ stateTitle }}</div>
              <n-progress
                v-if="wasmRatio > 0 && wasmRatio < 1"
                type="line"
                :percentage="100"
                :height="6"
                :show-indicator="false"
                status="info"
                processing
                style="width: 100%"
              />
              <div v-if="wasmRatio > 0 && wasmRatio < 1" class="state-progress">
                正在加载远程桌面组件…（首次约 4MB，之后会使用浏览器缓存）
              </div>
              <div v-if="stateHint" class="state-hint">{{ stateHint }}</div>
              <div v-if="canReconnect" class="state-actions">
                <n-button type="primary" size="small" @click="reconnect">重新连接</n-button>
                <n-button v-if="connectError" size="small" quaternary @click="changeAccount">
                  修改账号
                </n-button>
                <n-button
                  v-if="connected || sessionEnded"
                  size="small"
                  quaternary
                  @click="disconnect"
                >
                  断开
                </n-button>
              </div>
            </div>
          </div>
        </div>

      <div v-if="!maximized && !isFullscreen" class="resize-handle" @pointerdown.stop="startResize"></div>
      <input
        ref="fileInput"
        type="file"
        multiple
        style="display: none"
        @change="onFilePicked"
      />
    </div>
  </Teleport>
</template>

<style scoped>
.rdp-window {
  position: fixed;
  display: flex;
  flex-direction: column;
  background: #0a0d12;
  border: 1px solid var(--border);
  border-radius: 10px;
  box-shadow: 0 18px 48px rgba(0, 0, 0, 0.45);
  overflow: hidden;
  min-width: 720px;
  min-height: 480px;
}

.rdp-window.maximized {
  left: 8px !important;
  top: 8px !important;
  width: calc(100vw - 16px) !important;
  height: calc(100vh - 16px) !important;
  border-radius: 8px;
}

.rdp-window.fullscreen {
  inset: 0 !important;
  width: 100vw !important;
  height: 100vh !important;
  border: none;
  border-radius: 0;
}

.rdp-window.minimized {
  /* 最小化后整个窗口隐藏，只保留右下角的会话悬浮点，避免挡住其他页面。 */
  display: none;
}

.window-header {
  height: 38px;
  flex: none;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 8px 0 12px;
  background: var(--panel);
  border-bottom: 1px solid var(--border);
  cursor: move;
  user-select: none;
}

.rdp-window.fullscreen .window-header {
  display: none;
}

.window-state {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #6b7280;
  flex: none;
}

.window-state.Running {
  background: var(--success, #49c78b);
}

.window-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-strong);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 40%;
}

.window-status {
  font-size: 11px;
  color: var(--muted);
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.window-actions {
  display: flex;
  align-items: center;
  gap: 2px;
}

.win-btn {
  width: 26px;
  height: 26px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--text-2);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  font-size: 14px;
}

.win-btn:hover {
  background: var(--panel-hover);
}

.win-btn.close:hover {
  background: #b42318;
  color: #fff;
}

.window-toolbar {
  height: 34px;
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 0 10px;
  background: var(--panel);
  border-bottom: 1px solid var(--border);
}

.combo-panel {
  position: absolute;
  top: 74px;
  right: 12px;
  z-index: 30;
  width: min(340px, calc(100% - 24px));
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--panel);
  box-shadow: 0 16px 36px rgba(0, 0, 0, 0.45);
}

.quality-panel {
  width: 268px;
  padding: 4px 2px;
}

.quality-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-strong);
  margin-bottom: 8px;
}

.quality-panel :deep(.n-radio) {
  display: flex;
  align-items: flex-start;
  margin: 6px 0;
}

.quality-panel :deep(.n-radio__label) {
  display: block;
  line-height: 1.45;
}

.quality-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.quality-name {
  font-size: 12px;
  color: var(--text-1);
}

.quality-hint {
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.5;
}

.audio-panel {
  width: 210px;
  padding: 4px 2px;
}

.audio-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
  font-size: 12px;
  color: var(--text-1);
}

.audio-hint {
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.6;
}

.rdp-window.fullscreen .combo-panel {
  top: 12px;
}

.combo-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-strong);
  margin-bottom: 8px;
}

.combo-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
}

.combo-grid button,
.combo-arm {
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface-inset);
  color: var(--text-1);
  font-size: 11.5px;
  cursor: pointer;
  text-align: left;
}

.combo-grid button:hover,
.combo-arm:hover {
  border-color: var(--primary);
  color: var(--primary);
}

.combo-arm {
  width: 100%;
  margin-top: 8px;
  text-align: center;
}

.combo-tip {
  margin-top: 8px;
  font-size: 10.5px;
  line-height: 1.6;
  color: var(--muted);
}

.combo-armed-hint {
  position: absolute;
  left: 50%;
  bottom: 18px;
  transform: translateX(-50%);
  z-index: 31;
  padding: 6px 12px;
  border-radius: 7px;
  background: rgba(10, 13, 18, 0.88);
  border: 1px solid var(--primary);
  color: var(--text-1);
  font-size: 11.5px;
  white-space: nowrap;
}

.toolbar-left,
.toolbar-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.toolbar-label {
  font-size: 11px;
  color: var(--muted);
}

.toolbar-hint {
  font-size: 10px;
  color: var(--warning, #e0a95e);
}

.latency {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--muted);
}

.latency-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #6b7280;
}

.latency-good {
  color: #49c78b;
}

.latency-good .latency-dot {
  background: #49c78b;
}

.latency-ok {
  color: #e0a95e;
}

.latency-ok .latency-dot {
  background: #e0a95e;
}

.latency-bad {
  color: #ef6464;
}

.latency-bad .latency-dot {
  background: #ef6464;
}

.header-latency {
  flex: none;
  margin-right: 8px;
  white-space: nowrap;
}

.window-body {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #000;
  overflow: auto;
}

.rdp-canvas {
  max-width: 100%;
  max-height: 100%;
  outline: none;
  background: #000;
  image-rendering: auto;
}

.rdp-window.fullscreen .rdp-canvas,
.rdp-window.maximized .rdp-canvas {
  max-width: 100%;
  max-height: 100%;
}

/* 全屏时让画面按比例填满屏幕；远端分辨率切换完成后是 1:1，
   切换过程中或服务器不支持动态分辨率时也不会留出大片黑边。 */
.rdp-window.fullscreen .rdp-canvas {
  width: 100%;
  height: 100%;
  max-width: none;
  max-height: none;
  object-fit: contain;
}

/* 拖入文件时显示“可复制”的拖放光标。WASM 会把远程桌面光标写成
   画布的内联样式，所以这里必须用 !important 覆盖。 */
.rdp-window.file-drag,
.rdp-window.file-drag .rdp-canvas {
  cursor: copy !important;
}

.rdp-window.file-drag {
  outline: 2px solid var(--primary, #4f8cff);
  outline-offset: -2px;
}

.connect-overlay {
  position: absolute;
  inset: 0;
  z-index: 4;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(5, 7, 10, 0.82);
  padding: 16px;
  overflow: auto;
}

.connect-card {
  width: min(380px, 100%);
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 16px 18px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.connect-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
}

.auto-login {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: var(--muted);
}

.connect-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.connect-field > span {
  font-size: 11px;
  color: var(--muted);
}

.remember-row,
.saved-row {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11px;
  color: var(--muted);
}

.saved-row {
  justify-content: space-between;
}

.connect-actions {
  display: flex;
  gap: 8px;
  margin-top: 2px;
}

.connect-hint {
  font-size: 11px;
  color: var(--muted);
  line-height: 1.6;
}

.connect-progress,
.state-progress {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 11px;
  color: var(--muted);
}

.state-overlay {
  position: absolute;
  inset: 0;
  z-index: 6;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(5, 7, 10, 0.88);
  padding: 16px;
}

.state-card {
  width: min(380px, 100%);
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 20px 18px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  text-align: center;
}

.state-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-strong);
}

.state-hint {
  font-size: 12px;
  line-height: 1.7;
  color: var(--muted);
}

.state-actions {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 4px;
}

.drop-overlay {
  /* 已改用窗口边框和拖放光标提示，不再显示全屏蒙版。 */
  display: none;
}

.resize-handle {
  position: absolute;
  right: 0;
  bottom: 0;
  width: 16px;
  height: 16px;
  cursor: nwse-resize;
  background: linear-gradient(135deg, transparent 50%, var(--border) 50%);
}
</style>
