<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import { useRouter } from "vue-router";
import {
  NButton,
  NDropdown,
  NIcon,
  NSpace,
  useDialog,
  useMessage,
  type DataTableColumns,
  type DropdownOption,
} from "naive-ui";
import {
  AddCircleOutline,
  FolderOutline,
  CopyOutline,
  KeyOutline,
  RefreshOutline,
  SearchOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import HelpTip from "../components/HelpTip.vue";
import VmStateTag from "../components/VmStateTag.vue";
import {
  HyperVService,
  errorMessage,
  isBrowserMode,
  listVMCredentials,
  removeVMCredential,
  saveVMCredential,
  setVMNetworkDHCP,
} from "../api";
import type {
  Checkpoint,
  EditRequest,
  VMCredentialView,
  VMMetric,
  PortForwardRule,
  VM,
  VirtualSwitch,
} from "../api";
import { useAppStore } from "../stores/app";
import { useTaskStore } from "../stores/tasks";
import { useVMStore } from "../stores/vms";
import { useRdpSessionStore } from "../stores/rdpSessions";
import {
  compareNatural,
  formatDateTime,
  formatDuration,
  formatMB,
  primaryIPv4,
} from "../utils/format";
import {
  adaptColumns,
  pageSizeForView,
  responsive,
  tableScrollX,
  useViewport,
} from "../utils/responsive";
import {
  secureBootTemplates,
  supportsEncryptTraffic,
  supportsHwThreads,
  supportsIpsec,
  supportsNestedVirtualization,
  supportsProcessorMigration,
  supportsSecureBoot,
  supportsSriov,
  supportsTpm,
  supportsVbs,
  supportsVmq,
} from "../utils/capabilities";

const router = useRouter();
const message = useMessage();
const dialog = useDialog();

const app = useAppStore();
const vmStore = useVMStore();
const sessionStore = useRdpSessionStore();
const taskStore = useTaskStore();

const search = ref("");
const stateFilter = ref<string | null>(null);
const autoRefresh = ref(true);
const switches = ref<VirtualSwitch[]>([]);
const portForwards = ref<PortForwardRule[]>([]);
const caps = computed(() => app.capabilities);
const nestedSupported = computed(() => supportsNestedVirtualization(caps.value, app.hostInfo));

// VMConnect 是独立的 Windows 程序，浏览器里无法启动，因此网页端直接隐藏入口。
const consoleAvailable = computed(() => !isBrowserMode);

async function openConsole(vm: VM) {
  if (!consoleAvailable.value) {
    return;
  }
  try {
    await HyperVService.ConnectVM(vm.name);
  } catch (err) {
    message.error(errorMessage(err));
  }
}

/** 浏览器内的远程桌面：直接在全局会话层打开窗口，切换页面也不会断开。 */
function openWebConsole(vm: VM) {
  if (vm.state !== "Running") {
    message.warning(`「${vm.name}」当前不是运行状态，请先启动并登录系统`);
    return;
  }
  sessionStore.open(vm);
}

const stateOptions = [
  { label: "全部状态", value: "" },
  { label: "运行中", value: "Running" },
  { label: "已关机", value: "Off" },
  { label: "已保存", value: "Saved" },
  { label: "已暂停", value: "Paused" },
];

const filteredVMs = computed(() => {
  const keyword = search.value.trim().toLowerCase();
  return vmStore.items.filter((vm) => {
    if (keyword && !vm.name.toLowerCase().includes(keyword)) return false;
    if (stateFilter.value && vm.state !== stateFilter.value) return false;
    return true;
  });
});

// 虚拟机较多时只渲染当前页，降低表格布局与 DOM 开销；用户可切换每页数量。
// 具体每页数量按断点决定（见下方 displayColumns / pagination）。

// 队列中正在执行或等待执行的目标名称，用于在列表里标记“任务中”。
const pendingNames = computed(() => {
  const names = new Set<string>();
  for (const task of taskStore.items) {
    if (task.status === "queued" || task.status === "running") {
      names.add(task.target);
    }
  }
  return names;
});

const showDetail = ref(false);
const selectedName = ref("");
const selectedVM = computed(
  () => vmStore.items.find((vm) => vm.name === selectedName.value) ?? null
);

watch(selectedVM, (vm) => {
  if (!vm && showDetail.value) {
    showDetail.value = false;
  }
});

// 抽屉关闭时必须停掉采样轮询：之前只在组件卸载时停，用户看一次详情
// 就留下一个永久定时器，持续对已关闭的虚拟机发请求。
// 启动仍由 openDetail 负责，避免这里读到还没更新的 selectedName。
watch(showDetail, (visible) => {
  if (!visible) {
    stopMetricPolling();
  }
});

const showEdit = ref(false);
const showDelete = ref(false);
const editSource = ref<VM | null>(null);
const dhcpApplying = ref(false);
const editLoading = ref(false);
const savingEdit = ref(false);
const editBaseline = ref("");
let editRequestID = 0;
const deleteTarget = ref<VM | null>(null);
const deleteConfirmName = ref("");
const deleteFiles = ref(false);

interface NetworkAdapterForm {
  id: string;
  name: string;
  switchName: string;
  dynamicMacAddress: boolean;
  staticMacAddress: string;
  macAddressSpoofing: string;
  dhcpGuard: string;
  routerGuard: string;
  vlanMode: string;
  vlanID: number;
  deviceNaming: string;
  vmqWeight: number;
  iovWeight: number;
  ipsecOffload: boolean;
  stormLimit: number;
  bandwidthMbps: number;
  status: string;
  ipAddresses: string[];
}

const editForm = reactive({
  name: "",
  startupMB: 4096,
  dynamic: false,
  minimumMB: 1024,
  maximumMB: 8192,
  cpuCount: 4,
  switchName: "",
  bandwidthMbps: 0,
  checkpointsEnabled: true,
  nestedVirtualization: false,
  notes: "",
  automaticStartAction: "Nothing",
  automaticStartDelay: 0,
  automaticStopAction: "ShutDown",
  automaticCheckpoints: true,
  processorReserve: 0,
  processorMaximum: 100,
  processorWeight: 100,
  processorMigration: false,
  hwThreadsPerCore: 0,
  memoryBuffer: 20,
  memoryPriority: 50,
  secureBoot: false,
  secureBootTemplate: "MicrosoftWindows",
  networkBootProtocol: "IPv4",
  tpmEnabled: false,
  encryptTraffic: false,
  vbsOptOut: false,
  /** 光驱里的 ISO 路径；空字符串表示卸载。 */
  isoPath: "",
  /** 原始 ISO 路径，用于判断是否改动。 */
  isoPathOriginal: "",
  networkAdapters: [] as NetworkAdapterForm[],
  integrationServices: [] as { name: string; displayName: string; enabled: boolean }[],
});
const editDiskSizes = ref<number[]>([]);
const editOriginalAdapters = ref<NetworkAdapterForm[]>([]);
const editOriginal = ref<{
  tpmEnabled: boolean;
  secureBoot: boolean;
  secureBootTemplate: string;
  networkBootProtocol: string;
  encryptTraffic: boolean;
  vbsOptOut: boolean;
} | null>(null);

interface DiskChange {
  disk: DiskInfo;
  sizeGB: number;
  sizeBytes: number;
  shrink: boolean;
}

type DiskInfo = NonNullable<VM["hardDrives"]>[number];

const switchOptions = computed(() => [
  { label: "保持不变", value: "" },
  ...switches.value.map((item) => ({
    label: `${item.name}（${item.switchType === "External" ? "外部" : item.switchType === "Internal" ? "内部" : "专用"}）`,
    value: item.name,
  })),
]);

const onOffOptions = [
  { label: "关闭", value: "Off" },
  { label: "开启", value: "On" },
];

const automaticStartOptions = [
  { label: "不自动启动", value: "Nothing" },
  { label: "上次运行则启动", value: "StartIfRunning" },
  { label: "总是自动启动", value: "Start" },
];

const automaticStopOptions = [
  { label: "直接关闭", value: "TurnOff" },
  { label: "保存状态", value: "Save" },
  { label: "正常关机", value: "ShutDown" },
];

const secureBootTemplateOptions = computed(() => secureBootTemplates(caps.value));

const networkBootProtocolOptions = [
  { label: "IPv4", value: "IPv4" },
  { label: "IPv6", value: "IPv6" },
  { label: "无", value: "None" },
];

const vlanModeOptions = [
  { label: "未标记（Untagged）", value: "Untagged" },
  { label: "Access 单 VLAN", value: "Access" },
];

function vmIPv4(vm: VM): string {
  const addresses = (vm.networks ?? []).flatMap((adapter) => adapter.ipAddresses ?? []);
  return primaryIPv4(addresses);
}

function vmSwitch(vm: VM): string {
  const names = (vm.networks ?? [])
    .map((adapter) => adapter.switchName)
    .filter((name) => name);
  return names.length > 0 ? names[0] : "";
}

// 按运行状态排序时，把“正在运行”放最前面，过渡态其次，关机放最后。
// 用户点状态列表头时通常是想先看到正在跑的机器，而不是字母序。
const STATE_SORT_RANK: Record<string, number> = {
  Running: 0,
  Resuming: 1,
  Starting: 1,
  Restoring: 1,
  Recovering: 1,
  Paused: 2,
  Saving: 3,
  Stopping: 3,
  Pausing: 3,
  Saved: 4,
  Off: 9,
};

function stateSortWeight(state: string): number {
  return STATE_SORT_RANK[state] ?? 5;
}

const columns: DataTableColumns<VM> = [
  // 勾选列是批量启停、批量删除的入口。之前只有 checked-row-keys 绑定
  // 而没有这一列，导致批量操作栏永远不出现，整段批量逻辑实际不可达。
  // 窄屏下不固定，否则横向滚动时勾选框会挤掉名称列。
  {
    type: "selection",
    key: "__selection",
    width: 40,
  },
  {
    title: "名称",
    key: "name",
    width: 200,
    fixed: "left",
    sorter: (a, b) => compareNatural(a.name, b.name),
    render: (row) =>
      h("div", null, [
        h("div", { class: "vm-name" }, [
          row.name,
          pendingNames.value.has(row.name)
            ? h("span", { class: "vm-pending" }, "任务中")
            : null,
        ]),
        h(
          "div",
          { class: "vm-sub" },
          `第 ${row.generation} 代 · ${row.vmId ? row.vmId.slice(0, 8) : "—"}`
        ),
      ]),
  },
  {
    title: "状态",
    key: "state",
    width: 84,
    sorter: (a, b) =>
      stateSortWeight(a.state) - stateSortWeight(b.state) ||
      compareNatural(a.name, b.name),
    render: (row) => h(VmStateTag, { state: row.state }),
  },
  responsive(
    {
      title: "CPU",
      key: "processorCount",
      width: 68,
      sorter: (a, b) => a.processorCount - b.processorCount,
      render: (row) => h("span", { class: "cell-strong" }, `${row.processorCount} 核`),
    },
    { hideOnMobile: true }
  ),
  responsive(
    {
      title: "内存",
      key: "memoryStartupMB",
      width: 120,
      sorter: (a, b) => a.memoryStartupMB - b.memoryStartupMB,
      render: (row) =>
        h("div", null, [
          h("div", { class: "cell-strong" }, formatMB(row.memoryStartupMB)),
          row.dynamicMemoryEnabled
            ? h(
                "div",
                { class: "vm-sub" },
                `动态 ${formatMB(row.memoryMinimumMB)} - ${formatMB(row.memoryMaximumMB)}`
              )
            : null,
        ]),
    },
    { hideOnMobile: true }
  ),
  responsive(
    {
      title: "运行时长",
      key: "uptimeSeconds",
      width: 110,
      sorter: (a, b) => a.uptimeSeconds - b.uptimeSeconds,
      render: (row) =>
        h(
          "span",
          { class: "cell-strong" },
          row.state === "Running" ? formatDuration(row.uptimeSeconds) : "—"
        ),
    },
    { hideOnTablet: true }
  ),
  {
    title: "网络",
    key: "networks",
    width: 160,
    render: (row) =>
      h("div", null, [
        h("div", { class: "cell-strong" }, vmSwitch(row) || "未连接"),
        h("div", { class: "vm-sub" }, vmIPv4(row) || "无 IP"),
      ]),
  },
  responsive(
    {
      title: "端口转发",
      key: "nat",
      width: 150,
      render: (row) => {
        const rules = vmForwardRules(row);
        if (rules.length === 0) {
          return h("span", { class: "cell-muted" }, "未配置");
        }
        const lines = rules.slice(0, 2).map((item) =>
          h(
            "div",
            { class: "vm-sub" },
            `宿主 ${item.externalPort} → ${item.internalPort}`
          )
        );
        if (rules.length > 2) {
          lines.push(h("div", { class: "vm-sub" }, `还有 ${rules.length - 2} 条`));
        }
        return h("div", null, lines);
      },
    },
    { hideOnTablet: true }
  ),
  {
    title: "操作",
    key: "actions",
    width: 200,
    align: "right",
    fixed: "right",
    render: (row) => {
      // 过渡状态（启动中/停止中/保存中/暂停中/恢复中）不能提交电源操作，
      // 否则会把一个“正在启动”当成“已关机”再发一次启动。
      const transitioning = TRANSITIONAL_STATES.has(row.state);
      const pending = submittingNames.value.has(row.name);
      const action = powerActionFor(row.state);
      return h(
        NSpace,
        { justify: "end", size: 6, wrap: false },
        {
          default: () => [
            h(
              NButton,
              {
                size: "tiny",
                quaternary: true,
                disabled: pending,
                onClick: () => openDetail(row),
              },
              { default: () => "详情" }
            ),
            h(
              NButton,
              {
                size: "tiny",
                tertiary: true,
                type: action === "stop" ? "warning" : "success",
                loading: pending,
                disabled: transitioning || pending || action === null,
                onClick: () => action && submitPower(row, action),
              },
              {
                default: () =>
                  transitioning
                    ? "处理中"
                    : action === "stop"
                      ? "关机"
                      : action === "start"
                        ? "启动"
                        : "恢复",
              }
            ),
            h(
              NDropdown,
              {
                trigger: "click",
                placement: "bottom-end",
                options: actionOptions(row),
                onSelect: (key: string | number) => handleAction(String(key), row),
              },
              {
                default: () =>
                  h(
                    NButton,
                    { size: "tiny", quaternary: true },
                    { default: () => "更多" }
                  ),
              }
            ),
          ],
        }
      );
    },
  },
] as DataTableColumns<VM>;

// ---------- 资源使用 ----------
const metricSamples = ref<VMMetric[]>([]);
const metricsUpdatedAt = ref("");
const metricsError = ref("");
/** 详情抽屉打开时定时拉取最近 10 分钟采样。 */
let metricTimer: ReturnType<typeof setInterval> | undefined;

const currentMetric = computed<VMMetric | null>(() => {
  if (metricSamples.value.length === 0) return null;
  return metricSamples.value[metricSamples.value.length - 1];
});

/** 只取最近 2 分钟的采样画趋势，超过 24 个点时按步长抽稀。 */
const trendSamples = computed(() => {
  const samples = metricSamples.value.slice(-24);
  return samples.filter((sample) => sample.state === "Running");
});

/** 生成 SVG 折线路径；没有数据时返回空串，模板据此隐藏图表。 */
const cpuTrendPath = computed(() => {
  const samples = trendSamples.value;
  if (samples.length < 2) return "";
  const width = 300;
  const height = 60;
  const step = width / (samples.length - 1);
  return samples
    .map((sample, index) => {
      const value = Math.min(Math.max(sample.cpuUsagePercent, 0), 100);
      const x = (index * step).toFixed(1);
      // SVG 的 y 轴向下，100% 在顶部。
      const y = (height - (value / 100) * height).toFixed(1);
      return `${index === 0 ? "M" : "L"}${x},${y}`;
    })
    .join(" ");
});

function metricLevel(value: number, warn: number, danger: number): string {
  if (value >= danger) return "level-danger";
  if (value >= warn) return "level-warn";
  return "level-ok";
}

function formatMetricTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

/** 把字节数格式化成 KB/MB/GB，采样值可能很大。 */
function formatBytes(value: number): string {
  if (!value || value <= 0) return "0";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let size = value;
  let index = 0;
  while (size >= 1024 && index < units.length - 1) {
    size /= 1024;
    index += 1;
  }
  return `${size.toFixed(size >= 10 || index === 0 ? 0 : 1)} ${units[index]}`;
}

async function loadMetrics(vmName: string) {
  try {
    const samples = await HyperVService.GetVMMetrics(vmName);
    if (selectedName.value !== vmName) return;
    metricSamples.value = samples ?? [];
    // 用最后一个采样的时间作为"更新于"，避免再请求一次状态接口。
    const last = metricSamples.value[metricSamples.value.length - 1];
    metricsUpdatedAt.value = last?.timestamp ?? "";
    metricsError.value = "";
  } catch (err) {
    if (selectedName.value === vmName) {
      metricsError.value = errorMessage(err);
    }
  }
}

function stopMetricPolling() {
  if (metricTimer) clearInterval(metricTimer);
  metricTimer = undefined;
}

function startMetricPolling(vmName: string) {
  stopMetricPolling();
  // 采样本身 5 秒一次，这里跟着 5 秒刷新即可；页面不可见时跳过。
  metricTimer = setInterval(() => {
    if (document.hidden) return;
    void loadMetrics(vmName);
  }, 5000);
}

// ---------- 快照 ----------
const checkpoints = ref<Checkpoint[]>([]);
const checkpointsLoading = ref(false);
const checkpointsError = ref("");
const checkpointBusy = ref(false);

async function loadCheckpoints(vmName: string) {
  checkpointsLoading.value = true;
  checkpointsError.value = "";
  try {
    checkpoints.value = (await HyperVService.ListCheckpoints(vmName)) ?? [];
  } catch (err) {
    checkpointsError.value = errorMessage(err);
  } finally {
    checkpointsLoading.value = false;
  }
}

function openCreateCheckpoint(vm: VM) {
  const defaultName = `快照-${new Date()
    .toLocaleString("zh-CN", { hour12: false })
    .replace(/[/:\s]/g, "")
    .slice(0, 12)}`;
  let name = defaultName;
  let description = "";
  const d = dialog.success({
    title: "创建快照",
    content: () =>
      h("div", { class: "checkpoint-form" }, [
        h("div", { class: "form-hint" }, `为「${vm.name}」创建一个可恢复的状态点。`),
        h("input", {
          class: "n-input checkpoint-input",
          value: name,
          placeholder: "快照名称",
          onInput: (e: Event) => {
            name = (e.target as HTMLInputElement).value;
          },
        }),
        h("input", {
          class: "n-input checkpoint-input",
          value: "",
          placeholder: "说明（可选）",
          onInput: (e: Event) => {
            description = (e.target as HTMLInputElement).value;
          },
        }),
      ]),
    positiveText: "创建",
    negativeText: "取消",
    onPositiveClick: async () => {
      if (!name.trim()) {
        message.warning("请填写快照名称");
        return false;
      }
      checkpointBusy.value = true;
      try {
        await HyperVService.SubmitCheckpoint(vm.name, {
          action: "create",
          name: name.trim(),
          description: description.trim(),
        });
        message.success(`快照「${name.trim()}」创建任务已提交`);
        void taskStore.fetch();
        // 任务完成后再刷新列表。
        setTimeout(() => void loadCheckpoints(vm.name), 4000);
      } catch (err) {
        message.error(errorMessage(err));
        checkpointBusy.value = false;
        return false;
      }
      checkpointBusy.value = false;
    },
  });
  void d;
}

function restoreCheckpoint(vm: VM, cp: Checkpoint) {
  dialog.warning({
    title: "恢复快照",
    content: `将把「${vm.name}」恢复到快照「${cp.name}」的状态。

当前的磁盘改动会丢失，这台虚拟机会回到创建快照时的样子。此操作不可撤销。`,
    positiveText: "恢复",
    negativeText: "取消",
    onPositiveClick: async () => {
      checkpointBusy.value = true;
      try {
        await HyperVService.SubmitCheckpoint(vm.name, { action: "restore", name: cp.name });
        message.success(`恢复任务已提交，虚拟机将回到「${cp.name}」`);
        void taskStore.fetch();
      } catch (err) {
        message.error(errorMessage(err));
      } finally {
        checkpointBusy.value = false;
      }
    },
  });
}

function deleteCheckpoint(vm: VM, cp: Checkpoint) {
  dialog.warning({
    title: "删除快照",
    content: `确定删除快照「${cp.name}」吗？删除后无法再恢复到该状态。`,
    positiveText: "删除",
    negativeText: "取消",
    onPositiveClick: async () => {
      checkpointBusy.value = true;
      try {
        await HyperVService.SubmitCheckpoint(vm.name, { action: "delete", name: cp.name });
        message.success(`删除任务已提交`);
        void taskStore.fetch();
        setTimeout(() => void loadCheckpoints(vm.name), 3000);
      } catch (err) {
        message.error(errorMessage(err));
      } finally {
        checkpointBusy.value = false;
      }
    },
  });
}

// ---------- 响应式 ----------
const { view } = useViewport();
/** 窄屏裁剪次要列，并取消左右固定列（固定列会吃掉手机上大半可视宽度）。 */
const displayColumns = computed(() => adaptColumns(columns, view.value));
const tableScrollWidth = computed(() => tableScrollX(view.value, 1120));
const pagination = computed(() => ({
  pageSize: pageSizeForView(view.value),
  showSizePicker: view.value !== "mobile",
  pageSizes: view.value === "mobile" ? [10, 20] : [10, 20, 30, 50, 100],
}));

/** 过渡状态：这些状态下不接受新的电源操作。 */
const TRANSITIONAL_STATES = new Set([
  "Starting",
  "Stopping",
  "Saving",
  "Pausing",
  "Resuming",
]);

/** 主按钮对应的动作；Paused 显示“恢复”，Saved 用“启动”恢复保存的状态。 */
function powerActionFor(state: string): "start" | "stop" | "resume" | null {
  if (state === "Running") return "stop";
  if (state === "Off" || state === "Saved") return "start";
  if (state === "Paused") return "resume";
  return null;
}

/** 正在提交电源/删除等操作的目标名，用于禁用按钮避免重复提交。 */
const submittingNames = ref(new Set<string>());

// ---------- 批量操作 ----------
// 队列已经支持“不同虚拟机并行”，因此一次勾选多台再批量关机是真正并发的。
const checkedNames = ref<string[]>([]);
const batchBusy = ref(false);

const checkedVMs = computed(() =>
  vmStore.items.filter((vm) => checkedNames.value.includes(vm.name))
);
const checkedRunning = computed(() =>
  checkedVMs.value.filter((vm) => vm.state === "Running")
);
const checkedOff = computed(() =>
  checkedVMs.value.filter((vm) => vm.state === "Off" || vm.state === "Saved")
);
const checkedAllOff = computed(
  () => checkedVMs.value.length > 0 && checkedVMs.value.every((vm) => vm.state === "Off")
);

// 批量删除需要输入“删除”二次确认，并且可以选择是否连带删除虚拟机文件目录。
const showBatchDelete = ref(false);
const batchDeleteFiles = ref(false);
const batchDeleteConfirm = ref("");
const batchDeleting = ref(false);
const batchDeleteValid = computed(
  () => checkedVMs.value.length > 0 && batchDeleteConfirm.value.trim() === "删除"
);

function openBatchDelete() {
  if (checkedVMs.value.length === 0) return;
  batchDeleteFiles.value = false;
  batchDeleteConfirm.value = "";
  showBatchDelete.value = true;
}

async function confirmBatchDelete() {
  if (!batchDeleteValid.value || batchDeleting.value) return;
  const targets = checkedVMs.value.slice();
  batchDeleting.value = true;
  const results = await Promise.allSettled(
    targets.map((vm) => HyperVService.SubmitDelete(vm.name, batchDeleteFiles.value))
  );
  batchDeleting.value = false;
  let submitted = 0;
  const failures: string[] = [];
  results.forEach((result, index) => {
    if (result.status === "fulfilled") {
      submitted += 1;
    } else {
      failures.push(`${targets[index].name}：${errorMessage(result.reason)}`);
    }
  });
  void taskStore.fetch();
  if (submitted > 0) {
    showBatchDelete.value = false;
    checkedNames.value = [];
  }
  if (failures.length === 0) {
    message.success(`已提交 ${submitted} 个删除任务，可在任务队列查看进度`);
  } else if (submitted === 0) {
    message.error(`全部 ${failures.length} 台提交失败：${failures[0]}`);
  } else {
    message.warning(
      `已提交 ${submitted} 个任务，${failures.length} 台失败：${failures[0]}${
        failures.length > 1 ? " 等" : ""
      }`
    );
  }
}

/** 批量提交电源操作：每台虚拟机一个独立任务，并行执行。 */
async function batchPower(action: "start" | "stop") {
  const targets = action === "start" ? checkedOff.value : checkedRunning.value;
  if (targets.length === 0) {
    message.info(
      action === "start"
        ? "所选虚拟机都不在关机或已保存状态"
        : "所选虚拟机都不在运行状态"
    );
    return;
  }
  const label = action === "start" ? "启动" : "关机";
  const extra =
    action === "stop" ? "\n\n关机是正常关闭，虚拟机会向系统发出关机信号。" : "";
  dialog.warning({
    title: `批量${label}`,
    content: `将对 ${targets.length} 台虚拟机执行${label}，每台生成一个任务并行执行。${extra}`,
    positiveText: `${label} ${targets.length} 台`,
    negativeText: "取消",
    onPositiveClick: async () => {
      batchBusy.value = true;
      // 并发提交：任务本身就是并行的，这里如果逐个 await，20 台就要等
      // 20 次网络往返，用户会以为程序卡住。提交本身很轻，直接并发。
      const results = await Promise.allSettled(
        targets.map((vm) => HyperVService.SubmitPower(vm.name, action))
      );
      let submitted = 0;
      const failures: string[] = [];
      results.forEach((result, index) => {
        if (result.status === "fulfilled") {
          submitted += 1;
        } else {
          failures.push(`${targets[index].name}：${errorMessage(result.reason)}`);
        }
      });
      batchBusy.value = false;
      void taskStore.fetch();
      if (failures.length === 0) {
        message.success(`已提交 ${submitted} 个${label}任务，正在并行执行`);
      } else if (submitted === 0) {
        message.error(`全部 ${failures.length} 台提交失败：${failures[0]}`);
      } else {
        message.warning(
          `已提交 ${submitted} 个任务，${failures.length} 台失败：${failures[0]}${
            failures.length > 1 ? " 等" : ""
          }`
        );
      }
    },
  });
}

// ---------- 用其他虚拟机的磁盘覆盖目标机 ----------
const showReplaceDisks = ref(false);
const replaceTarget = ref<VM | null>(null);
const replaceSourceName = ref("");
const replaceDeleteOld = ref(false);
const replaceSubmitting = ref(false);

// 只列出关机、代数相同的其他虚拟机；硬盘数量/格式等更细的校验由任务执行。
const replaceCandidates = computed(() => {
  const target = replaceTarget.value;
  if (!target) return [];
  return vmStore.items.filter(
    (vm) =>
      vm.name !== target.name &&
      vm.state === "Off" &&
      vm.generation === target.generation
  );
});

const replaceSourceOptions = computed(() =>
  replaceCandidates.value.map((vm) => ({
    label: `${vm.name}（第 ${vm.generation} 代）`,
    value: vm.name,
  }))
);

function openReplaceDisks(vm: VM) {
  if (vm.state !== "Off") {
    message.warning("请先关机，再覆盖虚拟机的硬盘");
    return;
  }
  replaceTarget.value = vm;
  replaceSourceName.value = "";
  replaceDeleteOld.value = false;
  showReplaceDisks.value = true;
}

async function confirmReplaceDisks() {
  const target = replaceTarget.value;
  if (!target || !replaceSourceName.value || replaceSubmitting.value) return;
  replaceSubmitting.value = true;
  try {
    const task = await HyperVService.SubmitReplaceDisks({
      sourceName: replaceSourceName.value,
      targetName: target.name,
      deleteOldDisks: replaceDeleteOld.value,
    });
    message.success(
      `覆盖硬盘任务已提交${task ? `（${task.id}）` : ""}，可在任务队列查看进度`
    );
    showReplaceDisks.value = false;
    void taskStore.fetch();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    replaceSubmitting.value = false;
  }
}

// ---------- 批量用同一台虚拟机的磁盘覆盖多台目标机 ----------
const showBatchReplace = ref(false);
const batchReplaceSource = ref("");
const batchReplaceDeleteOld = ref(false);
const batchReplaceSubmitting = ref(false);
const batchReplaceTargets = computed(() => checkedVMs.value);
const batchReplaceGeneration = computed(() => {
  const generations = new Set(batchReplaceTargets.value.map((vm) => vm.generation));
  return generations.size === 1 ? [...generations][0] : 0;
});
const batchReplaceReady = computed(
  () =>
    batchReplaceTargets.value.length > 0 &&
    batchReplaceTargets.value.every((vm) => vm.state === "Off") &&
    batchReplaceGeneration.value > 0
);
// 源虚拟机不能同时是目标，所以从候选里排除所有已勾选的虚拟机。
const batchReplaceCandidates = computed(() => {
  if (!batchReplaceGeneration.value) return [];
  return vmStore.items.filter(
    (vm) =>
      vm.state === "Off" &&
      vm.generation === batchReplaceGeneration.value &&
      !checkedNames.value.includes(vm.name)
  );
});
const batchReplaceSourceOptions = computed(() =>
  batchReplaceCandidates.value.map((vm) => ({
    label: `${vm.name}（第 ${vm.generation} 代）`,
    value: vm.name,
  }))
);

watch(checkedNames, () => {
  if (batchReplaceSource.value && checkedNames.value.includes(batchReplaceSource.value)) {
    batchReplaceSource.value = "";
  }
});

function openBatchReplace() {
  if (!batchReplaceTargets.value.length) return;
  if (!checkedAllOff.value) {
    message.warning("请先关闭所有选中的虚拟机，再批量覆盖硬盘");
    return;
  }
  if (!batchReplaceGeneration.value) {
    message.warning("所选虚拟机的代数不同，请只选择同一代的目标后再覆盖");
    return;
  }
  batchReplaceSource.value = "";
  batchReplaceDeleteOld.value = false;
  showBatchReplace.value = true;
}

async function confirmBatchReplace() {
  const targets = batchReplaceTargets.value.slice();
  const source = batchReplaceSource.value;
  if (!source || targets.length === 0 || batchReplaceSubmitting.value) return;
  if (targets.some((vm) => vm.name === source)) {
    message.warning("源虚拟机不能同时作为被覆盖的目标");
    return;
  }
  batchReplaceSubmitting.value = true;
  const results = await Promise.allSettled(
    targets.map((vm) =>
      HyperVService.SubmitReplaceDisks({
        sourceName: source,
        targetName: vm.name,
        deleteOldDisks: batchReplaceDeleteOld.value,
      })
    )
  );
  batchReplaceSubmitting.value = false;
  let submitted = 0;
  const failures: string[] = [];
  results.forEach((result, index) => {
    if (result.status === "fulfilled") {
      submitted += 1;
    } else {
      failures.push(`${targets[index].name}：${errorMessage(result.reason)}`);
    }
  });
  void taskStore.fetch();
  if (submitted > 0) {
    showBatchReplace.value = false;
    checkedNames.value = [];
  }
  if (failures.length === 0) {
    message.success(`已提交 ${submitted} 个覆盖硬盘任务，可在任务队列查看进度`);
  } else if (submitted === 0) {
    message.error(`全部 ${failures.length} 台提交失败：${failures[0]}`);
  } else {
    message.warning(
      `已提交 ${submitted} 个任务，${failures.length} 台失败：${failures[0]}${
        failures.length > 1 ? " 等" : ""
      }`
    );
  }
}

function actionOptions(vm: VM): DropdownOption[] {
  return [
    ...(consoleAvailable.value
      ? [{ label: "连接控制台", key: "connect" as const }]
      : [{ label: "浏览器远程桌面", key: "web-console" as const }]),
    {
      label: "编辑配置",
      key: "edit",
    },
    {
      label: "用其他虚拟机的磁盘覆盖…（需先关机）",
      key: "replace-disks",
      disabled: vm.state !== "Off",
    },
    {
      label: "远程桌面账号",
      key: "credential",
    },
    {
      label: "设置租期",
      key: "lease",
    },
    {
      label: "端口转发",
      key: "forward",
    },
    { type: "divider", key: "divider-1" },
    { label: "启动", key: "start", disabled: vm.state !== "Off" && vm.state !== "Saved" },
    {
      label: "关机",
      key: "stop",
      disabled: vm.state !== "Running" && vm.state !== "Saved" && vm.state !== "Paused",
    },
    { label: "强制断电", key: "turnoff", disabled: vm.state === "Off" },
    { type: "divider", key: "divider-2" },
    { label: "保存状态", key: "save", disabled: vm.state !== "Running" },
    { label: "暂停", key: "pause", disabled: vm.state !== "Running" },
    { label: "恢复", key: "resume", disabled: vm.state !== "Paused" },
    {
      label: "重启",
      key: "restart",
      disabled: vm.state !== "Running",
    },
    { type: "divider", key: "divider-3" },
    { label: "删除虚拟机", key: "delete" },
  ];
}

async function handleAction(key: string, vm: VM) {
  switch (key) {
    case "connect":
      await openConsole(vm);
      return;
    case "web-console":
      openWebConsole(vm);
      return;
    case "edit":
      openEdit(vm);
      return;
    case "replace-disks":
      openReplaceDisks(vm);
      return;
    case "credential":
      openCredential(vm);
      return;
    case "lease":
      // 跳到租期页，并让它自动打开这台虚拟机的纳管/编辑弹窗。
      void router.push({ path: "/leases", query: { vm: vm.name } });
      return;
    case "forward":
      openPortForward(vm);
      return;
    case "delete":
      openDelete(vm);
      return;
    // 强制断电会立刻切断电源，未保存的数据直接丢失；重启会中断正在运行
    // 的进程。两者都无法撤销，必须二次确认。
    case "turnoff":
      dialog.warning({
        title: "强制断电",
        content: `将强制关闭「${vm.name}」，不做正常关机流程。如果虚拟机卡在关机或 Windows 更新状态，会等待并重试，仍无响应时会终止该虚拟机的 Hyper-V 工作进程。虚拟机内未保存的数据会丢失，文件系统也可能损坏。确定继续？`,
        positiveText: "强制断电",
        negativeText: "取消",
        onPositiveClick: () => submitPower(vm, key),
      });
      return;
    case "restart":
      dialog.warning({
        title: "重启虚拟机",
        content: `将重启「${vm.name}」，虚拟机内的服务会短暂中断。确定继续？`,
        positiveText: "重启",
        negativeText: "取消",
        onPositiveClick: () => submitPower(vm, key),
      });
      return;
    default:
      await submitPower(vm, key);
  }
}

async function submitPower(vm: VM, action: string) {
  // 防重复提交：同一条虚拟机在请求返回前不接受第二次点击，
  // 否则第二次会撞上“已有未完成的同类任务”并弹一个红色错误。
  if (submittingNames.value.has(vm.name)) return;
  submittingNames.value = new Set(submittingNames.value).add(vm.name);
  try {
    const task = await HyperVService.SubmitPower(vm.name, action);
    message.success(
      `已提交${powerActionLabel(action)}任务${task ? `（${task.id}）` : ""}，可在任务队列查看进度`
    );
    void taskStore.fetch();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    const next = new Set(submittingNames.value);
    next.delete(vm.name);
    submittingNames.value = next;
  }
}

/** 电源动作的中文标签，用于提示文案。 */
function powerActionLabel(action: string): string {
  switch (action) {
    case "start":
      return "启动";
    case "stop":
      return "关机";
    case "turnoff":
      return "强制断电";
    case "save":
      return "保存状态";
    case "pause":
      return "暂停";
    case "resume":
      return "恢复";
    case "restart":
      return "重启";
    default:
      return "电源";
  }
}

const detailLoading = ref(false);
const detailError = ref("");

async function openDetail(vm: VM) {
  selectedName.value = vm.name;
  showDetail.value = true;
  detailError.value = "";
  // 先清空上一次的快照与指标，避免串台。
  checkpoints.value = [];
  metricSamples.value = [];
  metricsUpdatedAt.value = "";
  metricsError.value = "";
  void loadCheckpoints(vm.name);
  void loadMetrics(vm.name);
  startMetricPolling(vm.name);

  detailLoading.value = true;
  try {
    const detail = await vmStore.fetchDetail(vm.name);
    if (!detail) {
      // 详情失败不再借用列表级错误，避免整页报“读取列表失败”。
      detailError.value = vmStore.error || "读取虚拟机详情失败";
    }
  } finally {
    detailLoading.value = false;
  }
}

/** 把 Hyper-V 英文状态翻译成中文，用于提示文案。 */
function stateLabelOf(state: string): string {
  switch (state) {
    case "Running":
      return "运行中";
    case "Off":
      return "已关机";
    case "Saved":
      return "已保存";
    case "Paused":
      return "已暂停";
    case "Starting":
      return "启动中";
    case "Stopping":
      return "停止中";
    case "Saving":
      return "保存中";
    case "Pausing":
      return "暂停中";
    case "Resuming":
      return "恢复中";
    default:
      return state;
  }
}

function formatGB(bytes: number): string {
  return `${(bytes / 1024 / 1024 / 1024).toFixed(1)} GB`;
}

function formatGBOrDash(bytes: number): string {
  return bytes > 0 ? formatGB(bytes) : "—";
}

function minSafeBytes(disk: DiskInfo): number {
  return Math.max(disk.minimumSizeBytes || 0, disk.fileSizeBytes || 0);
}

function suggestedDiskGB(disk: DiskInfo): number {
  const current = Math.ceil((disk.virtualSizeBytes || 0) / 1024 ** 3);
  const safe = Math.ceil(minSafeBytes(disk) / 1024 ** 3);
  return Math.max(current, safe + 10, Math.ceil(current * 1.25));
}

function diskRowWarning(disk: DiskInfo, index: number): string {
  const sizeGB = Number(editDiskSizes.value[index] || 0);
  if (sizeGB < 1) return "容量至少 1 GB";
  const newBytes = sizeGB * 1024 ** 3;
  const safe = minSafeBytes(disk);
  if (newBytes < safe) {
    return `低于安全下限 ${formatGB(safe)}，缩小可能丢失数据`;
  }
  if (disk.vhdType === "Differencing" && newBytes !== disk.virtualSizeBytes) {
    return "差异磁盘不能单独调整容量";
  }
  if (disk.vhdType === "Fixed" && newBytes < (disk.virtualSizeBytes || 0)) {
    return "固定大小硬盘不支持缩小";
  }
  if (newBytes < (disk.virtualSizeBytes || 0)) {
    return "缩小操作可能导致来宾分区数据丢失";
  }
  return "";
}

async function openEdit(vm: VM) {
  // 先用列表摘要撑起弹窗，再异步补全磁盘、安全与网络详情，避免“点了没反应”。
  const requestID = ++editRequestID;
  editSource.value = vm;
  editLoading.value = true;
  showEdit.value = true;
  try {
    const detail = await vmStore.fetchDetail(vm.name);
    if (requestID !== editRequestID) return;
    if (detail) {
      editSource.value = detail;
    } else if (vmStore.error) {
      message.warning(`读取完整配置失败，已使用列表摘要：${vmStore.error}`);
    }
    fillEditForm(editSource.value);
  } finally {
    if (requestID === editRequestID) {
      editLoading.value = false;
    }
  }
}

/** 通过 PowerShell Direct 把来宾系统网卡切换为 DHCP。 */
async function applyGuestDHCP() {
  const source = editSource.value;
  if (!source) return;
  dhcpApplying.value = true;
  try {
    const result = await setVMNetworkDHCP(source.name);
    const addresses = (result.addresses ?? [])
      .filter((item) => item.ip)
      .map((item) => `${item.interfaceAlias}: ${item.ip}`)
      .join("，");
    if (addresses) {
      message.success(`已切换为自动获取 IP：${addresses}`);
    } else {
      message.success("已让虚拟机重新获取 IP，请稍等几秒后在列表里刷新查看");
    }
    // 来宾 IP 变化后，刷新一次详情，让网络页显示新的地址。
    setTimeout(() => {
      void vmStore.fetchDetail(source.name);
    }, 2500);
  } catch (err) {
    const text = errorMessage(err);
    // 没有凭据时 PowerShell Direct 无法登录来宾系统，直接把账号设置弹窗打开，
    // 用户不需要再去菜单里找“账号”入口。
    if (text.includes("还没有保存账号密码")) {
      message.warning("请先保存这台虚拟机的 Windows 管理员账号密码，再重新点击");
      openCredential(source);
    } else {
      message.error(text);
    }
  } finally {
    dhcpApplying.value = false;
  }
}

function fillEditForm(source: VM) {
  editForm.name = source.name;
  editForm.startupMB = source.memoryStartupMB;
  editForm.dynamic = source.dynamicMemoryEnabled;
  editForm.minimumMB = source.memoryMinimumMB || 1024;
  editForm.maximumMB = source.memoryMaximumMB || Math.max(source.memoryStartupMB, 8192);
  editForm.cpuCount = source.processorCount;
  editForm.switchName = "";
  editForm.bandwidthMbps = Math.round(
    (source.networks?.[0]?.maximumBandwidthBps ?? 0) / 1_000_000
  );
  editForm.checkpointsEnabled = source.checkpointType !== "Disabled";
  editForm.nestedVirtualization = source.nestedVirtualization;
  editForm.notes = source.notes ?? "";
  // 取第一块光驱里的镜像，作为“未改动”的基准。
  const currentISO = (source.dvdDrives ?? [])[0]?.path ?? "";
  editForm.isoPath = currentISO;
  editForm.isoPathOriginal = currentISO;
  editForm.automaticStartAction = source.automaticStartAction || "Nothing";
  editForm.automaticStartDelay = source.automaticStartDelay ?? 0;
  editForm.automaticStopAction = source.automaticStopAction || "ShutDown";
  editForm.automaticCheckpoints = source.automaticCheckpoints ?? true;
  editForm.processorReserve = source.processorReserve ?? 0;
  editForm.processorMaximum = source.processorMaximum ?? 100;
  editForm.processorWeight = source.processorWeight ?? 100;
  editForm.processorMigration = source.processorMigration ?? false;
  editForm.hwThreadsPerCore = source.hwThreadsPerCore ?? 0;
  editForm.memoryBuffer = source.memoryBuffer ?? 0;
  editForm.memoryPriority = source.memoryPriority ?? 50;
  editForm.secureBoot = source.secureBoot === "On";
  editForm.secureBootTemplate = source.secureBootTemplate || "MicrosoftWindows";
  editForm.networkBootProtocol = source.networkBootProtocol || "IPv4";
  editForm.tpmEnabled = source.tpmEnabled ?? false;
  editForm.encryptTraffic = source.encryptTraffic ?? false;
  editForm.vbsOptOut = source.vbsOptOut ?? false;
  editForm.networkAdapters = (source.networks ?? []).map((adapter) => ({
    id: adapter.id || adapter.name,
    name: adapter.name,
    switchName: adapter.switchName || "",
    dynamicMacAddress: adapter.dynamicMacAddress,
    staticMacAddress: adapter.macAddress || "",
    macAddressSpoofing: adapter.macAddressSpoofing || "Off",
    dhcpGuard: adapter.dhcpGuard || "Off",
    routerGuard: adapter.routerGuard || "Off",
    vlanMode: adapter.vlanMode === "Access" ? "Access" : "Untagged",
    vlanID: adapter.vlanID || 1,
    deviceNaming: adapter.deviceNaming || "Off",
    vmqWeight: adapter.vmqWeight ?? 0,
    iovWeight: adapter.iovWeight ?? 0,
    ipsecOffload: adapter.ipsecOffload ?? false,
    stormLimit: adapter.stormLimit ?? 0,
    bandwidthMbps: adapter.maximumBandwidthBps
      ? Math.round(adapter.maximumBandwidthBps / 1_000_000)
      : 0,
    status: adapter.status,
    ipAddresses: adapter.ipAddresses ?? [],
  }));
  editForm.integrationServices = (source.integrationServices ?? []).map((service) => ({
    name: service.name,
    displayName: service.displayName,
    enabled: service.enabled,
  }));
  editOriginalAdapters.value = editForm.networkAdapters.map((adapter) => ({
    ...adapter,
  }));
  editOriginal.value = {
    tpmEnabled: editForm.tpmEnabled,
    secureBoot: editForm.secureBoot,
    secureBootTemplate: editForm.secureBootTemplate,
    networkBootProtocol: editForm.networkBootProtocol,
    encryptTraffic: editForm.encryptTraffic,
    vbsOptOut: editForm.vbsOptOut,
  };
  editDiskSizes.value = (source.hardDrives ?? []).map((disk) =>
    Math.max(1, Math.round((disk.virtualSizeBytes || 0) / 1024 ** 3))
  );
  editBaseline.value = editFormSignature();
}

function editFormSignature(): string {
  return JSON.stringify({
    form: editForm,
    disks: editDiskSizes.value,
    security: editOriginal.value,
  });
}

function isEditDirty(): boolean {
  return !!editBaseline.value && editBaseline.value !== editFormSignature();
}

function closeEdit(force = false) {
  if (savingEdit.value) return;
  if (!force && !editLoading.value && isEditDirty()) {
    dialog.warning({
      title: "放弃未保存的修改？",
      content: "当前编辑的配置还没有提交，关闭后这些修改会丢失。",
      positiveText: "放弃修改",
      negativeText: "继续编辑",
      onPositiveClick: () => {
        showEdit.value = false;
      },
    });
    return;
  }
  showEdit.value = false;
}

function onEditShowChange(value: boolean) {
  if (value) {
    showEdit.value = true;
    return;
  }
  closeEdit();
}

function resetEditForm() {
  if (editSource.value) {
    fillEditForm(editSource.value);
  }
}

function editRunningWarning(): string {
  const state = editSource.value?.state ?? "";
  if (state === "Off" || !state) return "";
  const locked: string[] = ["CPU 核数"];
  if (nestedSupported.value) locked.push("嵌套虚拟化");
  if (editSource.value?.generation === 2 && supportsTpm(caps.value, 2)) locked.push("TPM");
  if (editSource.value?.generation === 2 && supportsSecureBoot(caps.value, 2)) locked.push("安全启动/固件");
  if (supportsEncryptTraffic(caps.value)) locked.push("加密选项");
  return `虚拟机正在运行：${locked.join("、")}需要关机后才能修改，已暂时禁用；内存、备注、自动启动、网络适配器和集成服务可以继续在线修改。`;
}

async function saveEdit() {
  const vm = editSource.value;
  if (!vm || editLoading.value || savingEdit.value) return;

  const name = editForm.name.trim();
  if (!name) {
    message.warning("虚拟机名称不能为空");
    return;
  }
  if (name.length > 100 || /[\\/:*?"<>|]/.test(name)) {
    message.warning('名称不能包含 \\ / : * ? " < > | 这些字符，且不能超过 100 个字符');
    return;
  }
  const startupMB = Number(editForm.startupMB);
  const minimumMB = Number(editForm.minimumMB);
  const maximumMB = Number(editForm.maximumMB);
  if (!startupMB || startupMB < 256) {
    message.warning("启动内存不能小于 256 MB");
    return;
  }
  if (editForm.dynamic) {
    if (!minimumMB || minimumMB < 256 || !maximumMB || maximumMB < 256) {
      message.warning("动态内存最小值和最大值都不能小于 256 MB");
      return;
    }
    if (minimumMB > startupMB) {
      message.warning("动态内存最小值不能大于启动内存");
      return;
    }
    if (startupMB > maximumMB) {
      message.warning("启动内存不能大于动态内存最大值");
      return;
    }
  }
  const cpuCount = Number(editForm.cpuCount);
  if (!cpuCount || cpuCount < 1 || cpuCount > 128) {
    message.warning("CPU 核数必须在 1 到 128 之间");
    return;
  }

  const changes: DiskChange[] = (vm.hardDrives ?? []).flatMap((disk, index) => {
    const sizeGB = Number(editDiskSizes.value[index] || 0);
    if (!sizeGB || sizeGB < 1) return [];
    const sizeBytes = Math.round(sizeGB * 1024 ** 3);
    if (sizeBytes === disk.virtualSizeBytes) return [];
    return [{
      disk,
      sizeGB,
      sizeBytes,
      shrink: sizeBytes < (disk.virtualSizeBytes || 0),
    }];
  });

  const unsafe = changes.find((item) => item.sizeBytes < minSafeBytes(item.disk));
  if (unsafe) {
    message.error(
      `${unsafe.disk.path} 新容量 ${unsafe.sizeGB} GB 低于安全下限 ${formatGB(minSafeBytes(unsafe.disk))}，不允许缩小`
    );
    return;
  }

  const invalidType = changes.find((item) =>
    item.disk.vhdType === "Differencing"
      ? item.sizeBytes !== item.disk.virtualSizeBytes
      : item.disk.vhdType === "Fixed" && item.shrink
  );
  if (invalidType) {
    message.error(
      invalidType.disk.vhdType === "Differencing"
        ? "差异磁盘不能单独调整容量"
        : "固定大小硬盘不支持缩小"
    );
    return;
  }

  // 扩容也需要先关机，但之前只有缩容会确认，用户可能在运行中静默被强制关机。
  if (!changes.some((item) => item.shrink) && changes.length > 0 && vm.state !== "Off") {
    const detail = changes
      .map(
        (item) =>
          `${item.disk.path}\n  ${formatGB(item.disk.virtualSizeBytes)} → ${item.sizeGB} GB`
      )
      .join("\n\n");
    dialog.warning({
      title: "调整硬盘需要先关闭虚拟机",
      content: `虚拟机的当前状态是「${stateLabelOf(vm.state)}」。\n\n${detail}\n\n任务会先强制关闭虚拟机再调整容量，未保存的系统状态会丢失。`,
      positiveText: "关机并调整",
      negativeText: "取消",
      onPositiveClick: () => submitEdit(vm, changes),
    });
    return;
  }

  if (changes.some((item) => item.shrink)) {
    const detail = changes
      .filter((item) => item.shrink)
      .map(
        (item) =>
          `${item.disk.path}\n  ${formatGB(item.disk.virtualSizeBytes)} → ${item.sizeGB} GB（安全下限 ${formatGB(minSafeBytes(item.disk))}）`
      )
      .join("\n\n");
    dialog.warning({
      title: "缩小虚拟硬盘可能导致数据丢失",
      content: `${detail}\n\n缩小前请确认来宾系统内已经腾出足够空间。任务会先关闭虚拟机；Hyper-V 只调整虚拟容量，不会自动缩带来宾分区。`,
      positiveText: "确认缩小并提交",
      negativeText: "取消",
      onPositiveClick: () => submitEdit(vm, changes),
    });
    return;
  }

  await submitEdit(vm, changes);
}

async function submitEdit(vm: VM, changes: DiskChange[]) {
  const networkAdapters: NonNullable<EditRequest["networkAdapters"]> = [];
  editForm.networkAdapters.forEach((adapter, index) => {
    const original = editOriginalAdapters.value[index];
    if (!original) return;
    const update: NonNullable<EditRequest["networkAdapters"]>[number] = {
      id: adapter.id,
      name: adapter.name,
    };
    let changed = false;
    if (adapter.switchName && adapter.switchName !== original.switchName) {
      update.switchName = adapter.switchName;
      changed = true;
    }
    if (adapter.dynamicMacAddress !== original.dynamicMacAddress) {
      update.dynamicMacAddress = adapter.dynamicMacAddress;
      changed = true;
    }
    if (
      !adapter.dynamicMacAddress &&
      adapter.staticMacAddress &&
      adapter.staticMacAddress !== original.staticMacAddress
    ) {
      update.staticMacAddress = adapter.staticMacAddress;
      changed = true;
    }
    if (adapter.macAddressSpoofing !== original.macAddressSpoofing) {
      update.macAddressSpoofing = adapter.macAddressSpoofing;
      changed = true;
    }
    if (adapter.dhcpGuard !== original.dhcpGuard) {
      update.dhcpGuard = adapter.dhcpGuard;
      changed = true;
    }
    if (adapter.routerGuard !== original.routerGuard) {
      update.routerGuard = adapter.routerGuard;
      changed = true;
    }
    if (adapter.deviceNaming !== original.deviceNaming) {
      update.deviceNaming = adapter.deviceNaming;
      changed = true;
    }
    if (adapter.vmqWeight !== original.vmqWeight) {
      update.vmqWeight = Number(adapter.vmqWeight);
      changed = true;
    }
    if (adapter.iovWeight !== original.iovWeight) {
      update.iovWeight = Number(adapter.iovWeight);
      changed = true;
    }
    if (adapter.ipsecOffload !== original.ipsecOffload) {
      update.ipsecOffload = adapter.ipsecOffload;
      changed = true;
    }
    if (adapter.stormLimit !== original.stormLimit) {
      update.stormLimit = Number(adapter.stormLimit);
      changed = true;
    }
    if (adapter.bandwidthMbps !== original.bandwidthMbps) {
      update.bandwidthMbps = Number(adapter.bandwidthMbps);
      changed = true;
    }
    if (
      adapter.vlanMode !== original.vlanMode ||
      (adapter.vlanMode === "Access" && adapter.vlanID !== original.vlanID)
    ) {
      update.vlanMode = adapter.vlanMode;
      if (adapter.vlanMode === "Access") {
        update.vlanID = Number(adapter.vlanID);
      }
      changed = true;
    }
    if (changed) networkAdapters.push(update);
  });

  const security: NonNullable<EditRequest["security"]> = {};
  const originalSecurity = editOriginal.value;
  if (originalSecurity) {
    if (editForm.tpmEnabled !== originalSecurity.tpmEnabled) {
      security.tpmEnabled = editForm.tpmEnabled;
    }
    if (editForm.secureBoot !== originalSecurity.secureBoot) {
      security.secureBoot = editForm.secureBoot;
    }
    if (
      editForm.secureBoot &&
      editForm.secureBootTemplate !== originalSecurity.secureBootTemplate
    ) {
      security.secureBootTemplate = editForm.secureBootTemplate;
    }
    if (editForm.networkBootProtocol !== originalSecurity.networkBootProtocol) {
      security.preferredNetworkBootProtocol = editForm.networkBootProtocol;
    }
    if (editForm.encryptTraffic !== originalSecurity.encryptTraffic) {
      security.encryptStateAndVmMigrationTraffic = editForm.encryptTraffic;
    }
    if (editForm.vbsOptOut !== originalSecurity.vbsOptOut) {
      security.virtualizationBasedSecurityOptOut = editForm.vbsOptOut;
    }
  }
  const securityPayload =
    Object.keys(security).length > 0 ? security : undefined;

  const integrationServices = editForm.integrationServices
    .filter((service) => {
      const original = (vm.integrationServices ?? []).find(
        (item) => item.name === service.name
      );
      return !!original && original.enabled !== service.enabled;
    })
    .map((service) => ({ name: service.name, enabled: service.enabled }));

  const request: EditRequest = {};
  let changed = false;

  const name = editForm.name.trim();
  if (name && name !== vm.name) {
    request.newName = name;
    changed = true;
  }

  const sourceMinimum = vm.memoryMinimumMB || 1024;
  const sourceMaximum = vm.memoryMaximumMB || Math.max(vm.memoryStartupMB, 8192);
  if (
    Number(editForm.startupMB) !== vm.memoryStartupMB ||
    editForm.dynamic !== vm.dynamicMemoryEnabled ||
    (editForm.dynamic &&
      (Number(editForm.minimumMB) !== sourceMinimum ||
        Number(editForm.maximumMB) !== sourceMaximum))
  ) {
    request.memory = {
      startupMB: Number(editForm.startupMB),
      dynamic: editForm.dynamic,
      minimumMB: Number(editForm.minimumMB),
      maximumMB: Number(editForm.maximumMB),
    };
    changed = true;
  }

  if (Number(editForm.cpuCount) !== vm.processorCount) {
    request.cpuCount = Number(editForm.cpuCount);
    changed = true;
  }
  if (editForm.checkpointsEnabled !== (vm.checkpointType !== "Disabled")) {
    request.checkpointsEnabled = editForm.checkpointsEnabled;
    changed = true;
  }
  if (nestedSupported.value && editForm.nestedVirtualization !== vm.nestedVirtualization) {
    request.nestedVirtualization = editForm.nestedVirtualization;
    changed = true;
  }
  if (editForm.notes !== (vm.notes ?? "")) {
    request.notes = editForm.notes;
    changed = true;
  }
  // 只在 ISO 改动时提交，避免每次编辑都重设光驱。
  if (editForm.isoPath.trim() !== editForm.isoPathOriginal.trim()) {
    request.isoPath = editForm.isoPath.trim();
    changed = true;
  }
  if (editForm.automaticStartAction !== (vm.automaticStartAction || "Nothing")) {
    request.automaticStartAction = editForm.automaticStartAction;
    changed = true;
  }
  if (Number(editForm.automaticStartDelay) !== (vm.automaticStartDelay ?? 0)) {
    request.automaticStartDelay = Number(editForm.automaticStartDelay);
    changed = true;
  }
  if (editForm.automaticStopAction !== (vm.automaticStopAction || "ShutDown")) {
    request.automaticStopAction = editForm.automaticStopAction;
    changed = true;
  }
  if (editForm.automaticCheckpoints !== (vm.automaticCheckpoints ?? true)) {
    request.automaticCheckpoints = editForm.automaticCheckpoints;
    changed = true;
  }
  if (Number(editForm.processorReserve) !== (vm.processorReserve ?? 0)) {
    request.processorReserve = Number(editForm.processorReserve);
    changed = true;
  }
  if (Number(editForm.processorMaximum) !== (vm.processorMaximum ?? 100)) {
    request.processorMaximum = Number(editForm.processorMaximum);
    changed = true;
  }
  if (Number(editForm.processorWeight) !== (vm.processorWeight ?? 100)) {
    request.processorWeight = Number(editForm.processorWeight);
    changed = true;
  }
  if (editForm.processorMigration !== (vm.processorMigration ?? false)) {
    request.processorMigration = editForm.processorMigration;
    changed = true;
  }
  if (Number(editForm.hwThreadsPerCore) !== (vm.hwThreadsPerCore ?? 0)) {
    request.hwThreadsPerCore = Number(editForm.hwThreadsPerCore);
    changed = true;
  }
  if (editForm.dynamic && Number(editForm.memoryBuffer) !== (vm.memoryBuffer ?? 0)) {
    request.memoryBuffer = Number(editForm.memoryBuffer);
    changed = true;
  }
  if (Number(editForm.memoryPriority) !== (vm.memoryPriority ?? 50)) {
    request.memoryPriority = Number(editForm.memoryPriority);
    changed = true;
  }
  if (networkAdapters.length > 0) {
    request.networkAdapters = networkAdapters;
    changed = true;
  }
  if (securityPayload) {
    request.security = securityPayload;
    changed = true;
  }
  if (integrationServices.length > 0) {
    request.integrationServices = integrationServices;
    changed = true;
  }
  if (changes.length > 0) {
    request.disks = changes.map((item) => ({
      path: item.disk.path,
      sizeBytes: item.sizeBytes,
      allowShrink: true,
    }));
    request.stopVMForDiskResize = true;
    changed = true;
  }

  if (!changed) {
    message.info("没有检测到配置变更");
    return;
  }

  savingEdit.value = true;
  try {
    const task = await HyperVService.SubmitEdit(vm.name, request);
    message.success(`已提交编辑任务${task ? `（${task.id}）` : ""}`);
    editBaseline.value = editFormSignature();
    showEdit.value = false;
    if (request.newName) {
      // 改名任务完成后旧名称会消失，先关闭详情抽屉避免停留在旧数据。
      showDetail.value = false;
    }
    void taskStore.fetch();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    savingEdit.value = false;
  }
}

function openDelete(vm: VM) {
  deleteTarget.value = vm;
  deleteConfirmName.value = "";
  deleteFiles.value = false;
  showDelete.value = true;
}

const deleteConfirmValid = computed(
  () => !!deleteTarget.value && deleteConfirmName.value === deleteTarget.value.name
);

const deleting = ref(false);

/** 选择一个 ISO 文件填入编辑表单。 */
async function browseEditISO() {
  try {
    const initial = editForm.isoPath || (editSource.value?.path ?? "");
    const file = await HyperVService.PickFileIn(
      "选择 ISO 镜像",
      "镜像文件",
      "*.iso",
      initial
    );
    if (file) editForm.isoPath = file;
  } catch (err) {
    // 网页端没有原生对话框时，提示用户直接输入路径。
    if (isBrowserMode) {
      message.info("当前在浏览器中，请直接在上面输入宿主机上的 ISO 绝对路径");
      return;
    }
    message.error(errorMessage(err));
  }
}

async function confirmDelete() {
  const vm = deleteTarget.value;
  if (!vm || !deleteConfirmValid.value || deleting.value) return;
  deleting.value = true;
  try {
    const task = await HyperVService.SubmitDelete(vm.name, deleteFiles.value);
    message.success(
      `删除任务已提交${task ? `（${task.id}）` : ""}，可在任务队列查看进度`
    );
    showDelete.value = false;
    showDetail.value = false;
    void taskStore.fetch();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    deleting.value = false;
  }
}

const switchesError = ref("");

async function fetchSwitches() {
  try {
    const items = await HyperVService.ListSwitches();
    switches.value = items ?? [];
    switchesError.value = "";
  } catch (err) {
    // 之前这里静默清空，交换机下拉会变成“没有选项”且不解释原因。
    switches.value = [];
    switchesError.value = errorMessage(err);
  }
}

async function loadPortForwards() {
  try {
    portForwards.value = (await HyperVService.ListPortForwards()) ?? [];
  } catch {
    portForwards.value = [];
  }
}

// 端口转发可以绑定虚拟机名（跟随 IP），也可以使用固定 IP。
function vmForwardRules(vm: VM): PortForwardRule[] {
  const ips = new Set<string>();
  for (const adapter of vm.networks ?? []) {
    for (const ip of adapter.ipAddresses ?? []) {
      if (ip && !ip.includes(":")) ips.add(ip);
    }
  }
  return portForwards.value.filter((rule) => {
    if (rule.vmName) {
      return rule.vmName.toLowerCase() === vm.name.toLowerCase();
    }
    return Boolean(rule.internalIPAddress && ips.has(rule.internalIPAddress));
  });
}

function openPortForward(vm: VM) {
  void router.push({ path: "/portforward", query: { vm: vm.name } });
}

// ---------- 远程桌面账号（网页端打开远程桌面、PowerShell Direct 自动登录） ----------
const credentialMap = ref<Record<string, VMCredentialView>>({});
const showCredential = ref(false);
const credentialVMName = ref("");
const credentialSaving = ref(false);
const credentialForm = reactive({ username: "", password: "", domain: "" });

const credentialVM = computed(
  () => vmStore.items.find((vm) => vm.name === credentialVMName.value) ?? null
);
const credentialOptions = computed(() =>
  vmStore.items.map((vm) => ({ label: vm.name, value: vm.name }))
);
const credentialHasSaved = computed(
  () => Boolean(credentialMap.value[credentialVMName.value]?.hasPassword)
);

async function loadCredentials() {
  try {
    const items = await listVMCredentials();
    credentialMap.value = Object.fromEntries(items.map((item) => [item.vmName, item]));
  } catch {
    // 凭据库读取失败不影响虚拟机列表本身，打开弹窗时再提示。
  }
}

function fillCredentialForm(name: string) {
  const saved = credentialMap.value[name];
  credentialForm.username = saved?.username ?? "";
  credentialForm.domain = saved?.domain ?? "";
  credentialForm.password = "";
}

function onCredentialVMChange(name: string) {
  fillCredentialForm(name);
}

/** 不传虚拟机时打开管理弹窗，默认选中当前列表的第一台。 */
function openCredential(vm?: VM) {
  const name =
    vm?.name ?? (credentialVMName.value || credentialOptions.value[0]?.value || "");
  credentialVMName.value = name;
  fillCredentialForm(name);
  showCredential.value = true;
}

async function saveCredential() {
  const name = credentialVMName.value;
  if (!name) {
    message.warning("请选择要保存账号的虚拟机");
    return;
  }
  if (!credentialForm.username.trim()) {
    message.warning("请输入虚拟机里的 Windows 用户名");
    return;
  }
  if (!credentialForm.password && !credentialHasSaved.value) {
    message.warning("首次保存需要填写密码");
    return;
  }
  credentialSaving.value = true;
  try {
    await saveVMCredential(name, {
      username: credentialForm.username.trim(),
      domain: credentialForm.domain.trim(),
      password: credentialForm.password,
    });
    await loadCredentials();
    showCredential.value = false;
    message.success(`已保存「${name}」的账号密码`);
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    credentialSaving.value = false;
  }
}

async function clearCredential() {
  const name = credentialVMName.value;
  if (!name) return;
  credentialSaving.value = true;
  try {
    await removeVMCredential(name);
    await loadCredentials();
    credentialForm.password = "";
    showCredential.value = false;
    message.success("已删除保存的账号密码");
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    credentialSaving.value = false;
  }
}

function forwardTargetText(rule: PortForwardRule, vm: VM): string {
  if (rule.vmName) {
    return vmIPv4(vm) || "等待虚拟机 IP";
  }
  return rule.internalIPAddress || "—";
}

async function refresh() {
  // 虚拟机列表是主要等待项，交换机与端口转发在后台更新即可。
  await vmStore.fetch({ force: true });
  void fetchSwitches();
  void loadPortForwards();
}

let refreshTimer: ReturnType<typeof setInterval> | undefined;

function setupAutoRefresh() {
  if (refreshTimer) clearInterval(refreshTimer);
  refreshTimer = undefined;
  if (!autoRefresh.value) return;
  const seconds = Math.max(app.settings?.autoRefreshSeconds ?? 10, 3);
  refreshTimer = setInterval(() => {
    if (!document.hidden) {
      // 自动刷新走轻量摘要接口，静默更新，不显示表格 loading 遮罩。
      void vmStore.fetch({ silent: true });
    }
  }, seconds * 1000);
}

watch(
  () => [autoRefresh.value, app.settings?.autoRefreshSeconds],
  () => setupAutoRefresh()
);

onMounted(() => {
  void vmStore.fetch();
  void fetchSwitches();
  void loadPortForwards();
  void loadCredentials();
  setupAutoRefresh();
});

onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer);
  stopMetricPolling();
});

