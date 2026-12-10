// 浏览器内的 RDP 远程桌面：把 IronRDP 官方 WASM 客户端与我们的 WebSocket
// 中转端点接起来。
//
// 数据流：
//   浏览器(WASM) --WebSocket--> 本机管理服务 /api/v1/vms/{name}/console --> 虚拟机:3389
// WASM 客户端在浏览器里跑完整的 RDP 协议（含 CredSSP/NLA），
// 只有 TLS 之后的字节流通过 WebSocket 中转，因此不需要在虚拟机里装任何东西。

import { readText } from "./clipboard";

// 只在打开远程桌面时才动态加载约 4MB 的 WASM 客户端，避免主界面首屏被它拖慢。
type RdpApi = typeof import("../rdp-wasm");
type RdpSession = Awaited<
  ReturnType<InstanceType<RdpApi["Backend"]["SessionBuilder"]>["connect"]>
>;
type RdpDeviceEvent = Parameters<
  InstanceType<RdpApi["Backend"]["InputTransaction"]>["addEvent"]
>[0];
type RdpClipboardData = InstanceType<RdpApi["Backend"]["ClipboardData"]>;

let rdpApi: RdpApi | null = null;

function currentRdp(): RdpApi {
  if (!rdpApi) {
    throw new Error("远程桌面组件尚未加载");
  }
  return rdpApi;
}

/** 远程桌面音频回调收到的消息；由 IronRDP 以 JS 对象形式传入。 */
export interface RdpAudioMessage {
  type: "wave" | "volume" | "close";
  sampleRate?: number;
  channels?: number;
  data?: Uint8Array;
  left?: number;
  right?: number;
}

/**
 * 画质档位。
 * - high：32 位色 + 字体平滑 + 桌面合成，高分屏最高按 150% 设备像素渲染。
 * - ultra：同样的 32 位色和完整视觉效果，高分屏最高按 200% 渲染，最清晰但带宽最高。
 * - smooth：16 位色并关闭壁纸/动画等效果，优先保证弱网下的流畅度。
 */
export type RdpQuality = "high" | "ultra" | "smooth";

// MS-RDPBCGR 2.2.1.11.1.1.1 的 performanceFlags 位。
const PERF_DISABLE_WALLPAPER = 0x01;
const PERF_DISABLE_FULLWINDOWDRAG = 0x02;
const PERF_DISABLE_MENUANIMATIONS = 0x04;
const PERF_DISABLE_THEMING = 0x08;
const PERF_DISABLE_CURSOR_SHADOW = 0x20;
const PERF_ENABLE_FONT_SMOOTHING = 0x80;
const PERF_ENABLE_DESKTOP_COMPOSITION = 0x100;

/** 清晰优先：保留壁纸和窗口动画，启用字体平滑与桌面合成。 */
const QUALITY_PERFORMANCE_FLAGS =
  PERF_ENABLE_FONT_SMOOTHING | PERF_ENABLE_DESKTOP_COMPOSITION;
/** 流畅优先：关闭壁纸、拖动/菜单动画、主题和光标阴影，减少带宽与 CPU。 */
const SMOOTH_PERFORMANCE_FLAGS =
  PERF_DISABLE_WALLPAPER |
  PERF_DISABLE_FULLWINDOWDRAG |
  PERF_DISABLE_MENUANIMATIONS |
  PERF_DISABLE_THEMING |
  PERF_DISABLE_CURSOR_SHADOW;

/** 会话建立所需参数。 */
export interface RdpConnectOptions {
  vmName: string;
  /** 用于从 RDCleanPath 日志里辨认目标，可省略。 */
  destination?: string;
  username: string;
  password: string;
  domain?: string;
  /** 多网卡虚拟机可指定虚拟交换机，后端据此挑选 IP。 */
  network?: string;
  width: number;
  height: number;
  /** 画质档位，默认 high。 */
  quality?: RdpQuality;
  /**
   * 是否协商远程音频通道。默认 false：不建立 RDPSND 通道，
   * 虚拟机不会发送任何声音数据；需要声音时必须在连接前打开。
   */
  audio?: boolean;
  /**
   * 桌面缩放百分比（100–500）。高分屏下传入 125/150 时，
   * width/height 应使用设备像素尺寸，Windows 会按比例放大界面元素。
   */
  desktopScale?: number;
  canvas: HTMLCanvasElement;
  onClipboardText?: (text: string) => void;
  onCursor?: (cursor: string) => void;
  onStatus?: (text: string) => void;
  /** 是否允许把本机剪贴板同步到虚拟机；关闭时只接收远端内容。 */
  shouldSyncClipboard?: () => boolean;
  /** 远程剪贴板出现可下载文件时触发（目前用于提示，不自动下载）。 */
  onRemoteFiles?: (files: { name: string; fileSize: number }[]) => void;
  /** 远端音频 PCM / 音量 / 关闭通知。 */
  onAudio?: (message: RdpAudioMessage) => void;
}

