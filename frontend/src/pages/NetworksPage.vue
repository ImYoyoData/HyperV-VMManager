<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from "vue";
import { useRouter } from "vue-router";
import {
  NButton,
  NIcon,
  NSpace,
  useDialog,
  useMessage,
  type DataTableColumns,
} from "naive-ui";
import { AddCircleOutline, BuildOutline, RefreshOutline } from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage, isBrowserMode, isWebMode, getDHCPStatus, refreshDHCP } from "../api";
import {
  adaptColumns,
  pageSizeForView,
  responsive,
  tableScrollX,
  useViewport,
} from "../utils/responsive";
import type {
  DHCPStatus,
  HostNetworkAdapter,
  NATNetwork,
  VirtualSwitch,
} from "../api";
import { switchTypeLabel, switchTypeTag } from "../utils/format";

const router = useRouter();
const message = useMessage();
const dialog = useDialog();

const items = ref<VirtualSwitch[]>([]);
const adapters = ref<HostNetworkAdapter[]>([]);
const loading = ref(false);
const loadError = ref("");

const showCreate = ref(false);
const creating = ref(false);
const form = reactive({
  name: "",
  switchType: "External",
  netAdapterName: "",
  allowManagementOS: true,
});

const rawColumns: DataTableColumns<VirtualSwitch> = [
  {
    title: "名称",
    key: "name",
    width: 200,
    fixed: "left",
    render: (row) => h("span", { class: "vm-name" }, row.name),
  },
  {
    title: "类型",
    key: "switchType",
    width: 130,
    render: (row) =>
      h(
        "span",
        { class: "tag-wrapper" },
        h(
          "span",
          {
            class: "custom-tag",
            "data-type": row.switchType,
          },
          switchTypeLabel(row.switchType)
        )
      ),
  },
  {
    title: "自动分配 IP",
    key: "dhcp",
    width: 160,
    render: (row) => {
      const text = switchDHCPLabel(row);
      const enabled = text.includes("已开启") || text.includes("系统 DHCP");
      return h("span", { class: enabled ? "cell-strong" : "cell-muted" }, text);
    },
  },
  responsive(
    {
      title: "上行网卡",
      key: "netAdapterInterfaceDescription",
      width: 240,
      ellipsis: { tooltip: true },
      render: (row) => h("span", { class: "cell-muted" }, row.netAdapterInterfaceDescription || "—"),
    },
    { hideOnTablet: true }
  ),
  responsive(
    {
      title: "主机共享",
      key: "allowManagementOS",
      width: 100,
      render: (row) => h("span", { class: "cell-muted" }, row.allowManagementOS ? "是" : "否"),
    },
    { hideOnMobile: true }
  ),
  {
    title: "连接的虚拟机",
    key: "connectedVMCount",
    width: 130,
    render: (row) => {
      const count = row.connectedVMCount ?? 0;
      if (count === 0) {
        return h("span", { class: "cell-muted" }, "无");
      }
      const names = (row.connectedVMNames ?? []).join("、");
      return h(
        "span",
        { class: count > 0 ? "cell-strong" : "cell-muted", title: names },
        `${count} 台`
      );
    },
  },
  {
    title: "状态",
    key: "status",
    width: 90,
    render: (row) => h("span", { class: "cell-muted" }, row.status || "—"),
  },
  {
    title: "操作",
    key: "actions",
    width: 120,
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
              {
                size: "tiny",
                tertiary: true,
                type: "error",
                onClick: () => confirmRemove(row),
              },
              { default: () => "删除" }
            ),
          ],
        }
      ),
  },
];

const { view } = useViewport();
/** 窄屏裁掉次要列并取消固定列。 */
const columns = computed(() => adaptColumns(rawColumns, view.value));
const tableScrollWidth = computed(() => tableScrollX(view.value, 980));
const tablePagination = computed(() => ({
  pageSize: pageSizeForView(view.value),
  showSizePicker: view.value !== "mobile",
  pageSizes: view.value === "mobile" ? [10, 20] : [10, 20, 30, 50, 100],
}));

async function loadSwitches() {
  loading.value = true;
  loadError.value = "";
  try {
    items.value = (await HyperVService.ListSwitches()) ?? [];
  } catch (err) {
    loadError.value = errorMessage(err);
  } finally {
    loading.value = false;
  }
}

