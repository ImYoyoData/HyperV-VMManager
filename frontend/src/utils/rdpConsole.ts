// 浏览器内的 RDP 远程桌面：把 ironrdp-wasm 与我们的 WebSocket 中转端点接起来。
//
// 数据流：
//   浏览器(WASM) --WebSocket--> 本机管理服务 /api/v1/vms/{name}/console --> 虚拟机:3389
// WASM 客户端在浏览器里跑完整的 RDP 协议（含 CredSSP/NLA），
// 只有 TLS 之后的字节流通过 WebSocket 中转，因此不需要在虚拟机里装任何东西。

import init, {
  SessionBuilder,
  DesktopSize,
  Extension,
  DeviceEvent,
  InputTransaction,
  ClipboardData,
  type Session,
} from "ironrdp-wasm";
import { readText } from "./clipboard";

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
  canvas: HTMLCanvasElement;
  onClipboardText?: (text: string) => void;
  onCursor?: (cursor: string) => void;
  onStatus?: (text: string) => void;
}

export interface RdpSessionHandle {
  session: Session;
  close(): void;
  releaseInputs(): void;
  resize(width: number, height: number): void;
}

let wasmReady: Promise<unknown> | null = null;

function ensureWasm() {
  if (!wasmReady) {
    wasmReady = init().catch((err) => {
      wasmReady = null;
      throw err;
    });
  }
  return wasmReady;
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
  const builder = new SessionBuilder();
  builder.username(options.username);
  builder.password(options.password);
  if (options.domain) {
    builder.serverDomain(options.domain);
  }
  // destination 只用于 RDCleanPath 日志与 PCB；真正的目标地址由服务端
  // 根据虚拟机当前 IPv4 解析，前端无法指定任意主机。
  builder.destination(options.destination ?? `${options.vmName}:3389`);
  builder.proxyAddress(consoleWebSocketURL(options.vmName, options.network));
  // RDCleanPath 的 proxy_auth 字段必填；服务端不校验其内容，
  // 只作为中转授权的占位符。
  builder.authToken("hvvm-console");
  builder.desktopSize(new DesktopSize(options.width, options.height));
  builder.renderCanvas(canvas);
  // RDP 服务器普遍使用自签名证书；WASM 客户端通过 RDCleanPath 拿到证书链，
  // 这里不启用严格校验，与 VMConnect 的行为一致。
  builder.extension(new Extension("enable_credssp", true));

  builder.setCursorStyleCallbackContext(canvas);
  builder.setCursorStyleCallback((style: string) => {
    canvas.style.cursor = style || "default";
    options.onCursor?.(style || "default");
  });

  builder.remoteClipboardChangedCallback((data: ClipboardData) => {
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

  // WASM 客户端要求这个回调必须存在（剪贴板通道协商时会调用它），
  // 这里把本机剪贴板同步过去；读取被拒绝时发送空内容而不是抛错。
  let connectedSession: Session | null = null;
  builder.forceClipboardUpdateCallback(() => {
    void (async () => {
      const active = connectedSession;
      if (!active) return;
      try {
        const text = await readText();
        const data = new ClipboardData();
        if (text) data.addText("text/plain", text);
        await active.onClipboardPaste(data);
      } catch {
        // 浏览器不允许读取剪贴板时跳过。
      }
    })();
  });

  const session = await builder.connect();
  connectedSession = session;
  const size = session.desktopSize();
  canvas.width = size.width;
  canvas.height = size.height;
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
    resize(width: number, height: number) {
      try {
        session.resize(width, height);
      } catch {
        // 部分服务器不支持动态分辨率，忽略即可。
      }
    },
  };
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

/** 把键盘鼠标事件绑定到画布，返回解绑函数。 */
export function bindInput(
  canvas: HTMLCanvasElement,
  handle: () => RdpSessionHandle | null
): () => void {
  const send = (event: DeviceEvent) => {
    const active = handle();
    if (!active) return;
    const tx = new InputTransaction();
    tx.addEvent(event);
    try {
      active.session.applyInputs(tx);
    } catch {
      // 断线瞬间的输入直接丢弃。
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const scancode = SCANCODES[e.code];
    if (scancode === undefined) return;
    e.preventDefault();
    e.stopPropagation();
    send(DeviceEvent.keyPressed(scancode));
  };
  const onKeyUp = (e: KeyboardEvent) => {
    const scancode = SCANCODES[e.code];
    if (scancode === undefined) return;
    e.preventDefault();
    e.stopPropagation();
    send(DeviceEvent.keyReleased(scancode));
  };
  const onMouseMove = (e: MouseEvent) => {
    const rect = canvas.getBoundingClientRect();
    if (rect.width === 0 || rect.height === 0) return;
    const x = Math.round(((e.clientX - rect.left) * canvas.width) / rect.width);
    const y = Math.round(((e.clientY - rect.top) * canvas.height) / rect.height);
    send(DeviceEvent.mouseMove(x, y));
  };
  const onMouseDown = (e: MouseEvent) => {
    e.preventDefault();
    canvas.focus();
    send(DeviceEvent.mouseButtonPressed(e.button));
  };
  const onMouseUp = (e: MouseEvent) => {
    e.preventDefault();
    send(DeviceEvent.mouseButtonReleased(e.button));
  };
  const onWheel = (e: WheelEvent) => {
    e.preventDefault();
    if (e.deltaY !== 0) {
      send(DeviceEvent.wheelRotations(true, e.deltaY > 0 ? -1 : 1, 1));
    }
    if (e.deltaX !== 0) {
      send(DeviceEvent.wheelRotations(false, e.deltaX > 0 ? -1 : 1, 1));
    }
  };
  const onContextMenu = (e: Event) => e.preventDefault();

  canvas.addEventListener("keydown", onKeyDown);
  canvas.addEventListener("keyup", onKeyUp);
  canvas.addEventListener("mousemove", onMouseMove);
  canvas.addEventListener("mousedown", onMouseDown);
  canvas.addEventListener("mouseup", onMouseUp);
  canvas.addEventListener("wheel", onWheel, { passive: false });
  canvas.addEventListener("contextmenu", onContextMenu);
  // 逃逸键要能被浏览器收走，否则全屏后无法退出。
  canvas.tabIndex = 0;

  return () => {
    canvas.removeEventListener("keydown", onKeyDown);
    canvas.removeEventListener("keyup", onKeyUp);
    canvas.removeEventListener("mousemove", onMouseMove);
    canvas.removeEventListener("mousedown", onMouseDown);
    canvas.removeEventListener("mouseup", onMouseUp);
    canvas.removeEventListener("wheel", onWheel);
    canvas.removeEventListener("contextmenu", onContextMenu);
  };
}

/** 把浏览器剪贴板文本送进虚拟机。 */
export async function sendClipboard(handle: RdpSessionHandle | null): Promise<boolean> {
  if (!handle) return false;
  try {
    const text = await readText();
    const data = new ClipboardData();
    if (text) data.addText("text/plain", text);
    await handle.session.onClipboardPaste(data);
    return true;
  } catch {
    return false;
  }
}
