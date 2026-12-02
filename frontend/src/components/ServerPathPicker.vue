<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useMessage } from "naive-ui";
import {
  ArrowUpOutline,
  FolderOpenOutline,
  DocumentOutline,
  RefreshOutline,
} from "@vicons/ionicons5";
import { listDirectory, type DirectoryEntry } from "../api";

const props = withDefaults(
  defineProps<{
    show: boolean;
    title?: string;
    mode?: "directory" | "file";
    initialPath?: string;
    extensions?: string[];
  }>(),
  {
    title: "选择目录",
    mode: "directory",
    initialPath: "",
    extensions: () => [],
  }
);

const emit = defineEmits<{
  (event: "update:show", value: boolean): void;
  (event: "select", value: string): void;
}>();

const message = useMessage();
const path = ref("");
const parent = ref("");
const entries = ref<DirectoryEntry[]>([]);
const loading = ref(false);
const error = ref("");
const selected = ref("");
/** 最近一次成功读取的目录，用于“确认”按钮与错误恢复。 */
const lastGoodPath = ref("");

const visibleEntries = computed(() => {
  const list = entries.value
    .filter((entry) => !entry.name.startsWith("$") && entry.name !== "System Volume Information")
    .filter((entry) => {
      if (entry.isDir) return true;
      if (props.mode !== "file") return false;
      if (props.extensions.length === 0) return true;
      const lower = entry.name.toLowerCase();
      return props.extensions.some((ext) => lower.endsWith(ext.toLowerCase()));
    });
  return list.sort((a, b) => {
    if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
    return a.name.localeCompare(b.name, "zh-CN");
  });
});

const canConfirm = computed(() =>
  props.mode === "directory" ? Boolean(path.value) : Boolean(selected.value)
);

function close() {
  emit("update:show", false);
}

