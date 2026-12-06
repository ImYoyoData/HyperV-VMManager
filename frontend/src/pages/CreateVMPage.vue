<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { useMessage } from "naive-ui";
import { FolderOutline, AddCircleOutline } from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import HelpTip from "../components/HelpTip.vue";
import ServerPathPicker from "../components/ServerPathPicker.vue";
import { HyperVService, errorMessage, isBrowserMode } from "../api";
import type { CreateRequest, HostCapacity, VirtualSwitch } from "../api";
import { useAppStore } from "../stores/app";
import { useTaskStore } from "../stores/tasks";
import { formatMB, switchTypeLabel } from "../utils/format";
import { supportsNestedVirtualization } from "../utils/capabilities";

const router = useRouter();
const message = useMessage();
const app = useAppStore();
const taskStore = useTaskStore();

const step = ref(0);
const submitting = ref(false);
const switches = ref<VirtualSwitch[]>([]);
const defaultsApplied = ref(false);
const targetCapacity = ref<HostCapacity | null>(null);
const capacityLoading = ref(false);
// 容量读取失败时记录原因，让界面区分"未知"和"真的没有资源"。
const capacityError = ref("");
const nestedSupported = computed(() =>
  supportsNestedVirtualization(app.capabilities, app.hostInfo)
);

// 网页端没有操作系统文件对话框，用内置的目录浏览弹窗选择宿主机路径。
const showPicker = ref(false);
const pickerMode = ref<"directory" | "file">("directory");
const pickerTitle = ref("选择目录");
const pickerInitial = ref("");
const pickerExtensions = ref<string[]>([]);
const pickerTarget = ref<"directory" | "diskDirectory" | "imagePath" | "isoPath">("directory");

function openServerPicker(
  target: "directory" | "diskDirectory" | "imagePath" | "isoPath"
) {
  pickerTarget.value = target;
  pickerMode.value = target === "directory" || target === "diskDirectory" ? "directory" : "file";
  pickerExtensions.value =
    target === "isoPath" ? [".iso"] : target === "imagePath" ? [".vhdx", ".vhd"] : [];
  pickerTitle.value =
    target === "directory"
      ? "选择虚拟机存储根目录"
      : target === "diskDirectory"
        ? "选择虚拟硬盘存放目录"
        : target === "imagePath"
          ? "选择系统镜像"
          : "选择安装 ISO";
  pickerInitial.value =
    (target === "directory" ? form.directory : target === "diskDirectory" ? form.diskDirectory : target === "imagePath" ? form.imagePath : form.isoPath) ||
    form.diskDirectory ||
    form.directory ||
    app.settings?.storageRoot ||
    "C:\\";
  showPicker.value = true;
}

function onPickerSelect(value: string) {
  switch (pickerTarget.value) {
    case "directory":
      form.directory = value;
      break;
    case "diskDirectory":
      form.diskDirectory = value;
      break;
    case "imagePath":
      form.imagePath = value;
      break;
    case "isoPath":
      form.isoPath = value;
      break;
  }
}

const form = reactive({
  name: "",
  generation: 2,
  directory: "",

  diskMode: "new" as "new" | "differencing" | "copy",
  diskType: "dynamic" as "dynamic" | "fixed",
  diskDirectory: "",
  imagePath: "",
  diskSizeGB: 60,
  isoPath: "",

  startupMB: 4096,
  dynamic: false,
  minimumMB: 1024,
  maximumMB: 8192,
  cpuCount: 4,

  switchName: "",
  bandwidthMbps: 100,
  disableCheckpoints: true,
  nestedVirtualization: false,
});

function applyDefaults() {
  const settings = app.settings;
  if (!settings || defaultsApplied.value) return;
  defaultsApplied.value = true;
  form.generation = settings.defaultGeneration || 2;
  form.directory = settings.storageRoot || "";
  form.startupMB = settings.defaultMemoryStartupMB || 4096;
  form.dynamic = settings.defaultDynamicMemory;
  form.minimumMB = settings.defaultMemoryMinimumMB || 1024;
  form.maximumMB = settings.defaultMemoryMaximumMB || 8192;
  form.cpuCount = settings.defaultCPUCount || 4;
  form.bandwidthMbps = settings.defaultBandwidthMbps || 100;
  if (!form.name) {
    form.name = `NewVM-${new Date().toISOString().slice(5, 10).replace("-", "")}`;
  }
}