export interface RdpFileDescriptor {
  name: string;
  size: number;
  lastModified: number;
}

export interface RdpSessionHandle {
  session: RdpSession;
  close(): void;
  releaseInputs(): void;
  resize(width: number, height: number, scaleFactor?: number): void;
  /** 暂停/恢复远端画面更新；窗口最小化或页面切到后台时用，恢复时会整屏重绘。 */
  setDisplayUpdates(allow: boolean): void;
  /** 通过 CLIPRDR 发起文件复制；虚拟机内按 Ctrl+V 即可粘贴到资源管理器。 */
  sendFiles(files: File[]): number;
}

let wasmReady: Promise<unknown> | null = null;
let wasmDownloadRatio = 0;
const wasmProgressListeners = new Set<(ratio: number) => void>();

/** 远程桌面 WASM 组件的加载进度（0–1）；加载完成或未开始时为对应值。 */
export function getWasmProgress(): number {
  return wasmDownloadRatio;
}

/** 订阅 WASM 下载进度，返回取消订阅函数。 */
export function onWasmProgress(callback: (ratio: number) => void): () => void {
  wasmProgressListeners.add(callback);
  callback(wasmDownloadRatio);
  return () => {
    wasmProgressListeners.delete(callback);
  };
}

function setWasmProgress(ratio: number): void {
  wasmDownloadRatio = Math.min(1, Math.max(0, ratio));
  for (const listener of wasmProgressListeners) {
    try {
      listener(wasmDownloadRatio);
    } catch {
      // 单个监听器异常不影响其它窗口。
    }
  }
}

/** 预加载并初始化远程桌面 WASM；重复调用会复用同一个 Promise。 */
export function prepareWasm(): Promise<unknown> {
  if (!wasmReady) {
    setWasmProgress(0.05);
    const ready = (async () => {
      const api = await import("../rdp-wasm");
      rdpApi = api;
      await api.init("warn");
      setWasmProgress(1);
    })().catch((err) => {
      wasmReady = null;
      rdpApi = null;
      setWasmProgress(0);
      throw err;
    });
    wasmReady = ready;
    return ready;
  }
  return wasmReady;
}

function ensureWasm() {
  return prepareWasm();
}

/** 构造与当前页面同源的 WebSocket 地址，Cookie 会随握手一起发送。 */
function consoleWebSocketURL(vmName: string, network?: string): string {
  const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
  const path = `/api/v1/vms/${encodeURIComponent(vmName)}/console`;
  const query = network ? `?network=${encodeURIComponent(network)}` : "";
  return `${scheme}//${window.location.host}${path}${query}`;
}

/**
 * 建立一条 RDP 会话。
 * 失败时抛出带可读原因的 Error，交给页面展示。
 */
