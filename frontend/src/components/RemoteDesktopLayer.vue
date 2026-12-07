<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ChevronDownOutline, CloseOutline, TvOutline } from "@vicons/ionicons5";
import RemoteDesktopWindow from "./RemoteDesktopWindow.vue";
import { useRdpSessionStore } from "../stores/rdpSessions";

const store = useRdpSessionStore();
const expanded = ref(false);

onMounted(() => {
  void store.loadCredentials();
});

function statusLabel(id: string): string {
  const status = store.statuses[id];
  if (!status) return "未连接";
  return status.text;
}

function connectedOf(id: string): boolean {
  return Boolean(store.statuses[id]?.connected);
}

const title = computed(() =>
  store.connectedCount > 0
    ? `远程桌面会话：${store.connectedCount}/${store.count} 已连接`
    : `远程桌面会话：${store.count} 个`
);
</script>

<template>
  <div class="rdp-layer">
    <RemoteDesktopWindow
      v-for="win in store.windows"
      :key="win.id"
      :vm="win.vm"
      :saved="store.credentials[win.vm.name]"
      :initial="{ x: win.x, y: win.y, width: win.width, height: win.height }"
      :z-index="win.z"
      :minimized="win.minimized"
      @close="store.close(win.id)"
      @focus="store.focus(win.id)"
      @minimize="store.minimize(win.id)"
      @restore="store.restore(win.id)"
      @status="store.setStatus(win.id, $event)"
      @connected="store.loadCredentials()"
    />

    <div v-if="store.count" class="rdp-dock">
      <button
        v-if="!expanded"
        type="button"
        class="dock-bubble"
        :title="title"
        @click="expanded = true"
      >
        <n-icon :component="TvOutline" :size="18" />
        <span class="dock-count">{{ store.count }}</span>
        <span v-if="store.connectedCount" class="dock-live"></span>
      </button>

      <div v-else class="dock-panel">
        <div class="dock-header">
          <span>{{ title }}</span>
          <button type="button" class="dock-icon-btn" title="收起" @click="expanded = false">
            <n-icon :component="ChevronDownOutline" />
          </button>
        </div>
        <div class="dock-list">
          <div
            v-for="win in store.windows"
            :key="win.id"
            class="dock-item"
            :class="{ active: connectedOf(win.id) }"
            @click="store.restore(win.id)"
          >
            <span class="dock-dot" :class="{ on: connectedOf(win.id) }"></span>
            <div class="dock-item-text">
              <div class="dock-item-name">{{ win.vm.name }}</div>
              <div class="dock-item-status">{{ statusLabel(win.id) }}</div>
            </div>
            <button
              type="button"
              class="dock-icon-btn"
              title="关闭这个会话"
              @click.stop="store.close(win.id)"
            >
              <n-icon :component="CloseOutline" />
            </button>
          </div>
        </div>
        <div class="dock-footer">
          <span class="dock-hint">点击任意会话可展开并置顶</span>
          <button type="button" class="dock-close-all" @click="store.closeAll()">全部关闭</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.rdp-layer {
  position: relative;
}

.rdp-dock {
  position: fixed;
  right: 18px;
  bottom: 18px;
  z-index: 1650;
}

.dock-bubble {
  position: relative;
  width: 44px;
  height: 44px;
  border-radius: 50%;
  border: 1px solid var(--border);
  background: var(--panel);
  color: var(--text-strong);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  box-shadow: 0 8px 22px rgba(0, 0, 0, 0.35);
}

.dock-bubble:hover {
  background: var(--panel-hover);
}

.dock-count {
  position: absolute;
  top: -4px;
  right: -4px;
  min-width: 18px;
  height: 18px;
  padding: 0 4px;
  border-radius: 9px;
  background: var(--primary, #4f8cff);
  color: #fff;
  font-size: 10px;
  font-weight: 600;
  display: flex;
  align-items: center;
  justify-content: center;
}

.dock-live {
  position: absolute;
  bottom: 2px;
  right: 2px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #49c78b;
  border: 2px solid var(--panel);
}

.dock-panel {
  width: 276px;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 12px;
  box-shadow: 0 18px 46px rgba(0, 0, 0, 0.4);
  overflow: hidden;
}

.dock-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 12px;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-strong);
  border-bottom: 1px solid var(--border);
}

.dock-list {
  max-height: 260px;
  overflow: auto;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dock-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 8px;
  border-radius: 8px;
  cursor: pointer;
}

.dock-item:hover {
  background: var(--panel-hover);
}

.dock-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #6b7280;
  flex: none;
}

.dock-dot.on {
  background: #49c78b;
}

.dock-item-text {
  flex: 1;
  min-width: 0;
}

.dock-item-name {
  font-size: 12px;
  color: var(--text-strong);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dock-item-status {
  font-size: 10.5px;
  color: var(--muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dock-icon-btn {
  width: 24px;
  height: 24px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--text-2);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.dock-icon-btn:hover {
  background: rgba(255, 255, 255, 0.08);
}

.dock-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  border-top: 1px solid var(--border);
}

.dock-hint {
  font-size: 10.5px;
  color: var(--muted);
}

.dock-close-all {
  border: none;
  background: transparent;
  color: var(--danger, #ef6464);
  font-size: 11px;
  cursor: pointer;
}

.dock-close-all:hover {
  text-decoration: underline;
}
</style>