watch(
  () => app.settings,
  () => applyDefaults(),
  { immediate: true }
);

const switchOptions = computed(() => [
  { label: "不连接", value: "" },
  ...switches.value.map((item) => ({
    label: `${item.name}（${switchTypeLabel(item.switchType)}）`,
    value: item.name,
  })),
]);

const diskModeLabel = computed(() => {
  switch (form.diskMode) {
    case "differencing":
      return "差异磁盘";
    case "copy":
      return "完整复制";
    default:
      return "新建空硬盘";
  }
});

const finalDirectory = computed(() => {
  if (!form.directory) return "—";
  return `${form.directory.replace(/[\\/]+$/, "")}\\${form.name || "虚拟机名称"}`;
});

const driveOptions = computed(() =>
  (targetCapacity.value?.disks ?? []).map((disk) => ({
    label: `${disk.drive} 可用 ${formatGB(disk.freeBytes)} / 共 ${formatGB(disk.totalBytes)}`,
    value: disk.drive,
  }))
);

const selectedDrive = computed(() => {
  const match = /^[A-Za-z]:/.exec(form.directory);
  return match ? match[0].toUpperCase() : "";
});

const targetDisk = computed(() => {
  const drive = selectedDrive.value;
  return targetCapacity.value?.disks?.find((disk) => disk.drive.toUpperCase() === drive) ?? null;
});

const diskDirectoryDisk = computed(() => {
  const match = /^[A-Za-z]:/.exec(form.diskDirectory);
  if (!match) return null;
  return targetCapacity.value?.disks?.find((disk) => disk.drive.toUpperCase() === match[0].toUpperCase()) ?? null;
});

const diskTarget = computed(() => diskDirectoryDisk.value ?? targetDisk.value);

const diskSpaceWarning = computed(() => {
  if (form.diskMode !== "new" || form.diskType !== "fixed") return "";
  const disk = diskDirectoryDisk.value ?? targetDisk.value;
  if (!disk) return "";
  const need = Number(form.diskSizeGB) * 1024 * 1024 * 1024;
  if (need > disk.freeBytes) {
    return `目标磁盘 ${disk.drive} 可用 ${formatGB(disk.freeBytes)}，小于固定硬盘 ${form.diskSizeGB} GB，任务会失败。`;
  }
  return "";
});

const cpuAvailable = computed(() => Math.max(0, targetCapacity.value?.availableCPU ?? 0));
const memoryAvailableMB = computed(() => Math.max(0, targetCapacity.value?.availableMemoryMB ?? 0));
const memoryRequestedMB = computed(() =>
  form.dynamic ? Number(form.maximumMB) : Number(form.startupMB)
);

const suggestedCPU = computed(() => {
  if (cpuAvailable.value <= 0) return 2;
  return Math.max(1, Math.min(8, Math.floor(cpuAvailable.value / 2)));
});

const suggestedMemoryMB = computed(() => {
  if (memoryAvailableMB.value <= 0) return 4096;
  return Math.max(2048, Math.min(8192, Math.floor(memoryAvailableMB.value / 2 / 1024) * 1024));
});

const suggestedDiskGB = computed(() => {
  const free = diskTarget.value?.freeBytes ?? 0;
  if (free <= 0) return 60;
  return Math.max(20, Math.min(100, Math.floor((free / 1024 ** 3) * 0.2)));
});

function resourceLevel(requested: number, available: number): "ok" | "warn" | "bad" {
  if (available <= 0) return "bad";
  if (requested > available) return "bad";
  if (requested > available * 0.8) return "warn";
  return "ok";
}

