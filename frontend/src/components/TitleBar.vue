<script setup lang="ts">
import { computed, ref } from "vue";
import { Browser, Window } from "@wailsio/runtime";
import { NIcon, useMessage } from "naive-ui";
import {
  CloseOutline,
  OpenOutline,
  RemoveOutline,
  SquareOutline,
} from "@vicons/ionicons5";
import { errorMessage } from "../api";
import { useAppStore } from "../stores/app";

const win = Window;
const app = useAppStore();
const message = useMessage();

const toggling = ref(false);
const running = computed(() => app.api?.running === true);
const port = computed(() => app.settings?.web.port ?? 17890);
const serverLabel = computed(() => (running.value ? `服务端 ${port.value}` : "启动服务端"));
const serverAddress = computed(() => {
  const address = app.api?.address || `127.0.0.1:${port.value}`;
  return address.replace("0.0.0.0", "127.0.0.1").replace("[::]", "127.0.0.1");
});

async function toggleServer() {
  if (!app.settings || toggling.value) return;
  toggling.value = true;
  try {
    const enabled = !running.value;
    await app.setWebServerEnabled(enabled);
    message.success(enabled ? "网页服务端已启动，可在浏览器中同时使用" : "网页服务端已停止");
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    toggling.value = false;
  }
}

async function openServer() {
  try {
    await Browser.OpenURL(`http://${serverAddress.value}`);
  } catch {
    window.open(`http://${serverAddress.value}`, "_blank");
  }
}

async function minimise() {
  try {
    await win.Minimise();
  } catch {
    // ignore
  }
}

async function toggleMaximise() {
  try {
    await win.ToggleMaximise();
  } catch {
    // ignore
  }
}

async function close() {
  try {
    await win.Close();
  } catch {
    // ignore
  }
}
</script>

<template>
  <div class="titlebar">
    <div class="titlebar-brand">
      <img src="/logo.svg" alt="" class="titlebar-logo" />
      <span>Hyper-V 虚拟机管理助手</span>
    </div>

    <div class="titlebar-server">
      <button
        type="button"
        class="server-toggle"
        :class="{ on: running }"
        :disabled="toggling"
        :title="running ? '点击停止网页服务端' : '点击启动网页服务端'"
        @click="toggleServer"
      >
        <span class="server-dot" :class="{ on: running }"></span>
        <span>{{ serverLabel }}</span>
      </button>
      <button
        v-if="running"
        type="button"
        class="titlebar-btn server-open"
        title="在浏览器中打开"
        @click="openServer"
      >
        <n-icon :component="OpenOutline" :size="14" />
      </button>
    </div>

    <div class="titlebar-actions">
      <button class="titlebar-btn" title="最小化" @click="minimise">
        <n-icon :component="RemoveOutline" :size="15" />
      </button>
      <button class="titlebar-btn" title="最大化 / 还原" @click="toggleMaximise">
        <n-icon :component="SquareOutline" :size="13" />
      </button>
      <button class="titlebar-btn close" title="关闭" @click="close">
        <n-icon :component="CloseOutline" :size="16" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.titlebar {
  height: 36px;
  flex: 0 0 36px;
  display: flex;
  align-items: center;
  background: var(--bg-sidebar);
  border-bottom: 1px solid var(--border-soft);
  --wails-draggable: drag;
  user-select: none;
}

.titlebar-brand {
  display: flex;
  align-items: center;
  gap: 9px;
  padding-left: 12px;
  font-size: 12px;
  font-weight: 500;
  color: var(--text-soft);
  min-width: 0;
}

.titlebar-logo {
  width: 20px;
  height: 20px;
  border-radius: 5px;
}

.titlebar-server {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 2px;
  height: 100%;
  --wails-draggable: no-drag;
}

.server-toggle {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 24px;
  padding: 0 9px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--muted);
  font-size: 11.5px;
  cursor: pointer;
  transition: background 0.12s ease, color 0.12s ease, border-color 0.12s ease;
}

.server-toggle:hover {
  background: var(--panel-hover);
  color: var(--text-2);
}

.server-toggle.on {
  color: var(--text-2);
  border-color: var(--ok-border);
  background: var(--ok-surface);
}

.server-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--muted);
}

.server-dot.on {
  background: var(--success);
  box-shadow: 0 0 0 3px rgba(73, 199, 139, 0.14);
}

.server-open {
  width: 30px;
  height: 26px;
  border-radius: 6px;
}

.titlebar-actions {
  display: flex;
  height: 100%;
  margin-left: 4px;
  --wails-draggable: no-drag;
}

.titlebar-btn {
  width: 46px;
  height: 100%;
  border: none;
  background: transparent;
  color: var(--text-soft);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.12s ease, color 0.12s ease;
}

.titlebar-btn:hover {
  background: var(--panel-hover);
  color: var(--text-strong);
}

.titlebar-btn.close:hover {
  background: #d64545;
  color: #fff;
}
</style>