function onCheckedChange(keys: Array<string | number>) {
  checkedNames.value = keys.map((key) => String(key));
}

async function restartElevated() {
  try {
    await HyperVService.RestartElevated();
  } catch (err) {
    message.error(errorMessage(err));
  }
}
</script>

<template>
  <PageHeader title="虚拟机" subtitle="查看状态、连接控制台并管理电源与配置">
    <n-button size="small" @click="openCredential()">
      <template #icon>
        <n-icon :component="KeyOutline" />
      </template>
      账号
    </n-button>
    <n-button size="small" @click="router.push('/clone')">
      <template #icon>
        <n-icon :component="CopyOutline" />
      </template>
      克隆
    </n-button>
    <n-button size="small" type="primary" @click="router.push('/create')">
      <template #icon>
        <n-icon :component="AddCircleOutline" />
      </template>
      新建虚拟机
    </n-button>
  </PageHeader>

  <n-alert
    v-if="vmStore.error"
    type="warning"
    class="inline-error"
    title="读取虚拟机列表失败"
  >
    <div class="list-error">
      <span>{{ vmStore.error }}</span>
      <n-button v-if="!app.isAdmin && !isBrowserMode" size="tiny" type="warning" ghost @click="restartElevated">
        以管理员身份重启
      </n-button>
    </div>
  </n-alert>

  <div class="toolbar">
    <n-input v-model:value="search" placeholder="搜索虚拟机名称" clearable style="width: 220px">
      <template #prefix>
        <n-icon :component="SearchOutline" />
      </template>
    </n-input>
    <n-select
      v-model:value="stateFilter"
      :options="stateOptions"
      placeholder="全部状态"
      clearable
      style="width: 140px"
    />
    <span class="spacer"></span>
    <span v-if="vmStore.refreshing" class="cell-muted">后台更新中…</span>
    <n-switch v-model:value="autoRefresh" size="small" />
    <span class="cell-muted">自动刷新</span>
    <n-button size="small" :loading="vmStore.loading" @click="refresh">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      刷新
    </n-button>
  </div>

  <transition name="alert">
    <div v-if="checkedNames.length > 0" class="batch-bar">
      <span class="batch-count">已选 {{ checkedNames.length }} 台</span>
      <span class="batch-hint">
        运行中 {{ checkedRunning.length }} · 已关机 {{ checkedOff.length }}
      </span>
      <span class="spacer" />
      <n-button
        size="small"
        type="primary"
        :loading="batchBusy"
        :disabled="checkedOff.length === 0"
        @click="batchPower('start')"
      >
        批量启动{{ checkedOff.length > 0 ? `（${checkedOff.length}）` : "" }}
      </n-button>
      <n-button
        size="small"
        type="warning"
        :loading="batchBusy"
        :disabled="checkedRunning.length === 0"
        @click="batchPower('stop')"
      >
        批量关机{{ checkedRunning.length > 0 ? `（${checkedRunning.length}）` : "" }}
      </n-button>
      <n-button
        size="small"
        type="error"
        :loading="batchDeleting"
        :disabled="checkedNames.length === 0"
        @click="openBatchDelete"
      >
        批量删除{{ checkedNames.length > 0 ? `（${checkedNames.length}）` : "" }}
      </n-button>
      <n-button
        size="small"
        :disabled="!batchReplaceReady"
        title="需要所选虚拟机全部关机、代数相同，并且源虚拟机不能是目标之一"
        @click="openBatchReplace"
      >
        批量覆盖硬盘{{ checkedNames.length > 0 ? `（${checkedNames.length}）` : "" }}
      </n-button>
      <n-button size="small" quaternary @click="checkedNames = []">取消选择</n-button>
    </div>
  </transition>

  <div class="panel table-panel">
    <n-data-table
      :columns="displayColumns"
      :data="filteredVMs"
      :loading="vmStore.loading"
      :bordered="false"
      :single-line="view !== 'desktop'"
      size="small"
      :row-key="(row: VM) => row.name"
      :checked-row-keys="checkedNames"
      :scroll-x="tableScrollWidth"
      :pagination="pagination"
      @update:checked-row-keys="onCheckedChange"
    >
      <template #empty>
        <div v-if="vmStore.error" class="empty-hint">
          <div>无法读取虚拟机列表，请先处理上方错误。</div>
          <div class="form-hint" style="margin-top: 8px">
            当前进程权限不足时，虚拟机读取会被 Hyper-V 拒绝。
          </div>
        </div>
        <div v-else class="empty-hint">
          <div>{{ search || stateFilter ? "没有匹配的虚拟机" : "还没有虚拟机，创建一台试试。" }}</div>
          <n-button
            v-if="!search && !stateFilter"
            size="small"
            type="primary"
            style="margin-top: 12px"
            @click="router.push('/create')"
          >
            新建虚拟机
          </n-button>
        </div>
      </template>
    </n-data-table>
  </div>

  <!-- 窄屏用全宽：固定 560px 在 480px 手机上会把右侧内容裁到屏幕外。 -->
  <n-drawer v-model:show="showDetail" :width="view === 'mobile' ? '100%' : 560" placement="right">
    <n-drawer-content v-if="selectedVM" closable>
      <template #header>
        <div class="drawer-title">
          <span>{{ selectedVM.name }}</span>
          <VmStateTag :state="selectedVM.state" />
        </div>
      </template>

      <n-alert v-if="detailError" type="warning" :show-icon="true" style="margin-bottom: 12px">
        读取完整配置失败：{{ detailError }}。下方显示的是列表摘要，部分选项可能不准确。
      </n-alert>
      <div v-if="detailLoading" class="detail-loading-hint">
        <n-spin size="small" />
        <span>正在读取完整配置…</span>
      </div>

      <div class="detail-section">
        <div class="detail-section-title">基本信息</div>
        <n-descriptions :column="2" label-placement="top" size="small" bordered>
          <n-descriptions-item label="虚拟机 ID">
            <span class="mono-text">{{ selectedVM.vmId || "—" }}</span>
          </n-descriptions-item>
          <n-descriptions-item label="代数">
            第 {{ selectedVM.generation }} 代
          </n-descriptions-item>
          <n-descriptions-item label="版本">
            {{ selectedVM.version || "—" }}
          </n-descriptions-item>
          <n-descriptions-item label="运行时长">
            {{ formatDuration(selectedVM.uptimeSeconds) }}
          </n-descriptions-item>
          <n-descriptions-item label="检查点类型">
            {{ selectedVM.checkpointType || "—" }}
          </n-descriptions-item>
          <n-descriptions-item v-if="nestedSupported" label="嵌套虚拟化">
            {{ selectedVM.nestedVirtualization ? "已开启" : "已关闭" }}
          </n-descriptions-item>
          <n-descriptions-item label="状态说明">
            {{ selectedVM.status || "—" }}
          </n-descriptions-item>
          <n-descriptions-item label="虚拟机目录" :span="2">
            <span class="mono-text">{{ selectedVM.path || "—" }}</span>
          </n-descriptions-item>
        </n-descriptions>
      </div>

      <div class="detail-section">
        <div class="detail-section-title">内存与处理器</div>
        <n-descriptions :column="2" label-placement="top" size="small" bordered>
          <n-descriptions-item label="启动内存">
            {{ formatMB(selectedVM.memoryStartupMB) }}
          </n-descriptions-item>
          <n-descriptions-item label="已分配内存">
            {{ formatMB(selectedVM.memoryAssignedMB) }}
          </n-descriptions-item>
          <n-descriptions-item label="动态内存">
            {{ selectedVM.dynamicMemoryEnabled ? "已启用" : "已关闭" }}
          </n-descriptions-item>
          <n-descriptions-item label="动态范围">
            {{ selectedVM.dynamicMemoryEnabled
              ? `${formatMB(selectedVM.memoryMinimumMB)} - ${formatMB(selectedVM.memoryMaximumMB)}`
              : "—" }}
          </n-descriptions-item>
          <n-descriptions-item label="CPU 核数">
            {{ selectedVM.processorCount }} 核
          </n-descriptions-item>
        </n-descriptions>
      </div>

      <div class="detail-section">
        <div class="detail-section-title">网络适配器</div>
        <div v-if="(selectedVM.networks ?? []).length === 0" class="empty-hint">
          没有网络适配器
        </div>
        <div
          v-for="adapter in selectedVM.networks ?? []"
          :key="adapter.name || adapter.macAddress"
          class="adapter-card"
        >
          <div class="adapter-title">
            <span>{{ adapter.name || "网络适配器" }}</span>
            <n-tag size="tiny" :bordered="false" :type="adapter.switchName ? 'info' : 'default'">
              {{ adapter.switchName || "未连接交换机" }}
            </n-tag>
          </div>
          <div class="adapter-meta">
            <span>MAC：{{ adapter.macAddress || "—" }}</span>
            <span>状态：{{ adapter.status || "—" }}</span>
            <span>IP：{{ primaryIPv4(adapter.ipAddresses) || "无" }}</span>
          </div>
        </div>
      </div>

      <div class="detail-section">
        <div class="detail-section-title">端口转发</div>
        <div class="forward-summary">
          <div v-if="vmForwardRules(selectedVM).length > 0" class="forward-summary-list">
            <div
              v-for="rule in vmForwardRules(selectedVM)"
              :key="rule.id"
              class="forward-summary-row"
            >
              <span class="mono-text">宿主机 {{ rule.externalPort }}</span>
              <span class="mapping-arrow">→</span>
              <span class="mono-text">{{ forwardTargetText(rule, selectedVM) }}:{{ rule.internalPort }}</span>
              <n-tag v-if="!rule.enabled" size="tiny" :bordered="false">已停用</n-tag>
            </div>
          </div>
          <div v-else class="form-hint">
            这台虚拟机还没有端口转发。目标 IP 会自动跟随虚拟机变化，不需要手动更新。
          </div>
          <n-button size="small" type="primary" @click="openPortForward(selectedVM)">
            打开端口转发
          </n-button>
        </div>
      </div>

      <div class="detail-section">
        <div class="detail-section-title metric-title-row">
          <span>资源使用</span>
          <span v-if="metricsUpdatedAt" class="cell-muted metric-updated">
            更新于 {{ formatMetricTime(metricsUpdatedAt) }}
          </span>
        </div>
        <div v-if="metricsError" class="form-hint" style="color: var(--warning)">
          资源采样异常：{{ metricsError }}
        </div>
        <div v-if="!currentMetric" class="form-hint">
          还没有采样数据。后台每 5 秒采集一次，虚拟机运行几秒后这里会显示 CPU 与内存使用。
        </div>
        <template v-else>
          <div class="metric-grid">
            <div class="metric-card">
              <div class="metric-label">CPU</div>
              <div class="metric-value">{{ currentMetric.cpuUsagePercent.toFixed(1) }}%</div>
              <div class="metric-bar">
                <div
                  class="metric-bar-fill"
                  :class="metricLevel(currentMetric.cpuUsagePercent, 70, 90)"
                  :style="{ width: Math.min(currentMetric.cpuUsagePercent, 100) + '%' }"
                ></div>
              </div>
            </div>
            <div class="metric-card">
              <div class="metric-label">内存</div>
              <div class="metric-value">
                {{ formatMB(currentMetric.memoryAssignedMB) }}
              </div>
              <div class="metric-hint">
                需求 {{ formatMB(currentMetric.memoryDemandMB) }}
                <span v-if="currentMetric.memoryUsagePercent > 0">
                  · {{ currentMetric.memoryUsagePercent.toFixed(0) }}%
                </span>
              </div>
            </div>
            <div class="metric-card">
              <div class="metric-label">网络</div>
              <div class="metric-value metric-value-small">
                ↓ {{ formatBytes(currentMetric.networkInBytes) }}
              </div>
              <div class="metric-hint">↑ {{ formatBytes(currentMetric.networkOutBytes) }}</div>
            </div>
            <div class="metric-card">
              <div class="metric-label">磁盘</div>
              <div class="metric-value metric-value-small">
                读 {{ formatBytes(currentMetric.diskReadBytes) }}
              </div>
              <div class="metric-hint">写 {{ formatBytes(currentMetric.diskWriteBytes) }}</div>
            </div>
          </div>

          <!-- CPU 趋势：用 SVG 折线，避免引入图表库 -->
          <div v-if="cpuTrendPath" class="metric-chart">
            <div class="metric-chart-label">CPU 趋势（最近 2 分钟）</div>
            <svg viewBox="0 0 300 60" preserveAspectRatio="none" class="metric-svg">
              <line x1="0" y1="15" x2="300" y2="15" class="chart-grid" />
              <line x1="0" y1="30" x2="300" y2="30" class="chart-grid" />
              <line x1="0" y1="45" x2="300" y2="45" class="chart-grid" />
              <path :d="cpuTrendPath" class="chart-line" />
            </svg>
            <div class="metric-chart-scale">
              <span>100%</span><span>0%</span>
            </div>
          </div>
        </template>
      </div>

      <div class="detail-section">
        <div class="detail-section-title checkpoint-title-row">
          <span>快照</span>
          <span class="spacer" />
          <n-button
            size="tiny"
            type="primary"
            ghost
            :loading="checkpointBusy"
            @click="openCreateCheckpoint(selectedVM)"
          >
            创建快照
          </n-button>
        </div>
        <div v-if="checkpointsLoading" class="cell-muted">正在读取快照…</div>
        <div v-else-if="checkpointsError" class="checkpoint-error">
          读取快照失败：{{ checkpointsError }}
          <n-button size="tiny" quaternary @click="loadCheckpoints(selectedVM.name)">
            重试
          </n-button>
        </div>
        <div v-else-if="checkpoints.length === 0" class="form-hint">
          还没有快照。创建快照后，可以把这台虚拟机一键恢复到当前状态。
        </div>
        <div v-else class="checkpoint-list">
          <div v-for="cp in checkpoints" :key="cp.id" class="checkpoint-row">
            <div class="checkpoint-main">
              <div class="checkpoint-name">
                {{ cp.name }}
                <n-tag v-if="cp.isCurrent" size="tiny" :bordered="false" type="success">
                  当前
                </n-tag>
              </div>
              <div class="checkpoint-meta">
                {{ formatDateTime(cp.createdAt) }}
                <template v-if="cp.description"> · {{ cp.description }}</template>
              </div>
            </div>
            <n-space :size="4">
              <n-button
                size="tiny"
                type="primary"
                ghost
                :disabled="selectedVM.state === 'Running' || checkpointBusy"
                @click="restoreCheckpoint(selectedVM, cp)"
              >
                恢复
              </n-button>
              <n-button
                size="tiny"
                type="error"
                ghost
                :disabled="checkpointBusy"
                @click="deleteCheckpoint(selectedVM, cp)"
              >
                删除
              </n-button>
            </n-space>
          </div>
        </div>
        <div v-if="selectedVM.state === 'Running'" class="form-hint">
          恢复快照前需要先关闭虚拟机（Hyper-V 会保留当前状态）。创建快照可以在运行中直接执行。
        </div>
      </div>

      <div class="detail-section">
        <div class="detail-section-title">虚拟硬盘</div>
        <!-- 详情读取失败时列表摘要里没有磁盘信息，不能断言"没有虚拟硬盘"，
             否则用户会以为磁盘丢了。 -->
        <div v-if="(selectedVM.hardDrives ?? []).length === 0" class="empty-hint">
          {{ detailError ? "无法读取磁盘信息（详情加载失败）" : "没有虚拟硬盘" }}
        </div>
        <div v-for="disk in selectedVM.hardDrives ?? []" :key="disk.path" class="adapter-card">
          <div class="adapter-title">
            <span class="mono-text">{{ disk.path || "—" }}</span>
          </div>
          <div class="adapter-meta">
            <span>{{ disk.controllerType }} 控制器 {{ disk.controllerNumber }}</span>
            <span>位置 {{ disk.controllerLocation }}</span>
            <span>虚拟容量 {{ formatGBOrDash(disk.virtualSizeBytes) }}</span>
            <span>文件占用 {{ formatGBOrDash(disk.fileSizeBytes) }}</span>
            <span>{{ disk.vhdType || "—" }}</span>
          </div>
        </div>

        <div v-if="(selectedVM.dvdDrives ?? []).length > 0" class="detail-subtitle">
          虚拟光驱
        </div>
        <div v-for="dvd in selectedVM.dvdDrives ?? []" :key="'dvd-' + dvd.controllerNumber + '-' + dvd.controllerLocation" class="adapter-card">
          <div class="adapter-title">
            <span class="mono-text">{{ dvd.path || "未挂载 ISO" }}</span>
          </div>
          <div class="adapter-meta">
            <span>控制器 {{ dvd.controllerNumber }} · 位置 {{ dvd.controllerLocation }}</span>
          </div>
        </div>
      </div>

      <template #footer>
        <n-space justify="end">
          <n-button v-if="consoleAvailable" size="small" @click="openConsole(selectedVM)">
            连接控制台
          </n-button>
          <n-button v-else size="small" @click="openWebConsole(selectedVM)">
            浏览器远程桌面
          </n-button>
          <n-button size="small" @click="openCredential(selectedVM)">远程桌面账号</n-button>
          <n-button size="small" type="primary" @click="openEdit(selectedVM)">编辑配置</n-button>
          <n-button size="small" type="error" ghost @click="openDelete(selectedVM)">删除</n-button>
        </n-space>
      </template>
    </n-drawer-content>
  </n-drawer>

  <n-modal
    v-model:show="showCredential"
    preset="card"
    :title="credentialVM ? `远程桌面账号 · ${credentialVM.name}` : '远程桌面账号'"
    style="width: 440px; max-width: calc(100vw - 32px)"
  >
    <n-form label-placement="top" size="small">
      <n-form-item label="虚拟机">
        <n-select
          v-model:value="credentialVMName"
          :options="credentialOptions"
          filterable
          placeholder="选择虚拟机"
          @update:value="onCredentialVMChange"
        />
      </n-form-item>
      <n-form-item label="用户名">
        <n-input v-model:value="credentialForm.username" placeholder="虚拟机里的 Windows 账号" />
      </n-form-item>
      <n-form-item label="密码">
        <n-input
          v-model:value="credentialForm.password"
          type="password"
          show-password-on="click"
          :placeholder="credentialHasSaved ? '已保存，留空则保持不变' : '账号密码'"
          @keyup.enter="saveCredential"
        />
      </n-form-item>
      <n-form-item label="域（可选）">
        <n-input v-model:value="credentialForm.domain" placeholder="本地账号留空" />
      </n-form-item>
    </n-form>
    <n-alert type="info" :show-icon="true">
      密码用 Windows DPAPI 以本机范围加密后保存在管理服务本机，不会写进虚拟机配置。
      保存后，在网页端「远程桌面」页面打开这台虚拟机会自动填入并登录；
      桌面端走 Hyper-V 自带的 VMConnect，仍需在虚拟机里手动登录。
    </n-alert>
    <template #footer>
      <n-space justify="end">
        <n-button
          v-if="credentialHasSaved"
          size="small"
          tertiary
          type="error"
          :loading="credentialSaving"
          @click="clearCredential"
        >
          删除已保存
        </n-button>
        <n-button size="small" @click="showCredential = false">取消</n-button>
        <n-button size="small" type="primary" :loading="credentialSaving" @click="saveCredential">
          保存
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <n-modal
    :show="showEdit"
    preset="card"
    title="编辑虚拟机配置"
    style="width: 960px; max-width: calc(100vw - 40px)"
    @update:show="onEditShowChange"
  >
    <div v-if="editSource" class="edit-form">
      <div v-if="editLoading" class="edit-loading-mask">
        <n-spin size="small" />
        <span>正在读取虚拟机完整配置…</span>
      </div>
      <n-alert type="info" :show-icon="true" style="margin-bottom: 10px">
        只会提交你实际改动过的字段。安全、固件和 CPU 等设置通常需要虚拟机关机后才能修改。
      </n-alert>
      <n-alert
        v-if="!editLoading && editRunningWarning()"
        type="warning"
        :show-icon="true"
        style="margin-bottom: 10px"
      >
        {{ editRunningWarning() }}
      </n-alert>

      <n-tabs type="line" animated>
        <n-tab-pane name="general" tab="常规">
          <n-form label-placement="top" size="small">
            <div class="form-grid">
              <n-form-item label="虚拟机名称">
                <n-input v-model:value="editForm.name" />
              </n-form-item>
              <n-form-item label="虚拟化代数">
                <n-input :value="`第 ${editSource.generation} 代`" disabled />
              </n-form-item>
              <n-form-item label="备注" class="span-2">
                <n-input
                  v-model:value="editForm.notes"
                  type="textarea"
                  :autosize="{ minRows: 2, maxRows: 5 }"
                />
              </n-form-item>
              <n-form-item label="自动启动操作">
                <n-select
                  v-model:value="editForm.automaticStartAction"
                  :options="automaticStartOptions"
                />
              </n-form-item>
              <n-form-item label="自动启动延迟（秒）">
                <n-input-number
                  v-model:value="editForm.automaticStartDelay"
                  :min="0"
                  :max="86400"
                  style="width: 100%"
                />
              </n-form-item>
              <n-form-item label="自动停止操作">
                <n-select
                  v-model:value="editForm.automaticStopAction"
                  :options="automaticStopOptions"
                />
              </n-form-item>
              <n-form-item label="自动检查点">
                <n-switch
                  v-model:value="editForm.automaticCheckpoints"
                  :disabled="!editForm.checkpointsEnabled"
                />
              </n-form-item>
              <n-form-item>
                <template #label>
                  启用检查点
                  <HelpTip>
                    <p>检查点可保存虚拟机某一时刻的整机状态，便于测试后回滚。</p>
                    <p>长期使用会累积差异磁盘，占用空间并可能影响性能；生产虚拟机通常建议关闭。</p>
                  </HelpTip>
                </template>
                <n-switch v-model:value="editForm.checkpointsEnabled" />
              </n-form-item>
            </div>
          </n-form>
        </n-tab-pane>

        <n-tab-pane name="processor" tab="处理器">
          <n-form label-placement="top" size="small">
            <div class="form-grid">
              <n-form-item label="CPU 核数">
                <n-input-number
                  v-model:value="editForm.cpuCount"
                  :min="1"
                  :max="128"
                  :disabled="editSource.state !== 'Off'"
                  style="width: 100%"
                />
              </n-form-item>
              <n-form-item v-if="nestedSupported">
                <template #label>
                  嵌套虚拟化
                  <HelpTip>
                    <p>允许在该虚拟机内运行 Hyper-V、WSL2、Windows Sandbox、Docker 等需要虚拟化扩展的系统。</p>
                    <p>需要宿主机 CPU 支持；开启后会自动为虚拟网卡启用 MAC 地址欺骗。</p>
                    <p>修改后需要重新启动虚拟机才会在来宾系统里生效。</p>
                  </HelpTip>
                </template>
                <n-switch
                  v-model:value="editForm.nestedVirtualization"
                  :disabled="editSource.state !== 'Off'"
                />
              </n-form-item>
              <n-form-item label="处理器保留（%）">
                <n-input-number v-model:value="editForm.processorReserve" :min="0" :max="100" style="width: 100%" />
              </n-form-item>
              <n-form-item label="处理器上限（%）">
                <n-input-number v-model:value="editForm.processorMaximum" :min="1" :max="100" style="width: 100%" />
              </n-form-item>
              <n-form-item label="相对权重">
                <n-input-number v-model:value="editForm.processorWeight" :min="0" :max="10000" style="width: 100%" />
              </n-form-item>
              <n-form-item v-if="supportsProcessorMigration(caps)" label="迁移兼容模式">
                <n-switch v-model:value="editForm.processorMigration" />
              </n-form-item>
              <n-form-item v-if="supportsHwThreads(caps)" label="每核心硬件线程数">
                <n-input-number
                  v-model:value="editForm.hwThreadsPerCore"
                  :min="0"
                  :max="2"
                  :disabled="editSource.state !== 'Off'"
                  style="width: 100%"
                />
              </n-form-item>
            </div>
          </n-form>
        </n-tab-pane>

        <n-tab-pane name="memory" tab="内存">
          <n-form label-placement="top" size="small">
            <div class="form-grid">
              <n-form-item label="启动内存（MB）">
                <n-input-number v-model:value="editForm.startupMB" :min="256" :step="512" style="width: 100%" />
              </n-form-item>
              <n-form-item label="动态内存">
                <n-switch v-model:value="editForm.dynamic" />
              </n-form-item>
              <n-form-item v-if="editForm.dynamic" label="动态内存最小值（MB）">
                <n-input-number v-model:value="editForm.minimumMB" :min="256" :step="512" style="width: 100%" />
              </n-form-item>
              <n-form-item v-if="editForm.dynamic" label="动态内存最大值（MB）">
                <n-input-number v-model:value="editForm.maximumMB" :min="256" :step="512" style="width: 100%" />
              </n-form-item>
              <n-form-item label="内存缓冲区（%）">
                <n-input-number
                  v-model:value="editForm.memoryBuffer"
                  :min="0"
                  :max="200"
                  :disabled="!editForm.dynamic"
                  style="width: 100%"
                />
              </n-form-item>
              <n-form-item label="内存优先级">
                <n-input-number v-model:value="editForm.memoryPriority" :min="0" :max="100" style="width: 100%" />
              </n-form-item>
            </div>
          </n-form>
        </n-tab-pane>

        <n-tab-pane name="network" tab="网络">
          <n-alert type="info" :show-icon="true" style="margin-bottom: 10px">
            NAT 内部网络已经内置 DHCP。虚拟机内的网卡保持“自动获取 IP”即可；
            如果克隆出来的机器还保留源机的静态 IP，点下面按钮自动切换为 DHCP，
            之后克隆的机器会直接从内置 DHCP 拿到新地址。
          </n-alert>
          <div class="dhcp-action">
            <n-button
              size="small"
              type="primary"
              :loading="dhcpApplying"
              :disabled="editSource?.state !== 'Running'"
              @click="applyGuestDHCP"
            >
              一键设置为自动获取 IP
            </n-button>
            <n-button
              size="small"
              quaternary
              @click="editSource && openCredential(editSource)"
            >
              设置账号
            </n-button>
            <span class="form-hint">
              通过 PowerShell Direct 进入虚拟机执行，需要先保存该虚拟机的 Windows 管理员账号密码
              （点“设置账号”，或虚拟机列表「更多 → 远程桌面账号」）；虚拟机必须正在运行。
            </span>
          </div>
          <div v-if="editForm.networkAdapters.length === 0" class="empty-hint">
            这台虚拟机没有网络适配器。
          </div>
          <div
            v-for="(adapter, index) in editForm.networkAdapters"
            :key="adapter.id || index"
            class="adapter-edit-card"
          >
            <div class="adapter-edit-head">
              <div class="adapter-edit-title">
                <span class="vm-name">{{ adapter.name || "网络适配器" }}</span>
                <span class="cell-muted">
                  {{ adapter.ipAddresses.join("、") || "无 IP" }}
                </span>
              </div>
              <n-tag size="tiny" :bordered="false">{{ adapter.status || "—" }}</n-tag>
            </div>
            <n-form label-placement="top" size="small">
              <div class="form-grid">
                <n-form-item label="虚拟交换机">
                  <n-select
                    v-model:value="adapter.switchName"
                    :options="switchOptions.filter((item) => item.value !== '')"
                    placeholder="选择交换机"
                  />
                </n-form-item>
                <n-form-item label="VLAN 模式">
                  <n-select v-model:value="adapter.vlanMode" :options="vlanModeOptions" />
                </n-form-item>
                <n-form-item v-if="adapter.vlanMode === 'Access'" label="VLAN ID">
                  <n-input-number v-model:value="adapter.vlanID" :min="1" :max="4095" style="width: 100%" />
                </n-form-item>
                <n-form-item label="带宽上限（Mbps，0=不限）">
                  <n-input-number v-model:value="adapter.bandwidthMbps" :min="0" :max="100000" style="width: 100%" />
                </n-form-item>
                <n-form-item label="静态 MAC 地址">
                  <n-input v-model:value="adapter.staticMacAddress" :disabled="adapter.dynamicMacAddress" />
                </n-form-item>
                <n-form-item label="动态 MAC">
                  <n-switch v-model:value="adapter.dynamicMacAddress" />
                </n-form-item>
                <n-form-item label="MAC 地址欺骗">
                  <n-select v-model:value="adapter.macAddressSpoofing" :options="onOffOptions" />
                </n-form-item>
                <n-form-item label="DHCP 防护">
                  <n-select v-model:value="adapter.dhcpGuard" :options="onOffOptions" />
                </n-form-item>
                <n-form-item label="路由器防护">
                  <n-select v-model:value="adapter.routerGuard" :options="onOffOptions" />
                </n-form-item>
                <n-form-item label="设备命名">
                  <n-select v-model:value="adapter.deviceNaming" :options="onOffOptions" />
                </n-form-item>
                <n-form-item v-if="supportsVmq(caps)" label="VMQ 权重">
                  <n-input-number v-model:value="adapter.vmqWeight" :min="0" :max="100" style="width: 100%" />
                </n-form-item>
                <n-form-item v-if="supportsSriov(caps)" label="SR-IOV 权重">
                  <n-input-number v-model:value="adapter.iovWeight" :min="0" :max="100" style="width: 100%" />
                </n-form-item>
                <n-form-item label="广播风暴限制">
                  <n-input-number v-model:value="adapter.stormLimit" :min="0" style="width: 100%" />
                </n-form-item>
                <n-form-item v-if="supportsIpsec(caps)" label="IPsec 卸载">
                  <n-switch v-model:value="adapter.ipsecOffload" />
                </n-form-item>
              </div>
            </n-form>
          </div>
          <div class="form-hint">
            VLAN 需要交换机支持；修改交换机会影响该适配器的网络连接。
            <template v-if="!supportsVmq(caps) || !supportsSriov(caps) || !supportsIpsec(caps)">
              当前宿主机或物理网卡未检测到 VMQ、SR-IOV 或 IPsec 卸载能力，相关选项已隐藏。
            </template>
          </div>
        </n-tab-pane>

        <n-tab-pane name="security" tab="安全与固件">
          <n-alert v-if="editSource.generation !== 2" type="info" :show-icon="true" style="margin-bottom: 10px">
            安全启动和 TPM 仅第 2 代虚拟机支持。当前是第 {{ editSource.generation }} 代。
          </n-alert>
          <n-form label-placement="top" size="small">
            <div v-if="editSource.generation === 2" class="form-grid">
              <n-form-item v-if="supportsSecureBoot(caps, editSource.generation)" label="安全启动">
                <n-switch
                  v-model:value="editForm.secureBoot"
                  :disabled="editSource.state !== 'Off'"
                />
              </n-form-item>
              <n-form-item v-if="supportsSecureBoot(caps, editSource.generation)" label="安全启动模板">
                <n-select
                  v-model:value="editForm.secureBootTemplate"
                  :options="secureBootTemplateOptions"
                  :disabled="editSource.state !== 'Off' || !editForm.secureBoot"
                />
              </n-form-item>
              <n-form-item label="网络启动协议">
                <n-select
                  v-model:value="editForm.networkBootProtocol"
                  :options="networkBootProtocolOptions"
                  :disabled="editSource.state !== 'Off'"
                />
              </n-form-item>
              <n-form-item v-if="supportsTpm(caps, editSource.generation)" label="启用 TPM">
                <n-switch
                  v-model:value="editForm.tpmEnabled"
                  :disabled="editSource.state !== 'Off'"
                />
              </n-form-item>
            </div>
            <div class="form-grid" :style="editSource.generation === 2 ? { marginTop: '14px' } : undefined">
              <n-form-item v-if="supportsEncryptTraffic(caps)" label="加密状态与迁移流量">
                <n-switch
                  v-model:value="editForm.encryptTraffic"
                  :disabled="editSource.state !== 'Off'"
                />
              </n-form-item>
              <n-form-item v-if="supportsVbs(caps)" label="关闭基于虚拟化的安全（VBS）">
                <n-switch
                  v-model:value="editForm.vbsOptOut"
                  :disabled="editSource.state !== 'Off'"
                />
              </n-form-item>
            </div>
          </n-form>
          <div class="form-hint">
            加密、TPM 和安全启动通常需要虚拟机关机；启用 TPM 后建议同时启用安全启动。
            当前主机不支持的项目已隐藏，避免提交后才报错。
            <template v-if="caps?.notes?.length">
              {{ caps.notes.join(" ") }}
            </template>
          </div>
        </n-tab-pane>

        <n-tab-pane name="services" tab="集成服务">
          <div v-if="editForm.integrationServices.length === 0" class="empty-hint">
            没有读取到集成服务信息。
          </div>
          <div
            v-for="service in editForm.integrationServices"
            :key="service.name"
            class="service-row"
          >
            <div>
              <div class="service-name">{{ service.displayName || service.name }}</div>
              <div class="cell-muted mono-text">{{ service.name }}</div>
            </div>
            <n-switch v-model:value="service.enabled" />
          </div>
          <div class="form-hint">
            集成服务控制虚拟机与宿主机之间的心跳、时间同步、关机、数据交换、VSS 备份等能力。
            关闭“数据交换”后，宿主机可能无法读取虚拟机内的 IP 地址。
          </div>
        </n-tab-pane>

        <n-tab-pane name="forward" tab="端口转发">
          <n-alert type="info" :show-icon="true">
            端口转发已经移到独立页面，可以绑定虚拟机并自动跟随 IP 变化。
            虚拟机未运行时会显示“等待虚拟机”，启动后自动恢复。
          </n-alert>
          <n-button size="small" type="primary" style="margin-top: 12px" @click="openPortForward(editSource)">
            打开端口转发
          </n-button>
        </n-tab-pane>

        <n-tab-pane name="storage" tab="存储">
          <div v-if="(editSource.hardDrives ?? []).length > 0" class="disk-edit-section">
            <div class="detail-section-title">虚拟硬盘（可调整容量）</div>
            <div
              v-for="(disk, index) in editSource.hardDrives ?? []"
              :key="disk.path"
              class="disk-edit-row"
            >
              <div class="disk-edit-info">
                <div class="mono-text">{{ disk.path }}</div>
                <div class="adapter-meta">
                  <span>类型：{{ disk.vhdType || "—" }}</span>
                  <span>虚拟容量：{{ formatGBOrDash(disk.virtualSizeBytes) }}</span>
                  <span>文件占用：{{ formatGBOrDash(disk.fileSizeBytes) }}</span>
                  <span>最低安全：{{ formatGBOrDash(minSafeBytes(disk)) }}</span>
                </div>
              </div>
              <div class="disk-edit-actions">
                <n-input-number
                  v-model:value="editDiskSizes[index]"
                  :min="1"
                  :max="65536"
                  :disabled="!disk.virtualSizeBytes || disk.vhdType === 'Differencing'"
                  style="width: 150px"
                >
                  <template #suffix>GB</template>
                </n-input-number>
                <n-button
                  v-if="disk.vhdType !== 'Differencing'"
                  size="tiny"
                  @click="editDiskSizes[index] = suggestedDiskGB(disk)"
                >
                  建议 {{ suggestedDiskGB(disk) }} GB
                </n-button>
              </div>
              <div v-if="diskRowWarning(disk, index)" class="disk-warning">
                {{ diskRowWarning(disk, index) }}
              </div>
            </div>
            <n-alert type="warning" :show-icon="true">
              扩展后需要在来宾系统里用“磁盘管理”扩展分区；缩小只调整虚拟容量，不会自动缩带来宾分区。
              调整硬盘会先关闭虚拟机；缩小可能丢失数据，请确认来宾系统内已经腾出足够空间。
            </n-alert>
          </div>
          <div v-else class="empty-hint">没有虚拟硬盘。</div>

          <div class="disk-edit-section" style="margin-top: 16px">
            <div class="detail-section-title">虚拟光驱 / ISO</div>
            <n-form-item label="光驱中的镜像">
              <div class="input-with-button">
                <n-input
                  v-model:value="editForm.isoPath"
                  placeholder="留空表示卸载 ISO"
                  clearable
                />
                <n-button size="small" @click="browseEditISO">
                  <template #icon><n-icon :component="FolderOutline" /></template>
                  浏览
                </n-button>
              </div>
            </n-form-item>
            <div class="form-hint">
              安装完系统后可以清空这里并保存，即可卸载 ISO（等价于弹出光盘）。
              {{
                editSource.state !== "Off"
                  ? "运行中也可以更换或弹出 ISO，无需关机。"
                  : ""
              }}
            </div>
          </div>
        </n-tab-pane>
      </n-tabs>

      <div class="form-hint">
        编辑任务会进入队列执行。部分设置需要虚拟机关机；网络适配器只提交改动过的字段。
      </div>
    </div>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" :disabled="editLoading || savingEdit" @click="resetEditForm">
          还原修改
        </n-button>
        <n-button size="small" :disabled="savingEdit" @click="closeEdit()">取消</n-button>
        <n-button
          size="small"
          type="primary"
          :loading="savingEdit"
          :disabled="editLoading || savingEdit"
          @click="saveEdit"
        >
          提交任务
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <n-modal v-model:show="showDelete" preset="card" title="删除虚拟机" style="width: 520px">
    <div v-if="deleteTarget">
      <n-alert type="error" :show-icon="true" style="margin-bottom: 14px">
        删除操作不可撤销。虚拟机正在运行时会先强制关机。
      </n-alert>
      <div class="delete-target-name">{{ deleteTarget.name }}</div>
      <div class="cell-muted" style="margin-bottom: 12px">
        虚拟机目录：<span class="mono-text">{{ deleteTarget.path || "未知" }}</span>
      </div>
      <n-form label-placement="top" size="small">
        <n-form-item :label="`请输入虚拟机名称以确认：${deleteTarget.name}`">
          <n-input v-model:value="deleteConfirmName" placeholder="输入名称" />
        </n-form-item>
        <n-alert
          v-if="deleteTarget.state !== 'Off'"
          type="warning"
          :show-icon="true"
          style="margin-bottom: 10px"
        >
          这台虚拟机正在运行，删除前会先强制关闭，未保存的系统状态会丢失。
        </n-alert>
        <n-alert
          v-if="deleteFiles"
          type="error"
          :show-icon="true"
          style="margin-bottom: 10px"
        >
          已勾选删除文件目录：虚拟硬盘、快照和配置文件都会被永久删除，无法恢复。
        </n-alert>
        <n-checkbox v-model:checked="deleteFiles">
          同时删除虚拟机文件目录（不可恢复）
        </n-checkbox>
      </n-form>
    </div>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" :disabled="deleting" @click="showDelete = false">取消</n-button>
        <n-button
          size="small"
          type="error"
          :loading="deleting"
          :disabled="!deleteConfirmValid || deleting"
          @click="confirmDelete"
        >
          确认删除
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <n-modal v-model:show="showBatchDelete" preset="card" title="批量删除虚拟机" style="width: 620px">
    <div v-if="checkedVMs.length > 0">
      <n-alert type="error" :show-icon="true" style="margin-bottom: 14px">
        将删除 {{ checkedVMs.length }} 台虚拟机，删除操作不可撤销。运行中的虚拟机会先强制关机，未保存的数据会丢失。
      </n-alert>
      <div class="batch-delete-list">
        <n-tag
          v-for="vm in checkedVMs"
          :key="vm.name"
          size="small"
          type="error"
          :bordered="false"
        >
          {{ vm.name }}
        </n-tag>
      </div>
      <n-alert
        v-if="batchDeleteFiles"
        type="error"
        :show-icon="true"
        style="margin-bottom: 10px; margin-top: 12px"
      >
        已勾选删除文件目录：这些虚拟机的虚拟硬盘、快照和配置文件都会被永久删除，无法恢复。
      </n-alert>
      <n-checkbox v-model:checked="batchDeleteFiles" style="margin-top: 12px">
        同时删除虚拟机文件目录（不可恢复）
      </n-checkbox>
      <n-form label-placement="top" size="small" style="margin-top: 12px">
        <n-form-item label="输入「删除」以确认">
          <n-input v-model:value="batchDeleteConfirm" placeholder="删除" />
        </n-form-item>
      </n-form>
    </div>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" :disabled="batchDeleting" @click="showBatchDelete = false">
          取消
        </n-button>
        <n-button
          size="small"
          type="error"
          :loading="batchDeleting"
          :disabled="!batchDeleteValid || batchDeleting"
          @click="confirmBatchDelete"
        >
          确认删除 {{ checkedVMs.length }} 台
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <n-modal
    v-model:show="showReplaceDisks"
    preset="card"
    title="用其他虚拟机的磁盘覆盖"
    style="width: 620px"
  >
    <div v-if="replaceTarget">
      <n-alert type="warning" :show-icon="true" style="margin-bottom: 14px">
        会用源虚拟机的硬盘文件覆盖「{{ replaceTarget.name }}」的硬盘，目标机的系统、软件和数据都会变成源机的。
        两台虚拟机必须都已关机、代数相同、硬盘数量和格式一致，且目标机没有检查点。
        覆盖完成后不要同时运行两台机器，避免客户机磁盘签名冲突。
      </n-alert>
      <n-form label-placement="top" size="small">
        <n-form-item label="目标虚拟机（名称、内存、网络等配置保持不变）">
          <n-input :value="replaceTarget.name" disabled />
        </n-form-item>
        <n-form-item label="用哪台虚拟机的硬盘覆盖">
          <n-select
            v-model:value="replaceSourceName"
            :options="replaceSourceOptions"
            filterable
            placeholder="选择一台已关机、同代的其他虚拟机"
          />
        </n-form-item>
        <n-alert v-if="replaceCandidates.length === 0" type="info" :show-icon="true">
          没有可用的源虚拟机：需要另一台已关机、代数相同的虚拟机。
        </n-alert>
        <n-checkbox v-model:checked="replaceDeleteOld" style="margin-top: 8px">
          覆盖成功后删除原来的硬盘备份文件（不可恢复）
        </n-checkbox>
      </n-form>
    </div>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" :disabled="replaceSubmitting" @click="showReplaceDisks = false">
          取消
        </n-button>
        <n-button
          size="small"
          type="primary"
          :loading="replaceSubmitting"
          :disabled="!replaceSourceName || replaceSubmitting"
          @click="confirmReplaceDisks"
        >
          开始覆盖
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <n-modal
    v-model:show="showBatchReplace"
    preset="card"
    title="批量覆盖硬盘"
    style="width: 640px"
  >
    <div v-if="batchReplaceTargets.length > 0">
      <n-alert type="warning" :show-icon="true" style="margin-bottom: 14px">
        会用同一台源虚拟机的硬盘内容覆盖选中的 {{ batchReplaceTargets.length }} 台虚拟机。
        目标机的名称、内存、网络配置保持不变，但系统、软件和数据都会变成源机的。
        所有目标必须已关机、代数相同、硬盘数量和格式一致，且没有检查点。
        覆盖后不要同时运行源机和目标机，避免客户机磁盘签名冲突。
      </n-alert>
      <div class="batch-delete-list">
        <n-tag
          v-for="vm in batchReplaceTargets"
          :key="vm.name"
          size="small"
          type="warning"
          :bordered="false"
        >
          {{ vm.name }}
        </n-tag>
      </div>
      <n-form label-placement="top" size="small" style="margin-top: 12px">
        <n-form-item label="用哪台虚拟机的硬盘覆盖这些目标">
          <n-select
            v-model:value="batchReplaceSource"
            :options="batchReplaceSourceOptions"
            filterable
            placeholder="选择一台未被勾选、已关机、同代的其他虚拟机"
          />
        </n-form-item>
        <n-alert v-if="batchReplaceCandidates.length === 0" type="info" :show-icon="true">
          没有可用的源虚拟机：需要一台未被勾选、已关机、代数相同且不在目标列表里的虚拟机。
        </n-alert>
        <n-checkbox v-model:checked="batchReplaceDeleteOld" style="margin-top: 8px">
          覆盖成功后删除每台目标原来的硬盘备份文件（不可恢复）
        </n-checkbox>
      </n-form>
    </div>
    <template #footer>
      <n-space justify="end">
        <n-button
          size="small"
          :disabled="batchReplaceSubmitting"
          @click="showBatchReplace = false"
        >
          取消
        </n-button>
        <n-button
          size="small"
          type="primary"
          :loading="batchReplaceSubmitting"
          :disabled="!batchReplaceSource || batchReplaceSubmitting"
          @click="confirmBatchReplace"
        >
          开始覆盖 {{ batchReplaceTargets.length }} 台
        </n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<style scoped>