const cpuLevel = computed(() => resourceLevel(Number(form.cpuCount), cpuAvailable.value));
const memoryLevel = computed(() => resourceLevel(memoryRequestedMB.value, memoryAvailableMB.value));
const diskLevel = computed(() => {
  if (form.diskMode !== "new") return "ok";
  return resourceLevel(Number(form.diskSizeGB), (diskTarget.value?.freeBytes ?? 0) / 1024 ** 3);
});

function formatGB(bytes: number): string {
  return `${(bytes / 1024 / 1024 / 1024).toFixed(1)} GB`;
}

function onDriveChange(drive: string) {
  const rest = form.directory.replace(/^[A-Za-z]:[\\/]?/, "");
  form.directory = `${drive}\\${rest || "VMs"}`;
}

async function loadCapacity() {
  capacityLoading.value = true;
  try {
    targetCapacity.value = await HyperVService.GetHostCapacity();
    capacityError.value = "";
  } catch (err) {
    // 读不到容量和"容量真的是 0"必须区分开：前者应显示"未知"，
    // 否则界面会把 CPU/内存显示成"可用 0"并标红，让用户以为
    // 宿主机已经没有资源了。
    targetCapacity.value = null;
    capacityError.value = errorMessage(err);
  } finally {
    capacityLoading.value = false;
  }
}

async function browseDiskDirectory() {
  if (isBrowserMode) {
    openServerPicker("diskDirectory");
    return;
  }
  try {
    const dir = await HyperVService.PickDirectoryIn(
      "选择虚拟硬盘存放目录",
      form.diskDirectory || form.directory || app.settings?.storageRoot || ""
    );
    if (dir) form.diskDirectory = dir;
  } catch (err) {
    message.error(errorMessage(err));
  }
}

