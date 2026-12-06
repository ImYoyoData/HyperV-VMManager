<script setup lang="ts">
import { computed, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  NButton,
  NIcon,
 NProgress,
  NSpace,
  useDialog,
  useMessage,
  type DataTableColumns,
} from "naive-ui";
import {
  AlertCircleOutline,
  CheckmarkCircleOutline,
  CopyOutline,
  DownloadOutline,
  RefreshOutline,
  SyncOutline,
  TimeOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import StatCard from "../components/StatCard.vue";
import TaskKindTag from "../components/TaskKindTag.vue";
import TaskStatusTag from "../components/TaskStatusTag.vue";
import { HyperVService, errorMessage } from "../api";
import type { Task } from "../api";
import { useTaskStore } from "../stores/tasks";
import { copyText } from "../utils/clipboard";
import { formatDateTime, formatTimeOnly, isPendingStatus } from "../utils/format";
import {
  adaptColumns,
  pageSizeForView,
  responsive,
  tableScrollX,
  useViewport,
} from "../utils/responsive";

const message = useMessage();
const dialog = useDialog();
const taskStore = useTaskStore();

const selectedId = ref("");
const showDetail = ref(false);
const logBox = ref<HTMLElement | null>(null);
// 用集合而不是单个字符串：同时取消多个任务时，单值会被后一个覆盖，
// 前一个按钮的 loading 会提前消失，用户可以重复点击。
const canceling = ref<Set<string>>(new Set());
const clearing = ref(false);
/** 用户往上滚看日志时暂停自动跟随，避免被新日志拽回底部。 */
const followLogs = ref(true);
const detailLoading = ref(false);
const detailError = ref("");

// ---------- 筛选 ----------
type StatusFilter = "all" | "pending" | "succeeded" | "failed" | "canceled";
const statusFilter = ref<StatusFilter>("all");
const kindFilter = ref<string>("");
const search = ref("");

const statusFilters: { value: StatusFilter; label: string }[] = [
  { value: "all", label: "全部" },
  { value: "pending", label: "进行中" },
  { value: "succeeded", label: "已完成" },
  { value: "failed", label: "失败" },
  { value: "canceled", label: "已取消" },
];

const kindOptions = [
  { label: "全部类型", value: "" },
  { label: "新建", value: "create" },
  { label: "克隆", value: "clone" },
  { label: "编辑", value: "edit" },
  { label: "删除", value: "delete" },
  { label: "电源", value: "power" },
];

const filteredTasks = computed(() => {
  const keyword = search.value.trim().toLowerCase();
  return taskStore.items.filter((task) => {
    if (statusFilter.value !== "all") {
      if (statusFilter.value === "pending") {
        if (!isPendingStatus(task.status)) return false;
      } else if (task.status !== statusFilter.value) {
        return false;
      }
    }
    if (kindFilter.value !== "" && task.kind !== kindFilter.value) return false;
    if (keyword) {
      const haystack = `${task.id} ${task.target} ${task.step} ${task.error ?? ""}`.toLowerCase();
      if (!haystack.includes(keyword)) return false;
    }
    return true;
  });
});

const selectedTask = computed(
  () => taskStore.items.find((task) => task.id === selectedId.value) ?? null
);

const stats = computed(() => ({
  queued: taskStore.items.filter((task) => task.status === "queued").length,
  running: taskStore.items.filter((task) => task.status === "running").length,
  succeeded: taskStore.items.filter((task) => task.status === "succeeded").length,
  failed: taskStore.items.filter((task) => task.status === "failed").length,
}));

/** 已结束、可被“清空”的任务数量。 */
const finishedCount = computed(
  () =>
    taskStore.items.filter(
      (task) =>
        task.status === "succeeded" ||
        task.status === "failed" ||
        task.status === "canceled"
    ).length
);

const { view } = useViewport();
const tableScrollWidth = computed(() => tableScrollX(view.value, 1120));
const tablePagination = computed(() => ({
  pageSize: pageSizeForView(view.value),
  showSizePicker: view.value !== "mobile",
  pageSizes: view.value === "mobile" ? [10, 20] : [10, 20, 30, 50, 100],
}));

/** 运行中的任务用不确定进度条，避免停在某个百分比看起来像卡死。 */
function isUndetermined(task: Task): boolean {
  return task.status === "running" && task.progress <= 1;
}

/** 任务 ID 形如 T20261227144722DD2CF7，只展示最后 8 位便于识读。 */
function shortTaskID(id: string): string {
  if (id.length <= 10) return id;
  return `…${id.slice(-8)}`;
}

function progressStatus(task: Task): "default" | "success" | "error" | "info" | "warning" {
  switch (task.status) {
    case "running":
      return "info";
    case "succeeded":
      return "success";
    case "failed":
      return "error";
    case "canceled":
      return "warning";
    default:
      return "default";
  }
}

/** 已运行时长（秒），只对运行中任务有意义。 */
function elapsedText(task: Task): string {
  if (!task.startedAt) return "";
  const start = new Date(task.startedAt).getTime();
  const end = task.finishedAt ? new Date(task.finishedAt).getTime() : Date.now();
  if (!Number.isFinite(start)) return "";
  const seconds = Math.max(0, Math.round((end - start) / 1000));
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} 分 ${seconds % 60} 秒`;
  return `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分`;
}

const columns: DataTableColumns<Task> = [
  responsive(
    {
    title: "任务 ID",
    key: "id",
    width: 132,
    fixed: "left" as const,
    ellipsis: { tooltip: true },
    render: (row) =>
      h(
        "span",
        { class: "mono-text task-id", title: row.id },
        // 时间前缀对用户没有信息量，只显示末尾的短标识，完整值靠悬浮提示。
        shortTaskID(row.id)
      ),
    },
    { hideOnMobile: true }
  ),
  {
    title: "类型",
    key: "kind",
    width: 68,
    render: (row) => h(TaskKindTag, { kind: row.kind }),
  },
  {
    title: "目标",
    key: "target",
    width: 128,
    ellipsis: { tooltip: true },
    render: (row) => h("span", { class: "cell-strong" }, row.target || "—"),
  },
  {
    title: "状态",
    key: "status",
    width: 84,
    render: (row) => h(TaskStatusTag, { status: row.status }),
  },
  {
    title: "进度",
    key: "progress",
    width: 138,
    render: (row) =>
      h(NProgress, {
        type: "line",
        percentage: row.progress,
        status: progressStatus(row),
        height: 6,
        // 刚开始执行的长任务用不确定动画，避免看起来停在 0%。
        indicatorPlacement: "inside",
        showIndicator: !isUndetermined(row),
        processing: row.status === "running",
      }),
  },
  {
    title: "当前步骤 / 失败原因",
    key: "step",
    width: 220,
    ellipsis: { tooltip: true },
    render: (row) => {
      if (row.status === "failed" && row.error) {
        return h("span", { class: "cell-error" }, row.error);
      }
      const text = row.step || "—";
      return h("span", { class: "cell-muted" }, text);
    },
  },
  responsive(
    {
      title: "耗时",
      key: "elapsed",
      width: 96,
      render: (row) => h("span", { class: "cell-muted" }, elapsedText(row) || "—"),
    },
    { hideOnTablet: true }
  ),
  responsive(
    {
      title: "创建时间",
      key: "createdAt",
      width: 140,
      render: (row) => h("span", { class: "cell-muted" }, formatDateTime(row.createdAt)),
    },
    { hideOnTablet: true }
  ),
  {
    title: "操作",
    key: "actions",
    width: 132,
    align: "right",
    fixed: "right",
    render: (row) =>
      h(
        NSpace,
        { justify: "end", size: 4, wrap: false },
        {
          default: () => [
            h(
              NButton,
              { size: "tiny", quaternary: true, onClick: () => openDetail(row.id) },
              { default: () => "日志" }
            ),
            isPendingStatus(row.status)
              ? h(
                  NButton,
                  {
                    size: "tiny",
                    tertiary: true,
                    type: "error",
                    loading: canceling.value.has(row.id),
                    onClick: () => cancelTask(row),
                  },
                  { default: () => "取消" }
                )
              : null,
          ],
        }
      ),
  },
];

const displayColumns = computed(() => adaptColumns(columns, view.value));

function clearFilters() {
  search.value = "";
  statusFilter.value = "all";
  kindFilter.value = "";
}

function openDetail(id: string) {
  selectedId.value = id;
  showDetail.value = true;
  detailError.value = "";
  followLogs.value = true;
  void nextTick(scrollLogs);
  // 列表只带最近 20 条日志，这里补全完整日志。
  detailLoading.value = true;
  void HyperVService.GetTask(id)
    .then((task) => {
      if (task) {
        taskStore.upsert(task);
        void nextTick(scrollLogs);
      }
    })
    .catch((err) => {
      detailError.value = errorMessage(err);
    })
    .finally(() => {
      detailLoading.value = false;
    });
}

function reloadDetail() {
  if (selectedId.value) openDetail(selectedId.value);
}

function cancelTask(task: Task) {
  dialog.warning({
    title: "取消任务",
    content: `确定取消「${task.target || task.id}」吗？\n\n如果任务已经在写磁盘，可能留下部分文件或半成品虚拟机，需要手动清理。`,
    positiveText: "取消任务",
    negativeText: "继续等待",
    onPositiveClick: async () => {
      canceling.value = new Set(canceling.value).add(task.id);
      try {
        await taskStore.cancel(task.id);
        // 这只是“请求已发送”，任务真正停下需要 worker 响应。
        message.info(`取消请求已发送，等待任务 ${task.id} 停止`);
        await taskStore.fetch({ silent: true });
      } catch (err) {
        message.error(errorMessage(err));
      } finally {
        const next = new Set(canceling.value);
        next.delete(task.id);
        canceling.value = next;
      }
    },
  });
}

function clearFinished() {
  if (finishedCount.value === 0) {
    message.info("当前没有已结束的任务需要清理");
    return;
  }
  dialog.warning({
    title: "清空已结束任务",
    content: `将删除 ${finishedCount.value} 条已结束任务记录（含失败任务的日志），此操作不可撤销。`,
    positiveText: `删除 ${finishedCount.value} 条记录`,
    negativeText: "取消",
    onPositiveClick: async () => {
      clearing.value = true;
      try {
        const removed = await taskStore.clearFinished();
        // 详情抽屉里的任务可能已被删除，及时收起避免空白面板。
        if (selectedId.value && !taskStore.items.some((t) => t.id === selectedId.value)) {
          showDetail.value = false;
          selectedId.value = "";
        }
        message.success(`已清理 ${removed} 个已结束任务`);
      } catch (err) {
        message.error(errorMessage(err));
      } finally {
        clearing.value = false;
      }
    },
  });
}

async function refresh() {
  await taskStore.fetch();
}

function scrollLogs() {
  if (!followLogs.value) return;
  const box = logBox.value;
  if (box) box.scrollTop = box.scrollHeight;
}

/** 用户手动上滚时关闭跟随；滚回底部附近时重新开启。 */
function onLogScroll() {
  const box = logBox.value;
  if (!box) return;
  const distance = box.scrollHeight - box.scrollTop - box.clientHeight;
  followLogs.value = distance < 32;
}

async function copyLogs() {
  const task = selectedTask.value;
  if (!task) return;
  const text = [
    `# 任务 ${task.id}（${task.kind} / ${task.status}）`,
    `# 目标：${task.target}　进度：${task.progress}%　步骤：${task.step || "—"}`,
    task.error ? `# 错误：${task.error}` : "",
    "",
    ...(task.logs ?? []).map((log) => `[${log.time}] [${log.level}] ${log.message}`),
  ]
    .filter((line, index) => line !== "" || index > 3)
    .join("\n");
  if (await copyText(text)) {
    message.success("日志已复制");
  } else {
    message.warning("无法访问剪贴板，请手动选择复制");
  }
}

