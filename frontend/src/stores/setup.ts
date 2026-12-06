import { defineStore } from "pinia";
import { HyperVService, errorMessage } from "../api";
import type { EnvironmentStatus } from "../api";

// 用 localStorage 记住"用户已选择跳过环境检查"，关掉标签页或刷新后仍然有效。
// 之前用 sessionStorage，每次重新打开浏览器都要再点一次"仍然进入"，体验很差。
const SKIP_KEY = "hvvm.setup.skipped.v2";

// 启动与主机切换可能同时触发环境检查，合并成一次避免重复启动 PowerShell。
let inFlightCheck: Promise<void> | null = null;

function readSkipped(): boolean {
  try {
    return localStorage.getItem(SKIP_KEY) === "1";
  } catch {
    return false;
  }
}

/** 清掉旧版 sessionStorage 里的标记，避免两份状态互相干扰。 */
function clearLegacySkip() {
  try {
    sessionStorage.removeItem("hvvm.setup.skipped");
  } catch {
    // 忽略
  }
}

export const useSetupStore = defineStore("setup", {
  state: () => ({
    status: null as EnvironmentStatus | null,
    loading: false,
    error: "",
    checked: false,
    skipped: readSkipped(),
    fixing: false,
    fixingError: "",
  }),
  getters: {
    checks: (state) => state.status?.checks ?? [],
    ready: (state) => !!state.status?.ready,
    needsAction: (state) => state.status?.overall === "needs-action",
    unsupported: (state) => state.status?.overall === "unsupported",
  },
  actions: {
    async check(options: { force?: boolean } = {}) {
      if (inFlightCheck) {
        if (options.force) {
          await inFlightCheck;
          return this.check({ force: true });
        }
        return inFlightCheck;
      }
      this.loading = true;
      this.error = "";

      const run = (async () => {
        try {
          const status = options.force
            ? await HyperVService.RefreshEnvironmentStatus()
            : await HyperVService.GetEnvironmentStatus();
          if (!status) {
            throw new Error("服务未返回环境检测结果");
          }
          this.status = status;
          this.checked = true;
          // 环境已经正常时清掉跳过标记，下次启动直接进业务页。
          if (status.ready && this.skipped) {
            this.resetSkip();
          }
        } catch (err) {
          this.error = errorMessage(err);
        } finally {
          this.loading = false;
        }
      })();

      inFlightCheck = run;
      try {
        await run;
      } finally {
        if (inFlightCheck === run) {
          inFlightCheck = null;
        }
      }
    },
    skip() {
      this.skipped = true;
      clearLegacySkip();
      try {
        localStorage.setItem(SKIP_KEY, "1");
      } catch {
        // 忽略无法写入 localStorage 的情况
      }
    },
    resetSkip() {
      this.skipped = false;
      try {
        localStorage.removeItem(SKIP_KEY);
        sessionStorage.removeItem(SKIP_KEY);
      } catch {
        // 忽略
      }
    },
    async fixEnhancedSession() {
      this.fixing = true;
      this.fixingError = "";
      try {
        await HyperVService.SetEnhancedSession(true);
        await this.check({ force: true });
      } catch (err) {
        this.fixingError = errorMessage(err);
        throw err;
      } finally {
        this.fixing = false;
      }
    },
  },
});
