<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { useMessage } from "naive-ui";
import { useRouter } from "vue-router";
import {
  AddCircleOutline,
  CopyOutline,
  DesktopOutline,
  GitNetworkOutline,
  GlobeOutline,
  GridOutline,
  LayersOutline,
  ListOutline,
  PlayCircleOutline,
  RefreshOutline,
  SwapHorizontalOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import StatCard from "../components/StatCard.vue";
import TaskKindTag from "../components/TaskKindTag.vue";
import TaskStatusTag from "../components/TaskStatusTag.vue";
import VmStateTag from "../components/VmStateTag.vue";
import { HyperVService, errorMessage } from "../api";
import type { HostMetric } from "../api";
import { useAppStore } from "../stores/app";
import { useTaskStore } from "../stores/tasks";
import { useVMStore } from "../stores/vms";
import { formatDuration, formatMB } from "../utils/format";

const router = useRouter();
const message = useMessage();

const app = useAppStore();
const vmStore = useVMStore();
const taskStore = useTaskStore();

const refreshing = ref(false);

const host = computed(() => app.hostInfo);
// 只统计运行中的虚拟机：关机机器的"已分配内存"是保留值而非实际占用，
// 混进来会让"还能不能再开一台"的判断失真。
const assignedMemory = computed(() =>
  vmStore.items.reduce(
    (sum, vm) => sum + (vm.state === "Running" ? vm.memoryAssignedMB || 0 : 0),
    0
  )
);


async function refreshAll(options: { silent?: boolean } = {}) {
  refreshing.value = true;
  try {
    await Promise.all([
      app.refreshHostInfo(),
      vmStore.fetch({ force: true }),
      taskStore.fetch({ silent: options.silent }),
    ]);
    if (!options.silent) {
      // 只有手动刷新才提示，自动刷新不打扰用户。
      const err = vmStore.error || app.hostError;
      if (err) message.error(`刷新失败：${err}`);
    }
  } finally {
    refreshing.value = false;
  }
}

onMounted(() => {
  void refreshAll({ silent: true });
  void loadHostMetrics();
  startHostMetricPolling();
});

onBeforeUnmount(() => {
  if (hostMetricTimer) clearInterval(hostMetricTimer);
});

// ---------- 宿主机资源 ----------
const hostMetric = ref<HostMetric | null>(null);
const hostMetricSamples = ref<HostMetric[]>([]);
const hostMetricsUpdatedAt = ref("");
const hostMetricsError = ref("");
let hostMetricTimer: ReturnType<typeof setInterval> | undefined;

/** 把采样序列转成 SVG 折线路径（y 轴向下，100% 在顶部）。 */
function buildTrendPath(values: number[]): string {
  if (values.length < 2) return "";
  const width = 300;
  const height = 56;
  const step = width / (values.length - 1);
  return values
    .map((value, index) => {
      const clamped = Math.min(Math.max(value, 0), 100);
      const x = (index * step).toFixed(1);
      const y = (height - (clamped / 100) * height).toFixed(1);
      return `${index === 0 ? "M" : "L"}${x},${y}`;
    })
    .join(" ");
}

const hostTrendPaths = computed(() => {
  const samples = hostMetricSamples.value;
  return {
    cpu: buildTrendPath(samples.map((s) => s.cpuUsagePercent)),
    memory: buildTrendPath(samples.map((s) => s.memoryUsagePercent)),
  };
});

/** 负载分级，用于给数字和进度条上色。 */
function loadLevel(value: number, warn: number, danger: number): string {
  if (value >= danger) return "level-danger";
  if (value >= warn) return "level-warn";
  return "level-ok";
}

function formatClock(value: string): string {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

async function loadHostMetrics() {
  try {
    const samples = (await HyperVService.GetHostMetrics()) ?? [];
    hostMetricSamples.value = samples;
    const latest = samples[samples.length - 1];
    hostMetric.value = latest ?? null;
    hostMetricsUpdatedAt.value = formatClock(latest?.timestamp ?? "");
    hostMetricsError.value = "";
  } catch (err) {
    hostMetricsError.value = errorMessage(err);
  }
}

function startHostMetricPolling() {
  if (hostMetricTimer) clearInterval(hostMetricTimer);
  hostMetricTimer = setInterval(() => {
    if (document.hidden) return;
    void loadHostMetrics();
  }, 5000);
}

/** 数据是否真的加载过；未加载时不能把 0 当成“没有虚拟机”。 */
const vmLoaded = computed(() => Boolean(vmStore.lastUpdated));
/** 虚拟机列表读取失败时，避免显示一片假的 0。 */
const vmError = computed(() => vmStore.error || app.vmError || "");

/** 上次更新时间，让用户知道屏幕上的数据有多旧。 */
const updatedText = computed(() => {
  if (!vmStore.lastUpdated) return "";
  const date = new Date(vmStore.lastUpdated);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
});

/** 状态分布：把过渡态也算进去，保证各行之和等于总数。 */
const stateSummary = computed(() => {
  const counts = new Map<string, number>();
  for (const vm of vmStore.items) {
    counts.set(vm.state, (counts.get(vm.state) ?? 0) + 1);
  }
  const shown = ["Running", "Off", "Saved", "Paused"];
  const rows = shown.map((state) => ({ state, count: counts.get(state) ?? 0 }));
  const shownTotal = rows.reduce((sum, row) => sum + row.count, 0);
  const rest = vmStore.items.length - shownTotal;
  if (rest > 0) {
    rows.push({ state: "Starting", count: rest });
  }
  return rows;
});
</script>

<template>
  <PageHeader
    title="总览"
    :subtitle="
      updatedText
        ? `主机状态、虚拟机概况与最近任务 · 更新于 ${updatedText}`
        : '主机状态、虚拟机概况与最近任务'
    "
  >
    <n-button size="small" :loading="refreshing" @click="refreshAll()">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      刷新
    </n-button>
  </PageHeader>

  <n-alert
    v-if="app.hostError"
    type="warning"
    class="inline-error"
    title="无法完整读取 Hyper-V 主机信息"
  >
    {{ app.hostError }}
  </n-alert>

  <n-alert v-if="vmError" type="error" class="inline-error" title="读取虚拟机列表失败">
    <div class="list-error">
      <span>{{ vmError }}</span>
      <n-button size="tiny" type="primary" ghost @click="refreshAll()">重试</n-button>
    </div>
  </n-alert>

  <div class="stat-grid">
    <StatCard
      label="虚拟机总数"
      :value="vmLoaded ? vmStore.totalCount : '—'"
      :hint="
        vmError ? '读取失败' : !vmLoaded ? '正在读取…' : vmStore.totalCount === 0 ? '还没有虚拟机' : `${vmStore.runningCount} 台运行中`
      "
      tone="blue"
    >
      <template #icon>
        <n-icon :component="DesktopOutline" />
      </template>
    </StatCard>
    <StatCard
      label="运行中"
      :value="vmLoaded ? vmStore.runningCount : '—'"
      tone="green"
      :hint="
        vmError
          ? '读取失败'
          : !vmLoaded
            ? '正在读取…'
            : vmStore.totalCount > 0
              ? `占比 ${Math.round((vmStore.runningCount / vmStore.totalCount) * 100)}%`
              : '暂无虚拟机'
      "
    >
      <template #icon>
        <n-icon :component="PlayCircleOutline" />
      </template>
    </StatCard>
    <StatCard
      label="已分配内存"
      :value="vmLoaded ? formatMB(assignedMemory) : '—'"
      tone="violet"
      :hint="vmError ? '读取失败' : vmLoaded ? '所有运行中虚拟机的当前内存' : '正在读取…'"
    >
      <template #icon>
        <n-icon :component="LayersOutline" />
      </template>
    </StatCard>
    <StatCard
      label="待处理任务"
      :value="taskStore.pendingCount"
      tone="amber"
      :hint="taskStore.failedCount > 0 ? `${taskStore.failedCount} 个任务失败` : '队列空闲'"
    >
      <template #icon>
        <n-icon :component="ListOutline" />
      </template>
    </StatCard>
  </div>

  <div class="panel host-metric-panel">
    <div class="panel-header">
      <div>
        <div class="card-title">主机资源</div>
        <div class="card-subtitle">
          每 5 秒采样，用来判断这台机器还能不能再开虚拟机
        </div>
      </div>
      <div class="spacer"></div>
      <span v-if="hostMetricsUpdatedAt" class="cell-muted">
        更新于 {{ hostMetricsUpdatedAt }}
      </span>
    </div>

    <div v-if="hostMetricsError" class="form-hint" style="color: var(--warning)">
      {{ hostMetricsError }}
    </div>

    <div v-if="!hostMetric" class="form-hint">
      还没有宿主机采样数据，启动后几秒内会自动采集。
    </div>
    <template v-else>
      <div class="host-metric-grid">
        <div class="host-metric-card">
          <div class="metric-label">CPU</div>
          <div class="metric-big" :class="loadLevel(hostMetric.cpuUsagePercent, 70, 90)">
            {{ hostMetric.cpuUsagePercent.toFixed(1) }}%
          </div>
          <div class="metric-bar">
            <div
              class="metric-bar-fill"
              :class="loadLevel(hostMetric.cpuUsagePercent, 70, 90)"
              :style="{ width: Math.min(hostMetric.cpuUsagePercent, 100) + '%' }"
            ></div>
          </div>
          <div class="metric-hint">{{ hostMetric.logicalProcessors }} 个逻辑处理器</div>
        </div>

        <div class="host-metric-card">
          <div class="metric-label">内存</div>
          <div class="metric-big" :class="loadLevel(hostMetric.memoryUsagePercent, 80, 92)">
            {{ hostMetric.memoryUsagePercent.toFixed(0) }}%
          </div>
          <div class="metric-bar">
            <div
              class="metric-bar-fill"
              :class="loadLevel(hostMetric.memoryUsagePercent, 80, 92)"
              :style="{ width: Math.min(hostMetric.memoryUsagePercent, 100) + '%' }"
            ></div>
          </div>
          <div class="metric-hint">
            已用 {{ formatMB(hostMetric.memoryUsedMB) }} / 共
            {{ formatMB(hostMetric.memoryTotalMB) }}，可用
            {{ formatMB(hostMetric.memoryFreeMB) }}
          </div>
        </div>

        <div class="host-metric-card">
          <div class="metric-label">系统盘</div>
          <div class="metric-big" :class="loadLevel(hostMetric.diskUsagePercent, 85, 95)">
            {{ hostMetric.diskUsagePercent.toFixed(0) }}%
          </div>
          <div class="metric-bar">
            <div
              class="metric-bar-fill"
              :class="loadLevel(hostMetric.diskUsagePercent, 85, 95)"
              :style="{ width: Math.min(hostMetric.diskUsagePercent, 100) + '%' }"
            ></div>
          </div>
          <div class="metric-hint">
            可用 {{ hostMetric.diskFreeGB.toFixed(1) }} GB / 共
            {{ hostMetric.diskTotalGB.toFixed(0) }} GB
          </div>
        </div>

        <div class="host-metric-card">
          <div class="metric-label">虚拟机</div>
          <div class="metric-big">{{ hostMetric.runningVmCount }}<span class="metric-unit">/ {{ hostMetric.vmCount }}</span></div>
          <div class="metric-hint">运行中 / 总数</div>
        </div>
      </div>

      <div v-if="hostTrendPaths.cpu" class="host-trends">
        <div class="host-trend">
          <div class="metric-label">CPU 趋势（最近 10 分钟）</div>
          <svg viewBox="0 0 300 56" preserveAspectRatio="none" class="trend-svg">
            <line x1="0" y1="14" x2="300" y2="14" class="chart-grid" />
            <line x1="0" y1="28" x2="300" y2="28" class="chart-grid" />
            <line x1="0" y1="42" x2="300" y2="42" class="chart-grid" />
            <path :d="hostTrendPaths.cpu" class="trend-line trend-cpu" />
          </svg>
        </div>
        <div class="host-trend">
          <div class="metric-label">内存趋势</div>
          <svg viewBox="0 0 300 56" preserveAspectRatio="none" class="trend-svg">
            <line x1="0" y1="14" x2="300" y2="14" class="chart-grid" />
            <line x1="0" y1="28" x2="300" y2="28" class="chart-grid" />
            <line x1="0" y1="42" x2="300" y2="42" class="chart-grid" />
            <path :d="hostTrendPaths.memory" class="trend-line trend-memory" />
          </svg>
        </div>
      </div>
    </template>
  </div>

  <div class="dashboard-grid">
    <div class="panel">
      <div class="panel-header">
        <div>
          <div class="card-title">主机信息</div>
          <div class="card-subtitle">Hyper-V 服务与系统概况</div>
        </div>
        <div class="spacer"></div>
        <n-tag
          v-if="host"
          size="small"
          :type="host.enhancedSessionEnabled ? 'success' : 'default'"
          :bordered="false"
        >
          增强会话{{ host.enhancedSessionEnabled ? "已开启" : "已关闭" }}
        </n-tag>
      </div>

      <div v-if="host" class="info-list">
        <div>
          <div class="info-item-label">计算机名</div>
          <div class="info-item-value">{{ host.computerName }}</div>
        </div>
        <div>
          <div class="info-item-label">Hyper-V 版本</div>
          <div class="info-item-value">{{ host.hyperVVersion || "—" }}</div>
        </div>
        <div>
          <div class="info-item-label">操作系统</div>
          <div class="info-item-value">{{ host.osName || "—" }}</div>
        </div>
        <div>
          <div class="info-item-label">处理器 / 物理内存</div>
          <div class="info-item-value">
            {{ host.logicalProcessors || "—" }} 逻辑处理器 · {{ formatMB(host.totalMemoryMB) }}
          </div>
        </div>
        <div>
          <div class="info-item-label">虚拟机默认目录</div>
          <div class="info-item-value mono-text">{{ host.virtualMachinePath || "—" }}</div>
        </div>
        <div>
          <div class="info-item-label">虚拟硬盘默认目录</div>
          <div class="info-item-value mono-text">{{ host.virtualHardDiskPath || "—" }}</div>
        </div>
        <div>
          <div class="info-item-label">vmms 服务</div>
          <div class="info-item-value">
            <span class="status-dot" :class="host.vmServiceStatus === 'Running' ? 'ok' : 'bad'"></span>
            {{ host.vmServiceStatus || "未知" }}
          </div>
        </div>
        <div>
          <div class="info-item-label">TermService 服务</div>
          <div class="info-item-value">
            <span class="status-dot" :class="host.termServiceStatus === 'Running' ? 'ok' : 'idle'"></span>
            {{ host.termServiceStatus || "未知" }}
          </div>
        </div>
      </div>
      <div v-else class="empty-hint">
        {{ app.loading ? "正在读取主机信息..." : "尚未获取主机信息" }}
      </div>
    </div>

    <div class="panel">
      <div class="panel-header">
        <div>
          <div class="card-title">快捷操作</div>
          <div class="card-subtitle">常用入口与系统工具</div>
        </div>
      </div>
      <div class="quick-grid">
        <button class="quick-btn" @click="router.push('/create')">
          <span class="quick-icon"><n-icon :component="AddCircleOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">新建虚拟机</span>
            <span class="quick-hint">从镜像或空硬盘创建</span>
          </span>
        </button>
        <button class="quick-btn" @click="router.push('/clone')">
          <span class="quick-icon"><n-icon :component="CopyOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">克隆虚拟机</span>
            <span class="quick-hint">复制现有虚拟机</span>
          </span>
        </button>
        <button class="quick-btn" @click="router.push('/tasks')">
          <span class="quick-icon"><n-icon :component="ListOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">任务队列</span>
            <span class="quick-hint">查看进度与日志</span>
          </span>
        </button>
        <button class="quick-btn" @click="router.push('/vms')">
          <span class="quick-icon"><n-icon :component="GridOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">虚拟机列表</span>
            <span class="quick-hint">管理电源与配置</span>
          </span>
        </button>
        <button class="quick-btn" @click="router.push('/portforward')">
          <span class="quick-icon"><n-icon :component="SwapHorizontalOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">端口转发</span>
            <span class="quick-hint">把宿主机端口映射到虚拟机</span>
          </span>
        </button>
        <button class="quick-btn" @click="router.push('/network')">
          <span class="quick-icon"><n-icon :component="GitNetworkOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">虚拟交换机</span>
            <span class="quick-hint">配置网络与桥接</span>
          </span>
        </button>
        <button class="quick-btn" @click="router.push('/tunnel')">
          <span class="quick-icon"><n-icon :component="GlobeOutline" /></span>
          <span class="quick-text">
            <span class="quick-label">内网穿透</span>
            <span class="quick-hint">自建服务端或粘贴 frpc 配置</span>
          </span>
        </button>
      </div>
    </div>
  </div>

  <div class="dashboard-grid">
    <div class="panel">
      <div class="panel-header">
        <div>
          <div class="card-title">最近任务</div>
          <div class="card-subtitle">克隆、新建、删除等操作的执行情况</div>
        </div>
        <div class="spacer"></div>
        <n-button size="tiny" quaternary @click="router.push('/tasks')">查看全部</n-button>
      </div>

      <div v-if="taskStore.recent.length === 0" class="empty-hint">
        暂无任务，创建或克隆虚拟机后会在这里显示进度。
      </div>
      <div v-else>
        <div v-for="task in taskStore.recent" :key="task.id" class="recent-row">
          <div class="recent-main">
            <TaskKindTag :kind="task.kind" />
            <span class="recent-target">{{ task.target || "—" }}</span>
            <span class="cell-muted recent-step">{{ task.step }}</span>
          </div>
          <div class="recent-side">
            <n-progress
              class="recent-progress"
              type="line"
              :percentage="task.progress"
              :show-indicator="false"
              :status="task.status === 'failed' ? 'error' : task.status === 'running' ? 'info' : 'default'"
            />
            <TaskStatusTag :status="task.status" />
          </div>
        </div>
      </div>
    </div>

    <div class="panel">
      <div class="panel-header">
        <div>
          <div class="card-title">虚拟机状态分布</div>
          <div class="card-subtitle">共 {{ vmStore.totalCount }} 台虚拟机</div>
        </div>
      </div>

      <div v-for="entry in stateSummary" :key="entry.state" class="state-row">
        <div class="state-label">
          <VmStateTag :state="entry.state" />
        </div>
        <div class="state-bar">
          <div
            class="state-bar-fill"
            :style="{
              width:
                vmStore.totalCount > 0
                  ? `${Math.max((entry.count / vmStore.totalCount) * 100, entry.count > 0 ? 4 : 0)}%`
                  : '0%',
            }"
          ></div>
        </div>
        <div class="state-count">{{ entry.count }}</div>
      </div>

      <div v-if="vmStore.error" class="empty-hint">
        {{ vmStore.error }}
      </div>
      <div v-else-if="vmStore.totalCount === 0 && vmStore.loading" class="empty-hint">
        正在读取虚拟机列表...
      </div>
      <div v-else-if="vmStore.totalCount === 0" class="empty-hint">
        还没有虚拟机，去新建一台吧。
      </div>
    </div>
  </div>
</template>

<style scoped>
.recent-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 9px 0;
  border-bottom: 1px dashed var(--border-soft);
}