function downloadLogs() {
  const task = selectedTask.value;
  if (!task) return;
  const text = (task.logs ?? [])
    .map((log) => `[${log.time}] [${log.level}] ${log.message}`)
    .join("\n");
  const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = `${task.id}.log`;
  document.body.appendChild(anchor);
  anchor.click();
  document.body.removeChild(anchor);
  URL.revokeObjectURL(url);
  message.success("日志文件已开始下载");
}

async function copyTaskId() {
  const task = selectedTask.value;
  if (!task) return;
  if (await copyText(task.id)) message.success("任务 ID 已复制");
  else message.warning("无法访问剪贴板");
}

/** 日志被后端截断时给出明确说明，避免用户以为日志就这么多。 */
const logTruncatedHint = computed(() =>
  (selectedTask.value?.logs?.length ?? 0) >= 300
    ? "仅保留最近 300 条日志"
    : ""
);

watch(
  () => selectedTask.value?.logs?.length,
  () => {
    if (showDetail.value) void nextTick(scrollLogs);
  }
);

// 任务被清空或裁剪后收起抽屉，避免出现空白详情面板。
watch(
  () => selectedTask.value,
  (task) => {
    if (showDetail.value && !task) {
      showDetail.value = false;
      selectedId.value = "";
    }
  }
);