export async function connectRdp(options: RdpConnectOptions): Promise<RdpSessionHandle> {
  const { canvas, onStatus } = options;
  onStatus?.("正在加载远程桌面组件…");
  await ensureWasm();

  onStatus?.("正在连接虚拟机…");
  const api = currentRdp();
  const builder = new api.Backend.SessionBuilder();
  // 新版 IronRDP 的 SessionBuilder.username/password 是空实现，凭据必须
  // 通过 credentials_callback 扩展传入；否则 CredSSP 会拿空账号去登录，
  // 即使密码正确也会报“远程登录认证失败”。
  builder.extension(
    api.credentialsCallback(() => ({
      username: options.username,
      password: options.password,
      domain: options.domain?.trim() || undefined,
    }))
  );
  // destination 只用于 RDCleanPath 日志与 PCB；真正的目标地址由服务端
  // 根据虚拟机当前 IPv4 解析，前端无法指定任意主机。
  builder.destination(options.destination ?? `${options.vmName}:3389`);
  builder.proxyAddress(consoleWebSocketURL(options.vmName, options.network));
  // RDCleanPath 的 proxy_auth 字段必填；服务端不校验其内容，
  // 只作为中转授权的占位符。
  builder.authToken("hvvm-console");
  builder.desktopSize(new api.Backend.DesktopSize(options.width, options.height));
  const quality: RdpQuality =
    options.quality === "smooth" ? "smooth" : options.quality === "ultra" ? "ultra" : "high";
  const desktopScale = Math.round(options.desktopScale ?? 100);
  if (quality !== "smooth" && desktopScale > 100) {
    // 高分屏：width/height 是设备像素，缩放比例告诉 Windows 按同样比例
    // 放大界面元素，这样文字和图标是原生分辨率，不会先放大再被浏览器糊掉。
    builder.extension(api.desktopScaleFactor(Math.min(500, desktopScale)));
  }
  // 默认的 16 位色会把渐变压成色带，也无法启用 ClearType 字体平滑；
  // 高清/超清使用 32 位色，流畅档用 16 位色省带宽。
  builder.extension(api.colorDepth(quality === "smooth" ? 16 : 32));
  // 高清/超清对齐 mstsc 的“局域网”体验：保留壁纸、窗口拖动和动画，
  // 同时启用字体平滑与桌面合成。流畅档关闭这些效果，节省带宽。
  builder.extension(
    api.performanceFlags(
      quality === "smooth" ? SMOOTH_PERFORMANCE_FLAGS : QUALITY_PERFORMANCE_FLAGS
    )
  );
  // 不要在 renderCanvas 之前改 canvas.width/height：WASM 渲染器初始化时会
  // 记录画布尺寸，之后再改会让它的绘制缓冲区与画布不同步，表现为整屏黑。
  // 画布尺寸在 connect() 之后按远端协商的 desktopSize 设置一次。
  builder.renderCanvas(canvas);
  // RDP 服务器普遍使用自签名证书；WASM 客户端通过 RDCleanPath 拿到证书链，
  // 这里不启用严格校验，与 VMConnect 的行为一致。
  builder.extension(api.enableCredssp(true));
  // 启用显示控制动态通道：进入/退出全屏、最大化时才能让虚拟机真正切换
  // 分辨率，否则 session.resize() 只是发个请求，远端桌面大小不会变。
  builder.extension(api.displayControl(true));
  // 光标由前端绘制，移动更跟手。
  builder.extension(api.enableServerPointer(true));
  // 有 WebCodecs H.264 解码时优先使用 AVC420，降低位图和 PNG 解码的 CPU 占用。
  builder.extension(api.gfxH264(true));
  // 只有明确要求声音时才协商 RDPSND。关闭时虚拟机根本不会发送音频数据，
  // 而不是收到后再在前端丢弃。
  if (options.audio && options.onAudio) {
    builder.extension(api.audioPlayback((message: unknown) => {
      options.onAudio?.(message as RdpAudioMessage);
    }));
  }

  builder.setCursorStyleCallbackContext(canvas);
  builder.setCursorStyleCallback((style: string) => {
    canvas.style.cursor = style || "default";
    options.onCursor?.(style || "default");
  });

  builder.remoteClipboardChangedCallback((data: RdpClipboardData) => {
    try {
      if (!data || data.isEmpty()) return;
      const text = data
        .items()
        .filter((item) => item.mimeType().startsWith("text/"))
        .map((item) => String(item.value()))
        .join("\n");
      if (text) options.onClipboardText?.(text);
    } catch {
      // 剪贴板是可选能力，失败不影响桌面。
    }
  });

  // 文件传输走 CLIPRDR 的"复制文件"通道：
  // 浏览器发起复制后，虚拟机的剪贴板里就会出现这些文件，
  // 在虚拟机资源管理器里按 Ctrl+V 即可保存到本地磁盘。
  //
  // 远端请求里的 index 是"本次文件列表中的下标"，从 0 开始，而不是一个
  // 跨多次复制持续自增的编号。之前用一个全局自增 Map，第一次复制之后
  // 所有请求都会找不到文件，客户端只能回错误，虚拟机里就表现为拒绝访问。
  let uploadedFiles: File[] = [];
  let connectedSession: RdpSession | null = null;

  builder.extension(
    api.filesAvailableCallback((files: { name?: string; size?: number }[]) => {
      try {
        if (Array.isArray(files) && files.length > 0) {
          options.onRemoteFiles?.(
            files.map((file, index) => ({
              name: file.name || `file_${index}`,
              fileSize: Number(file.size) || 0,
            }))
          );
        }
      } catch {
        // 远程文件列表只是附加能力，失败不影响桌面。
      }
    })
  );

  builder.extension(
    api.fileContentsRequestCallback(async (request: {
      streamId: number;
      index: number;
      flags: number;
      position: number;
      size: number;
    }) => {
      const active = connectedSession;
      if (!active) return;
      const submit = (isError: boolean, data: Uint8Array) => {
        try {
          active.invokeExtension(
            api.submitFileContents({
              stream_id: request.streamId,
              is_error: isError,
              data,
            })
          );
        } catch {
          // 会话已断开时忽略。
        }
      };
      const file = uploadedFiles[Number(request.index)];
      if (!file) {
        submit(true, new Uint8Array(0));
        return;
      }
      try {
        if (request.flags & 0x00000001) {
          // 客户端先请求 8 字节文件大小（小端 uint64）。
          const sizeBytes = new Uint8Array(8);
          new DataView(sizeBytes.buffer).setBigUint64(0, BigInt(file.size), true);
          submit(false, sizeBytes);
        } else if (request.flags & 0x00000002) {
          const start = Math.max(0, Number(request.position) || 0);
          const length = Math.max(0, Number(request.size) || 0);
          const buffer = await file.slice(start, start + length).arrayBuffer();
          submit(false, new Uint8Array(buffer));
        }
      } catch {
        submit(true, new Uint8Array(0));
      }
    })
  );

  // WASM 客户端要求这个回调必须存在（剪贴板通道协商时会调用它）。
  // 只有用户打开"剪贴板同步"时才把本机内容推过去，否则发送空内容。
  builder.forceClipboardUpdateCallback(() => {
    void (async () => {
      const active = connectedSession;
      if (!active) return;
      try {
        const text = options.shouldSyncClipboard?.() === false ? "" : await readText();
        const data = new api.Backend.ClipboardData();
        if (text) data.addText("text/plain", text);
        await active.onClipboardPaste(data);
      } catch {
        // 浏览器不允许读取剪贴板时跳过。
      }
    })();
  });

  let session: RdpSession;
  try {
    session = await builder.connect();
  } catch (err) {
    // WASM 抛出的 IronError 没有 message 字段，直接展示会变成
    // {"__wbg_ptr":123456} 这种无意义内容，这里翻译成可读原因。
    throw new Error(describeIronError(err));
  }
  connectedSession = session;
  // RDP 服务器协商后的桌面尺寸不一定等于请求值（虚拟机可能不允许动态分辨率）。
  // WASM 渲染器按 canvas 的内部像素尺寸绘制，尺寸不一致时会整屏黑掉，
  // 所以连接成功后按远端返回的桌面尺寸校准一次，且必须在首帧渲染前完成。
  try {
    const desktop = session.desktopSize();
    if (desktop && desktop.width > 0 && desktop.height > 0) {
      canvas.width = desktop.width;
      canvas.height = desktop.height;
    }
    desktop?.free();
  } catch {
    // 读取失败时保留连接前设置的尺寸。
  }
  onStatus?.("已连接");
  return {
    session,
    close() {
      try {
        session.shutdown();
      } catch {
        // 已断开时忽略。
      }
    },
    releaseInputs() {
      try {
        session.releaseAllInputs();
      } catch {
        // 忽略。
      }
    },
    resize(width: number, height: number, scaleFactor?: number) {
      try {
        session.resize(
          width,
          height,
          scaleFactor && scaleFactor > 100 ? scaleFactor : null
        );
      } catch {
        // 部分服务器不支持动态分辨率，忽略即可。
      }
    },
    setDisplayUpdates(allow: boolean) {
      try {
        // Suppress Output PDU：最小化或切到后台时让服务器停止发送画面，
        // 恢复时会自动整屏重绘；服务器不支持时该调用会被忽略。
        session.invokeExtension(api.displayUpdates(allow));
      } catch {
        // 会话已断开或服务器不支持时忽略。
      }
    },
    sendFiles(files: File[]): number {
      if (files.length === 0) return 0;
      // 远端按文件列表下标（0..n-1）请求内容，所以每次复制都用新列表覆盖。
      uploadedFiles = files.slice();
      const descriptors = uploadedFiles.map((file) => ({
        name: file.name,
        size: file.size,
        lastModified: file.lastModified,
        // 只传根级文件，显式标记非目录，避免 Windows 把条目当成文件夹。
        isDirectory: false,
      }));
      session.invokeExtension(api.initiateFileCopy(descriptors));
      return descriptors.length;
    },
  };
}

