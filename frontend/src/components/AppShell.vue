<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, ref, watch, type Component } from "vue";
import { useRoute, useRouter } from "vue-router";
import { NIcon, useMessage, useNotification, type MenuOption } from "naive-ui";
import { Events } from "@wailsio/runtime";
import {
  AddCircleOutline,
  AlarmOutline,
  BuildOutline,
  CopyOutline,
  CubeOutline,
  DesktopOutline,
  DocumentTextOutline,
  GitNetworkOutline,
  GlobeOutline,
  GridOutline,
  ListOutline,
  MenuOutline,
  SettingsOutline,
  ShieldCheckmarkOutline,
  SwapHorizontalOutline,
  TvOutline,
} from "@vicons/ionicons5";
import { TaskFinished } from "../../bindings/events";
import { HyperVService, errorMessage, isBrowserMode, isWebMode, resetWebAuth, webLogout, webMe } from "../api";
import type { Task } from "../api";
import { useAppStore } from "../stores/app";
import { useVMStore } from "../stores/vms";
import { onWebTaskFinished, useTaskStore } from "../stores/tasks";
import { useSetupStore } from "../stores/setup";
import TitleBar from "./TitleBar.vue";
import RemoteDesktopLayer from "./RemoteDesktopLayer.vue";
import { useThemeStore, type ThemeMode } from "../stores/theme";
import {
  taskKindLabel,
  taskStatusLabel,
} from "../utils/format";

const route = useRoute();
const router = useRouter();
const message = useMessage();
const notification = useNotification();

const app = useAppStore();
const vmStore = useVMStore();
const taskStore = useTaskStore();
const setup = useSetupStore();
const themeStore = useThemeStore();
const initializing = ref(true);
/** 窄屏时侧栏收起为抽屉，由按钮打开。 */
const navOpen = ref(false);
const contentEl = ref<HTMLElement | null>(null);

function renderIcon(icon: Component) {
  return () => h(NIcon, null, { default: () => h(icon) });
}

const menuOptions = computed<MenuOption[]>(() => [
  {
    type: "group",
    label: "工作台",
    key: "group-workbench",
    children: [
      {
        label: "总览",
        key: "/",
        icon: renderIcon(GridOutline),
      },
    ],
  },
  {
    type: "group",
    label: "虚拟机",
    key: "group-vms",
    children: [
      {
        label: "虚拟机",
        key: "/vms",
        icon: renderIcon(DesktopOutline),
      },
      {
        label: "新建虚拟机",
        key: "/create",
        icon: renderIcon(AddCircleOutline),
      },
      {
        label: "克隆虚拟机",
        key: "/clone",
        icon: renderIcon(CopyOutline),
      },
      {
        label: "虚拟机模板",
        key: "/templates",
        icon: renderIcon(CubeOutline),
      },
      {
        label: "租期管理",
        key: "/leases",
        icon: renderIcon(AlarmOutline),
      },
      // 浏览器远程桌面依赖网页服务端的中转端点；桌面端用 VMConnect。
      ...(isBrowserMode
        ? [
            {
              label: "远程桌面",
              key: "/vms/console",
              icon: renderIcon(TvOutline),
            },
          ]
        : []),
      {
        label: () =>
          h("div", { class: "menu-label" }, [
            h("span", "任务队列"),
            taskStore.pendingCount > 0
              ? h("span", { class: "menu-badge" }, String(taskStore.pendingCount))
              : null,
          ]),
        key: "/tasks",
        icon: renderIcon(ListOutline),
      },
    ],
  },
  {
    type: "group",
    label: "网络",
    key: "group-network",
    children: [
      {
        label: "虚拟交换机",
        key: "/network",
        icon: renderIcon(GitNetworkOutline),
      },
      {
        label: "端口转发",
        key: "/portforward",
        icon: renderIcon(SwapHorizontalOutline),
      },
      {
        label: "内网穿透",
        key: "/tunnel",
        icon: renderIcon(GlobeOutline),
      },
    ],
  },
  {
    type: "group",
    label: "系统",
    key: "group-system",
    children: [
      {
        label: "环境检查",
        key: "/setup",
        icon: renderIcon(ShieldCheckmarkOutline),
      },
      {
        label: "主机与工具",
        key: "/host",
        icon: renderIcon(BuildOutline),
      },
      {
        label: "API 文档",
        key: "/api-docs",
        icon: renderIcon(DocumentTextOutline),
      },
      {
        label: "设置",
        key: "/settings",
        icon: renderIcon(SettingsOutline),
      },
    ],
  },
]);

