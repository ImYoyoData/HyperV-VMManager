<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { useMessage } from "naive-ui";
import {
  AddCircleOutline,
  CubeOutline,
  RefreshOutline,
  TrashOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage } from "../api";
import type { DeployResult, VMTemplate, VM } from "../api";
import { useAppStore } from "../stores/app";
import { useVMStore } from "../stores/vms";
import { useTaskStore } from "../stores/tasks";

const message = useMessage();
const app = useAppStore();
const vmStore = useVMStore();
const taskStore = useTaskStore();

const templates = ref<VMTemplate[]>([]);
const loading = ref(false);
const loadError = ref("");

async function load() {
  loading.value = true;
  loadError.value = "";
  try {
    templates.value = (await HyperVService.ListTemplates()) ?? [];
  } catch (err) {
    loadError.value = errorMessage(err);
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  await load();
  if (vmStore.items.length === 0) void vmStore.fetch({ silent: true });
});

// ---------- 新建 / 编辑模板 ----------
const showEditor = ref(false);
const editing = ref<VMTemplate | null>(null);
const saving = ref(false);
const form = reactive({
  name: "",
  description: "",
  kind: "create" as string,
  // 新建类
  generation: 2,
  directory: "",
  startupMB: 4096,
  cpuCount: 4,
  diskSizeGB: 80,
  isoPath: "",
  // 克隆类
  sourceName: "",
  diskMode: "differencing" as "differencing" | "copy",
});
const formError = ref("");

const installableVMs = computed(() =>
  vmStore.items.map((vm: VM) => ({ label: `${vm.name}（${stateLabel(vm.state)}）`, value: vm.name }))
);

function stateLabel(state: string): string {
  switch (state) {
    case "Running":
      return "运行中";
    case "Off":
      return "已关机";
    case "Saved":
      return "已保存";
    case "Paused":
      return "已暂停";
    default:
      return state;
  }
}

async function ensureSettings() {
  // 首次进入或刷新后 settings 可能还是 null，先补齐再预填默认目录。
  if (!app.settings) await app.init();
}

function openCreate() {
  void ensureSettings().then(() => {
    if (!form.directory) form.directory = app.settings?.storageRoot ?? "";
  });
  editing.value = null;
  form.name = "";
  form.description = "";
  form.kind = "create";
  form.generation = 2;
  // 用设置里的默认存储目录预填：placeholder 不算值，留空会直接校验失败。
  form.directory = app.settings?.storageRoot ?? "";
  form.startupMB = 4096;
  form.cpuCount = 4;
  form.diskSizeGB = 80;
  form.isoPath = "";
  form.sourceName = "";
  form.diskMode = "differencing";
  formError.value = "";
  showEditor.value = true;
}

function openEdit(item: VMTemplate) {
  editing.value = item;
  form.name = item.name;
  form.description = item.description ?? "";
  form.kind = item.kind === "clone" ? "clone" : "create";
  if (item.kind === "create" && item.create) {
    form.generation = item.create.generation;
    form.directory = item.create.directory;
    form.startupMB = Number(item.create.memory?.startupMB ?? 4096);
    form.cpuCount = item.create.cpuCount;
    form.diskSizeGB = item.create.diskSizeGB;
    form.isoPath = item.create.isoPath ?? "";
  }
  if (item.kind === "clone" && item.clone) {
    form.sourceName = item.clone.sourceName;
    form.diskMode = item.clone.diskMode === "copy" ? "copy" : "differencing";
  }
  formError.value = "";
  showEditor.value = true;
}

function validateForm(): string {
  if (!form.name.trim()) return "请填写模板名称";
  if (form.kind === "create") {
    if (!form.directory.trim()) {
      return "请填写默认存储目录。可以在「设置 → 默认虚拟机配置」里配置默认值，避免每次手工填写";
    }
    if (form.startupMB < 256) return "启动内存不能小于 256 MB";
    if (form.cpuCount < 1 || form.cpuCount > 128) return "CPU 核数必须在 1 到 128 之间";
    if (form.diskSizeGB < 1) return "硬盘大小至少 1 GB";
  } else {
    if (!form.sourceName) return "请选择基准虚拟机";
  }
  return "";
}