.table-panel {
  padding: 6px 8px;
}

.list-error {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.drawer-title {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 16px;
  font-weight: 600;
}

.detail-subtitle {
  font-size: 12px;
  color: var(--text-3);
  margin: 14px 0 8px;
}

.edit-form :deep(.n-form-item) {
  margin-bottom: 4px;
}

.edit-form {
  position: relative;
  max-height: calc(100vh - 220px);
  overflow-y: auto;
  padding-right: 6px;
}

.edit-loading-mask {
  position: absolute;
  inset: -6px;
  z-index: 20;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  border-radius: 8px;
  background: var(--bg);
  opacity: 0.92;
  font-size: 12.5px;
  color: var(--text-2);
}

.delete-target-name {
  font-size: 16px;
  font-weight: 600;
  color: var(--text-strong);
  margin-bottom: 4px;
}

.host-switch-label {
  flex: 0 0 auto;
}

.metric-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.metric-updated {
  font-size: 10.5px;
  font-weight: 400;
}

.metric-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(130px, 1fr));
  gap: 8px;
}

.metric-card {
  padding: 9px 11px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
}

.metric-label {
  font-size: 10.5px;
  color: var(--muted);
  margin-bottom: 3px;
}

.metric-value {
  font-size: 16px;
  font-weight: 600;
  color: var(--text-strong);
  font-variant-numeric: tabular-nums;
}

