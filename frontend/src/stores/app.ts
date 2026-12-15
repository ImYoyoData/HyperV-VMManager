import { defineStore } from "pinia";
import { HyperVService, errorMessage } from "../api";
import type { Bootstrap, HostInfo, HostCapabilities, Settings, APIStatus } from "../api";

// 首屏初始化与页面切换可能同时触发 app.init，合并成一次可以避免
// 重复读取主机信息与虚拟机列表（每次都要启动 PowerShell，代价很高）。
let inFlightInit: Promise<void> | null = null;

export const useAppStore = defineStore("app", {
  state: () => ({
    loaded: false,
    loading: false,
    error: "",
    isAdmin: false,
    dataDir: "",
    hostInfo: null as HostInfo | null,
    capabilities: null as HostCapabilities | null,
    hostError: "",
    vmError: "",
    vmCount: 0,
    runningCount: 0,
    settings: null as Settings | null,
    api: null as APIStatus | null,
    appVersion: "",
    wailsVersion: "",
  }),
  getters: {
    hostName: (state) => state.hostInfo?.computerName || "本机",
    apiBaseURL: (state) =>
      state.settings && state.settings.web
        ? `http://${state.settings.web.listenAddress}:${state.settings.web.port}`
        : "http://127.0.0.1:17890",
  },
  actions: {
    async init() {
      if (inFlightInit) return inFlightInit;
      this.loading = true;
      this.error = "";

      const run = (async () => {
        try {
          const data = await HyperVService.GetBootstrap();
          if (!data) {
            throw new Error("未收到应用的启动数据");
          }
          this.applyBootstrap(data);
        } catch (err) {
          this.error = errorMessage(err);
        } finally {
          this.loaded = true;
          this.loading = false;
        }
      })();

      inFlightInit = run;
      try {
        await run;
      } finally {
        if (inFlightInit === run) {
          inFlightInit = null;
        }
      }
    },
    applyBootstrap(data: Bootstrap) {
      this.isAdmin = data.isAdmin;
      this.dataDir = data.dataDir;
      this.hostInfo = data.hostInfo ?? null;
      this.capabilities = data.capabilities ?? null;
      this.hostError = data.hostError ?? "";
      this.vmError = data.vmError ?? "";
      this.vmCount = data.vmCount;
      this.runningCount = data.runningCount;
      this.settings = data.settings;
      this.api = data.api;
      this.appVersion = data.appVersion;
      this.wailsVersion = data.wailsVersion;
    },
    async refreshHostInfo() {
      try {
        const info = await HyperVService.GetHostInfo();
        if (info) {
          this.hostInfo = info;
          this.hostError = "";
        }
      } catch (err) {
        this.hostError = errorMessage(err);
      }
    },
    async refreshCapabilities() {
      try {
        const caps = await HyperVService.GetCapabilities();
        if (caps) {
          this.capabilities = caps;
        }
      } catch {
        // 能力读取失败时保持旧值，由页面按“未确认”处理。
      }
    },
    async refreshAdmin() {
      try {
        this.isAdmin = await HyperVService.IsAdmin();
      } catch {
        this.isAdmin = false;
      }
    },
    async refreshAPIStatus() {
      try {
        this.api = await HyperVService.GetAPIStatus();
      } catch {
        // 状态读取失败时保持旧值
      }
    },
    async saveSettings(value: Settings): Promise<Settings> {
      const saved = await HyperVService.SaveSettings(value);
      if (!saved) {
        throw new Error("保存设置失败：服务未返回数据");
      }
      this.settings = saved;
      await this.refreshAPIStatus();
      return saved;
    },
    /** 启动或停止内置网页服务端；桌面端和网页端共用同一套任务队列。 */
    async setWebServerEnabled(enabled: boolean): Promise<Settings> {
      // 先向服务端读最新设置再只改 web.enabled。不能直接用本地缓存的
      // this.settings：设置页里的“开机自启动”等改动可能还没自动保存，
      // 旧快照会在启动/停止服务端时把刚改的值覆盖回去。
      let base = this.settings;
      try {
        const latest = await HyperVService.GetSettings();
        if (latest) base = latest;
      } catch {
        // 读取失败时退回本地缓存
      }
      if (!base) {
        throw new Error("设置尚未加载");
      }
      const value: Settings = {
        ...base,
        web: { ...base.web, enabled },
      };
      const saved = await this.saveSettings(value);
      // 服务端重启是延迟执行的，等监听状态稳定后再刷新一次。
      await new Promise((resolve) => setTimeout(resolve, 700));
      await this.refreshAPIStatus();
      if (enabled && !this.api?.running) {
        throw new Error(this.api?.error || "网页服务端启动失败，请检查端口是否被占用");
      }
      return saved;
    },
  },
});