function validateStep(index: number): string {
  if (index === 0) {
    const name = form.name.trim();
    if (!name) return "请输入虚拟机名称";
    if (name.length > 100) return "虚拟机名称不能超过 100 个字符";
    if (/[\\/:*?"<>|]/.test(name)) return `名称不能包含 \\ / : * ? " < > | 这些字符`;
    if (!form.directory.trim()) return "请选择虚拟机存储目录";
    if (form.generation !== 1 && form.generation !== 2) return "请选择虚拟机代数";
  }
  if (index === 1) {
    if (form.diskMode === "new") {
      if (!form.diskSizeGB || form.diskSizeGB < 1) return "硬盘大小至少 1 GB";
    } else if (!form.imagePath.trim()) {
      return form.diskMode === "differencing"
        ? "请选择差异磁盘的父盘镜像"
        : "请选择要复制的系统镜像";
    }
  }
  if (index === 2) {
    if (!form.startupMB || form.startupMB < 256) return "启动内存不能小于 256 MB";
    if (form.dynamic) {
      if (!form.minimumMB || form.minimumMB < 256) return "动态内存最小值不能小于 256 MB";
      if (!form.maximumMB || form.maximumMB < 256) return "动态内存最大值不能小于 256 MB";
      if (form.minimumMB > form.startupMB) return "动态内存最小值不能大于启动内存";
      if (form.startupMB > form.maximumMB) return "启动内存不能大于动态内存最大值";
    }
    if (!form.cpuCount || form.cpuCount < 1 || form.cpuCount > 128) return "CPU 核数必须在 1 到 128 之间";
  }
  if (index === 3) {
    if (form.bandwidthMbps < 0) return "带宽不能为负数";
  }
  return "";
}

function next() {
  const error = validateStep(step.value);
  if (error) {
    message.warning(error);
    return;
  }
  if (step.value < 3) step.value += 1;
}

function previous() {
  if (step.value > 0) step.value -= 1;
}

async function browseDirectory() {
  if (isBrowserMode) {
    openServerPicker("directory");
    return;
  }
  try {
    const dir = await HyperVService.PickDirectoryIn(
      "选择虚拟机存储目录",
      form.directory || app.settings?.storageRoot || ""
    );
    if (dir) form.directory = dir;
  } catch (err) {
    message.error(errorMessage(err));
  }
}

async function browseImage() {
  if (isBrowserMode) {
    openServerPicker("imagePath");
    return;
  }
  try {
    const file = await HyperVService.PickFileIn(
      "选择系统镜像",
      "虚拟硬盘",
      "*.vhdx;*.vhd",
      form.directory || app.settings?.storageRoot || ""
    );
    if (file) form.imagePath = file;
  } catch (err) {
    message.error(errorMessage(err));
  }
}

async function browseISO() {
  if (isBrowserMode) {
    openServerPicker("isoPath");
    return;
  }
  try {
    const file = await HyperVService.PickFileIn(
      "选择安装 ISO",
      "镜像文件",
      "*.iso",
      form.directory || app.settings?.storageRoot || ""
    );
    if (file) form.isoPath = file;
  } catch (err) {
    message.error(errorMessage(err));
  }
}

async function submit() {
  for (let index = 0; index <= 3; index += 1) {
    const error = validateStep(index);
    if (error) {
      step.value = index;
      message.warning(error);
      return;
    }
  }
  submitting.value = true;
  try {
    const request: CreateRequest = {
      name: form.name.trim(),
      generation: form.generation,
      directory: form.directory.trim(),
      memory: {
        startupMB: Number(form.startupMB),
        dynamic: form.dynamic,
        minimumMB: Number(form.minimumMB),
        maximumMB: Number(form.maximumMB),
      },
      cpuCount: Number(form.cpuCount),
      switchName: form.switchName,
      bandwidthMbps: Number(form.bandwidthMbps),
      diskMode: form.diskMode,
      diskType: form.diskType,
      diskDirectory: form.diskDirectory.trim(),
      imagePath: form.imagePath.trim(),
      diskSizeGB: Number(form.diskSizeGB),
      isoPath: form.isoPath.trim(),
      disableCheckpoints: form.disableCheckpoints,
      nestedVirtualization: nestedSupported.value ? form.nestedVirtualization : false,
    };
    const task = await HyperVService.SubmitCreate(request);
    message.success(`新建任务已提交到本机${task ? `（${task.id}）` : ""}`);
    void taskStore.fetch();
    void router.push("/tasks");
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    submitting.value = false;
  }
}

async function loadSwitches() {
  try {
    switches.value = (await HyperVService.ListSwitches()) ?? [];
  } catch {
    switches.value = [];
  }
}

onMounted(async () => {
  applyDefaults();
  await Promise.all([loadSwitches(), loadCapacity()]);
});
</script>

<template>
  <PageHeader title="新建虚拟机" subtitle="从镜像或空硬盘创建，硬件配置可在提交前调整">
    <n-button size="small" @click="router.push('/vms')">返回虚拟机列表</n-button>
  </PageHeader>

  <n-steps :current="step" size="small" style="margin-bottom: 18px">
    <n-step title="基本信息" description="名称、代数与位置" />
    <n-step title="磁盘与镜像" description="硬盘来源与安装介质" />
    <n-step title="硬件配置" description="内存与处理器" />
    <n-step title="网络与确认" description="交换机、带宽与检查点" />
  </n-steps>

  <div class="wizard-layout">
    <div class="panel step-panel">
      <template v-if="step === 0">
        <n-form label-placement="top" size="small">
          <div class="form-grid">
            <n-form-item label="虚拟机名称">
              <n-input v-model:value="form.name" placeholder="例如 Win11-Test" />
            </n-form-item>
            <n-form-item>
              <template #label>
                虚拟机代数
                <HelpTip>
                  <p><strong>第 2 代（UEFI）</strong>：使用 UEFI 启动、GPT 分区，支持 Secure Boot，适合 Windows 8/10/11 和现代 Linux。新系统优先选择。</p>
                  <p><strong>第 1 代（BIOS）</strong>：使用传统 BIOS 启动、MBR 分区，适合 Windows 7 等老系统，或需要从旧机器迁移。</p>
                  <p>代数创建后不能直接修改，选错需要重新创建虚拟机。</p>
                </HelpTip>
              </template>
              <n-radio-group v-model:value="form.generation">
                <n-radio-button :value="2">第 2 代（UEFI，推荐）</n-radio-button>
                <n-radio-button :value="1">第 1 代（BIOS）</n-radio-button>
              </n-radio-group>
            </n-form-item>
          </div>
          <n-form-item label="存储根目录">
            <div class="input-with-button">
              <n-input v-model:value="form.directory" placeholder="例如 D:\VMs" />
              <n-button size="small" @click="browseDirectory">
                <template #icon>
                  <n-icon :component="FolderOutline" />
                </template>
                浏览
              </n-button>
            </div>
          </n-form-item>
          <n-form-item>
            <template #label>
              目标磁盘
              <HelpTip>
                <p>选择虚拟机文件存放在哪个磁盘。列表显示这台电脑上的固定磁盘与可用空间。</p>
                <p>如果目标磁盘空间不足，可以换一个磁盘，或在下一步把虚拟硬盘单独放到其他磁盘。</p>
              </HelpTip>
            </template>
            <n-select
              :value="selectedDrive"
              :options="driveOptions"
              :loading="capacityLoading"
              placeholder="选择目标磁盘"
              @update:value="onDriveChange"
            />
          </n-form-item>
          <div v-if="targetDisk" class="form-hint" style="margin: -4px 0 10px">
            {{ targetDisk.drive }} 可用 {{ formatGB(targetDisk.freeBytes) }} / 共
            {{ formatGB(targetDisk.totalBytes) }}
          </div>
          <n-alert
            v-if="capacityError"
            type="warning"
            :bordered="false"
            style="margin-bottom: 10px"
          >
            无法读取宿主机资源容量（{{ capacityError }}）。下面的 CPU / 内存建议不可用，
            但不影响创建虚拟机。
          </n-alert>
          <div class="form-hint">
            虚拟机最终目录：<span class="mono-text">{{ finalDirectory }}</span>
          </div>
        </n-form>
      </template>

      <template v-else-if="step === 1">
        <n-form label-placement="top" size="small">
          <n-form-item>
            <template #label>
              磁盘方式
              <HelpTip>
                <p><strong>新建空硬盘</strong>：创建一块动态扩展的空白 VHDX，配合下方 ISO 全新安装系统。</p>
                <p><strong>差异磁盘</strong>：以现有镜像为父盘，只记录后续改动。占空间小、创建快，但父盘必须保持不变。</p>
                <p><strong>完整复制</strong>：生成独立副本，占用空间约等于镜像大小，适合需要独立修改的场景。</p>
              </HelpTip>
            </template>
            <n-radio-group v-model:value="form.diskMode">
              <n-radio-button value="new">新建空硬盘</n-radio-button>
              <n-radio-button value="differencing">差异磁盘（推荐）</n-radio-button>
              <n-radio-button value="copy">完整复制</n-radio-button>
            </n-radio-group>
          </n-form-item>

          <n-form-item label="虚拟硬盘目录（可选）">
            <div class="input-with-button">
              <n-input
                v-model:value="form.diskDirectory"
                placeholder="留空则与虚拟机目录相同，或单独放到其他磁盘"
              />
              <n-button size="small" @click="browseDiskDirectory">
                <template #icon>
                  <n-icon :component="FolderOutline" />
                </template>
                浏览
              </n-button>
            </div>
          </n-form-item>

          <n-form-item v-if="form.diskMode === 'new'" label="空硬盘大小（GB）">
            <n-input-number v-model:value="form.diskSizeGB" :min="1" :max="65536" style="width: 220px" />
          </n-form-item>
          <div v-if="diskTarget" class="resource-hint inline" :class="'res-' + diskLevel">
            <span>目标磁盘 {{ diskTarget.drive }}：可用 {{ formatGB(diskTarget.freeBytes) }} / 总 {{ formatGB(diskTarget.totalBytes) }}</span>
            <span v-if="form.diskMode === 'new'">本次 {{ form.diskSizeGB }} GB · 建议 {{ suggestedDiskGB }} GB</span>
            <n-button
              v-if="form.diskMode === 'new'"
              size="tiny"
              text
              type="primary"
              @click="form.diskSizeGB = suggestedDiskGB"
            >
              使用建议
            </n-button>
          </div>
          <!-- 固定大小硬盘必须一次性写满，空间不够会在任务执行到一半时失败，
               提前在这里挡住，避免用户等几分钟才看到失败。 -->
          <n-alert
            v-if="diskSpaceWarning"
            type="error"
            :bordered="false"
            style="margin-bottom: 12px"
          >
            {{ diskSpaceWarning }}
          </n-alert>

          <n-form-item
            v-if="form.diskMode !== 'new'"
            :label="form.diskMode === 'differencing' ? '父盘镜像（.vhdx / .vhd）' : '系统镜像（.vhdx / .vhd）'"
          >
            <div class="input-with-button">
              <n-input v-model:value="form.imagePath" placeholder="选择已有的虚拟硬盘文件" />
              <n-button size="small" @click="browseImage">
                <template #icon>
                  <n-icon :component="FolderOutline" />
                </template>
                浏览
              </n-button>
            </div>
          </n-form-item>

          <n-form-item>
            <template #label>
              安装 ISO（可选）
              <HelpTip>
                <p>选择系统安装镜像（.iso）。创建任务会自动挂载到虚拟光驱，并把光驱设为第一启动项。</p>
                <p>安装完成后可以回到虚拟机编辑面板卸载 ISO，或调整启动顺序从硬盘启动。</p>
              </HelpTip>
            </template>
            <div class="input-with-button">
              <n-input v-model:value="form.isoPath" placeholder="选择系统安装 ISO，留空则不挂载" />
              <n-button size="small" @click="browseISO">
                <template #icon>
                  <n-icon :component="AddCircleOutline" />
                </template>
                浏览
              </n-button>
            </div>
          </n-form-item>

          <n-alert type="info" :show-icon="true">
            <div class="hint-lines">
              <div>差异磁盘基于父盘建立，占用空间小、创建速度快，但父盘必须保持不变。</div>
              <div>完整复制会生成独立副本，占用空间等于镜像大小，适合需要独立修改的场景。</div>
              <div v-if="form.isoPath">创建后会自动挂载 ISO，并将光驱设为第一启动项。</div>
            </div>
          </n-alert>
        </n-form>
      </template>

      <template v-else-if="step === 2">
        <n-form label-placement="top" size="small">
          <div class="form-grid">
            <n-form-item>
              <template #label>
                启动内存（MB）
                <HelpTip>
                  <p>虚拟机启动时分配的内存。未开启动态内存时，虚拟机将固定使用这个值。</p>
                  <p>如果开启动态内存，启动内存应位于最小值和最大值之间，Hyper-V 会根据负载自动调整。</p>
                </HelpTip>
              </template>
              <n-input-number v-model:value="form.startupMB" :min="256" :step="512" style="width: 100%" />
            </n-form-item>
            <n-form-item label="CPU 核数">
              <n-input-number v-model:value="form.cpuCount" :min="1" :max="128" style="width: 100%" />
            </n-form-item>
            <n-form-item>
              <template #label>
                动态内存
                <HelpTip>
                  <p>关闭：固定使用启动内存，行为最可预测，适合游戏或对内存敏感的负载。</p>
                  <p>开启：在最小值与最大值之间按负载动态调整。来宾系统需要安装 Hyper-V 集成服务；Windows 通常自带。适合多台虚拟机共用主机内存。</p>
                </HelpTip>
              </template>
              <n-switch v-model:value="form.dynamic" />
            </n-form-item>
          </div>
          <div v-if="form.dynamic" class="form-grid">
            <n-form-item label="动态内存最小值（MB）">
              <n-input-number v-model:value="form.minimumMB" :min="256" :step="512" style="width: 100%" />
            </n-form-item>
            <n-form-item label="动态内存最大值（MB）">
              <n-input-number v-model:value="form.maximumMB" :min="256" :step="512" style="width: 100%" />
            </n-form-item>
          </div>
          <div class="resource-grid">
            <div class="resource-hint" :class="'res-' + memoryLevel">
              <div class="resource-label">内存</div>
              <div>
                可用 {{ formatMB(memoryAvailableMB) }} / 总
                {{ formatMB(targetCapacity?.totalMemoryMB ?? 0) }}
              </div>
              <div>当前 {{ formatMB(memoryRequestedMB) }} · 建议 {{ formatMB(suggestedMemoryMB) }}</div>
              <n-button
                size="tiny"
                text
                type="primary"
                @click="form.startupMB = suggestedMemoryMB; form.maximumMB = Math.max(form.maximumMB, suggestedMemoryMB)"
              >
                使用建议
              </n-button>
            </div>
            <div class="resource-hint" :class="'res-' + cpuLevel">
              <div class="resource-label">CPU</div>
              <div>可用 {{ cpuAvailable }} / 总 {{ targetCapacity?.logicalProcessors ?? 0 }} 核</div>
              <div>当前 {{ form.cpuCount }} 核 · 建议 {{ suggestedCPU }} 核</div>
              <n-button size="tiny" text type="primary" @click="form.cpuCount = suggestedCPU">
                使用建议
              </n-button>
            </div>
          </div>
          <n-form-item v-if="nestedSupported">
            <template #label>
              嵌套虚拟化
              <HelpTip>
                <p>允许在该虚拟机内继续运行 Hyper-V、WSL2、Windows Sandbox、Docker 等需要 CPU 虚拟化扩展的系统。</p>
                <p>需要宿主机 CPU 支持虚拟化；开启后会自动为虚拟网卡启用 MAC 地址欺骗，嵌套虚拟机才能正常联网。</p>
                <p>建议使用固定内存；如果开启后虚拟机无法启动，请关闭动态内存再试。</p>
              </HelpTip>
            </template>
            <n-switch v-model:value="form.nestedVirtualization" />
          </n-form-item>
          <div class="form-hint">
            当前配置：{{ formatMB(form.startupMB) }} 启动内存，{{ form.cpuCount }} 个虚拟处理器。
          </div>
        </n-form>
      </template>

      <template v-else>
        <n-form label-placement="top" size="small">
          <div class="form-grid">
            <n-form-item>
              <template #label>
                虚拟交换机
                <HelpTip>
                  <p><strong>外部（桥接）</strong>：连接物理网卡，虚拟机和主机都能访问局域网与互联网。</p>
                  <p><strong>内部</strong>：仅虚拟机与主机互通，适合在主机上做代理或隔离测试。</p>
                  <p><strong>专用</strong>：仅虚拟机之间互通，主机不参与。</p>
                  <p>创建时也可以留空，之后再在虚拟机编辑面板中连接。</p>
                </HelpTip>
              </template>
              <n-select v-model:value="form.switchName" :options="switchOptions" />
            </n-form-item>
            <n-form-item label="带宽上限（Mbps，0 = 不限）">
              <n-input-number v-model:value="form.bandwidthMbps" :min="0" :max="100000" style="width: 100%" />
            </n-form-item>
            <n-form-item>
              <template #label>
                禁用检查点
                <HelpTip>
                  <p>检查点用于保存虚拟机某一时刻的完整状态，之后可以回滚。</p>
                  <p>禁用检查点可以减少磁盘占用、避免快照链过长导致性能下降；需要时可以在编辑面板重新开启。</p>
                </HelpTip>
              </template>
              <n-switch v-model:value="form.disableCheckpoints" />
            </n-form-item>
          </div>
          <n-alert type="info" :show-icon="true">
            网络交换机可以为空，创建后再到编辑面板连接。检查点默认禁用，可在编辑中重新开启。
          </n-alert>
        </n-form>
      </template>

      <div class="steps-actions">
        <n-button size="small" :disabled="step === 0" @click="previous">上一步</n-button>
        <n-space>
          <n-button v-if="step < 3" size="small" type="primary" @click="next">下一步</n-button>
          <n-button v-else size="small" type="primary" :loading="submitting" @click="submit">
            提交新建任务
          </n-button>
        </n-space>
      </div>
    </div>

    <div class="summary-card">
      <div class="summary-title">配置摘要</div>
      <div class="summary-row">
        <span class="key">执行主机</span>
        <span class="value">{{ app.hostName }}</span>
      </div>
      <div class="summary-row">
        <span class="key">名称</span>
        <span class="value">{{ form.name || "—" }}</span>
      </div>
      <div class="summary-row">
        <span class="key">代数</span>
        <span class="value">第 {{ form.generation }} 代</span>
      </div>
      <div class="summary-row">
        <span class="key">目录</span>
        <span class="value mono-text">{{ finalDirectory }}</span>
      </div>
      <div class="summary-row">
        <span class="key">磁盘</span>
        <span class="value">
          {{ diskModeLabel }}
          <template v-if="form.diskMode === 'new'"> · {{ form.diskSizeGB }} GB</template>
        </span>
      </div>
      <div v-if="form.imagePath" class="summary-row">
        <span class="key">镜像</span>
        <span class="value mono-text">{{ form.imagePath }}</span>
      </div>
      <div v-if="form.isoPath" class="summary-row">
        <span class="key">安装 ISO</span>
        <span class="value mono-text">{{ form.isoPath }}</span>
      </div>
      <div class="summary-row">
        <span class="key">内存</span>
        <span class="value">
          {{ formatMB(form.startupMB) }}
          <template v-if="form.dynamic">
            （动态 {{ formatMB(form.minimumMB) }} - {{ formatMB(form.maximumMB) }}）
          </template>
        </span>
      </div>
      <div class="summary-row">
        <span class="key">CPU</span>
        <span class="value">{{ form.cpuCount }} 核</span>
      </div>
      <div class="summary-row">
        <span class="key">网络</span>
        <span class="value">{{ form.switchName || "不连接" }}</span>
      </div>
      <div class="summary-row">
        <span class="key">带宽</span>
        <span class="value">{{ form.bandwidthMbps > 0 ? `${form.bandwidthMbps} Mbps` : "不限" }}</span>
      </div>
      <div class="summary-row">
        <span class="key">检查点</span>
        <span class="value">{{ form.disableCheckpoints ? "禁用" : "启用" }}</span>
      </div>
      <div v-if="nestedSupported" class="summary-row">
        <span class="key">嵌套虚拟化</span>
        <span class="value">{{ form.nestedVirtualization ? "开启" : "关闭" }}</span>
      </div>

      <n-button
        type="primary"
        block
        size="small"
        style="margin-top: 14px"
        :loading="submitting"
        @click="submit"
      >
        提交新建任务
      </n-button>
      <div class="form-hint" style="text-align: center; margin-top: 8px">
        任务会进入队列，可在任务队列查看进度
      </div>
    </div>
  </div>

  <ServerPathPicker
    v-model:show="showPicker"
    :title="pickerTitle"
    :mode="pickerMode"
    :initial-path="pickerInitial"
    :extensions="pickerExtensions"
    @select="onPickerSelect"
  />
</template>

<style scoped>
.input-with-button {
  display: flex;
  gap: 8px;
  width: 100%;
}

.input-with-button :deep(.n-input) {
  flex: 1;
}

.hint-lines {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12px;
  line-height: 1.6;
}

.resource-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin: 4px 0 12px;
}

.resource-hint {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 9px 11px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
  font-size: 11.5px;
  line-height: 1.7;
}

.resource-hint.inline {
  flex-direction: row;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
  margin: -4px 0 10px;
}

.resource-label {
  font-weight: 600;
  color: var(--text-1);
}

.res-ok {
  border-color: var(--ok-border);
  background: var(--ok-surface);
}

.res-warn {
  border-color: var(--amber-border);
  background: var(--amber-surface);
}

.res-bad {
  border-color: var(--err-border);
  background: var(--err-surface);
}
</style>
