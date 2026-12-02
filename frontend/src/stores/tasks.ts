import { defineStore } from "pinia";
import { Events } from "@wailsio/runtime";
import { TaskFinished, TaskUpdate } from "../../bindings/events";
import { HyperVService, errorMessage, isWebMode } from "../api";
import type { Task } from "../api";

let webPollTimer: ReturnType<typeof setInterval> | undefined;
let offTaskUpdate: (() => void) | undefined;
let offTaskFinished: (() => void) | undefined;

function isFinishedStatus(status: string): boolean {
  return status === "succeeded" || status === "failed" || status === "canceled";
}

// 网页端轮询发现任务结束时，通知订阅者（AppShell 用它弹提示并刷新虚拟机列表）。
const taskFinishedListeners = new Set<(task: Task) => void>();

/** 订阅“任务结束”，返回取消订阅函数。网页端靠轮询触发，桌面端不用它。 */
export function onWebTaskFinished(fn: (task: Task) => void): () => void {
  taskFinishedListeners.add(fn);
  return () => taskFinishedListeners.delete(fn);
}

export const useTaskStore = defineStore("tasks", {
  state: () => ({
    items: [] as Task[],
    loading: false,
    error: "",
    bound: false,
  }),
  getters: {
    pendingCount: (state) =>
      state.items.filter((task) => task.status === "queued" || task.status === "running").length,
    runningCount: (state) => state.items.filter((task) => task.status === "running").length,
    failedCount: (state) => state.items.filter((task) => task.status === "failed").length,
    finishedCount: (state) =>
      state.items.filter(
        (task) =>
          task.status === "succeeded" || task.status === "failed" || task.status === "canceled"
      ).length,
    recent: (state) => state.items.slice(0, 5),
  },
  actions: {
    /**
     * 拉取任务列表。
     * silent=true 用于轮询：不切换 loading 遮罩，也不清空 error，
     * 避免每 3 秒整张表闪一次骨架屏。
     */
    async fetch(options: { silent?: boolean } = {}) {
      const silent = options.silent === true;
      if (!silent && this.loading) return;
      if (!silent) this.loading = true;
      if (!silent) this.error = "";
      try {
        const items = (await HyperVService.ListTasks(200)) ?? [];
        // 列表接口只返回最近 20 条日志；如果详情页已经拉取过完整日志，
        // 保留完整日志并把列表中的新日志合并进来，避免轮询把日志清空。
        const previous = new Map(this.items.map((item) => [item.id, item]));
        this.items = items.map((task) => {
          const existing = previous.get(task.id);
          const existingLogs = existing?.logs ?? [];
          const incomingLogs = task.logs ?? [];
          if (existingLogs.length <= incomingLogs.length) {
            return task;
          }
          const seen = new Set(existingLogs.map((log) => `${log.time}|${log.message}`));
          const merged = [
            ...existingLogs,
            ...incomingLogs.filter((log) => !seen.has(`${log.time}|${log.message}`)),
          ];
          return { ...task, logs: merged.slice(-300) };
        });
      } catch (err) {
        // 轮询失败不要把已加载的列表替换成错误状态，静默重试即可。
        if (!silent) this.error = errorMessage(err);
      } finally {
        if (!silent) this.loading = false;
      }
    },
    upsert(task: Task) {
      const index = this.items.findIndex((item) => item.id === task.id);
      if (index >= 0) {
        this.items[index] = task;
      } else {
        this.items.unshift(task);
      }
    },
    bindEvents() {
      if (this.bound) return;
      this.bound = true;
      if (isWebMode) {
        // 浏览器没有 Wails 事件通道，用轮询刷新任务进度；页面不可见时暂停。
        // 轮询时对比上一轮状态，把“刚结束”的任务交给页面通知，
        // 否则网页端永远收不到任务完成提醒。
        webPollTimer = setInterval(() => {
          if (document.hidden) return;
          const before = new Map(this.items.map((item) => [item.id, item.status]));
          void this.fetch({ silent: true }).then(() => {
            for (const task of this.items) {
              if (!isFinishedStatus(task.status)) continue;
              const previous = before.get(task.id);
              // 首次见到就已是终态的任务（历史任务）不通知。
              if (previous === undefined || isFinishedStatus(previous)) continue;
              taskFinishedListeners.forEach((fn) => fn(task));
            }
          });
        }, 3000);
        return;
      }
      const offUpdate = Events.On(TaskUpdate, (event: { data: Task }) => {
        if (event?.data) {
          this.upsert(event.data);
        }
      });
      const offFinished = Events.On(TaskFinished, (event: { data: Task }) => {
        if (event?.data) {
          this.upsert(event.data);
        }
      });
      offTaskUpdate = typeof offUpdate === "function" ? offUpdate : undefined;
      offTaskFinished = typeof offFinished === "function" ? offFinished : undefined;
    },
    stopEvents() {
      if (webPollTimer) {
        clearInterval(webPollTimer);
        webPollTimer = undefined;
      }
      offTaskUpdate?.();
      offTaskFinished?.();
      offTaskUpdate = undefined;
      offTaskFinished = undefined;
      this.bound = false;
    },
    async cancel(id: string) {
      await HyperVService.CancelTask(id);
    },
    async clearFinished() {
      const removed = await HyperVService.ClearFinishedTasks();
      this.items = this.items.filter(
        (task) =>
          task.status === "queued" || task.status === "running"
      );
      return removed;
    },
  },
});
