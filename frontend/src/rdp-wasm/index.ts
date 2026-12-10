// 自编译的 IronRDP Web 客户端。
//
// 与 npm 上的 @devolutions/iron-remote-desktop-rdp 使用同一份源码，但把
// Canvas 渲染层换成了 WebGL2 纹理上传，避免每个脏区域走 putImageData
// 的 CPU 拷贝。WASM 在首次打开远程桌面时按需下载，浏览器会缓存。
import wasmInit, {
  ClipboardData,
  DesktopSize,
  DeviceEvent,
  Extension,
  InputTransaction,
  Session,
  SessionBuilder,
  setup,
} from "./ironrdp_web";
import wasmUrl from "./ironrdp_web_bg.wasm?url";

export {
  ClipboardData,
  DesktopSize,
  DeviceEvent,
  Extension,
  InputTransaction,
  Session,
  SessionBuilder,
};

export interface RdpFileInfo {
  name: string;
  size: number;
  lastModified: number;
  path?: string;
  isDirectory?: boolean;
}

export interface RdpFileContentsRequest {
  streamId: number;
  index: number;
  flags: number;
  position: number;
  size: number;
  dataId?: number;
}

let initPromise: Promise<void> | null = null;

/** 加载并初始化 WASM；重复调用复用同一个 Promise。 */
export function init(logLevel: string): Promise<void> {
  if (!initPromise) {
    initPromise = (async () => {
      // 自己 fetch 再交给 wasm-bindgen，避免服务器没有给 .wasm 正确的
      // application/wasm MIME 时 instantiateStreaming 失败。
      const response = await fetch(wasmUrl, { cache: "force-cache" });
      if (!response.ok) {
        throw new Error(`加载远程桌面组件失败（HTTP ${response.status}）`);
      }
      const bytes = await response.arrayBuffer();
      await wasmInit(bytes);
      setup(logLevel);
    })().catch((err) => {
      initPromise = null;
      throw err;
    });
  }
  return initPromise;
}

export const Backend = {
  DesktopSize,
  InputTransaction,
  SessionBuilder,
  ClipboardData,
  DeviceEvent,
};

export interface RdpCredentials {
  username: string;
  password: string;
  domain?: string;
  kdcProxyUrl?: string;
}

/**
 * 新版 IronRDP 不再使用 SessionBuilder.username/password，
 * CredSSP 认证前会通过这个回调取账号密码。回调必须返回
 * { username, password, domain? }，否则会以 LogonFailure 结束。
 */
export function credentialsCallback(
  callback: (requirement: string) => RdpCredentials | Promise<RdpCredentials>
): Extension {
  return new Extension("credentials_callback", callback);
}

export function displayControl(enable: boolean): Extension {
  return new Extension("display_control", enable);
}

export function enableCredssp(enable: boolean): Extension {
  return new Extension("enable_credssp", enable);
}

export function enableServerPointer(enable: boolean): Extension {
  return new Extension("enable_server_pointer", enable);
}

export function gfxH264(enable: boolean): Extension {
  return new Extension("gfx_h264", enable);
}

export function audioPlayback(callback: (message: unknown) => void): Extension {
  return new Extension("audio_playback", callback);
}

export function performanceFlags(flags: number): Extension {
  return new Extension("performance_flags", flags);
}

export function desktopScaleFactor(percent: number): Extension {
  return new Extension("desktop_scale_factor", percent);
}

export function colorDepth(bitsPerPixel: 15 | 16 | 24 | 32): Extension {
  return new Extension("color_depth", bitsPerPixel);
}

export function displayUpdates(allow: boolean): Extension {
  return new Extension("display_updates", allow);
}

export function filesAvailableCallback(
  callback: (files: { name?: string; size?: number }[], clipDataId?: number) => void
): Extension {
  return new Extension("files_available_callback", callback);
}

export function fileContentsRequestCallback(
  callback: (request: RdpFileContentsRequest) => void
): Extension {
  return new Extension("file_contents_request_callback", callback);
}

export function submitFileContents(params: {
  stream_id: number;
  is_error: boolean;
  data: Uint8Array;
}): Extension {
  return new Extension("submit_file_contents", params);
}

export function initiateFileCopy(files: RdpFileInfo[]): Extension {
  return new Extension("initiate_file_copy", files);
}