const activeKey = computed(() => route.path);

function onMenuSelect(key: string) {
  navOpen.value = false;
  if (key !== route.path) {
    void router.push(key);
  }
}

// 切换页面时把滚动位置复位，否则从长列表跳设置页会落在中间。
watch(
  () => route.path,
  () => {
    contentEl.value?.scrollTo({ top: 0, behavior: "auto" });
  }
);

function notifyTaskFinished(task: Task) {
  const title = `${taskKindLabel(task.kind)} · ${taskStatusLabel(task.status)}`;
  const content =
    task.status === "failed"
      ? task.error || "任务执行失败，请查看任务日志"
      : `${task.target || task.id} ${taskStatusLabel(task.status)}`;
  if (task.status === "failed") {
    notification.error({ title, content, duration: 6500, keepAliveOnHover: true });
  } else if (task.status === "canceled") {
    notification.warning({ title, content, duration: 4000 });
  } else {
    notification.success({ title, content, duration: 3500 });
  }
  void vmStore.fetch({ silent: true, force: true });
}

let offTaskFinished: (() => void) | undefined;

function onUnauthorized() {
  if (isWebMode) {
    resetWebAuth();
    void router.replace("/login");
  }
}

async function logout() {
  await webLogout();
  await router.replace("/login");
}

onMounted(async () => {
  if (isWebMode) {
    try {
      await webMe();
    } catch {
      await router.replace("/login");
      return;
    }
  }

  taskStore.bindEvents();
  if (!isWebMode) {
    offTaskFinished = Events.On(TaskFinished, (event: { data: Task }) => {
      if (event?.data) {
        notifyTaskFinished(event.data);
      }
    });
  } else {
    // 浏览器没有 Wails 事件通道，由任务轮询在状态变为终态时回调。
    offTaskFinished = onWebTaskFinished((task) => notifyTaskFinished(task));
  }
  window.addEventListener("hvvm:unauthorized", onUnauthorized);

  try {
    // 首屏只等待基础数据；环境检查使用服务端缓存（软件启动时通常已经检查过），
    // 放到后台执行，避免登录后卡在"正在检查运行环境"几秒钟。
    await app.init();
    if (app.settings?.theme) {
      themeStore.setMode(app.settings.theme as ThemeMode);
    }
  } finally {
    initializing.value = false;
  }

  void (async () => {
    await setup.check();
    if (!setup.ready && !setup.skipped && route.path !== "/setup") {
      await router.replace("/setup");
    }
  })();

  void vmStore.fetch();
  void taskStore.fetch();
});

onUnmounted(() => {
  offTaskFinished?.();
  taskStore.stopEvents();
  window.removeEventListener("hvvm:unauthorized", onUnauthorized);
});

async function restartElevated() {
  try {
    await HyperVService.RestartElevated();
  } catch (err) {
    message.error(errorMessage(err));
  }
}
</script>

<template>
  <div class="app-root">
    <TitleBar v-if="!isBrowserMode" />
    <div class="shell">
    <button
      v-if="!navOpen"
      type="button"
      class="nav-toggle"
      aria-label="打开导航菜单"
      @click="navOpen = true"
    >
      <n-icon :component="MenuOutline" />
    </button>
    <div v-if="navOpen" class="nav-scrim" @click="navOpen = false"></div>
    <aside class="sidebar" :class="{ open: navOpen }">
      <div v-if="isBrowserMode" class="sidebar-brand">
        <img src="/logo.svg" class="brand-mark" alt="" />
        <div class="brand-text">
          <div class="brand-title">Hyper-V 虚拟机管理助手</div>
          <div class="brand-subtitle">网页控制台</div>
        </div>
      </div>

      <div class="sidebar-nav" :class="{ 'no-brand': !isBrowserMode }">
        <n-menu
          :options="menuOptions"
          :value="activeKey"
          :indent="16"
          :root-indent="12"
          @update:value="onMenuSelect"
        />
      </div>

      <div class="sidebar-footer">
        <button
          type="button"
          class="sidebar-host"
          aria-label="查看主机与工具"
          @click="router.push('/host')"
        >
          <span class="role-dot" :class="{ admin: app.isAdmin }"></span>
          <div class="sidebar-host-text">
            <div class="sidebar-host-name">{{ app.hostName }}</div>
            <div class="sidebar-host-address">本地 Hyper-V</div>
          </div>
        </button>
        <div class="sidebar-version">
          <span>v{{ app.appVersion || "0.1.0" }}</span>
          <span>{{ app.isAdmin ? "管理员" : "普通用户" }}</span>
        </div>
        <n-button v-if="isWebMode" size="tiny" quaternary style="margin-top: 8px" @click="logout">
          退出登录
        </n-button>
      </div>
    </aside>

    <main class="main">
      <div v-if="app.loaded && !app.isAdmin" class="admin-banner">
        <span>
          当前进程不是以管理员身份运行。查看虚拟机可能受限，启动 / 克隆 / 新建 / 删除等操作会失败。
        </span>
        <span class="spacer"></span>
        <n-button v-if="!isBrowserMode" size="tiny" type="warning" ghost @click="restartElevated">
          以管理员身份重启
        </n-button>
      </div>

      <div v-if="app.loading" class="app-loading-bar">
        <n-progress :percentage="100" :show-indicator="false" status="info" processing />
      </div>

      <div ref="contentEl" class="content">
        <div class="page">
          <n-alert
            v-if="app.error"
            type="error"
            class="inline-error"
            :title="'初始化失败'"
            closable
          >
            {{ app.error }}
          </n-alert>
          <router-view v-slot="{ Component }">
            <transition name="page" mode="out-in">
              <component :is="Component" :key="route.fullPath" />
            </transition>
          </router-view>
        </div>
      </div>
    </main>

    </div>

    <RemoteDesktopLayer />

    <div v-if="initializing" class="boot-screen">
      <img src="/logo.svg" class="boot-mark" alt="" />
      <div class="boot-title">正在加载管理界面</div>
      <div class="boot-desc">
        登录状态确认后直接进入；环境检查会在后台复用上次结果，只有需要时才重新检测。
      </div>
      <n-spin size="small" />
    </div>
  </div>