.metric-value-small {
  font-size: 12.5px;
}

.metric-hint {
  margin-top: 2px;
  font-size: 10.5px;
  color: var(--muted);
}

.metric-bar {
  margin-top: 6px;
  height: 4px;
  border-radius: 2px;
  background: var(--bar-track);
  overflow: hidden;
}

.metric-bar-fill {
  height: 100%;
  border-radius: 2px;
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

.metric-chart {
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
  position: relative;
}

.metric-chart-label {
  font-size: 10.5px;
  color: var(--muted);
  margin-bottom: 4px;
}

.metric-svg {
  width: 100%;
  height: 60px;
  display: block;
}

.chart-grid {
  stroke: var(--border-soft);
  stroke-width: 0.5;
}

.chart-line {
  fill: none;
  stroke: var(--primary);
  stroke-width: 1.5;
  stroke-linejoin: round;
}

.metric-chart-scale {
  display: flex;
  justify-content: space-between;
  font-size: 9.5px;
  color: var(--muted);
  margin-top: -18px;
  padding: 0 2px;
  pointer-events: none;
}

.checkpoint-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.checkpoint-title-row .spacer {
  flex: 1;
}

.checkpoint-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.checkpoint-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
}

.checkpoint-main {
  min-width: 0;
}

.checkpoint-name {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--text-2);
}