function formatBytes(size: number | undefined): string {
  if (!size || size <= 0) return "";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = size;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value.toFixed(value >= 10 || index === 0 ? 0 : 1)} ${units[index]}`;
}

async function load(target: string) {
  loading.value = true;
  error.value = "";
  try {
    // 空路径表示“列出盘符”，供用户先选磁盘再逐级进入。
    const listing = await listDirectory(target.trim());
    if (!listing) {
      error.value = "当前环境不支持目录浏览，请直接输入路径";
      return;
    }
    path.value = listing.path;
    parent.value = listing.parent;
    entries.value = listing.entries ?? [];
    selected.value = "";
    if (props.mode === "directory" && listing.path) {
      lastGoodPath.value = listing.path;
    }
  } catch (err) {
    const text = err instanceof Error ? err.message : String(err);
    error.value = friendlyListError(text);
    // 读取失败时清空列表，避免旧目录内容与新输入路径不一致造成误解。
    entries.value = [];
    selected.value = "";
  } finally {
    loading.value = false;
  }
}

/** 把后端原始错误（含英文）翻译成可执行的中文提示。 */
function friendlyListError(text: string): string {
  if (/permission|access is denied|拒绝访问/i.test(text)) {
    return "没有权限访问该目录。请换一个位置，或用管理员身份运行后再试。";
  }
  if (/not exist|cannot find|找不到|系统找不到/i.test(text)) {
    return "这个路径不存在。请检查盘符和目录名是否拼写正确。";
  }
  if (/not a directory|路径不是目录/i.test(text)) {
    return "这个路径是一个文件，不是目录。请选择目录，或改用文件选择模式。";
  }
  if (/The filename, directory name|参数错误|invalid/i.test(text)) {
    return "路径格式不正确。Windows 路径需要类似 D:\\VMs 的形式。";
  }
  return text;
}

function enter(entry: DirectoryEntry) {
  if (entry.isDir) {
    void load(entry.path);
    return;
  }
  selected.value = entry.path;
}

/** 盘符根目录的上一级是盘符列表，这样可以重新选磁盘。 */
function goUp() {
  if (parent.value) {
    void load(parent.value);
    return;
  }
  if (path.value) {
    void load("");
  }
}

function goDrives() {
  void load("");
}

function confirm() {
  const value = props.mode === "directory" ? path.value : selected.value;
  if (!value) {
    message.warning(props.mode === "directory" ? "请先进入一个目录" : "请选择一个文件");
    return;
  }
  emit("select", value);
  close();
}

watch(
  () => props.show,
  (value) => {
    if (!value) return;
    const start =
      props.initialPath.trim() ||
      window.localStorage.getItem("hvvm:last-path") ||
      "";
    void load(start);
  }
);

watch(path, (value) => {
  if (value) {
    window.localStorage.setItem("hvvm:last-path", value);
  }
});
</script>

<template>
  <n-modal
    :show="show"
    preset="card"
    :title="title"
    style="width: 720px"
    @update:show="emit('update:show', $event)"
  >
    <div class="picker-toolbar">
      <n-button size="small" :disabled="!parent" @click="goUp">
        <template #icon>
          <n-icon :component="ArrowUpOutline" />
        </template>
        上一级
      </n-button>
      <n-input
        v-model:value="path"
        size="small"
        placeholder="输入绝对路径后回车"
        @keyup.enter="load(path)"
      />
      <n-button size="small" :loading="loading" @click="load(path)">
        <template #icon>
          <n-icon :component="RefreshOutline" />
        </template>
        打开
      </n-button>
    </div>

    <n-alert v-if="error" type="warning" :show-icon="true" style="margin-bottom: 10px">
      {{ error }}
    </n-alert>

    <div class="picker-list">
      <div v-if="loading" class="picker-empty">正在读取目录…</div>
      <div v-else-if="visibleEntries.length === 0" class="picker-empty">
        {{ path ? (mode === "file" ? "这个目录里没有匹配的文件" : "这个目录是空的") : "没有找到可用的磁盘" }}
      </div>
      <button
        v-for="entry in visibleEntries"
        :key="entry.path"
        type="button"
        class="picker-row"
        :class="{ selected: selected === entry.path }"
        @click="enter(entry)"
        @dblclick="enter(entry)"
      >
        <n-icon
          :component="entry.isDir ? FolderOpenOutline : DocumentOutline"
          class="picker-icon"
          :class="{ dir: entry.isDir }"
        />
        <span class="picker-name">{{ entry.name }}</span>
        <span class="picker-size">{{ entry.isDir ? "" : formatBytes(entry.size) }}</span>
      </button>
    </div>

    <div class="picker-hint">
      <template v-if="mode === 'directory'">
        当前选择：<span class="mono-text">{{ path || "—" }}</span>
      </template>
      <template v-else>
        已选文件：<span class="mono-text">{{ selected || "未选择" }}</span>
      </template>
    </div>

    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="close">取消</n-button>
        <n-button size="small" type="primary" :disabled="!canConfirm" @click="confirm">
          {{ mode === "directory" ? "选择此目录" : "选择此文件" }}
        </n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<style scoped>
.picker-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.picker-toolbar :deep(.n-input) {
  flex: 1;
}

.picker-list {
  height: 360px;
  overflow-y: auto;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
  padding: 4px;
}

.picker-row {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  border: none;
  background: transparent;
  color: var(--text-2);
  text-align: left;
  padding: 7px 9px;
  border-radius: 6px;
  cursor: pointer;
  font-size: 12.5px;
}

.picker-row:hover {
  background: var(--panel-hover);
}

.picker-row.selected {
  background: var(--chip-blue-bg);
  color: var(--chip-blue-fg);
}

.picker-icon {
  color: var(--muted);
  flex: 0 0 auto;
}

.picker-icon.dir {
  color: var(--primary);
}

.picker-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.picker-size {
  flex: 0 0 auto;
  font-size: 11px;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}

.picker-empty {
  padding: 36px 16px;
  text-align: center;
  color: var(--muted);
  font-size: 12px;
}

.picker-hint {
  margin-top: 10px;
  font-size: 12px;
  color: var(--muted);
  word-break: break-all;
}
</style>