.recent-row:last-child {
  border-bottom: none;
}

.recent-main {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
  flex: 1;
}

.recent-target {
  font-weight: 500;
  color: var(--text-1);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.recent-step {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.recent-side {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: 0 0 auto;
}

.recent-progress {
  width: 110px;
}

.state-row {
  display: grid;
  grid-template-columns: 90px minmax(0, 1fr) 36px;
  align-items: center;
  gap: 12px;
  padding: 7px 0;
}

.state-bar {
  height: 5px;
  border-radius: 3px;
  background: var(--bar-track);
  overflow: hidden;
}

.state-bar-fill {
  height: 100%;
  background: var(--bar-fill);
  border-radius: 3px;
  transition: width 0.3s ease;
}

.state-count {
  text-align: right;
  font-variant-numeric: tabular-nums;
  color: var(--text-3);
  font-size: 12px;
}

/* ---------- 宿主机资源 ---------- */
.host-metric-panel {
  margin-bottom: 18px;
}

.host-metric-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 12px;
}

.host-metric-card {
  padding: 12px 14px;
  border: 1px solid var(--border-soft);
  border-radius: 9px;
  background: var(--surface-inset);
}

.metric-label {
  font-size: 11px;
  color: var(--muted);
  margin-bottom: 4px;
}

.metric-big {
  font-size: 24px;
  font-weight: 600;
  letter-spacing: -0.5px;
  font-variant-numeric: tabular-nums;
  color: var(--text-strong);
}

.metric-big.level-warn {
  color: var(--warning);
}

.metric-big.level-danger {
  color: var(--danger);
}

.metric-unit {
  font-size: 13px;
  font-weight: 400;
  color: var(--muted);
  margin-left: 3px;
}

.metric-bar {
  margin-top: 8px;
  height: 5px;
  border-radius: 3px;
  background: var(--bar-track);
  overflow: hidden;
}

.metric-bar-fill {
  height: 100%;
  border-radius: 3px;
  transition: width var(--dur-base) var(--ease-out);
}

.metric-bar-fill.level-ok {
  background: var(--success);
}

.metric-bar-fill.level-warn {
  background: var(--warning);
}

.metric-bar-fill.level-danger {
  background: var(--danger);
}

.metric-hint {
  margin-top: 6px;
  font-size: 10.5px;
  color: var(--muted);
  line-height: 1.6;
}

.host-trends {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 12px;
  margin-top: 12px;
}

.host-trend {
  padding: 8px 10px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
}

.trend-svg {
  width: 100%;
  height: 56px;
  display: block;
  margin-top: 4px;
}

.chart-grid {
  stroke: var(--border-soft);
  stroke-width: 0.5;
}

.trend-line {
  fill: none;
  stroke-width: 1.5;
  stroke-linejoin: round;
  stroke-linecap: round;
}

.trend-cpu {
  stroke: var(--primary);
}

.trend-memory {
  stroke: var(--success);
}

@media (max-width: 720px) {
  .host-metric-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .host-trends {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