.checkpoint-meta {
  margin-top: 2px;
  font-size: 11px;
  color: var(--muted);
  word-break: break-all;
}

.checkpoint-error {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: var(--danger);
}

.checkpoint-input {
  width: 100%;
  margin-top: 8px;
}

.detail-loading-hint {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
  font-size: 12px;
  color: var(--muted);
}

.batch-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  margin-bottom: 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-md);
  background: var(--chip-blue-bg);
  color: var(--chip-blue-fg);
  font-size: 12px;
}

.batch-count {
  font-weight: 600;
}

.batch-hint {
  font-size: 11px;
  opacity: 0.8;
}

.batch-bar .spacer {
  flex: 1;
}

.batch-bar :deep(.n-button) {
  --n-color: transparent;
}

.connect-address {
  font-size: 12px;
  color: var(--text-3);
  background: var(--input-bg);
  border: 1px solid var(--border-soft);
  border-radius: 7px;
  padding: 8px 10px;
  word-break: break-all;
}

.connect-error {
  font-size: 11.5px;
  line-height: 1.7;
  max-height: 150px;
  overflow-y: auto;
  word-break: break-word;
}

.disk-edit-section {
  margin-top: 16px;
}

.disk-edit-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
  margin-bottom: 8px;
}

.disk-edit-info {
  flex: 1;
  min-width: 200px;
}

