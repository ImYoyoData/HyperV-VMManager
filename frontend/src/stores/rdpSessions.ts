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