/** 把 WASM IronError 的 kind()/backtrace() 翻译成用户能看懂的中文。 */
export function describeIronError(err: unknown): string {
  const record = err as { kind?: () => number; backtrace?: () => string };
  let kind: number | undefined;
  let backtrace = "";
  try {
    kind = typeof record?.kind === "function" ? record.kind() : undefined;
  } catch {
    kind = undefined;
  }
  try {
    backtrace = typeof record?.backtrace === "function" ? record.backtrace() : "";
  } catch {
    backtrace = "";
  }

  switch (kind) {
    case 1: // WrongPassword
      return "用户名或密码错误。请确认虚拟机里的 Windows 账号和密码（本地账号的域可以留空）。";
    case 2: // LogonFailure
      return "登录被拒绝。可能是账号被锁定、密码过期，或该账号不允许远程登录。";
    case 3: // AccessDenied
      return "该账号没有远程桌面登录权限。请在虚拟机里把账号加入「Remote Desktop Users」组，或使用管理员账号。";
    case 4: // RDCleanPath
      return "远程桌面中转握手失败，请确认管理服务仍在运行，并检查虚拟机的 RDP 服务。";
    case 5: // ProxyConnect
      return "无法通过管理服务建立远程桌面通道，请确认服务端仍在运行、网络没有被中断。";
    default:
      break;
  }

  // 兜底：从 backtrace 里挑出最有信息量的一行。
  const hint = backtrace
    .split(/[\r\n]+/)
    .map((line) => line.trim())
    .filter(Boolean)
    .pop();
  if (hint) {
    if (/not enough bytes|RDCleanPath request/i.test(hint)) {
      return "远程桌面握手没有完成：管理服务在返回结果前断开了连接。通常是虚拟机的 3389 端口暂时不可达或握手超时；请确认虚拟机内“远程桌面”已开启、防火墙放行 3389，然后重试。";
    }
    if (/tls|handshake/i.test(hint)) {
      return "与虚拟机的 TLS 握手失败，请确认虚拟机内已开启远程桌面并允许网络级身份验证。";
    }
    if (/closed|disconnect|eof/i.test(hint)) {
      return "远程桌面连接被关闭。虚拟机可能已关机、重启，或会话被其他用户接管。";
    }
    if (/timeout|unreachable|refused/i.test(hint)) {
      return "无法连接到虚拟机的 3389 端口，请确认虚拟机正在运行且已获取 IP。";
    }
    if (/credssp|nla|logon/i.test(hint)) {
      return "远程登录认证失败，请检查账号密码，或在虚拟机中调整远程桌面的身份验证要求。";
    }
    return `远程桌面连接失败：${hint}`;
  }
  return "远程桌面连接失败，请检查虚拟机状态、账号密码和远程桌面设置。";
}