async function save() {
  const err = validateForm();
  if (err) {
    formError.value = err;
    return;
  }
  saving.value = true;
  formError.value = "";
  try {
    const item: VMTemplate = {
      id: editing.value?.id ?? "",
      name: form.name.trim(),
      description: form.description.trim() || undefined,
      kind: form.kind,
      createdAt: editing.value?.createdAt ?? "",
      updatedAt: editing.value?.updatedAt ?? "",
      create:
        form.kind === "create"
          ? {
              name: "",
              generation: form.generation,
              directory: form.directory.trim(),
              memory: {
                startupMB: form.startupMB,
                dynamic: false,
                minimumMB: Math.min(1024, form.startupMB),
                maximumMB: Math.max(form.startupMB, form.startupMB * 2),
              },
              cpuCount: form.cpuCount,
              switchName: "",
              bandwidthMbps: 0,
              diskMode: "new",
              diskType: "dynamic",
              imagePath: "",
              diskSizeGB: form.diskSizeGB,
              isoPath: form.isoPath.trim(),
              disableCheckpoints: false,
              nestedVirtualization: false,
            }
          : null,
      clone:
        form.kind === "clone"
          ? {
              sourceName: form.sourceName,
              newName: "",
              targetDirectory: "",
              stopSourceIfRunning: false,
              diskMode: form.diskMode,
              memory: { startupMB: 0, dynamic: false, minimumMB: 0, maximumMB: 0 },
              cpuCount: 0,
              switchName: "",
              bandwidthMbps: 0,
              nestedVirtualization: false,
            }
          : null,
    };
    const saved = await HyperVService.SaveTemplate(item);
    message.success(editing.value ? "模板已更新" : "模板已创建");
    showEditor.value = false;
    // 直接用返回值更新本地列表，避免再发一次请求；列表为空时退回完整加载。
    if (saved) {
      const index = templates.value.findIndex((t) => t.id === saved.id);
      if (index >= 0) {
        templates.value[index] = saved;
      } else {
        templates.value = [...templates.value, saved];
      }
    } else {
      await load();
    }
  } catch (err) {
    formError.value = errorMessage(err);
  } finally {
    saving.value = false;
  }
}

// ---------- 删除 ----------
const deletingId = ref("");

async function remove(item: VMTemplate) {
  deletingId.value = item.id;
  try {
    await HyperVService.RemoveTemplate(item.id);
    message.success(`模板「${item.name}」已删除`);
    await load();
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    deletingId.value = "";
  }
}

// ---------- 批量部署 ----------
const showDeploy = ref(false);
const deploying = ref(false);
const deployTarget = ref<VMTemplate | null>(null);
const deployForm = reactive({
  count: 3,
  namePrefix: "",
  directory: "",
  startAfterCreate: false,
  memoryStartupMB: 0,
  cpuCount: 0,
});
const deployError = ref("");
const deployResult = ref<DeployResult | null>(null);

function openDeploy(item: VMTemplate) {
  deployTarget.value = item;
  deployForm.count = 3;
  deployForm.namePrefix = item.name.replace(/[^\w\u4e00-\u9fa5-]/g, "").slice(0, 20) || "vm";
  deployForm.directory = item.create?.directory ?? "";
  deployForm.startAfterCreate = false;
  deployForm.memoryStartupMB = 0;
  deployForm.cpuCount = 0;
  deployError.value = "";
  deployResult.value = null;
  showDeploy.value = true;
}

/** 根据模板类型给出"留空会怎样"的说明，避免用户误解。 */
function inheritHint(field: string): string {
  if (deployTarget.value?.kind === "clone") {
    return `留空则沿用基准机的${field}`;
  }
  return `留空则沿用模板的${field}`;
}

/** 预览将要创建的名称，让用户在提交前确认命名规则。 */
const previewNames = computed(() => {
  const prefix = deployForm.namePrefix.trim() || "vm";
  const count = Math.min(deployForm.count, 3);
  const names: string[] = [];
  for (let i = 1; i <= count; i++) {
    names.push(`${prefix}-${String(i).padStart(3, "0")}`);
  }
  if (deployForm.count > 3) names.push(`… 共 ${deployForm.count} 台`);
  return names;
});