onMounted(() => {
  void taskStore.fetch();
});

onBeforeUnmount(() => {
  // 抽屉关闭后不再需要跟随状态。
  followLogs.value = false;
});
</script>

<template>
  <PageHeader title="任务队列" subtitle="不同虚拟机并行执行，同一虚拟机内按顺序执行">
    <n-button size="small" :loading="taskStore.loading" @click="refresh">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      刷新
    </n-button>
    <n-button
      size="small"
      :loading="clearing"
      :disabled="finishedCount === 0"
      @click="clearFinished"
    >
      清空已结束{{ finishedCount > 0 ? `（${finishedCount}）` : "" }}
    </n-button>
  </PageHeader>

  <n-alert v-if="taskStore.error" type="error" class="inline-error" title="读取任务失败">
    {{ taskStore.error }}
  </n-alert>

  <div class="stat-grid">
    <StatCard label="排队中" :value="stats.queued" hint="等待执行的任务" tone="blue">
      <template #icon><n-icon :component="TimeOutline" /></template>
    </StatCard>
    <StatCard label="执行中" :value="stats.running" hint="当前正在执行" tone="amber">
      <template #icon><n-icon :component="SyncOutline" /></template>
    </StatCard>
    <StatCard label="已完成" :value="stats.succeeded" hint="最近 200 条任务内" tone="green">
      <template #icon><n-icon :component="CheckmarkCircleOutline" /></template>
    </StatCard>
    <StatCard label="失败" :value="stats.failed" hint="展开日志查看原因" tone="violet">
      <template #icon><n-icon :component="AlertCircleOutline" /></template>
    </StatCard>
  </div>

  <div class="panel table-panel">
    <div class="toolbar task-toolbar">
      <n-input
        v-model:value="search"
        size="small"
        clearable
        placeholder="搜索任务 ID、虚拟机名、步骤或错误"
        style="max-width: 300px"
      />
      <n-select
        v-model:value="kindFilter"
        size="small"
        :options="kindOptions"
        style="width: 128px"
      />
      <div class="filter-chips">
        <button
          v-for="item in statusFilters"
          :key="item.value"
          type="button"
          class="filter-chip"
          :class="{ active: statusFilter === item.value }"
          @click="statusFilter = item.value"
        >
          {{ item.label }}
        </button>
      </div>
      <span class="spacer" />
      <span class="cell-muted">共 {{ filteredTasks.length }} 条</span>
    </div>

    <n-data-table
      :columns="displayColumns"
      :data="filteredTasks"
      :loading="taskStore.loading"
      :bordered="false"
      :single-line="view !== 'desktop'"
      size="small"
      :row-key="(row: Task) => row.id"
      :row-props="(row: Task) => ({ class: row.status === 'running' ? 'row-running' : '' })"
      :scroll-x="tableScrollWidth"
      :pagination="tablePagination"
    >
      <template #empty>
        <div class="empty-state">
          <div class="empty-state-icon">
            <n-icon :component="TimeOutline" />
          </div>
          <div class="empty-state-title">
            {{ search || statusFilter !== "all" || kindFilter ? "没有匹配的任务" : "还没有任务" }}
          </div>
          <div class="empty-state-desc">
            {{
              search || statusFilter !== "all" || kindFilter
                ? "换个关键词或切换筛选条件试试。"
                : "新建、克隆、编辑或删除虚拟机后，任务会出现在这里，可以查看进度与日志。"
            }}
          </div>
          <div class="empty-state-actions">
            <n-button
              v-if="search || statusFilter !== 'all' || kindFilter"
              size="small"
              @click="clearFilters"
            >
              清除筛选
            </n-button>
            <n-button v-else size="small" type="primary" @click="$router.push('/create')">
              新建虚拟机
            </n-button>
          </div>
        </div>
      </template>
    </n-data-table>
  </div>

  <n-drawer v-model:show="showDetail" :width="view === 'mobile' ? '100%' : 680" placement="right">
    <n-drawer-content v-if="selectedTask" closable>
      <template #header>
        <div class="drawer-title">
          <span>任务详情</span>
          <TaskKindTag :kind="selectedTask.kind" />
          <TaskStatusTag :status="selectedTask.status" />
        </div>
      </template>

      <n-alert
        v-if="selectedTask.status === 'failed' && selectedTask.error"
        type="error"
        title="任务失败"
        style="margin-bottom: 14px"
      >
        <div class="failure-text">{{ selectedTask.error }}</div>
        <div class="failure-hint">
          可以先看下方日志定位出错的步骤；常见原因是磁盘空间不足、同名虚拟机已存在、
          虚拟机正在运行无法修改配置，或宿主机权限不足。
        </div>
        <n-space justify="end" style="margin-top: 8px">
          <n-button size="tiny" @click="copyTaskId">复制任务 ID</n-button>
          <n-button size="tiny" @click="copyLogs">复制日志</n-button>
        </n-space>
      </n-alert>

      <n-descriptions :column="2" label-placement="top" size="small" bordered>
        <n-descriptions-item label="任务 ID" :span="2">
          <span class="mono-text">{{ selectedTask.id }}</span>
        </n-descriptions-item>
        <n-descriptions-item label="目标">
          {{ selectedTask.target || "—" }}
        </n-descriptions-item>
        <n-descriptions-item label="耗时">
          {{ elapsedText(selectedTask) || "—" }}
        </n-descriptions-item>
        <n-descriptions-item label="创建时间">
          {{ formatDateTime(selectedTask.createdAt) }}
        </n-descriptions-item>
        <n-descriptions-item label="开始时间">
          {{ formatDateTime(selectedTask.startedAt) }}
        </n-descriptions-item>
        <n-descriptions-item label="结束时间" :span="2">
          {{ formatDateTime(selectedTask.finishedAt) }}
        </n-descriptions-item>
        <n-descriptions-item label="当前步骤" :span="2">
          {{ selectedTask.step || "—" }}
        </n-descriptions-item>
      </n-descriptions>

      <div class="detail-section">
        <div class="detail-section-title">进度</div>
        <n-progress
          type="line"
          :percentage="selectedTask.progress"
          :status="progressStatus(selectedTask)"
          :height="10"
          :processing="selectedTask.status === 'running'"
        />
        <div v-if="selectedTask.status === 'running'" class="form-hint">
          长任务（例如导出镜像）在某个步骤会停留较久，进度不动并不代表卡死。
        </div>
      </div>

      <div class="detail-section">
        <div class="detail-section-title log-title-row">
          <span>执行日志</span>
          <span v-if="logTruncatedHint" class="log-truncated">{{ logTruncatedHint }}</span>
          <span class="spacer" />
          <n-space :size="6">
            <n-button size="tiny" quaternary :disabled="!followLogs" @click="followLogs = true">
              跟随最新
            </n-button>
            <n-button size="tiny" quaternary :disabled="detailLoading" @click="reloadDetail">
              <template #icon><n-icon :component="RefreshOutline" /></template>
              重新加载
            </n-button>
            <!-- 详情还在加载时只有列表里的 20 条摘要日志，此时复制/下载会拿到
                 不完整的内容，禁用掉避免误导。 -->
            <n-button size="tiny" quaternary :disabled="detailLoading" @click="copyLogs">
              <template #icon><n-icon :component="CopyOutline" /></template>
              复制
            </n-button>
            <n-button size="tiny" quaternary :disabled="detailLoading" @click="downloadLogs">
              <template #icon><n-icon :component="DownloadOutline" /></template>
              下载
            </n-button>
          </n-space>
        </div>

        <n-alert v-if="detailError" type="warning" :show-icon="true" style="margin-bottom: 8px">
          完整日志加载失败（{{ detailError }}），当前仅显示最近 20 条。
        </n-alert>

        <div ref="logBox" class="log-view" @scroll.passive="onLogScroll">
          <div v-if="(selectedTask.logs ?? []).length === 0" class="cell-muted">
            暂无日志
          </div>
          <div
            v-for="(log, index) in selectedTask.logs ?? []"
            :key="index"
            class="log-line"
          >
            <span class="log-time">{{ formatTimeOnly(log.time) }}</span>
            <span class="log-level" :class="'log-level-' + log.level">
              {{ log.level === "error" ? "ERR" : log.level === "warn" ? "WARN" : "INFO" }}
            </span>
            <span :class="'log-' + log.level">{{ log.message }}</span>
          </div>
        </div>
      </div>

      <template #footer>
        <n-space justify="end">
          <n-button v-if="isPendingStatus(selectedTask.status)" size="small" @click="copyTaskId">
            复制任务 ID
          </n-button>
          <n-button
            v-if="isPendingStatus(selectedTask.status)"
            size="small"
            type="error"
            ghost
            :loading="canceling.has(selectedTask.id)"
            @click="cancelTask(selectedTask)"
          >
            取消任务
          </n-button>
          <n-button size="small" @click="showDetail = false">关闭</n-button>
        </n-space>
      </template>
    </n-drawer-content>
  </n-drawer>