async function loadAdapters() {
  try {
    adapters.value = (await HyperVService.ListHostNetworkAdapters()) ?? [];
  } catch {
    adapters.value = [];
  }
}

function openCreate() {
  form.name = "";
  form.switchType = "External";
  form.netAdapterName = adapters.value.length > 0 ? adapters.value[0].name : "";
  form.allowManagementOS = true;
  showCreate.value = true;
}

async function createSwitch() {
  if (!form.name.trim()) {
    message.warning("请输入交换机名称");
    return;
  }
  if (/[\\/:*?"<>|]/.test(form.name.trim())) {
    message.warning(`名称不能包含 \\ / : * ? " < > | 这些字符`);
    return;
  }
  if (form.switchType === "External" && !form.netAdapterName) {
    message.warning("创建外部交换机需要选择物理网卡");
    return;
  }
  creating.value = true;
  try {
    await HyperVService.CreateSwitch({
      name: form.name.trim(),
      switchType: form.switchType,
      netAdapterName: form.netAdapterName,
      allowManagementOS: form.allowManagementOS,
    });
    message.success("虚拟交换机创建成功");
    showCreate.value = false;
    await loadSwitches();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    creating.value = false;
  }
}

function confirmRemove(item: VirtualSwitch) {
  dialog.warning({
    title: "删除虚拟交换机",
    content: `确定删除交换机「${item.name}」吗？只会检查虚拟机的网卡，主机虚拟网卡不会阻止删除；如果报错，会列出仍连接着的虚拟机名称。`,
    positiveText: "删除",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        await HyperVService.RemoveSwitch(item.name);
        message.success("交换机已删除");
        await loadSwitches();
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

// ---------- Internal + 自建 NAT ----------

const natNetworks = ref<NATNetwork[]>([]);
const natLoading = ref(false);
const natError = ref("");
const dhcp = ref<DHCPStatus>({ running: false });
const dhcpLoading = ref(false);

const showCreateNAT = ref(false);
const creatingNAT = ref(false);
const editingNAT = ref(false);
const natForm = reactive({
  name: "NAT-Internal",
  switchName: "NAT-Internal",
  hostIP: "192.168.100.1",
  prefixLength: 24,
});

async function loadNAT() {
  natLoading.value = true;
  natError.value = "";
  try {
    natNetworks.value = (await HyperVService.ListNATNetworks()) ?? [];
  } catch (err) {
    natError.value = errorMessage(err);
    natNetworks.value = [];
  } finally {
    natLoading.value = false;
  }
  await loadDHCP();
}

async function loadDHCP() {
  try {
    dhcp.value = await getDHCPStatus();
  } catch (err) {
    dhcp.value = { running: false, error: errorMessage(err) };
  }
}

/** 交换机是否具备自动分配 IP 能力。Hyper-V 类型本身不带 DHCP。 */
function switchDHCPLabel(row: VirtualSwitch): string {
  if (row.name === "Default Switch") {
    return "系统 DHCP（NAT）";
  }
  const nat = natNetworks.value.find(
    (item) => item.switchName === row.name || item.name === row.name
  );
  if (nat) {
    const natSwitch = nat.switchName || nat.name;
    if (dhcp.value.running && dhcp.value.switchName === natSwitch) {
      return "DHCP 已开启";
    }
    return "NAT 已配置，DHCP 未运行";
  }
  if (row.switchType === "Internal") {
    return "未配置自动 IP";
  }
  return "—";
}

async function restartDHCPService() {
  dhcpLoading.value = true;
  try {
    dhcp.value = await refreshDHCP();
    if (dhcp.value.running) {
      message.success(
        `自动分配 IP 已开启：${dhcp.value.rangeStart} - ${dhcp.value.rangeEnd}`
      );
    } else {
      message.warning(dhcp.value.error || "自动分配 IP 未能启动，请确认服务以管理员权限运行");
    }
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    dhcpLoading.value = false;
  }
}

function openCreateNAT() {
  editingNAT.value = false;
  natForm.name = "NAT-Internal";
  natForm.switchName = "NAT-Internal";
  natForm.hostIP = "192.168.100.1";
  natForm.prefixLength = 24;
  showCreateNAT.value = true;
}

function openEditNAT(nat: NATNetwork) {
  // Hyper-V 不支持原地修改 NAT，保存时会先删除再创建。
  // 这里提前告知，避免用户以为是一次无损编辑。
  dialog.info({
    title: "修改 NAT 网络",
    content: `Hyper-V 不支持直接修改 NAT 配置。保存时会先删除现有的 NAT「${nat.name}」再按新参数重建，期间该 NAT 下的虚拟机网络会短暂中断。`,
    positiveText: "继续修改",
    negativeText: "取消",
    onPositiveClick: () => {
      editingNAT.value = true;
      natForm.name = nat.name;
      natForm.switchName = nat.switchName || nat.name;
      natForm.hostIP = nat.hostIP || "192.168.100.1";
      natForm.prefixLength = Number(nat.prefix.split("/")[1] || 24);
      showCreateNAT.value = true;
    },
  });
}

async function createNAT() {
  if (!natForm.name.trim()) {
    message.warning("请输入 NAT 名称");
    return;
  }
  if (!natForm.switchName.trim()) {
    message.warning("请输入内部交换机名称");
    return;
  }
  if (!/^(?:\d{1,3}\.){3}\d{1,3}$/.test(natForm.hostIP.trim())) {
    message.warning("主机 IP 格式不正确");
    return;
  }
  if (natForm.prefixLength < 8 || natForm.prefixLength > 30) {
    message.warning("前缀长度必须在 8 到 30 之间");
    return;
  }
  creatingNAT.value = true;
  try {
    const editing = editingNAT.value;
    if (editing) {
      // Hyper-V 的 NAT 只能创建/删除，没有"修改"。同名重复创建会直接报
      // "已存在"，所以编辑必须先删再建。这一步会短暂中断该 NAT 的转发。
      await HyperVService.RemoveNATNetwork(natForm.name.trim());
    }
    await HyperVService.CreateNATNetwork({
      name: natForm.name.trim(),
      switchName: natForm.switchName.trim(),
      hostIP: natForm.hostIP.trim(),
      prefixLength: Number(natForm.prefixLength),
    });
    message.success(
      editing
        ? "NAT 网络已重建（先删除旧实例，再按新参数创建）"
        : "NAT 网络创建成功"
    );
    showCreateNAT.value = false;
    await loadSwitches();
    await loadNAT();
    await restartDHCPService();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    creatingNAT.value = false;
  }
}

function confirmRemoveNAT(nat: NATNetwork) {
  dialog.warning({
    title: "删除 NAT 网络",
    content: `确定删除 NAT「${nat.name}」吗？只删除 NAT 实例，不会删除内部交换机和主机 IP。`,
    positiveText: "删除 NAT",
    negativeText: "取消",
    onPositiveClick: async () => {
      try {
        await HyperVService.RemoveNATNetwork(nat.name);
        message.success("NAT 已删除");
        await loadNAT();
        await restartDHCPService();
      } catch (err) {
        message.error(errorMessage(err));
      }
    },
  });
}

async function openSwitchManager() {
  try {
    await HyperVService.OpenTool("switch-manager");
  } catch (err) {
    message.error(errorMessage(err));
  }
}

onMounted(() => {
  void loadSwitches();
  void loadAdapters();
  void loadNAT();
  // DHCP 由后台任务启动，稍后再刷新一次状态，避免页面先显示"未运行"。
  if (isWebMode) {
    setTimeout(() => void loadDHCP(), 3500);
  }
});
</script>

<template>
  <PageHeader title="虚拟交换机" subtitle="管理 Hyper-V 网络交换机与外部桥接">
    <n-button v-if="!isBrowserMode" size="small" @click="openSwitchManager">
      <template #icon>
        <n-icon :component="BuildOutline" />
      </template>
      交换机管理器
    </n-button>
    <n-button size="small" :loading="loading" @click="loadSwitches">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      刷新
    </n-button>
    <n-button size="small" type="primary" @click="openCreate">
      <template #icon>
        <n-icon :component="AddCircleOutline" />
      </template>
      新建交换机
    </n-button>
  </PageHeader>

  <n-alert v-if="loadError" type="warning" class="inline-error" title="无法读取虚拟交换机">
    {{ loadError }}
  </n-alert>

  <div class="network-legend">
    <div class="legend-item">
      <div class="legend-title">外部（桥接）</div>
      <div class="legend-desc">绑定物理网卡，虚拟机和主机可以访问局域网与互联网。</div>
    </div>
    <div class="legend-item">
      <div class="legend-title">内部</div>
      <div class="legend-desc">虚拟机只能与主机通信，适合主机代理上网或隔离测试。</div>
    </div>
    <div class="legend-item">
      <div class="legend-title">专用</div>
      <div class="legend-desc">仅虚拟机之间互通，主机不参与，适合搭建隔离实验环境。</div>
    </div>
  </div>

  <div class="panel table-panel">
    <n-data-table
      :columns="columns"
      :data="items"
      :loading="loading"
      :bordered="false"
      :single-line="view !== 'desktop'"
      size="small"
      :row-key="(row: VirtualSwitch) => row.id || row.name"
      :scroll-x="tableScrollWidth"
      :pagination="tablePagination"
    >
      <template #empty>
        <div v-if="loadError" class="empty-hint">
          <div>无法读取虚拟交换机，请先处理上方错误。</div>
          <div class="form-hint" style="margin-top: 8px">
            当前进程权限不足时，Hyper-V 网络信息会被拒绝读取。
          </div>
        </div>
        <div v-else class="empty-hint">
          还没有虚拟交换机。新建一台外部交换机后，虚拟机才能访问外部网络。
        </div>
      </template>
    </n-data-table>
  </div>

  <div class="panel nat-panel">
    <div class="panel-header">
      <div>
        <div class="card-title">内部网络 NAT（端口转发）</div>
        <div class="card-subtitle">
          内部交换机 + 自建 Windows NAT。虚拟机网卡保持“自动获取 IP”即可，
          内置 DHCP 会分配地址并下发网关；端口转发请到独立的“端口转发”页面配置。
        </div>
      </div>
      <div class="spacer"></div>
      <n-button size="small" :loading="natLoading" @click="loadNAT">
        <template #icon>
          <n-icon :component="RefreshOutline" />
        </template>
        刷新 NAT
      </n-button>
      <n-button size="small" @click="router.push('/portforward')">
        端口转发
      </n-button>
      <n-tag v-if="natNetworks.length > 0" size="small" type="info" :bordered="false">
        同一时间仅支持 1 个 NAT
      </n-tag>
      <n-button v-else size="small" type="primary" @click="openCreateNAT">
        <template #icon>
          <n-icon :component="AddCircleOutline" />
        </template>
        新建 NAT 网络
      </n-button>
    </div>

    <n-alert v-if="natError" type="warning" class="inline-error" title="无法读取 NAT 网络">
      {{ natError }}
    </n-alert>

    <n-alert
      v-if="natNetworks.length > 1"
      type="warning"
      :show-icon="true"
      style="margin-bottom: 10px"
    >
      检测到 {{ natNetworks.length }} 个 NAT 网络。Windows 同一时间只应存在一个
      NAT 实例，请保留一个，删除其余的；新建时也会自动阻止再创建第二个。
    </n-alert>

    <div class="form-hint nat-tip">
      Windows NAT 负责虚拟机出站上网；端口转发使用 Windows portproxy（TCP），
      外部端口监听在宿主机所有网卡。内置 DHCP 会自动分配同网段地址并下发网关，
      虚拟机不需要再手工设置静态 IP。端口转发已移到独立的“端口转发”页面，
      支持绑定虚拟机并自动跟随 IP 变化。
    </div>

    <n-alert v-if="editingNAT" type="warning" :show-icon="true" style="margin-bottom: 10px">
      修改主机 IP 或网段会让虚拟机原来的 IP、网关失效；保存后 DHCP 会按新网段重新分配。
    </n-alert>

    <div v-if="natNetworks.length === 0" class="empty-hint">
      还没有 NAT 网络。新建后会自动创建内部交换机、配置主机 IP 并开启 DHCP。
    </div>

    <div v-for="nat in natNetworks" :key="nat.name" class="nat-card">
      <div class="nat-card-head">
        <div class="nat-card-title">
          <span class="vm-name">{{ nat.name }}</span>
          <n-tag size="tiny" :type="nat.active ? 'success' : 'default'" :bordered="false">
            {{ nat.active ? "已启用" : "未启用" }}
          </n-tag>
        </div>
        <div class="nat-card-actions">
          <n-button size="tiny" @click="openEditNAT(nat)">编辑 NAT</n-button>
          <n-button size="tiny" @click="router.push('/portforward')">管理端口转发</n-button>
          <n-button size="tiny" tertiary type="error" @click="confirmRemoveNAT(nat)">
            删除 NAT
          </n-button>
        </div>
      </div>
      <div class="nat-meta">
        <span>网段 <span class="mono-text">{{ nat.prefix || "未知" }}</span></span>
        <span>主机 IP <span class="mono-text">{{ nat.hostIP || "未找到" }}</span></span>
        <span>对外 IP <span class="mono-text">{{ nat.externalIP || "未找到" }}</span></span>
        <span>交换机 <span class="mono-text">{{ nat.switchName || "—" }}</span></span>
      </div>

      <div v-if="isWebMode" class="dhcp-row">
        <span class="dhcp-dot" :class="{ on: dhcp.running }"></span>
        <div class="dhcp-text">
          <div>
            自动分配 IP（DHCP）：
            <span v-if="dhcp.running" class="dhcp-on">
              已开启，地址池 {{ dhcp.rangeStart }} - {{ dhcp.rangeEnd }}
            </span>
            <span v-else class="dhcp-off">
              未运行{{ dhcp.error ? `（${dhcp.error}）` : "" }}
            </span>
          </div>
          <div class="form-hint">
            已租出 {{ (dhcp.leases ?? []).length }} 个地址；虚拟机内保持“自动获取 IP”即可。
          </div>
        </div>
        <n-button size="tiny" :loading="dhcpLoading" @click="restartDHCPService">
          重新启动
        </n-button>
      </div>

      <div class="nat-mappings">
        <div class="nat-mappings-title">
          静态映射
          <span class="cell-muted">（{{ (nat.staticMappings ?? []).length }} 条）</span>
        </div>
        <div v-if="(nat.staticMappings ?? []).length === 0" class="form-hint">
          这个 NAT 网段下还没有端口映射。可以在“端口转发”页面添加，规则会跟随虚拟机 IP 自动更新。
        </div>
        <div v-else class="nat-mapping-list">
          <div
            v-for="mapping in nat.staticMappings ?? []"
            :key="`${mapping.protocol}-${mapping.externalPort}-${mapping.internalIPAddress}`"
            class="nat-mapping-row"
          >
            <span class="mono-text">宿主 {{ mapping.externalPort }}</span>
            <span class="mapping-arrow">→</span>
            <span class="mono-text">{{ mapping.internalIPAddress }}:{{ mapping.internalPort }}</span>
            <span class="cell-muted">{{ mapping.protocol }}</span>
          </div>
        </div>
      </div>
    </div>
  </div>

  <n-modal
    v-model:show="showCreateNAT"
    preset="card"
    :title="editingNAT ? '编辑内部 NAT 网络' : '新建内部 NAT 网络'"
    style="width: 560px"
  >
    <n-form label-placement="top" size="small">
      <div class="form-grid">
        <n-form-item label="NAT 名称">
          <n-input
            v-model:value="natForm.name"
            placeholder="NAT-Internal"
            :disabled="editingNAT"
          />
        </n-form-item>
        <n-form-item label="内部交换机名称">
          <n-input v-model:value="natForm.switchName" placeholder="NAT-Internal" />
        </n-form-item>
        <n-form-item label="主机 IP">
          <n-input v-model:value="natForm.hostIP" placeholder="192.168.100.1" />
        </n-form-item>
        <n-form-item label="前缀长度">
          <n-input-number
            v-model:value="natForm.prefixLength"
            :min="8"
            :max="30"
            style="width: 100%"
          />
        </n-form-item>
      </div>
      <n-alert type="info" :show-icon="true">
        如果交换机不存在，会自动创建 Internal 交换机，并把主机 IP 配置到 vEthernet 网卡。
        同一时间只保留一个内部交换机；如果已经有旧的内部交换机，请在上面填写它的名称复用，
        避免重复创建。建议使用 192.168.x.0/24 等不会与现有网络冲突的网段。
      </n-alert>
      <n-alert type="success" :show-icon="true" style="margin-top: 10px">
        创建后会自动启动内置 DHCP，虚拟机网卡保持“自动获取 IP”即可；
        网关和 DNS 由服务下发，不需要手工设置静态 IP。
      </n-alert>
    </n-form>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showCreateNAT = false">取消</n-button>
        <n-button size="small" type="primary" :loading="creatingNAT" @click="createNAT">
          {{ editingNAT ? "保存" : "创建" }}
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <n-modal v-model:show="showCreate" preset="card" title="新建虚拟交换机" style="width: 520px">
    <n-form label-placement="top" size="small">
      <n-form-item label="交换机名称">
        <n-input v-model:value="form.name" placeholder="例如 External-Bridge" />
      </n-form-item>
      <n-form-item label="类型">
        <n-radio-group v-model:value="form.switchType">
          <n-radio-button value="External">外部（桥接）</n-radio-button>
          <n-radio-button value="Internal">内部</n-radio-button>
          <n-radio-button value="Private">专用</n-radio-button>
        </n-radio-group>
      </n-form-item>
      <n-form-item v-if="form.switchType === 'External'" label="物理网卡">
        <n-select
          v-model:value="form.netAdapterName"
          :options="adapters.map((item) => ({ label: `${item.name}（${item.description}）`, value: item.name }))"
          placeholder="选择用于桥接的物理网卡"
          filterable
        />
      </n-form-item>
      <n-form-item v-if="form.switchType === 'External'" label="主机共享">
        <n-switch v-model:value="form.allowManagementOS" />
        <span class="form-hint" style="margin-left: 10px">
          允许主机通过该交换机继续联网
        </span>
      </n-form-item>
      <n-alert v-if="form.switchType === 'Internal'" type="info" :show-icon="true">
        Hyper-V 内部交换机本身不提供 DHCP，不会自动分配 IP。
        创建后请到下方“内部网络 NAT”为它开启内置 DHCP；
        也可以直接使用系统自带的 Default Switch（自带 NAT + DHCP）。
      </n-alert>
      <n-alert v-if="form.switchType === 'External'" type="warning" :show-icon="true">
        创建外部交换机时，Windows 会重新配置物理网卡，可能导致主机网络短暂中断。
      </n-alert>
    </n-form>
    <template #footer>
      <n-space justify="end">
        <n-button size="small" @click="showCreate = false">取消</n-button>
        <n-button size="small" type="primary" :loading="creating" @click="createSwitch">
          创建
        </n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<style scoped>
.table-panel {
  padding: 6px 8px;
}

.tag-wrapper {
  display: inline-flex;
}

.custom-tag {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border-radius: 6px;
  font-size: 11px;
  background: var(--net-neutral-bg);
  color: var(--net-neutral-fg);
}

.custom-tag[data-type="External"] {
  background: var(--net-blue-bg);
  color: var(--net-blue-fg);
}

.custom-tag[data-type="Internal"] {
  background: var(--net-cyan-bg);
  color: var(--net-cyan-fg);
}

.custom-tag[data-type="Private"] {
  background: var(--net-purple-bg);
  color: var(--net-purple-fg);
}

.nat-panel {
  margin-top: 16px;
}

.nat-tip {
  margin: 4px 0 12px;
  line-height: 1.7;
}

.nat-card {
  border: 1px solid var(--border-soft);
  border-radius: 9px;
  padding: 14px 16px;
  margin-top: 10px;
  background: var(--panel);
}

.nat-card-head {
  display: flex;
  align-items: center;
  gap: 10px;
  /* 窄屏时名称和三个操作按钮会挤在一行，名称被压到不可读。 */
  flex-wrap: wrap;
}

.nat-card-title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  min-width: 0;
}

.nat-card-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.nat-mappings {
  margin-top: 12px;
}

.nat-mappings-title {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-3);
  margin-bottom: 6px;
}

.nat-mapping-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.nat-mapping-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 9px;
  border-radius: 6px;
  background: var(--surface-sunken);
  border: 1px solid var(--border-soft);
  font-size: 11.5px;
}

.mapping-arrow {
  color: var(--primary);
}

.nat-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 18px;
  margin-top: 8px;
  font-size: 11.5px;
  color: var(--text-3);
}

.dhcp-row {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-sunken);
}

.dhcp-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #7e879c;
  flex: none;
}

.dhcp-dot.on {
  background: #49c78b;
}

.dhcp-text {
  flex: 1;
  min-width: 0;
  font-size: 11.5px;
  color: var(--text-2);
}

.dhcp-on {
  color: #49c78b;
}

.dhcp-off {
  color: var(--warning, #e0a95e);
}

</style>

@media (max-width: 720px) {
  .nat-card-actions {
    width: 100%;
    margin-top: 6px;
  }
}
