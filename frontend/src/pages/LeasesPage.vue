<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from "vue";
import {
  NButton,
  NTag,
  useDialog,
  useMessage,
  type DataTableColumns,
} from "naive-ui";
import { useRoute, useRouter } from "vue-router";
import {
  AddCircleOutline,
  AlarmOutline,
  LinkOutline,
  RefreshOutline,
  TimeOutline,
  TrashOutline,
  WarningOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage } from "../api";
import type { Lease, VM, VMTemplate } from "../api";
import { adaptColumns, responsive, useViewport } from "../utils/responsive";

const message = useMessage();
const dialog = useDialog();
const router = useRouter();
const route = useRoute();

const leases = ref<Lease[]>([]);
const templates = ref<VMTemplate[]>([]);
const vms = ref<VM[]>([]);
const loading = ref(false);
const loadError = ref("");

async function load() {
  loading.value = true;
  loadError.value = "";
  try {
    leases.value = (await HyperVService.ListLeases()) ?? [];
    leaseHealth.value = await loadLeaseHealth();
  } catch (err) {
    loadError.value = errorMessage(err);
  } finally {
    loading.value = false;
  }
}

/** 巡检整体健康状况：非空表示自动回收暂时不可用。 */
const leaseHealth = ref("");

async function loadLeaseHealth(): Promise<string> {
  // 读不到健康状态不影响租期列表本身，按正常处理而不是报错。
  try {
    return ((await HyperVService.GetLeaseHealth()) as string) ?? "";
  } catch {
    return "";
  }
}

async function loadVMs() {
  // 虚拟机列表只用于“纳管现有虚拟机”；读不到时不影响租期列表本身。
  try {
    vms.value = (await HyperVService.ListVMSummaries()) ?? [];
  } catch {
    vms.value = [];
  }
}

onMounted(async () => {
  await load();
  void loadVMs();
  try {
    templates.value = (await HyperVService.ListTemplates()) ?? [];
  } catch {
    // 模板列表读不到不影响租期管理，开通对话框会提示。
  }
  await openFromQuery();
});

/**
 * 支持从虚拟机列表点「设置租期」跳转过来：/leases?vm=名称。
 * 已有租期记录时直接打开编辑，否则打开纳管对话框并预选这台虚拟机。
 */
async function openFromQuery() {
  const requested = typeof route.query.vm === "string" ? route.query.vm : "";
  if (!requested) return;
  void router.replace({ path: "/leases" });
  const existing = leases.value.find((item) => item.vmName === requested);
  if (existing) {
    openEditLease(existing);
    return;
  }
  openAttach(requested);
}

// ---------- 状态与时间展示 ----------

/** 剩余时间的人类可读形式。 */
function remainingText(item: Lease): string {
  const deadline = new Date(item.expiresAt).getTime();
  if (Number.isNaN(deadline)) return "时间无效";
  const diff = deadline - Date.now();
  const abs = Math.abs(diff);
  const days = Math.floor(abs / 86400000);
  const hours = Math.floor((abs % 86400000) / 3600000);
  let text: string;
  if (days >= 1) text = `${days} 天 ${hours} 小时`;
  else if (hours >= 1) text = `${hours} 小时`;
  else text = "不到 1 小时";
  return diff >= 0 ? `剩余 ${text}` : `已过期 ${text}`;
}

/** 宽容期截止说明：到期后还有多久会被删除。 */
function graceText(item: Lease): string {
  if (!item.autoDelete) return "不自动删除";
  const expire = new Date(item.expiresAt).getTime();
  if (Number.isNaN(expire)) return "—";
  const deadline = expire + (item.graceDays ?? 0) * 86400000;
  const diff = deadline - Date.now();
  if (diff <= 0) return "已超过宽容期";
  const days = Math.floor(diff / 86400000);
  const hours = Math.floor((diff % 86400000) / 3600000);
  return days >= 1 ? `${days} 天 ${hours} 小时后删除` : `${hours} 小时后删除`;
}

