<script setup lang="ts">
import { computed, h, onMounted, onUnmounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  NButton,
  NSpace,
  NSwitch,
  NTag,
  useDialog,
  useMessage,
  type DataTableColumns,
} from "naive-ui";
import { AddCircleOutline, RefreshOutline, SwapHorizontalOutline } from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage } from "../api";
import type { PortForwardRule, PortForwardStatus, VM } from "../api";
import {
  adaptColumns,
  pageSizeForView,
  responsive,
  tableScrollX,
  useViewport,
} from "../utils/responsive";

const route = useRoute();
const router = useRouter();
const message = useMessage();
const dialog = useDialog();

const rules = ref<PortForwardRule[]>([]);
const statuses = ref<Record<string, PortForwardStatus | undefined>>({});
const vms = ref<VM[]>([]);
const loading = ref(false);
const refreshing = ref(false);
const loadError = ref("");
const busyId = ref("");

const showEditor = ref(false);
const saving = ref(false);
const editing = ref<PortForwardRule | null>(null);
const form = reactive({
  targetType: "vm" as "vm" | "ip",
  name: "",
  vmName: "",
  networkName: "",
  internalIPAddress: "",
  externalPort: 13389,
  internalPort: 3389,
  note: "",
  enabled: true,
});

let statusTimer: ReturnType<typeof setInterval> | undefined;

function vmIPv4(vm: VM | undefined): string[] {
  return networkIPv4(vm, "");
}

function networkIPv4(vm: VM | undefined, networkName: string | undefined): string[] {
  if (!vm) return [];
  const target = (networkName || "").trim().toLowerCase();
  const seen = new Set<string>();
  const result: string[] = [];
  for (const adapter of vm.networks ?? []) {
    if (target && (adapter.switchName || "").trim().toLowerCase() !== target) continue;
    for (const raw of adapter.ipAddresses ?? []) {
      const ip = (raw || "").trim();
      if (!ip || ip.includes(":") || ip.startsWith("127.") || ip.startsWith("169.254.")) continue;
      if (seen.has(ip)) continue;
      seen.add(ip);
      result.push(ip);
    }
  }
  return result;
}

function findVM(name: string | undefined): VM | undefined {
  if (!name) return undefined;
  return vms.value.find((vm) => vm.name.toLowerCase() === name.toLowerCase());
}

const vmOptions = computed(() =>
  vms.value.map((vm) => {
    const ips = vmIPv4(vm);
    return {
      label: `${vm.name}${ips.length ? `（${ips.join(" / ")}）` : "（暂无 IPv4）"}`,
      value: vm.name,
    };
  })
);

const selectedVM = computed(() => findVM(form.vmName));

const networkOptions = computed(() => {
  const vm = selectedVM.value;
  const options = [{ label: "自动选择（优先私有 IPv4）", value: "" }];
  if (!vm) return options;
  const names = new Set<string>();
  for (const adapter of vm.networks ?? []) {
    const name = (adapter.switchName || "").trim();
    if (!name || names.has(name)) continue;
    names.add(name);
    const ips = networkIPv4(vm, name);
    options.push({
      label: `${name}${ips.length ? ` · ${ips.join(" / ")}` : "（暂无 IPv4）"}`,
      value: name,
    });
  }
  return options;
});

function onVMChange(value: string) {
  form.vmName = value;
  form.networkName = "";
}

function targetAddress(row: PortForwardRule): string {
  const status = statuses.value[row.id];
  if (status?.targetIP) return status.targetIP;
  if (row.vmName) {
    return networkIPv4(findVM(row.vmName), row.networkName)[0] || "等待虚拟机 IP";
  }
  return row.internalIPAddress || "—";
}

function statusOf(row: PortForwardRule): PortForwardStatus | undefined {
  return statuses.value[row.id];
}

function statusText(row: PortForwardRule): string {
  if (!row.enabled) return "已停用";
  const status = statusOf(row);
  if (!status) return "检查中";
  switch (status.state) {
    case "applied":
      return "已生效";
    case "waiting":
      return "等待虚拟机";
    case "error":
      return "失败";
    default:
      return "检查中";
  }
}

// ---------- 响应式 ----------
const { view } = useViewport();
/** 窄屏裁掉次要列，并取消左右固定列。 */
const columns = computed(() => adaptColumns(rawColumns, view.value));
const tableScrollWidth = computed(() => tableScrollX(view.value, 1120));
const tablePagination = computed(() => ({
  pageSize: pageSizeForView(view.value),
  showSizePicker: view.value !== "mobile",
  pageSizes: view.value === "mobile" ? [10, 20] : [10, 20, 30, 50, 100],
}));

