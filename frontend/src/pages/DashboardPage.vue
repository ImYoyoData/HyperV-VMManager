<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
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
const assignedMemory = computed(() =>
  vmStore.items.reduce((sum, vm) => sum + (vm.memoryAssignedMB || 0), 0)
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
});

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
</style>