.disk-edit-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.disk-warning {
  flex-basis: 100%;
  color: var(--warning);
  font-size: 11.5px;
  line-height: 1.6;
}

.console-user-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.console-user-row :deep(.n-auto-complete) {
  flex: 1;
  min-width: 0;
}

.console-command {
  margin: 8px 0 0;
  padding: 8px 10px;
  border-radius: 6px;
  background: var(--surface-inset);
  border: 1px solid var(--border-soft);
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11px;
  line-height: 1.7;
  white-space: pre-wrap;
  word-break: break-all;
}

.console-password-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.console-password-row :deep(.n-input) {
  flex: 1;
  min-width: 0;
}

.page-loading-mask {
  position: fixed;
  inset: 0;
  z-index: 1500;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  background: rgba(8, 10, 14, 0.45);
  backdrop-filter: blur(2px);
}

.page-loading-text {
  font-size: 13px;
  color: var(--text-1);
}

.span-2 {
  grid-column: 1 / -1;
}

.adapter-edit-card {
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  padding: 12px 14px;
  margin-bottom: 12px;
  background: var(--surface-inset);
}

.dhcp-action {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
}

.adapter-edit-head {
  display: flex;
  align-items: center;
  gap: 10px;
  justify-content: space-between;
  margin-bottom: 8px;
}

.adapter-edit-title {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  min-width: 0;
}

.service-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
  margin-bottom: 8px;
}

.service-name {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-strong);
}

.forward-summary {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.forward-summary-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  flex: 1;
  min-width: 200px;
}

.forward-summary-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--text-2);
}

.batch-delete-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 160px;
  overflow-y: auto;
  padding: 4px 0;
}

.mapping-arrow {
  color: var(--text-3);
}
</style>