/** 把后端 RFC3339 时间显示成 HH:mm:ss。 */
function formatStatusTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

/** 最近一次成功读取状态的时间，用来判断页面数据是否过期。 */
const statusUpdatedAt = ref("");

/** 已生效规则里最新的更新时间，作为整页数据新鲜度的参考。 */
const lastStatusTime = computed(() => {
  let latest = "";
  for (const rule of rules.value) {
    const updated = statuses.value[rule.id]?.updatedAt;
    if (updated && updated > latest) latest = updated;
  }
  return latest || statusUpdatedAt.value;
});

function statusType(row: PortForwardRule): "default" | "success" | "warning" | "error" {
  if (!row.enabled) return "default";
  const status = statusOf(row);
  if (!status) return "default";
  switch (status.state) {
    case "applied":
      return "success";
    case "waiting":
      return "warning";
    case "error":
      return "error";
    default:
      return "default";
  }
}

const rawColumns: DataTableColumns<PortForwardRule> = [
  {
    title: "启用",
    key: "enabled",
    width: 70,
    render: (row) =>
      h(NSwitch, {
        size: "small",
        value: row.enabled,
        loading: busyId.value === `toggle:${row.id}`,
        "onUpdate:value": (value: boolean) => void toggleRule(row, value),
      }),
  },
  {
    title: "名称 / 目标",
    key: "name",
    minWidth: 190,
    render: (row) =>
      h("div", null, [
        h("div", { class: "vm-name" }, row.name || "未命名"),
        h(
          "div",
          { class: "vm-sub" },
          row.vmName
            ? `跟随虚拟机 · ${row.vmName}${row.networkName ? ` · ${row.networkName}` : ""}`
            : `固定 IP · ${row.internalIPAddress || "—"}`
        ),
      ]),
  },
  {
    title: "宿主机端口",
    key: "externalPort",
    width: 110,
    render: (row) => h("span", { class: "mono-text" }, String(row.externalPort)),
  },
  {
    title: "转发到",
    key: "target",
    minWidth: 200,
    render: (row) =>
      h("div", null, [
        h("div", { class: "mono-text" }, `${targetAddress(row)}:${row.internalPort}`),
        row.vmName && statusOf(row)?.vmState
          ? h("div", { class: "vm-sub" }, `虚拟机状态：${statusOf(row)?.vmState}`)
          : null,
      ]),
  },
  {
    title: "状态",
    key: "status",
    width: 110,
    render: (row) => h(NTag, { size: "tiny", bordered: false, type: statusType(row) }, {
      default: () => statusText(row),
    }),
  },
  {
    // 状态原因是运维最需要看的信息，不能被用户备注遮盖。
    title: "状态说明",
    key: "statusMessage",
    minWidth: 190,
    ellipsis: { tooltip: true },
    render: (row) => {
      const status = statusOf(row);
      const message = status?.message ?? "";
      if (message) {
        const isProblem = status?.state === "error" || status?.state === "waiting";
        return h(
          "span",
          { class: isProblem ? "cell-warn-text" : "cell-muted" },
          message
        );
      }
      return h("span", { class: "cell-muted" }, row.note || "—");
    },
  },
  responsive(
    {
      title: "备注",
      key: "note",
      minWidth: 110,
      ellipsis: { tooltip: true },
      render: (row) => h("span", { class: "cell-muted" }, row.note || "—"),
    },
    { hideOnTablet: true }
  ),
  {
    title: "操作",
    key: "actions",
    width: 190,
    align: "right",
    fixed: "right",
    render: (row) =>
      h(
        NSpace,
        { justify: "end", size: 6, wrap: false },
        {
          default: () => [
            h(
              NButton,
              { size: "tiny", quaternary: true, onClick: () => openEdit(row) },
              { default: () => "编辑" }
            ),
            h(
              NButton,
              {
                size: "tiny",
                tertiary: true,
                loading: busyId.value === `restart:${row.id}`,
                disabled: !row.enabled,
                onClick: () => void restartRule(row),
              },
              { default: () => "重连" }
            ),
            h(
              NButton,
              { size: "tiny", quaternary: true, type: "error", onClick: () => confirmRemove(row) },
              { default: () => "删除" }
            ),
          ],
        }
      ),
  },
];