</template>

<style scoped>
.app-root {
  height: 100vh;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--border-soft);
}

.shell {
  flex: 1;
  min-height: 0;
  height: auto;
}

/* 桌面端标题栏已经展示应用名称，侧栏不再重复品牌块；网页端没有标题栏，保留品牌。 */
.sidebar-nav.no-brand {
  padding-top: 12px;
}

/* 侧栏底部的主机卡片现在是可点按钮，去掉按钮默认外观。 */
.sidebar-host {
  width: 100%;
  font: inherit;
  text-align: left;
}

/* 窄屏：侧栏变成可收起的抽屉，内容区占满宽度。 */
.nav-toggle {
  display: none;
}

.nav-scrim {
  display: none;
}

/* 路由切换淡入：与 .page 动画叠加会更自然，但避免双重位移，这里只做透明度。 */
.page-enter-active,
.page-leave-active {
  transition: opacity var(--dur-fast) var(--ease-in-out);
}

.page-enter-from,
.page-leave-to {
  opacity: 0;
}

.boot-screen {
  position: fixed;
  inset: 0;
  z-index: 100;
  background: var(--bg);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.boot-mark {
  width: 46px;
  height: 46px;
  border-radius: 12px;
  background: var(--primary);
  color: #fff;
  font-weight: 700;
  font-size: 19px;
  display: flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 8px;
  box-shadow: inset 0 -2px 0 rgba(0, 0, 0, 0.16);
}

.boot-title {
  font-size: 15px;
  font-weight: 600;
  color: var(--text-strong);
}

.boot-desc {
  font-size: 12px;
  color: var(--muted);
  margin-bottom: 12px;
}

.app-loading-bar {
  height: 2px;
  overflow: hidden;
  margin-bottom: -2px;
}

.app-loading-bar :deep(.n-progress .n-progress-graph-line-fill) {
  border-radius: 0;
}

@media (max-width: 900px) {
  .nav-toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    position: fixed;
    top: 10px;
    left: 10px;
    z-index: 95;
    width: 34px;
    height: 34px;
    border-radius: 9px;
    border: 1px solid var(--border);
    background: var(--panel);
    color: var(--text-2);
    cursor: pointer;
    transition: background var(--dur-fast) var(--ease-in-out);
  }
  .nav-toggle:hover {
    background: var(--panel-hover);
  }
  .nav-scrim {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 98;
    background: rgba(8, 10, 14, 0.5);
    backdrop-filter: blur(2px);
  }
  .sidebar {
    position: fixed;
    top: 0;
    bottom: 0;
    left: 0;
    z-index: 99;
    width: 272px;
    flex-basis: 272px;
    transform: translateX(-100%);
    transition: transform var(--dur-base) var(--ease-out);
    box-shadow: var(--shadow-panel);
  }
  .sidebar.open {
    transform: none;
  }
  .content {
    padding: 12px 14px 32px;
  }
}
</style>