async function deploy() {
  const item = deployTarget.value;
  if (!item) return;
  if (!deployForm.namePrefix.trim()) {
    deployError.value = "请填写名称前缀";
    return;
  }
  if (deployForm.count < 1 || deployForm.count > 50) {
    deployError.value = "数量必须在 1 到 50 之间";
    return;
  }
  deploying.value = true;
  deployError.value = "";
  try {
    const result = await HyperVService.DeployTemplate({
      templateId: item.id,
      count: deployForm.count,
      namePrefix: deployForm.namePrefix.trim(),
      directory: deployForm.directory.trim() || undefined,
      startAfterCreate: deployForm.startAfterCreate,
      memoryStartupMB: deployForm.memoryStartupMB || undefined,
      cpuCount: deployForm.cpuCount || undefined,
    });
    if (!result) {
      deployError.value = "服务端没有返回部署结果";
      return;
    }
    deployResult.value = result;
    void taskStore.fetch();
    const tasks = result.tasks ?? [];
    const errors = result.errors ?? [];
    if (errors.length === 0) {
      message.success(`已提交 ${tasks.length} 个创建任务，正在并行执行`);
    } else {
      message.warning(`成功 ${tasks.length} 台，失败 ${errors.length} 台，请查看下方明细`);
    }
  } catch (err) {
    deployError.value = errorMessage(err);
  } finally {
    deploying.value = false;
  }
}

function formatTemplateKind(kind: string): string {
  return kind === "clone" ? "差异磁盘克隆" : "空硬盘新建";
}

function templateSummary(item: VMTemplate): string {
  if (item.kind === "clone" && item.clone) {
    return `基准机 ${item.clone.sourceName} · ${item.clone.diskMode === "copy" ? "完整复制" : "差异磁盘"}`;
  }
  if (item.create) {
    return `${item.create.generation} 代 · ${item.create.memory?.startupMB ?? 0} MB · ${
      item.create.cpuCount
    } 核 · ${item.create.diskSizeGB} GB`;
  }
  return "—";
}
</script>