async function loadRules() {
  loading.value = true;
  loadError.value = "";
  try {
    rules.value = (await HyperVService.ListPortForwards()) ?? [];
  } catch (err) {
    loadError.value = errorMessage(err);
    rules.value = [];
  } finally {
    loading.value = false;
  }
}

/** 网页控制台端口，保存前用于拦截端口冲突。 */
const webPort = ref(0);

/** 连续读取状态失败的次数；超过阈值就提示用户状态可能已过期。 */
const statusFailures = ref(0);

async function loadStatuses() {
  try {
    statuses.value = (await HyperVService.GetPortForwardStatuses()) ?? {};
    statusUpdatedAt.value = new Date().toISOString();
    statusFailures.value = 0;
  } catch {
    // 单次失败保留旧值，让下一次轮询重试；连续失败才提示。
    statusFailures.value += 1;
  }
}

async function loadVMs() {
  try {
    vms.value = (await HyperVService.ListVMSummaries()) ?? [];
  } catch {
    vms.value = [];
  }
}

/** 刷新只做读取，不触发任何写操作。 */
async function refreshAll() {
  refreshing.value = true;
  try {
    await Promise.all([loadRules(), loadStatuses(), loadVMs()]);
  } finally {
    refreshing.value = false;
  }
}

/** 立即重新应用：把当前规则重新写入宿主机 portproxy（写操作）。 */
const reapplying = ref(false);

async function reapplyAll() {
  reapplying.value = true;
  try {
    statuses.value = (await HyperVService.ReconcilePortForwards()) ?? {};
    statusUpdatedAt.value = new Date().toISOString();
    message.success("已把全部规则重新写入宿主机");
  } catch (err) {
    message.error(`重新应用失败：${errorMessage(err)}`);
  } finally {
    reapplying.value = false;
  }
}

/** 读取网页控制台端口，用于保存前拦截冲突。 */
async function loadWebPort() {
  try {
    const settings = await HyperVService.GetSettings();
    webPort.value = settings?.web?.port ?? 0;
  } catch {
    // 读不到就不做前端预检，交给后端拒绝。
  }
}

function resetForm() {
  form.targetType = "vm";
  form.name = "";
  form.vmName = vms.value[0]?.name ?? "";
  form.networkName = "";
  form.internalIPAddress = "";
  form.externalPort = 13389;
  form.internalPort = 3389;
  form.note = "";
  form.enabled = true;
  editing.value = null;
}

function openCreate(vmName?: string) {
  resetForm();
  if (vmName) {
    form.targetType = "vm";
    form.vmName = vmName;
  }
  showEditor.value = true;
}

function openEdit(row: PortForwardRule) {
  editing.value = row;
  form.targetType = row.vmName ? "vm" : "ip";
  form.name = row.name;
  form.vmName = row.vmName || vms.value[0]?.name || "";
  form.networkName = row.networkName || "";
  form.internalIPAddress = row.internalIPAddress || "";
  form.externalPort = row.externalPort;
  form.internalPort = row.internalPort;
  form.note = row.note || "";
  form.enabled = row.enabled;
  showEditor.value = true;
}

async function saveRule() {
  const externalPort = Number(form.externalPort);
  const internalPort = Number(form.internalPort);
  if (!Number.isInteger(externalPort) || externalPort < 1 || externalPort > 65535) {
    message.warning("宿主机端口必须在 1 到 65535 之间");
    return;
  }
  if (!Number.isInteger(internalPort) || internalPort < 1 || internalPort > 65535) {
    message.warning("目标端口必须在 1 到 65535 之间");
    return;
  }
  if (form.targetType === "vm" && !form.vmName) {
    message.warning("请选择虚拟机");
    return;
  }
  if (form.targetType === "ip" && !/^(?:\d{1,3}\.){3}\d{1,3}$/.test(form.internalIPAddress.trim())) {
    message.warning("请输入有效的目标 IPv4 地址");
    return;
  }
  const duplicate = rules.value.find(
    (rule) => rule.externalPort === externalPort && rule.id !== editing.value?.id
  );
  if (duplicate) {
    message.warning(`宿主机端口 ${externalPort} 已被「${duplicate.name}」使用`);
    return;
  }
  // 网页服务端端口被占用会导致控制台失联，必须提前拦住。
  if (externalPort === webPort.value && webPort.value > 0) {
    message.warning(
      `宿主机端口 ${externalPort} 是网页控制台正在使用的端口，改为它会让网页端失联`
    );
    return;
  }
  saving.value = true;
  try {
    const saved = await HyperVService.SavePortForward({
      id: editing.value?.id || "",
      name: form.name.trim(),
      enabled: form.enabled,
      vmName: form.targetType === "vm" ? form.vmName : "",
      networkName: form.targetType === "vm" ? form.networkName : "",
      internalIPAddress: form.targetType === "ip" ? form.internalIPAddress.trim() : "",
      protocol: "TCP",
      externalPort,
      internalPort,
      note: form.note.trim(),
    });
    rules.value = saved ?? rules.value;
    showEditor.value = false;
    message.success(editing.value ? "端口转发已更新" : "端口转发已添加");
    await loadStatuses();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    saving.value = false;
  }
}