/** 状态标签的颜色类型。 */
function statusType(status: string): "success" | "warning" | "error" | "default" | "info" {
  switch (status) {
    case "active":
      return "success";
    case "grace":
      return "warning";
    case "reclaiming":
      return "info";
    case "reclaim-failed":
      return "error";
    case "reclaimed":
      return "default";
    case "canceled":
      return "default";
    default:
      return "error";
  }
}

function statusLabel(status: string): string {
  switch (status) {
    case "active":
      return "使用中";
    case "expired":
      return "已到期";
    case "grace":
      return "宽容期";
    case "reclaiming":
      return "回收中";
    case "reclaim-failed":
      return "回收失败";
    case "reclaimed":
      return "已回收";
    case "canceled":
      return "已取消";
    default:
      return status || "未知";
  }
}

function isUrgent(item: Lease): boolean {
  const deadline = new Date(item.expiresAt).getTime();
  if (Number.isNaN(deadline)) return false;
  return deadline - Date.now() < 3 * 86400000;
}

const stats = computed(() => {
  const now = Date.now();
  let active = 0;
  let soon = 0;
  let grace = 0;
  let reclaimed = 0;
  for (const item of leases.value) {
    switch (item.status) {
      case "active":
        active += 1;
        if (new Date(item.expiresAt).getTime() - now < 3 * 86400000) soon += 1;
        break;
      case "grace":
      case "expired":
        grace += 1;
        break;
      case "reclaiming":
      case "reclaimed":
        reclaimed += 1;
        break;
    }
  }
  return { total: leases.value.length, active, soon, grace, reclaimed };
});

/** 状态标签。 */
const columns: DataTableColumns<Lease> = [
  {
    title: "虚拟机",
    key: "vmName",
    width: 176,
    fixed: "left",
    render: (row) => {
      // 订单号与备注放在名称下方，比单独占一列更省横向空间，
      // 也便于一眼看出这台虚拟机属于哪张订单。
      const subParts: string[] = [];
      if (row.externalId) subParts.push(row.externalId);
      if (row.note) subParts.push(row.note);
      return h("div", null, [
        h("div", { class: "cell-strong" }, row.vmName),
        subParts.length > 0
          ? h(
              "div",
              { class: "vm-sub mono-text", title: subParts.join(" · ") },
              subParts.join(" · ")
            )
          : null,
      ]);
    },
  },
  {
    title: "状态",
    key: "status",
    width: 84,
    render: (row) =>
      h(
        NTag,
        { type: statusType(row.status), size: "small", bordered: false },
        { default: () => statusLabel(row.status) }
      ),
  },
  responsive(
    {
      title: "到期时间",
      key: "expiresAt",
      width: 148,
      render: (row) => h("span", null, formatDateTime(row.expiresAt)),
    },
    { hideOnMobile: true }
  ),
  {
    title: "剩余",
    key: "remaining",
    width: 138,
    render: (row) =>
      h(
        "span",
        { class: isUrgent(row) && row.status === "active" ? "text-warning" : "" },
        remainingText(row)
      ),
  },
  responsive(
    {
      title: "自动回收",
      key: "grace",
      width: 140,
      render: (row) =>
        h(
          "span",
          { class: row.autoDelete ? "text-warning" : "form-hint" },
          graceText(row)
        ),
    },
    { hideOnMobile: true }
  ),
  {
    title: "操作",
    key: "actions",
    width: 176,
    fixed: "right",
    render: (row) =>
      h("div", { class: "row-actions" }, [
        h(
          NButton,
          { size: "tiny", tertiary: true, onClick: () => openRenew(row) },
          { default: () => "续费" }
        ),
        h(
          NButton,
          { size: "tiny", tertiary: true, onClick: () => openEditLease(row) },
          { default: () => "编辑" }
        ),
        row.status === "reclaimed" || row.status === "canceled"
          ? h(
              NButton,
              {
                size: "tiny",
                tertiary: true,
                type: "error",
                onClick: () => confirmRemove(row),
              },
              { default: () => "删除记录" }
            )
          : h(
              NButton,
              { size: "tiny", tertiary: true, onClick: () => confirmRemove(row) },
              { default: () => "停止管理" }
            ),
      ]),
  },
];

// 窄屏去掉固定列，否则左右固定的列会把中间内容挤没。
const { view } = useViewport();
const displayColumns = computed(() => adaptColumns(columns, view.value));