/** PS/2 Set 1 扫描码映射，用于把浏览器键盘事件送进 RDP。 */
const SCANCODES: Record<string, number> = {
  Escape: 0x01, Digit1: 0x02, Digit2: 0x03, Digit3: 0x04, Digit4: 0x05,
  Digit5: 0x06, Digit6: 0x07, Digit7: 0x08, Digit8: 0x09, Digit9: 0x0a,
  Digit0: 0x0b, Minus: 0x0c, Equal: 0x0d, Backspace: 0x0e, Tab: 0x0f,
  KeyQ: 0x10, KeyW: 0x11, KeyE: 0x12, KeyR: 0x13, KeyT: 0x14, KeyY: 0x15,
  KeyU: 0x16, KeyI: 0x17, KeyO: 0x18, KeyP: 0x19, BracketLeft: 0x1a,
  BracketRight: 0x1b, Enter: 0x1c, ControlLeft: 0x1d, KeyA: 0x1e,
  KeyS: 0x1f, KeyD: 0x20, KeyF: 0x21, KeyG: 0x22, KeyH: 0x23, KeyJ: 0x24,
  KeyK: 0x25, KeyL: 0x26, Semicolon: 0x27, Quote: 0x28, Backquote: 0x29,
  ShiftLeft: 0x2a, Backslash: 0x2b, KeyZ: 0x2c, KeyX: 0x2d, KeyC: 0x2e,
  KeyV: 0x2f, KeyB: 0x30, KeyN: 0x31, KeyM: 0x32, Comma: 0x33,
  Period: 0x34, Slash: 0x35, ShiftRight: 0x36, NumpadMultiply: 0x37,
  AltLeft: 0x38, Space: 0x39, CapsLock: 0x3a,
  F1: 0x3b, F2: 0x3c, F3: 0x3d, F4: 0x3e, F5: 0x3f, F6: 0x40, F7: 0x41,
  F8: 0x42, F9: 0x43, F10: 0x44, NumLock: 0x45, ScrollLock: 0x46,
  Numpad7: 0x47, Numpad8: 0x48, Numpad9: 0x49, NumpadSubtract: 0x4a,
  Numpad4: 0x4b, Numpad5: 0x4c, Numpad6: 0x4d, NumpadAdd: 0x4e,
  Numpad1: 0x4f, Numpad2: 0x50, Numpad3: 0x51, Numpad0: 0x52,
  NumpadDecimal: 0x53, F11: 0x57, F12: 0x58,
  NumpadEnter: 0xe01c, ControlRight: 0xe01d, NumpadDivide: 0xe035,
  PrintScreen: 0xe037, AltRight: 0xe038, Home: 0xe047, ArrowUp: 0xe048,
  PageUp: 0xe049, ArrowLeft: 0xe04b, ArrowRight: 0xe04d, End: 0xe04f,
  ArrowDown: 0xe050, PageDown: 0xe051, Insert: 0xe052, Delete: 0xe053,
  MetaLeft: 0xe05b, MetaRight: 0xe05c, ContextMenu: 0xe05d,
};