async function toggleRule(row: PortForwardRule, enabled: boolean) {
  const previous = row.enabled;
  row.enabled = enabled;
  busyId.value = `toggle:${row.id}`;
  try {
    const saved = await HyperVService.SavePortForward({ ...row, enabled });
    rules.value = saved ?? rules.value;
    await loadStatuses();
  } catch (err) {
    row.enabled = previous;
    message.error(errorMessage(err));
  } finally {
    busyId.value = "";
  }
}

async function restartRule(row: PortForwardRule) {
  busyId.value = `restart:${row.id}`;
  try {
    const saved = await HyperVService.RestartPortForward(row.id);
    rules.value = saved ?? rules.value;
    await loadStatuses();
    message.success("已重新写入端口转发");
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    busyId.value = "";
  }
}

function confirmRemove(row: PortForwardRule) {
  dialog.warning({
    title: "删除端口转发",
    content: `确定删除「${row.name || row.id}」吗？宿主机端口 ${row.externalPort} 会被清理。`,
    positiveText: "删除",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        const saved = await HyperVService.RemovePortForward(row.id);
        rules.value = saved ?? rules.value.filter((item) => item.id !== row.id);
        message.success("端口转发已删除");
        await loadStatuses();
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

onMounted(async () => {
  const vmQuery = typeof route.query.vm === "string" ? route.query.vm : "";
  void loadWebPort();
  await refreshAll();
  if (vmQuery) {
    openCreate(vmQuery);
    void router.replace({ path: route.path, query: {} });
  }
  // 页面不可见时暂停轮询，避免常驻标签页持续请求宿主机。
  statusTimer = setInterval(() => {
    if (document.hidden) return;
    void loadStatuses();
  }, 5000);
});

onUnmounted(() => {
  if (statusTimer) clearInterval(statusTimer);
});
</script>

<template>
  <PageHeader title="端口转发" subtitle="把宿主机端口转发到虚拟机，虚拟机 IP 变化时自动跟随">
    <n-button size="small" :loading="refreshing" @click="refreshAll">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      刷新
    </n-button>
    <n-button size="small" :loading="reapplying" @click="reapplyAll">
      重新应用
    </n-button>
    <n-button size="small" type="primary" @click="openCreate()">
      <template #icon>
        <n-icon :component="AddCircleOutline" />
      </template>
      添加转发
    </n-button>
  </PageHeader>

  <div class="panel forward-tip">
    <div class="forward-tip-title">虚拟机 IP 会自动跟随</div>
    <div class="form-hint">
      选择目标虚拟机后，后台每 20 秒读取一次虚拟机当前 IPv4，IP 变化时自动更新 Windows portproxy。
      多网卡虚拟机可以指定跟随哪块虚拟交换机。虚拟机未运行或还没获取到 IP 时，规则会显示为“等待虚拟机”，
      旧映射会自动移除，避免指向错误地址。目前只支持 TCP。
    </div>
  </div>

  <n-alert v-if="loadError" type="warning" class="inline-error" title="无法读取端口转发规则">
    {{ loadError }}
  </n-alert>

  <div class="panel table-panel">
    <n-alert
      v-if="statusFailures >= 3"
      type="warning"
      :show-icon="true"
      style="margin-bottom: 10px"
    >
      连续 {{ statusFailures }} 次读取转发状态失败，下方状态可能已经过期。
      <n-button size="tiny" quaternary @click="loadStatuses">立即重试</n-button>
    </n-alert>
    <div class="forward-table-meta">
      <span class="cell-muted">共 {{ rules.length }} 条规则</span>
      <span class="spacer" />
      <span v-if="lastStatusTime" class="cell-muted">
        状态更新于 {{ formatStatusTime(lastStatusTime) }}
      </span>
    </div>
    <n-data-table
      :columns="columns"
      :data="rules"
      :loading="loading"
      :bordered="false"
      :single-line="view !== 'desktop'"
      size="small"
      :row-key="(row: PortForwardRule) => row.id"
      :scroll-x="tableScrollWidth"
      :pagination="tablePagination"
    >
      <template #empty>
        <div class="empty-state">
          <div class="empty-state-icon">
            <n-icon :component="SwapHorizontalOutline" />
          </div>
          <div class="empty-state-title">
            {{ loadError ? "无法读取端口转发规则" : "还没有端口转发规则" }}
          </div>
          <div class="empty-state-desc">
            {{
              loadError
                ? "请先处理上方的错误提示，然后重试。"
                : "把宿主机端口映射到虚拟机的服务端口（例如 3389 远程桌面），虚拟机 IP 变化时会自动跟随。"
            }}
          </div>
          <div class="empty-state-actions">
            <n-button size="small" :disabled="!loadError" @click="refreshAll">重试</n-button>
            <n-button v-if="!loadError" size="small" type="primary" @click="openCreate()">
              添加第一条转发
            </n-button>
          </div>
        </div>
      </template>
    </n-data-table>
  </div>

  <n-modal
    v-model:show="showEditor"
    preset="card"
    :title="editing ? '编辑端口转发' : '添加端口转发'"
    style="width: 600px"
  >
    <n-form label-placement="top" size="small">
      <n-form-item label="目标类型">
        <n-radio-group v-model:value="form.targetType">
          <n-radio-button value="vm">虚拟机（自动跟随 IP）</n-radio-button>
          <n-radio-button value="ip">固定 IP</n-radio-button>
        </n-radio-group>
      </n-form-item>
      <n-form-item v-if="form.targetType === 'vm'" label="虚拟机">
        <n-select
          :value="form.vmName"
          :options="vmOptions"
          filterable
          placeholder="选择虚拟机"
          :status="!form.vmName ? 'warning' : undefined"
          @update:value="onVMChange"
        />
        <div class="form-hint" style="margin-top: 4px">
          <template v-if="selectedVM">
            当前 IPv4：{{ vmIPv4(selectedVM).join("、") || "暂未获取到" }}
            <template v-if="selectedVM.state !== 'Running'"> · 虚拟机当前 {{ selectedVM.state }}</template>
          </template>
          <template v-else>虚拟机列表读取失败时可以直接使用“固定 IP”。</template>
        </div>
      </n-form-item>
      <n-form-item v-if="form.targetType === 'vm'" label="跟随网卡（多网卡可选）">
        <n-select v-model:value="form.networkName" :options="networkOptions" />
        <div class="form-hint" style="margin-top: 4px">
          留空时自动选择私有 IPv4；多网卡虚拟机可以指定跟随哪块虚拟交换机。
        </div>
      </n-form-item>
      <n-form-item v-else label="目标 IPv4">
        <n-input v-model:value="form.internalIPAddress" placeholder="例如 192.168.100.2" />
      </n-form-item>

      <n-form-item label="名称（可选）">
        <n-input v-model:value="form.name" placeholder="留空时使用虚拟机名或目标 IP" />
      </n-form-item>

      <div class="form-grid">
        <n-form-item label="宿主机端口">
          <n-input-number
            v-model:value="form.externalPort"
            :min="1"
            :max="65535"
            style="width: 100%"
          />
        </n-form-item>
        <n-form-item label="虚拟机服务端口">
          <n-input-number
            v-model:value="form.internalPort"
            :min="1"
            :max="65535"
            style="width: 100%"
          />
        </n-form-item>
      </div>

      <n-form-item label="说明（可选）">
        <n-input v-model:value="form.note" placeholder="例如：Windows 远程桌面、网站 80 端口" />
      </n-form-item>

      <n-form-item label="立即启用">
        <n-switch v-model:value="form.enabled" />
        <span class="form-hint" style="margin-left: 10px">
          停用后宿主机端口会被清理，规则仍会保留。
        </span>
      </n-form-item>

      <n-alert type="info" :show-icon="true" style="margin-top: 4px">
        宿主机端口监听在 0.0.0.0，局域网设备可以直接访问。
        虚拟机重启导致 IP 变化时，这里会自动更新，不需要手动改规则。
      </n-alert>
    </n-form>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showEditor = false">取消</n-button>
        <n-button size="small" type="primary" :loading="saving" @click="saveRule">
          保存
        </n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<style scoped>
.forward-tip {
  padding: 12px 16px;
}

.forward-tip-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
  margin-bottom: 4px;
}

.table-panel {
  padding: 6px 8px;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 0 14px;
}
</style>