/** 日期时间展示，去掉秒与时区噪音。 */
function formatDateTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

// ---------- 纳管现有虚拟机 ----------
const showAttach = ref(false);
const attaching = ref(false);
const attachError = ref("");
const attachForm = reactive({
  vmName: "",
  days: 30,
  graceDays: 3,
  autoDelete: false,
  externalID: "",
  note: "",
});

// 已有租期记录的虚拟机不再出现在“纳管”下拉框里，避免重复绑定。
const attachOptions = computed(() =>
  vms.value
    .filter((vm) => !leases.value.some((item) => item.vmName === vm.name))
    .map((vm) => ({
      label: `${vm.name}（${vm.state}）`,
      value: vm.name,
    }))
);

function openAttach(vmName = "") {
  attachError.value = "";
  attachForm.vmName = vmName;
  attachForm.days = 30;
  attachForm.graceDays = 3;
  attachForm.autoDelete = false;
  attachForm.externalID = "";
  attachForm.note = "";
  void loadVMs();
  showAttach.value = true;
}

async function submitAttach() {
  if (!attachForm.vmName) {
    attachError.value = "请选择要纳管的虚拟机";
    return;
  }
  if (attachForm.days < 1 || attachForm.days > 3650) {
    attachError.value = "租期天数必须在 1 到 3650 之间";
    return;
  }
  if (attachForm.graceDays < 0 || attachForm.graceDays > 365) {
    attachError.value = "宽容期天数必须在 0 到 365 之间";
    return;
  }
  attaching.value = true;
  attachError.value = "";
  try {
    await HyperVService.SaveLease({
      id: "",
      vmName: attachForm.vmName,
      expiresAt: new Date(
        Date.now() + attachForm.days * 86400000
      ).toISOString(),
      graceDays: attachForm.graceDays,
      autoDelete: attachForm.autoDelete,
      status: "active",
      createdAt: "",
      updatedAt: "",
      externalId: attachForm.externalID.trim() || undefined,
      note: attachForm.note.trim() || undefined,
    });
    message.success(`已把「${attachForm.vmName}」纳入租期管理`);
    showAttach.value = false;
    await load();
  } catch (err) {
    attachError.value = errorMessage(err);
  } finally {
    attaching.value = false;
  }
}

// ---------- 开通 ----------
const showProvision = ref(false);
const provisioning = ref(false);
const provisionError = ref("");
const provisionForm = reactive({
  templateId: "",
  name: "",
  days: 30,
  graceDays: 3,
  autoDelete: true,
  start: true,
  directory: "",
  memoryStartupMB: 0,
  cpuCount: 0,
  externalID: "",
  note: "",
});

function openProvision() {
  provisionError.value = "";
  provisionForm.name = "";
  provisionForm.externalID = "";
  provisionForm.note = "";
  if (!provisionForm.templateId && templates.value.length > 0) {
    provisionForm.templateId = templates.value[0].id;
  }
  showProvision.value = true;
}

async function submitProvision() {
  if (!provisionForm.templateId) {
    provisionError.value = "请选择模板";
    return;
  }
  if (!provisionForm.name.trim()) {
    provisionError.value = "请填写虚拟机名称";
    return;
  }
  provisioning.value = true;
  provisionError.value = "";
  try {
    const result = await HyperVService.Provision({
      templateId: provisionForm.templateId,
      name: provisionForm.name.trim(),
      days: provisionForm.days,
      graceDays: provisionForm.graceDays,
      autoDelete: provisionForm.autoDelete,
      start: provisionForm.start,
      directory: provisionForm.directory.trim() || undefined,
      memoryStartupMB: provisionForm.memoryStartupMB || undefined,
      cpuCount: provisionForm.cpuCount || undefined,
      externalId: provisionForm.externalID.trim() || undefined,
      note: provisionForm.note.trim() || undefined,
    });
    if (!result) {
      provisionError.value = "服务端没有返回开通结果";
      return;
    }
    showProvision.value = false;
    message.success(`已开通 ${result.vmName}，正在创建中`);
    if (result.warning) {
      message.warning(result.warning);
    }
    await load();
    void router.push("/tasks");
  } catch (err) {
    provisionError.value = errorMessage(err);
  } finally {
    provisioning.value = false;
  }
}