</template>

<style scoped>
.table-panel {
  padding: 6px 8px 10px;
}

.drawer-title {
  display: flex;
  align-items: center;
  gap: 9px;
  font-size: 16px;
  font-weight: 600;
}

.task-toolbar {
  padding: 8px 8px 10px;
  margin-bottom: 0;
}

.filter-chips {
  display: flex;
  gap: 6px;
}

.filter-chip {
  padding: 3px 11px;
  border-radius: 999px;
  border: 1px solid var(--border);
  background: var(--surface-inset);
  color: var(--muted);
  font-size: 11.5px;
  cursor: pointer;
  transition: all var(--dur-fast) var(--ease-in-out);
}

.filter-chip:hover {
  color: var(--text-2);
  border-color: var(--border-strong);
}

.filter-chip.active {
  background: var(--chip-blue-bg);
  border-color: var(--chip-blue-fg);
  color: var(--chip-blue-fg);
  font-weight: 500;
}

.task-id {
  white-space: nowrap;
}

.cell-error {
  color: var(--danger);
  font-size: 12px;
}

.failure-text {
  font-size: 12.5px;
  line-height: 1.7;
  word-break: break-word;
}

.failure-hint {
  margin-top: 8px;
  font-size: 11.5px;
  color: var(--muted);
  line-height: 1.7;
}

.log-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.log-truncated {
  font-size: 10.5px;
  color: var(--warning);
  border: 1px solid var(--amber-border);
  background: var(--amber-bg);
  padding: 1px 6px;
  border-radius: 999px;
  font-weight: 400;
}

.log-level {
  flex: 0 0 auto;
  width: 34px;
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.3px;
  opacity: 0.85;
}

.log-level-info {
  color: var(--muted);
}

.log-level-warn {
  color: var(--warning);
}

.log-level-error {
  color: var(--danger);
}
</style>

<style>
/* 运行中的行给一条左侧高亮，滚动时也容易定位。 */
.row-running td:first-child {
  box-shadow: inset 2px 0 0 var(--primary);
}
</style>