<template>
  <PageHeader
    title="虚拟机模板"
    subtitle="把一套建机参数存成模板，之后可以一次创建多台，不用重复填表"
  >
    <n-button size="small" :loading="loading" @click="load">
      <template #icon><n-icon :component="RefreshOutline" /></template>
      刷新
    </n-button>
    <n-button size="small" type="primary" @click="openCreate">
      <template #icon><n-icon :component="AddCircleOutline" /></template>
      新建模板
    </n-button>
  </PageHeader>

  <n-alert v-if="loadError" type="error" class="inline-error" title="读取模板失败">
    {{ loadError }}
  </n-alert>

  <div v-if="!loading && templates.length === 0 && !loadError" class="panel">
    <div class="empty-state">
      <div class="empty-state-icon"><n-icon :component="CubeOutline" /></div>
      <div class="empty-state-title">还没有模板</div>
      <div class="empty-state-desc">
        模板保存一套建机参数（代数、内存、CPU、磁盘，或从基准机差异克隆）。
        之后填写数量就能一次创建多台，适合批量开机器或做实验环境。
      </div>
      <div class="empty-state-actions">
        <n-button size="small" type="primary" @click="openCreate">新建第一个模板</n-button>
      </div>
    </div>
  </div>

  <div v-else class="template-grid">
    <div v-for="item in templates" :key="item.id" class="template-card">
      <div class="template-head">
        <div class="template-icon"><n-icon :component="CubeOutline" /></div>
        <div class="template-title-block">
          <div class="template-name">{{ item.name }}</div>
          <div class="template-kind">{{ formatTemplateKind(item.kind) }}</div>
        </div>
      </div>
      <div v-if="item.description" class="template-desc">{{ item.description }}</div>
      <div class="template-summary">{{ templateSummary(item) }}</div>
      <div class="template-actions">
        <n-button size="small" type="primary" @click="openDeploy(item)">批量创建</n-button>
        <n-button size="small" @click="openEdit(item)">编辑</n-button>
        <n-popconfirm @positive-click="remove(item)">
          <template #trigger>
            <n-button size="small" type="error" ghost :loading="deletingId === item.id">
              <template #icon><n-icon :component="TrashOutline" /></template>
              删除
            </n-button>
          </template>
          删除模板不会影响已创建的虚拟机。确定删除「{{ item.name }}」吗？
        </n-popconfirm>
      </div>
    </div>
  </div>

  <!-- 新建 / 编辑 -->
  <n-modal
    v-model:show="showEditor"
    preset="card"
    :title="editing ? '编辑模板' : '新建模板'"
    style="width: 620px; max-width: calc(100vw - 24px)"
    :mask-closable="!saving"
  >
    <n-form label-placement="top" size="small">
      <div class="form-grid">
        <n-form-item label="模板名称">
          <n-input v-model:value="form.name" placeholder="例如：Windows 11 开发机" />
        </n-form-item>
        <n-form-item label="创建方式">
          <n-select
            v-model:value="form.kind"
            :options="[
              { label: '空硬盘新建', value: 'create' },
              { label: '从基准机克隆', value: 'clone' },
            ]"
          />
        </n-form-item>
      </div>
      <n-form-item label="说明（可选）">
        <n-input v-model:value="form.description" placeholder="这个模板适合什么场景" />
      </n-form-item>

      <template v-if="form.kind === 'create'">
        <div class="form-grid">
          <n-form-item label="虚拟化代数">
            <n-select
              v-model:value="form.generation"
              :options="[
                { label: '第 1 代（BIOS，兼容性最好）', value: 1 },
                { label: '第 2 代（UEFI，支持安全启动）', value: 2 },
              ]"
            />
          </n-form-item>
          <n-form-item label="默认存储目录">
            <n-input v-model:value="form.directory" placeholder="D:\\VMs" />
          </n-form-item>
          <n-form-item label="启动内存（MB）">
            <n-input-number v-model:value="form.startupMB" :min="256" :step="512" style="width: 100%" />
          </n-form-item>
          <n-form-item label="CPU 核数">
            <n-input-number v-model:value="form.cpuCount" :min="1" :max="128" style="width: 100%" />
          </n-form-item>
          <n-form-item label="空硬盘大小（GB）">
            <n-input-number v-model:value="form.diskSizeGB" :min="1" :max="65536" style="width: 100%" />
          </n-form-item>
          <n-form-item label="安装 ISO（可选）">
            <n-input v-model:value="form.isoPath" placeholder="留空则不挂载" />
          </n-form-item>
        </div>
      </template>

      <template v-else>
        <div class="form-grid">
          <n-form-item label="基准虚拟机">
            <n-select
              v-model:value="form.sourceName"
              filterable
              :options="installableVMs"
              placeholder="选择作为模板源的虚拟机"
            />
          </n-form-item>
          <n-form-item label="克隆方式">
            <n-select
              v-model:value="form.diskMode"
              :options="[
                { label: '差异磁盘（快、省空间，依赖源盘）', value: 'differencing' },
                { label: '完整复制（独立磁盘，慢）', value: 'copy' },
              ]"
            />
          </n-form-item>
        </div>
        <div class="form-hint">
          差异磁盘克隆依赖基准虚拟机的磁盘文件，删除基准机后新机器会启动失败。
          建议把基准机保留但保持关机。
        </div>
      </template>

      <n-alert v-if="formError" type="error" :show-icon="true" style="margin-top: 12px">
        {{ formError }}
      </n-alert>
    </n-form>

    <template #footer>
      <n-space justify="end">
        <n-button size="small" :disabled="saving" @click="showEditor = false">取消</n-button>
        <n-button size="small" type="primary" :loading="saving" @click="save">
          {{ editing ? "保存修改" : "创建模板" }}
        </n-button>
      </n-space>
    </template>
  </n-modal>

  <!-- 批量部署 -->
  <n-modal
    v-model:show="showDeploy"
    preset="card"
    :title="deployTarget ? `从「${deployTarget.name}」批量创建` : '批量创建'"
    style="width: 620px; max-width: calc(100vw - 24px)"
    :mask-closable="!deploying"
  >
    <n-form label-placement="top" size="small">
      <div class="form-grid">
        <n-form-item label="创建数量">
          <n-input-number v-model:value="deployForm.count" :min="1" :max="50" style="width: 100%" />
        </n-form-item>
        <n-form-item label="名称前缀">
          <n-input v-model:value="deployForm.namePrefix" placeholder="例如 web" />
        </n-form-item>
        <n-form-item label="存储目录（可选）">
          <n-input v-model:value="deployForm.directory" placeholder="留空则用模板默认目录" />
        </n-form-item>
        <n-form-item label="覆盖启动内存（MB，可选）">
          <n-input-number
            v-model:value="deployForm.memoryStartupMB"
            :min="0"
            :step="512"
            :placeholder="inheritHint('内存')"
            style="width: 100%"
          />
        </n-form-item>
        <n-form-item label="覆盖 CPU 核数（可选）">
          <n-input-number
            v-model:value="deployForm.cpuCount"
            :min="0"
            :max="128"
            :placeholder="inheritHint('CPU')"
            style="width: 100%"
          />
        </n-form-item>
      </div>
    </n-form>

    <div class="preview-block">
      <div class="preview-label">将创建的名称</div>
      <div class="preview-names">
        <span v-for="name in previewNames" :key="name" class="preview-name">{{ name }}</span>
      </div>
    </div>

    <n-alert v-if="deployError" type="error" :show-icon="true" style="margin-top: 12px">
      {{ deployError }}
    </n-alert>

    <div v-if="deployResult" class="deploy-result">
      <div class="deploy-result-head">
        成功 {{ (deployResult.tasks ?? []).length }} 台，失败 {{ (deployResult.errors ?? []).length }} 台
      </div>
      <div v-if="(deployResult.errors ?? []).length > 0" class="deploy-error-list">
        <div v-for="err in deployResult.errors ?? []" :key="err.name" class="deploy-error-row">
          <span class="mono-text">{{ err.name }}</span>
          <span class="cell-muted">{{ err.reason }}</span>
        </div>
      </div>
      <n-button size="small" @click="$router.push('/tasks')">查看任务队列</n-button>
    </div>

    <template #footer>
      <n-space justify="end">
        <n-button size="small" :disabled="deploying" @click="showDeploy = false">关闭</n-button>
        <n-button
          size="small"
          type="primary"
          :loading="deploying"
          :disabled="deployResult !== null"
          @click="deploy"
        >
          创建 {{ deployForm.count }} 台
        </n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<style scoped>