/** 根据 KeyboardEvent.code 返回 PS/2 扫描码；不认识的键返回 undefined。 */
export function scancodeFor(code: string): number | undefined {
  return SCANCODES[code];
}

/** 向虚拟机发送一组组合键：按顺序按下，再反序松开。 */
export function sendKeyCombo(handle: RdpSessionHandle | null, codes: number[]): void {
  if (!handle || codes.length === 0) return;
  const api = currentRdp();
  const tx = new api.Backend.InputTransaction();
  for (const code of codes) {
    tx.addEvent(api.Backend.DeviceEvent.keyPressed(code));
  }
  for (let i = codes.length - 1; i >= 0; i--) {
    tx.addEvent(api.Backend.DeviceEvent.keyReleased(codes[i]));
  }
  try {
    handle.session.applyInputs(tx);
  } catch {
    // 会话断开时忽略。
  }
}

/** 把一段文本通过 RDP Unicode 键盘事件送进虚拟机。返回 false 表示服务器不支持。 */
export function sendUnicodeText(handle: RdpSessionHandle | null, text: string): boolean {
  if (!handle || !text) return false;
  try {
    if (!handle.session.supportsUnicodeKeyboardShortcuts()) {
      return false;
    }
  } catch {
    return false;
  }
  const api = currentRdp();
  const tx = new api.Backend.InputTransaction();
  for (const char of Array.from(text)) {
    tx.addEvent(api.Backend.DeviceEvent.unicodePressed(char));
    tx.addEvent(api.Backend.DeviceEvent.unicodeReleased(char));
  }
  try {
    handle.session.applyInputs(tx);
    return true;
  } catch {
    return false;
  }
}