// ---------- 续费 ----------
const showRenew = ref(false);
const renewing = ref(false);
const renewTarget = ref<Lease | null>(null);
const renewDays = ref(30);

function openRenew(item: Lease) {
  renewTarget.value = item;
  renewDays.value = 30;
  showRenew.value = true;
}

async function submitRenew() {
  const target = renewTarget.value;
  if (!target) return;
  renewing.value = true;
  try {
    await HyperVService.RenewLease(target.id, renewDays.value);
    message.success(`${target.vmName} 已续费 ${renewDays.value} 天`);
    showRenew.value = false;
    await load();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    renewing.value = false;
  }
}

// ---------- 取消租期管理 ----------
function confirmRemove(item: Lease) {
  dialog.warning({
    title: "停止租期管理",
    content: `将不再自动处理「${item.vmName}」的到期停机与回收，虚拟机本身不会被删除。如需彻底删除请到虚拟机列表操作。`,
    positiveText: "停止管理",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        await HyperVService.RemoveLease(item.id);
        message.success("已停止租期管理");
        await load();
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

const editingLease = ref<Lease | null>(null);

// ---------- 手动编辑租期 ----------
const showEditor = ref(false);
const saving = ref(false);
// n-date-picker 用毫秒时间戳，提交时再转成 RFC3339。
const editorExpiresAt = ref<number | null>(null);
const editorForm = reactive({
  graceDays: 3,
  autoDelete: true,
  note: "",
  externalID: "",
});


function openEditLease(item: Lease) {
  editingLease.value = item;
  const parsed = new Date(item.expiresAt).getTime();
  editorExpiresAt.value = Number.isNaN(parsed) ? null : parsed;
  editorForm.graceDays = item.graceDays ?? 3;
  editorForm.autoDelete = item.autoDelete;
  editorForm.note = item.note ?? "";
  editorForm.externalID = item.externalId ?? "";
  showEditor.value = true;
}

async function submitEditLease() {
  const target = editingLease.value;
  if (!target) return;
  if (!editorExpiresAt.value) {
    message.error("请选择到期时间");
    return;
  }
  saving.value = true;
  try {
    await HyperVService.SaveLease({
      ...target,
      expiresAt: new Date(editorExpiresAt.value).toISOString(),
      graceDays: editorForm.graceDays,
      autoDelete: editorForm.autoDelete,
      note: editorForm.note,
      externalId: editorForm.externalID,
    });
    message.success("租期已更新");
    showEditor.value = false;
    await load();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="租期管理"
      subtitle="到期自动停机，宽容期结束后可自动删除虚拟机与虚拟硬盘"
    >
      <template #actions>
        <n-button size="small" :loading="loading" @click="load">
          <template #icon><n-icon :component="RefreshOutline" /></template>
          刷新
        </n-button>
        <n-button size="small" @click="openAttach()">
          <template #icon><n-icon :component="LinkOutline" /></template>
          纳管现有虚拟机
        </n-button>
        <n-button size="small" type="primary" @click="openProvision">
          <template #icon><n-icon :component="AddCircleOutline" /></template>
          开通虚拟机
        </n-button>
      </template>
    </PageHeader>

    <div class="stat-grid lease-stat-grid">
      <div class="stat-card">
        <div class="stat-label">租期总数</div>
        <div class="stat-value">{{ stats.total }}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">使用中</div>
        <div class="stat-value">{{ stats.active }}</div>
      </div>
      <div class="stat-card">
        <div class="stat-label">3 天内到期</div>
        <div class="stat-value" :class="{ 'text-warning': stats.soon > 0 }">
          {{ stats.soon }}
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-label">宽容期 / 已回收</div>
        <div class="stat-value">{{ stats.grace }} / {{ stats.reclaimed }}</div>
      </div>
    </div>

    <div class="panel">
      <n-alert v-if="loadError" type="error" :bordered="false" style="margin-bottom: 14px">
        {{ loadError }}
      </n-alert>

      <!-- 巡检整体不可用：到期不会停机、宽容期结束也不会删除，必须让用户知道。 -->
      <n-alert
        v-if="leaseHealth"
        type="warning"
        :bordered="false"
        title="自动回收暂不可用"
        style="margin-bottom: 14px"
      >
        {{ leaseHealth }}
      </n-alert>

      <n-alert type="info" :bordered="false" style="margin-bottom: 16px">
        <div style="line-height: 1.8">
          到期后应用会自动关机并进入宽容期，宽容期内续费即可恢复使用。
          开启「自动删除」的记录在宽容期结束后会删除虚拟机及其全部虚拟硬盘，此操作不可恢复。
        </div>
      </n-alert>

      <n-data-table
        :columns="displayColumns"
        :data="leases"
        :loading="loading"
        :bordered="false"
        :single-line="false"
        size="small"
        :row-key="(row: Lease) => row.id"
        :pagination="{ pageSize: 20 }"
        :scroll-x="862"
      >
        <template #empty>
          <div class="empty-state">
            <n-icon :component="AlarmOutline" size="28" />
            <p>还没有租期记录</p>
            <p class="form-hint">
              可以直接纳管一台已有虚拟机，或按模板开通一台新虚拟机并设置到期时间。
            </p>
            <div class="empty-actions">
              <n-button size="small" type="primary" @click="openProvision">
                开通虚拟机
              </n-button>
              <n-button size="small" @click="openAttach()">
                纳管现有虚拟机
              </n-button>
            </div>
          </div>
        </template>
      </n-data-table>
    </div>

    <!-- 纳管现有虚拟机 -->
    <n-modal
      v-model:show="showAttach"
      preset="card"
      title="纳管现有虚拟机"
      style="width: 520px; max-width: calc(100vw - 32px)"
    >
      <n-alert v-if="attachError" type="error" :bordered="false" style="margin-bottom: 14px">
        {{ attachError }}
      </n-alert>
      <n-form label-placement="top" size="small">
        <n-form-item label="虚拟机">
          <n-select
            v-model:value="attachForm.vmName"
            :options="attachOptions"
            filterable
            placeholder="选择一台还没有租期记录的虚拟机"
          />
        </n-form-item>
        <div class="form-grid">
          <n-form-item label="租期（天）">
            <n-input-number v-model:value="attachForm.days" :min="1" :max="3650" style="width: 100%" />
          </n-form-item>
          <n-form-item label="宽容期（天）">
            <n-input-number v-model:value="attachForm.graceDays" :min="0" :max="365" style="width: 100%" />
          </n-form-item>
        </div>
        <n-form-item label="外部订单号（可选）">
          <n-input v-model:value="attachForm.externalID" placeholder="便于和计费系统对账" />
        </n-form-item>
        <n-form-item label="备注（可选）">
          <n-input v-model:value="attachForm.note" />
        </n-form-item>
        <n-checkbox v-model:checked="attachForm.autoDelete">
          宽容期结束后自动删除虚拟机与虚拟硬盘（不可恢复）
        </n-checkbox>
        <div class="form-hint" style="margin-top: 10px; line-height: 1.7">
          纳管后到期会自动关机并进入宽容期；续费后可在虚拟机列表手动启动。
          自动定时开机暂不支持。
        </div>
      </n-form>
      <template #footer>
        <div class="modal-footer">
          <n-button @click="showAttach = false">取消</n-button>
          <n-button type="primary" :loading="attaching" @click="submitAttach">
            纳管
          </n-button>
        </div>
      </template>
    </n-modal>

    <!-- 开通 -->
    <n-modal
      v-model:show="showProvision"
      preset="card"
      title="开通虚拟机"
      style="width: 560px; max-width: calc(100vw - 32px)"
    >
      <n-alert v-if="provisionError" type="error" :bordered="false" style="margin-bottom: 14px">
        {{ provisionError }}
      </n-alert>
      <n-form label-placement="top" size="small">
        <n-form-item label="使用模板">
          <n-select
            v-model:value="provisionForm.templateId"
            :options="templates.map((t) => ({ label: t.name, value: t.id }))"
            placeholder="选择模板"
          />
        </n-form-item>
        <n-form-item label="虚拟机名称">
          <n-input v-model:value="provisionForm.name" placeholder="例如 web-001" />
        </n-form-item>
        <div class="form-grid">
          <n-form-item label="租期（天）">
            <n-input-number v-model:value="provisionForm.days" :min="1" :max="3650" style="width: 100%" />
          </n-form-item>
          <n-form-item label="宽容期（天）">
            <n-input-number v-model:value="provisionForm.graceDays" :min="0" :max="365" style="width: 100%" />
          </n-form-item>
        </div>
        <n-form-item label="存储目录（留空用模板值）">
          <n-input v-model:value="provisionForm.directory" placeholder="例如 D:\\VMs" />
        </n-form-item>
        <div class="form-grid">
          <n-form-item label="内存 MB（留空沿用模板）">
            <n-input-number v-model:value="provisionForm.memoryStartupMB" :min="0" style="width: 100%" />
          </n-form-item>
          <n-form-item label="CPU 核数（留空沿用模板）">
            <n-input-number v-model:value="provisionForm.cpuCount" :min="0" style="width: 100%" />
          </n-form-item>
        </div>
        <n-form-item label="外部订单号（可选）">
          <n-input v-model:value="provisionForm.externalID" placeholder="便于和计费系统对账" />
        </n-form-item>
        <n-form-item label="备注（可选）">
          <n-input v-model:value="provisionForm.note" />
        </n-form-item>
        <n-space vertical>
          <n-checkbox v-model:checked="provisionForm.autoDelete">
            宽容期结束后自动删除虚拟机与虚拟硬盘（不可恢复）
          </n-checkbox>
          <n-checkbox v-model:checked="provisionForm.start">创建完成后自动启动</n-checkbox>
        </n-space>
      </n-form>
      <template #footer>
        <div class="modal-footer">
          <n-button @click="showProvision = false">取消</n-button>
          <n-button type="primary" :loading="provisioning" @click="submitProvision">
            开通
          </n-button>
        </div>
      </template>
    </n-modal>

    <!-- 续费 -->
    <n-modal
      v-model:show="showRenew"
      preset="card"
      title="续费"
      style="width: 420px; max-width: calc(100vw - 32px)"
    >
      <p v-if="renewTarget" style="margin-bottom: 14px">
        为「{{ renewTarget.vmName }}」延长租期。已过期的记录从现在开始计算。
      </p>
      <n-form-item label="延长天数">
        <n-input-number v-model:value="renewDays" :min="1" :max="3650" style="width: 100%" />
      </n-form-item>
      <template #footer>
        <div class="modal-footer">
          <n-button @click="showRenew = false">取消</n-button>
          <n-button type="primary" :loading="renewing" @click="submitRenew">确认续费</n-button>
        </div>
      </template>
    </n-modal>

    <!-- 编辑租期 -->
    <n-modal
      v-model:show="showEditor"
      preset="card"
      title="编辑租期"
      style="width: 480px; max-width: calc(100vw - 32px)"
    >
      <n-form label-placement="top" size="small">
        <n-form-item label="到期时间">
          <n-date-picker
            v-model:value="editorExpiresAt"
            type="datetime"
            style="width: 100%"
            clearable
          />
        </n-form-item>
        <n-form-item label="宽容期（天）">
          <n-input-number v-model:value="editorForm.graceDays" :min="0" :max="365" style="width: 100%" />
        </n-form-item>
        <n-form-item label="外部订单号">
          <n-input v-model:value="editorForm.externalID" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="editorForm.note" />
        </n-form-item>
        <n-checkbox v-model:checked="editorForm.autoDelete">
          宽容期结束后自动删除虚拟机与虚拟硬盘
        </n-checkbox>
      </n-form>
      <template #footer>
        <div class="modal-footer">
          <n-button @click="showEditor = false">取消</n-button>
          <n-button type="primary" :loading="saving" @click="submitEditLease">保存</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>

<style scoped>
.lease-stat-grid {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.text-warning {
  color: var(--warning);
}

.modal-footer {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}

.empty-actions {
  display: flex;
  justify-content: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}

@media (max-width: 720px) {
  .lease-stat-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