.template-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 12px;
}

.template-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 16px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-lg);
  background: var(--panel);
  box-shadow: var(--shadow-soft);
}

.template-head {
  display: flex;
  align-items: center;
  gap: 10px;
}

.template-icon {
  width: 36px;
  height: 36px;
  flex: 0 0 36px;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  background: var(--icon-bg);
  color: var(--icon-fg);
  font-size: 18px;
}

.template-title-block {
  min-width: 0;
}

.template-name {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-strong);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.template-kind {
  font-size: 11px;
  color: var(--muted);
  margin-top: 1px;
}

.template-desc {
  font-size: 12px;
  color: var(--text-3);
  line-height: 1.6;
}

.template-summary {
  font-size: 11.5px;
  color: var(--muted);
  padding: 6px 9px;
  border-radius: 6px;
  background: var(--surface-sunken);
}

.template-actions {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
  margin-top: auto;
}

.preview-block {
  margin-top: 4px;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--surface-sunken);
  border: 1px solid var(--border-soft);
}

.preview-label {
  font-size: 11px;
  font-weight: 600;
  color: var(--text-3);
  margin-bottom: 6px;
}

.preview-names {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.preview-name {
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11.5px;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--chip-blue-bg);
  color: var(--chip-blue-fg);
}

.deploy-result {
  margin-top: 14px;
  padding: 12px;
  border-radius: 8px;
  background: var(--surface-sunken);
  border: 1px solid var(--border-soft);
}

.deploy-result-head {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-2);
  margin-bottom: 8px;
}

.deploy-error-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-bottom: 10px;
}

.deploy-error-row {
  display: flex;
  gap: 8px;
  font-size: 11.5px;
}

@media (max-width: 720px) {
  .template-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