/** 把键盘鼠标事件绑定到画布，返回解绑函数。 */
export function bindInput(
  canvas: HTMLCanvasElement,
  handle: () => RdpSessionHandle | null,
  forwardPaste?: () => boolean,
  onLocalPaste?: () => void,
  imeInput?: HTMLTextAreaElement | null
): () => void {
  const api = currentRdp();
  const send = (event: RdpDeviceEvent) => {
    const active = handle();
    if (!active) return;
    const tx = new api.Backend.InputTransaction();
    tx.addEvent(event);
    try {
      active.session.applyInputs(tx);
    } catch {
      // 断线瞬间的输入直接丢弃。
    }
  };

  // 有透明输入框时，键盘焦点放在它上面，本地输入法（中文/日文等）
  // 才能正常弹出候选窗口；画布本身只负责鼠标和渲染。
  const keyTarget: HTMLElement = imeInput ?? canvas;
  let composing = false;
  // Ctrl+V 会被页面自己的 paste 逻辑处理；抑制输入框随后产生的 input，
  // 避免同一段文本既走粘贴又走 Unicode 输入。
  let suppressInputUntil = 0;

  const focusKeyTarget = (clientX?: number, clientY?: number) => {
    if (imeInput) {
      if (clientX !== undefined && clientY !== undefined) {
        // 把输入框放到鼠标点击处，输入法候选框会出现在相近位置。
        imeInput.style.left = `${Math.round(clientX)}px`;
        imeInput.style.top = `${Math.round(clientY)}px`;
      }
      imeInput.focus({ preventScroll: true });
      imeInput.value = "";
    } else {
      canvas.focus({ preventScroll: true });
    }
  };

  const commitText = (text: string) => {
    if (!text) return;
    const active = handle();
    if (!active) return;
    if (sendUnicodeText(active, text)) return;
    // 服务器不支持 Unicode 输入时退回剪贴板：先写远端剪贴板，再发 Ctrl+V。
    void sendClipboardText(active, text).then((ok) => {
      if (ok) sendPasteShortcut(active);
    });
  };

  const isPasteShortcut = (e: KeyboardEvent) =>
    e.code === "KeyV" && (e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey;
  // 拖入/发送文件后，虚拟机剪贴板里已经有文件列表，此时必须把 Ctrl+V
  // 原样送进虚拟机，让资源管理器执行粘贴；否则右键能粘贴、快捷键不行。
  let pasteForwardActive = false;

  const onKeyDown = (e: KeyboardEvent) => {
    // 输入法组合期间（拼音候选阶段）不能把原始按键当扫描码发过去，
    // 否则虚拟机会先收到一串字母，再收到上屏文本。
    if (composing || e.isComposing || e.keyCode === 229) return;
    const scancode = SCANCODES[e.code];
    if (scancode === undefined) return;
    if (isPasteShortcut(e)) {
      suppressInputUntil = performance.now() + 300;
      if (!forwardPaste?.()) {
        // 本机剪贴板里有内容时交给页面里的 paste 事件处理：
        // 这样可以拿到本机文件并走 CLIPRDR，也能在非 HTTPS 下可靠地粘贴文字。
        // 同时通知页面安排一次兜底转发：如果 paste 事件是空的（例如在虚拟机里
        // 复制文本后再粘贴），稍后把 Ctrl+V 补发给虚拟机，避免快捷键失效。
        onLocalPaste?.();
        return;
      }
      pasteForwardActive = true;
    }
    e.preventDefault();
    e.stopPropagation();
    send(api.Backend.DeviceEvent.keyPressed(scancode));
  };
  const onKeyUp = (e: KeyboardEvent) => {
    const scancode = SCANCODES[e.code];
    if (scancode === undefined) return;
    if (isPasteShortcut(e)) {
      if (!pasteForwardActive) return;
      pasteForwardActive = false;
    }
    e.preventDefault();
    e.stopPropagation();
    send(api.Backend.DeviceEvent.keyReleased(scancode));
  };

  const onCompositionStart = () => {
    composing = true;
    if (imeInput) imeInput.value = "";
  };
  const onCompositionEnd = (e: CompositionEvent) => {
    composing = false;
    const text = e.data || imeInput?.value || "";
    if (imeInput) imeInput.value = "";
    commitText(text);
  };
  const onInput = () => {
    if (!imeInput || composing) return;
    if (performance.now() < suppressInputUntil) {
      imeInput.value = "";
      return;
    }
    const text = imeInput.value;
    if (!text) return;
    imeInput.value = "";
    commitText(text);
  };

  // 高刷新率鼠标每秒可能产生上千个 mousemove，逐个跨 WASM 边界调用
  // applyInputs 会占满主线程，表现为桌面发卡。这里按动画帧合并，
  // 只把当帧最新的位置发给虚拟机。
  let pendingMove: { x: number; y: number } | null = null;
  let moveFrame: number | undefined;
  const flushMove = () => {
    moveFrame = undefined;
    const pending = pendingMove;
    pendingMove = null;
    if (pending) send(api.Backend.DeviceEvent.mouseMove(pending.x, pending.y));
  };
  const onMouseMove = (e: MouseEvent) => {
    const rect = canvas.getBoundingClientRect();
    if (rect.width === 0 || rect.height === 0) return;
    const x = Math.round(((e.clientX - rect.left) * canvas.width) / rect.width);
    const y = Math.round(((e.clientY - rect.top) * canvas.height) / rect.height);
    pendingMove = { x, y };
    if (moveFrame === undefined) {
      moveFrame = requestAnimationFrame(flushMove);
    }
  };
  const onMouseDown = (e: MouseEvent) => {
    e.preventDefault();
    focusKeyTarget(e.clientX, e.clientY);
    send(api.Backend.DeviceEvent.mouseButtonPressed(e.button));
  };
  const onMouseUp = (e: MouseEvent) => {
    e.preventDefault();
    send(api.Backend.DeviceEvent.mouseButtonReleased(e.button));
  };
  const onWheel = (e: WheelEvent) => {
    e.preventDefault();
    if (e.deltaY !== 0) {
      send(api.Backend.DeviceEvent.wheelRotations(true, e.deltaY > 0 ? -1 : 1, 1));
    }
    if (e.deltaX !== 0) {
      send(api.Backend.DeviceEvent.wheelRotations(false, e.deltaX > 0 ? -1 : 1, 1));
    }
  };
  const onContextMenu = (e: Event) => e.preventDefault();
  // 焦点离开画布时松开所有按下的键，避免 Ctrl/Shift/Alt 在远端一直处于按下状态。
  const onBlur = () => {
    handle()?.releaseInputs();
  };

  keyTarget.addEventListener("keydown", onKeyDown);
  keyTarget.addEventListener("keyup", onKeyUp);
  keyTarget.addEventListener("blur", onBlur);
  canvas.addEventListener("mousemove", onMouseMove);
  canvas.addEventListener("mousedown", onMouseDown);
  canvas.addEventListener("mouseup", onMouseUp);
  canvas.addEventListener("wheel", onWheel, { passive: false });
  canvas.addEventListener("contextmenu", onContextMenu);
  if (imeInput) {
    imeInput.addEventListener("compositionstart", onCompositionStart);
    imeInput.addEventListener("compositionend", onCompositionEnd);
    imeInput.addEventListener("input", onInput);
  }
  // 逃逸键要能被浏览器收走，否则全屏后无法退出。
  canvas.tabIndex = 0;

  return () => {
    keyTarget.removeEventListener("keydown", onKeyDown);
    keyTarget.removeEventListener("keyup", onKeyUp);
    keyTarget.removeEventListener("blur", onBlur);
    canvas.removeEventListener("mousemove", onMouseMove);
    canvas.removeEventListener("mousedown", onMouseDown);
    canvas.removeEventListener("mouseup", onMouseUp);
    canvas.removeEventListener("wheel", onWheel);
    canvas.removeEventListener("contextmenu", onContextMenu);
    if (imeInput) {
      imeInput.removeEventListener("compositionstart", onCompositionStart);
      imeInput.removeEventListener("compositionend", onCompositionEnd);
      imeInput.removeEventListener("input", onInput);
    }
    if (moveFrame !== undefined) {
      cancelAnimationFrame(moveFrame);
      moveFrame = undefined;
    }
    pendingMove = null;
    pasteForwardActive = false;
    composing = false;
  };
}

/** 把文本送进虚拟机剪贴板。 */
export async function sendClipboardText(
  handle: RdpSessionHandle | null,
  text: string
): Promise<boolean> {
  if (!handle) return false;
  try {
    const data = new (currentRdp().Backend.ClipboardData)();
    if (text) data.addText("text/plain", text);
    await handle.session.onClipboardPaste(data);
    return true;
  } catch {
    return false;
  }
}

/** 向虚拟机发送一次 Ctrl+V 组合键（先同步剪贴板，再调用它）。 */
export function sendPasteShortcut(handle: RdpSessionHandle | null): void {
  if (!handle) return;
  const api = currentRdp();
  const tx = new api.Backend.InputTransaction();
  tx.addEvent(api.Backend.DeviceEvent.keyPressed(0x1d)); // ControlLeft
  tx.addEvent(api.Backend.DeviceEvent.keyPressed(0x2f)); // KeyV
  tx.addEvent(api.Backend.DeviceEvent.keyReleased(0x2f));
  tx.addEvent(api.Backend.DeviceEvent.keyReleased(0x1d));
  try {
    handle.session.applyInputs(tx);
  } catch {
    // 会话断开时忽略。
  }
}

/** 把浏览器剪贴板文本送进虚拟机。 */
export async function sendClipboard(handle: RdpSessionHandle | null): Promise<boolean> {
  if (!handle) return false;
  const text = await readText();
  return sendClipboardText(handle, text);
}
