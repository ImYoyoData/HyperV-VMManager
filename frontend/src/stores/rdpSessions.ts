import { defineStore } from "pinia";
import { listVMCredentials } from "../api";
import type { VM, VMCredentialView } from "../api";

/** 一个独立远程桌面窗口的状态。窗口本身由全局层渲染，切换页面不会销毁。 */
export interface RdpWindowState {
  id: string;
  vm: VM;
  x: number;
  y: number;
  width: number;
  height: number;
  z: number;
  minimized: boolean;
}

export interface RdpSessionStatus {
  connected: boolean;
  text: string;
}

/** 远程桌面最后一帧的缩略图，按虚拟机名保存，刷新页面后仍然可用。 */
export interface RdpThumbnail {
  data: string;
  at: string;
}

const THUMBNAIL_STORAGE_KEY = "hvvm.rdp.thumbnails.v1";
const THUMBNAIL_LIMIT = 60;

function readThumbnails(): Record<string, RdpThumbnail> {
  if (typeof window === "undefined") return {};
  try {
    const raw = window.localStorage.getItem(THUMBNAIL_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== "object") return {};
    const result: Record<string, RdpThumbnail> = {};
    for (const [name, value] of Object.entries(parsed)) {
      if (!value || typeof value !== "object") continue;
      const item = value as Partial<RdpThumbnail>;
      if (typeof item.data !== "string" || !item.data.startsWith("data:image/")) continue;
      result[name] = { data: item.data, at: typeof item.at === "string" ? item.at : "" };
    }
    return result;
  } catch {
    return {};
  }
}

/** 写入缩略图；localStorage 容量不足时丢弃最旧的记录再试。 */
function persistThumbnails(map: Record<string, RdpThumbnail>): void {
  if (typeof window === "undefined") return;
  const entries = Object.entries(map).sort((a, b) => a[1].at.localeCompare(b[1].at));
  while (entries.length > 0) {
    try {
      window.localStorage.setItem(
        THUMBNAIL_STORAGE_KEY,
        JSON.stringify(Object.fromEntries(entries))
      );
      return;
    } catch {
      entries.shift();
    }
  }
}

let counter = 0;

function nextId(): string {
  counter += 1;
  return `rdp-${Date.now().toString(36)}-${counter}`;
}

function initialGeometry(index: number): { x: number; y: number; width: number; height: number } {
  const viewportWidth = typeof window === "undefined" ? 1440 : window.innerWidth;
  const viewportHeight = typeof window === "undefined" ? 900 : window.innerHeight;
  const width = Math.min(1280, Math.max(760, Math.round(viewportWidth * 0.74)));
  const height = Math.min(900, Math.max(520, Math.round(viewportHeight * 0.78)));
  const cascade = (index % 6) * 26;
  return {
    x: Math.max(8, Math.round((viewportWidth - width) / 2) + cascade),
    y: Math.max(8, Math.round((viewportHeight - height) / 2) + cascade),
    width,
    height,
  };
}

/**
 * 远程桌面会话仓库。
 *
 * 关键点：窗口状态放在全局 Pinia 里，由 AppShell 常驻渲染，
 * 因此切换侧边栏菜单不会卸载 canvas 或断开 RDP 会话；
 * 右下角的悬浮点可以随时把窗口找回来。
 */
export const useRdpSessionStore = defineStore("rdpSessions", {
  state: () => ({
    windows: [] as RdpWindowState[],
    topZ: 1400,
    credentials: {} as Record<string, VMCredentialView>,
    statuses: {} as Record<string, RdpSessionStatus>,
    thumbnails: readThumbnails(),
  }),
  getters: {
    count: (state) => state.windows.length,
    connectedCount: (state) =>
      state.windows.filter((item) => state.statuses[item.id]?.connected).length,
    byVM: (state) => (name: string) => state.windows.find((item) => item.vm.name === name),
  },
  actions: {
    open(vm: VM): string {
      const existing = this.windows.find((item) => item.vm.name === vm.name);
      if (existing) {
        existing.minimized = false;
        this.focus(existing.id);
        return existing.id;
      }
      const geometry = initialGeometry(this.windows.length);
      const id = nextId();
      this.topZ += 1;
      this.windows.push({
        id,
        vm,
        ...geometry,
        z: this.topZ,
        minimized: false,
      });
      return id;
    },
    close(id: string) {
      this.windows = this.windows.filter((item) => item.id !== id);
      delete this.statuses[id];
    },
    closeAll() {
      this.windows = [];
      this.statuses = {};
    },
    focus(id: string) {
      const item = this.windows.find((entry) => entry.id === id);
      if (!item) return;
      this.topZ += 1;
      item.z = this.topZ;
    },
    minimize(id: string) {
      const item = this.windows.find((entry) => entry.id === id);
      if (item) item.minimized = true;
    },
    restore(id: string) {
      const item = this.windows.find((entry) => entry.id === id);
      if (item) item.minimized = false;
      this.focus(id);
    },
    setStatus(id: string, status: RdpSessionStatus) {
      this.statuses[id] = status;
    },
    /** 保存某台虚拟机的远程桌面最后一帧（正方形 JPEG Data URL）。 */
    setThumbnail(vmName: string, data: string) {
      if (!vmName || !data || !data.startsWith("data:image/")) return;
      this.thumbnails[vmName] = { data, at: new Date().toISOString() };
      const entries = Object.entries(this.thumbnails).sort((a, b) =>
        a[1].at.localeCompare(b[1].at)
      );
      if (entries.length > THUMBNAIL_LIMIT) {
        for (const [name] of entries.slice(0, entries.length - THUMBNAIL_LIMIT)) {
          delete this.thumbnails[name];
        }
      }
      persistThumbnails(this.thumbnails);
    },
    async loadCredentials() {
      try {
        const items = await listVMCredentials();
        const map: Record<string, VMCredentialView> = {};
        for (const item of items) {
          map[item.vmName] = item;
        }
        this.credentials = map;
      } catch {
        // 凭据摘要读取失败不影响打开桌面。
      }
    },
  },
});
