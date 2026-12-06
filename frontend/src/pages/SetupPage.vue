<script setup lang="ts">
import { computed, h, onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { useDialog, useMessage } from "naive-ui";
import {
  ArrowForwardOutline,
  CheckmarkCircleOutline,
  CloseCircleOutline,
  CopyOutline,
  HelpCircleOutline,
  RefreshOutline,
  ShieldCheckmarkOutline,
  WarningOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { HyperVService, errorMessage, isBrowserMode } from "../api";
import type { EnvironmentCheck } from "../api";
import { useSetupStore } from "../stores/setup";
import { formatMB } from "../utils/format";
import { copyText as clipboardCopy } from "../utils/clipboard";

const router = useRouter();
const message = useMessage();
const dialog = useDialog();
const setup = useSetupStore();

const showBiosHelp = ref(false);
const showUpgradeHelp = ref(false);
const showGpuHelp = ref(false);
const showMemoryHelp = ref(false);
const showDiskHelp = ref(false);

const visibleChecks = computed(() =>
  setup.checks.filter(
    (check) => check.id !== "gpu" || (status.value?.gpus?.length ?? 0) > 0
  )
);

const status = computed(() => setup.status);

const overallTitle = computed(() => {
  if (!status.value) return "正在检查运行环境";
  switch (status.value.overall) {
    case "ready":
      return "环境已就绪";
    case "unsupported":
      return "当前系统不支持 Hyper-V";
    default:
      return "还需要完成一些配置";
  }
});

const overallClass = computed(() => {
  if (!status.value) return "neutral";
  switch (status.value.overall) {
    case "ready":
      return "success";
    case "unsupported":
      return "danger";
    default:
      return "warning";
  }
});

const overallDescription = computed(() => {
  if (!status.value) {
    return "正在读取 Windows 版本、CPU 虚拟化、Hyper-V 组件与增强会话状态，请稍候。";
  }
  switch (status.value.overall) {
    case "ready":
      return "所有必要检查均已通过，可以开始创建、克隆和管理虚拟机。";
    case "unsupported":
      return "当前 Windows 版本或硬件不满足 Hyper-V 的运行条件。请查看下方说明，必要时升级系统或更换硬件。";
    default:
      return "按下方检查项逐项处理后，点击“重新检查”。部分操作需要重启电脑才能生效。";
  }
});

/** 内存不足时给出扩容与降配建议。 */
const memoryTutorial = computed(
  () =>
    status.value?.checks?.some(
      (check) => check.id === "memory" && check.status !== "ok"
    ) ?? false
);

/** 磁盘空间不足时给出清理与改路径建议。 */
const diskTutorial = computed(
  () =>
    status.value?.checks?.some(
      (check) => check.id === "disk" && check.status !== "ok"
    ) ?? false
);

const featureTutorial = computed(
  () =>
    status.value?.checks?.some(
      (check) => check.id === "hyperv-feature" && check.status !== "ok"
    ) ?? false
);

const biosTutorial = computed(
  () =>
    status.value?.checks?.some(
      (check) => check.id === "virtualization" && check.action === "bios"
    ) ?? false
);

const upgradeTutorial = computed(
  () =>
    status.value?.checks?.some(
      (check) => check.action === "upgrade-windows"
    ) ?? false
);

function checkType(check: EnvironmentCheck): "success" | "warning" | "error" | "default" {
  switch (check.status) {
    case "ok":
      return "success";
    case "warn":
      return "warning";
    case "error":
      return "error";
    default:
      return "default";
  }
}

// ---------- 一键启用 Hyper-V ----------
const installing = ref(false);

/** 启用 Hyper-V 是不可逆的系统操作，必须让用户明确知道会发生什么。 */
function installHyperV(repair = false) {
  dialog.warning({
    title: repair ? "修复 Hyper-V 组件" : "启用 Hyper-V 组件",
    content: () =>
      h("div", null, [
        h(
          "p",
          { style: "margin:0 0 8px" },
          repair
            ? "Hyper-V 功能项显示已启用，但服务或管理工具缺失。将重新执行一次启用命令来补齐组件。"
            : "将执行系统命令启用 Hyper-V，包括管理工具与虚拟化平台。"
        ),
        h("p", { style: "margin:0 0 8px;font-weight:600" }, "请注意："),
        h("ul", { style: "margin:0;padding-left:18px;line-height:1.8" }, [
          h("li", null, "需要管理员权限，当前不是管理员时会失败。"),
          h("li", null, "组件安装通常需要几分钟，期间 PowerShell 窗口会在后台运行。"),
          h("li", null, "安装完成后必须重启电脑才能生效。"),
          h("li", null, "重启后需要回到本页面重新检查环境。"),
        ]),
      ]),
    positiveText: repair ? "开始修复" : "开始安装",
    negativeText: "取消",
    onPositiveClick: async () => {
      installing.value = true;
      try {
        const result = await HyperVService.InstallHyperV(false);
        if (!result) {
          message.error("服务端没有返回安装结果");
          return;
        }
        if (result.needsReboot) {
          dialog.success({
            title: "组件已安装，需要重启",
            content: result.message,
            positiveText: "我知道了",
            onPositiveClick: () => {
              void setup.check({ force: true });
            },
          });
        } else {
          message.success(result.message);
          await setup.check({ force: true });
        }
      } catch (err) {
        message.error(errorMessage(err));
      } finally {
        installing.value = false;
      }
    },
  });
}

// ---------- 检查项展开与命令复制 ----------
/** 默认展开用户手动点开的项；错误项始终展开，不需要点击。 */
const expandedIds = ref<Set<string>>(new Set());

function isExpanded(id: string): boolean {
  return expandedIds.value.has(id);
}

function toggleExpanded(id: string) {
  const next = new Set(expandedIds.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  expandedIds.value = next;
}

/** 只有具备影响说明、步骤或命令的检查项才显示展开入口。 */
function hasGuidance(check: EnvironmentCheck): boolean {
  return Boolean(
    check.impact ||
      (check.fixSteps && check.fixSteps.length > 0) ||
      (check.commands && check.commands.length > 0)
  );
}

async function copyCommand(text: string, label: string) {
  if (await clipboardCopy(text)) {
    message.success(`已复制：${label}`);
  } else {
    message.warning("无法访问剪贴板，请手动选中命令复制");
  }
}

/** 复制完整诊断报告，便于交给技术支持或 AI。 */
async function copyDiagnostics() {
  const report = status.value?.diagnosticsReport;
  if (!report) {
    message.info("诊断报告尚未生成，请先完成环境检查");
    return;
  }
  if (await clipboardCopy(report)) {
    message.success("诊断报告已复制，可以粘贴给技术支持或 AI");
  } else {
    message.warning("无法访问剪贴板，请改用“下载报告”");
  }
}

/** 下载诊断报告为 .txt，剪贴板不可用时使用。 */
function downloadDiagnostics() {
  const report = status.value?.diagnosticsReport;
  if (!report) {
    message.info("诊断报告尚未生成，请先完成环境检查");
    return;
  }
  const blob = new Blob([report], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = `hyperv-env-${status.value?.computerName || "report"}.txt`;
  document.body.appendChild(anchor);
  anchor.click();
  document.body.removeChild(anchor);
  URL.revokeObjectURL(url);
  message.success("诊断报告已开始下载");
}

function checkIcon(check: EnvironmentCheck) {
  switch (check.status) {
    case "ok":
      return CheckmarkCircleOutline;
    case "warn":
      return WarningOutline;
    case "error":
      return CloseCircleOutline;
    default:
      return HelpCircleOutline;
  }
}

function checkStatusLabel(check: EnvironmentCheck): string {
  switch (check.status) {
    case "ok":
      return "通过";
    case "warn":
      return "注意";
    case "error":
      return "需要处理";
    default:
      return "未确定";
  }
}

function formatBytes(bytes: number | null | undefined): string {
  if (!bytes || bytes <= 0) return "未知";
  const gb = bytes / 1024 ** 3;
  if (gb >= 1) return `${gb.toFixed(1)} GB`;
  return `${Math.max(1, Math.round(bytes / 1024 ** 2))} MB`;
}

function gpuPathLabel(path: string): string {
  if (!path) return "";
  if (path.length <= 80) return path;
  return `${path.slice(0, 42)}…${path.slice(-32)}`;
}

function actionLabel(action: string): string {
  switch (action) {
    case "elevate":
      return "以管理员身份重启";
    case "open-features":
      return "打开 Windows 功能";
    case "open-services":
      return "打开服务管理器";
    case "fix-enhanced-session":
      return "修复增强会话";
    case "bios":
      return "查看 BIOS 设置教程";
    case "upgrade-windows":
      return "查看版本升级建议";
    case "gpu-help":
      return "查看显存分配说明";
    case "install-hyperv":
      return "一键启用 Hyper-V";
    default:
      return "";
  }
}

// 网页端无法启动桌面进程或弹出 UAC，这些操作直接隐藏，避免点了才报错。
const desktopOnlyActions = new Set(["elevate", "open-features", "open-services"]);

/**
 * 检查项按钮文案。
 *
 * install-hyperv 有两种用途：
 *   - 功能未启用（error）→ "一键启用"
 *   - 已启用但组件残缺（warn）→ "修复"
 * 两种情况按钮做的事一样，但文案必须区分：界面上已经写着"功能已启用"，
 * 再让用户点"启用"会让人以为自己看错了。
 */
function checkActionLabel(check: EnvironmentCheck): string {
  if (check.action === "install-hyperv") {
    return check.status === "warn" ? "修复 Hyper-V 组件" : "一键启用 Hyper-V";
  }
  return actionLabel(check.action);
}

function actionVisible(action: string): boolean {
  return !(isBrowserMode && desktopOnlyActions.has(action));
}

async function runAction(check: EnvironmentCheck) {
  switch (check.action) {
    case "install-hyperv":
      installHyperV(check.status === "warn");
      return;
    case "elevate":
      try {
        await HyperVService.RestartElevated();
      } catch (err) {
        message.error(errorMessage(err));
      }
      return;
    case "open-features":
      try {
        await HyperVService.OpenTool("features");
      } catch (err) {
        message.error(errorMessage(err));
      }
      return;
    case "open-services":
      try {
        await HyperVService.OpenTool("services");
      } catch (err) {
        message.error(errorMessage(err));
      }
      return;
    case "fix-enhanced-session":
      dialog.warning({
        title: "修复增强会话",
        content:
          "将开启 Hyper-V 主机增强会话策略，并确保 vmms 与 TermService 服务已启动。此操作需要管理员权限。",
        positiveText: "开始修复",
        negativeText: "取消",
        onPositiveClick: async () => {
          try {
            await setup.fixEnhancedSession();
            message.success("增强会话配置已更新，请重启 VMConnect 后验证");
          } catch (err) {
            message.error(errorMessage(err));
          }
        },
      });
      return;
    case "bios":
      showBiosHelp.value = true;
      return;
    case "upgrade-windows":
      showUpgradeHelp.value = true;
      return;
    case "gpu-help":
      showGpuHelp.value = true;
      return;
    default:
      return;
  }
}

async function checkAgain() {
  await setup.check({ force: true });
  if (setup.ready) {
    message.success("环境检查通过");
  }
}

async function enterApp() {
  setup.skip();
  await router.push("/vms");
}

async function copyPrompt() {
  const prompt = status.value?.aiHelperPrompt;
  if (!prompt) return;
  if (await clipboardCopy(prompt)) {
    message.success("提示词已复制，可以发给豆包、元宝等 AI 助手");
  } else {
    message.warning("无法访问剪贴板，请手动选择复制");
  }
}

async function openFeatures() {
  try {
    await HyperVService.OpenTool("features");
  } catch (err) {
    message.error(errorMessage(err));
  }
}

onMounted(() => {
  if (!setup.checked) {
    void setup.check();
  }
});
</script>

<template>
  <PageHeader
    title="环境检查"
    subtitle="运行 Hyper-V 管理前，确认系统版本、虚拟化、组件与增强会话"
  >
    <n-button
      v-if="status"
      size="small"
      @click="copyDiagnostics"
    >
      <template #icon>
        <n-icon :component="CopyOutline" />
      </template>
      复制诊断报告
    </n-button>
    <n-button v-if="status" size="small" quaternary @click="downloadDiagnostics">
      下载报告
    </n-button>
    <n-button size="small" :loading="setup.loading" @click="checkAgain">
      <template #icon>
        <n-icon :component="RefreshOutline" />
      </template>
      重新检查
    </n-button>
    <n-button
      v-if="setup.ready"
      size="small"
      type="primary"
      @click="router.push('/vms')"
    >
      <template #icon>
        <n-icon :component="ArrowForwardOutline" />
      </template>
      进入管理
    </n-button>
  </PageHeader>

  <n-alert v-if="setup.error" type="error" class="inline-error" title="环境检查失败">
    {{ setup.error }}
  </n-alert>

  <div class="setup-hero" :class="overallClass">
    <div class="setup-hero-icon">
      <n-icon
        :component="status?.overall === 'ready' ? ShieldCheckmarkOutline : status?.overall === 'unsupported' ? CloseCircleOutline : WarningOutline"
        :size="26"
      />
    </div>
    <div class="setup-hero-text">
      <div class="setup-hero-title">{{ overallTitle }}</div>
      <div class="setup-hero-desc">{{ overallDescription }}</div>
    </div>
    <div class="setup-hero-actions">
      <n-spin v-if="setup.loading" size="small" />
      <n-button
        v-if="setup.checked && !setup.ready"
        size="small"
        @click="enterApp"
      >
        仍然进入
      </n-button>
    </div>
  </div>

  <div v-if="status" class="device-card">
    <div class="info-list">
      <div>
        <div class="info-item-label">设备</div>
        <div class="info-item-value">{{ status.computerName }}</div>
      </div>
      <div>
        <div class="info-item-label">系统</div>
        <div class="info-item-value">
          {{ status.productName }} · {{ status.editionId }} · {{ status.displayVersion }}
          <span class="cell-muted">Build {{ status.buildNumber }}</span>
        </div>
      </div>
      <div>
        <div class="info-item-label">CPU</div>
        <div class="info-item-value">{{ status.cpuName }}</div>
      </div>
      <div>
        <div class="info-item-label">内存</div>
        <div class="info-item-value">
          {{ formatMB(status.totalMemoryMB) }} · {{ status.cpuCores }} 核 / {{ status.logicalProcessors }} 线程
        </div>
      </div>
    </div>
  </div>

  <div class="check-list">
    <div
      v-for="check in visibleChecks"
      :key="check.id"
      class="check-item"
      :class="['status-' + check.status, { expanded: isExpanded(check.id) }]"
    >
      <div class="check-icon" :class="'icon-' + check.status">
        <n-icon :component="checkIcon(check)" :size="19" />
      </div>
      <div class="check-body">
        <div class="check-heading">
          <span class="check-title">{{ check.title }}</span>
          <n-tag size="tiny" :type="checkType(check)" :bordered="false">
            {{ checkStatusLabel(check) }}
          </n-tag>
          <!-- 阻断项明确标注，用户能立刻分清“必须修”和“只是建议” -->
          <!-- 阻塞与否用“阻断使用 / 可稍后处理”区分，避免和状态标签重复 -->
          <n-tag
            v-if="check.status !== 'ok'"
            size="tiny"
            :bordered="false"
            :type="check.blocking ? 'error' : 'default'"
          >
            {{ check.blocking ? "阻断使用" : "可稍后处理" }}
          </n-tag>
          <n-tag v-if="check.needsReboot && check.status !== 'ok'" size="tiny" :bordered="false" type="warning">
            需重启
          </n-tag>
        </div>
        <div class="check-detail">{{ check.detail }}</div>

        <!-- 展开区：影响 + 步骤 + 可复制命令 -->
        <template v-if="hasGuidance(check) && (isExpanded(check.id) || check.status === 'error')">
          <div v-if="check.impact" class="check-guidance">
            <div class="guidance-label">影响</div>
            <div class="guidance-text">{{ check.impact }}</div>
          </div>
          <div v-if="(check.fixSteps ?? []).length > 0" class="check-guidance">
            <div class="guidance-label">修复步骤</div>
            <ol class="guidance-steps">
              <li v-for="(step, index) in check.fixSteps ?? []" :key="index">{{ step }}</li>
            </ol>
          </div>
          <div v-if="(check.commands ?? []).length > 0" class="check-guidance">
            <div class="guidance-label">
              可复制命令
              <span class="form-hint" style="display: inline; margin-left: 6px">
                需要管理员 PowerShell 的命令已标注
              </span>
            </div>
            <div
              v-for="(cmd, index) in check.commands ?? []"
              :key="index"
              class="command-row"
            >
              <div class="command-head">
                <span class="command-label">
                  {{ cmd.label }}
                  <n-tag v-if="cmd.requiresAdmin" size="tiny" :bordered="false" type="warning">
                    管理员
                  </n-tag>
                </span>
                <n-button size="tiny" quaternary @click="copyCommand(cmd.text, cmd.label)">
                  <template #icon><n-icon :component="CopyOutline" /></template>
                  复制
                </n-button>
              </div>
              <pre class="command-text">{{ cmd.text }}</pre>
            </div>
          </div>
          <div v-if="check.docUrl" class="check-guidance">
            <a :href="check.docUrl" target="_blank" rel="noopener noreferrer">
              查看微软官方文档
            </a>
          </div>
        </template>

        <n-button
          v-if="hasGuidance(check)"
          size="tiny"
          text
          type="primary"
          class="expand-toggle"
          @click="toggleExpanded(check.id)"
        >
          {{ isExpanded(check.id) ? "收起详细说明" : "查看如何修复" }}
        </n-button>
      </div>
      <div class="check-actions">
        <n-button
          v-if="check.action !== 'none' && actionLabel(check.action) && actionVisible(check.action)"
          size="tiny"
          :type="check.action === 'install-hyperv' ? 'primary' : 'default'"
          :tertiary="check.action !== 'install-hyperv'"
          :loading="check.action === 'install-hyperv' && installing"
          :disabled="check.action === 'install-hyperv' && installing"
          @click="runAction(check)"
        >
          {{ checkActionLabel(check) }}
        </n-button>
      </div>
    </div>
  </div>

  <div v-if="featureTutorial" class="panel tutorial-panel">
    <div class="card-title">如何启用 Hyper-V 组件</div>
    <ol class="tutorial-steps">
      <li>点击下方按钮打开“启用或关闭 Windows 功能”。</li>
      <li>在列表中找到 <strong>Hyper-V</strong>，勾选它（包含“Hyper-V 管理工具”和“Hyper-V 平台”）。</li>
      <li>点击“确定”，等待 Windows 安装组件。</li>
      <li>安装完成后按提示重启电脑。</li>
      <li>重启后回到本页面，点击“重新检查”。</li>
    </ol>
    <n-button v-if="!isBrowserMode" size="small" type="primary" @click="openFeatures">
      打开“启用或关闭 Windows 功能”
    </n-button>
    <div v-else class="form-hint">
      请在主机上打开“启用或关闭 Windows 功能”，勾选 Hyper-V（管理工具与平台）后重启电脑。
    </div>
  </div>

  <div v-if="memoryTutorial" class="panel tutorial-panel">
    <div class="card-title">物理内存不足怎么办</div>
    <div class="form-hint" style="margin-bottom: 10px">
      当前物理内存
      <strong>{{ formatMB(status?.totalMemoryMB ?? 0) }}</strong>。
      Hyper-V 官方要求至少 4 GB，实际使用建议 16 GB 以上。
    </div>
    <div class="card-title gpu-section-title">方案一：降低虚拟机内存需求</div>
    <ol class="tutorial-steps">
      <li>新建虚拟机时把启动内存设为 2048 MB（Windows 10/11 客户机可正常运行）。</li>
      <li>在虚拟机设置里开启“动态内存”，最小值 512 MB，最大值不超过宿主机可用内存的一半。</li>
      <li>同一时间只运行 1 台虚拟机，关机后再开下一台。</li>
    </ol>
    <div class="card-title gpu-section-title">方案二：增加物理内存</div>
    <ol class="tutorial-steps">
      <li>台式机一般有 2-4 个内存插槽，确认空闲插槽数量和内存规格（DDR4 / DDR5）。</li>
      <li>笔记本需要确认是否支持自行加装，部分轻薄本为板载内存无法扩展。</li>
      <li>加装后开机进入任务管理器 → 性能 → 内存，确认总容量已变化。</li>
    </ol>
    <n-button size="small" type="primary" @click="showMemoryHelp = true">
      查看内存使用明细
    </n-button>
  </div>

  <div v-if="diskTutorial" class="panel tutorial-panel">
    <div class="card-title">磁盘空间不足怎么办</div>
    <div class="form-hint" style="margin-bottom: 10px">
      虚拟机磁盘是几十 GB 级别的文件，空间不足会在创建或克隆中途失败，并可能留下不完整文件。
    </div>
    <div class="card-title gpu-section-title">方案一：清理现有空间</div>
    <ol class="tutorial-steps">
      <li>打开“设置 → 系统 → 存储”，查看各类型占用，优先清理临时文件和旧的系统更新。</li>
      <li>删除不再使用的虚拟机时，务必勾选“同时删除虚拟机文件目录”，否则磁盘文件仍然占用空间。</li>
      <li>检查是否残留了历史克隆产生的临时导出目录。</li>
    </ol>
    <div class="card-title gpu-section-title">方案二：换到空间更大的磁盘</div>
    <ol class="tutorial-steps">
      <li>打开“设置 → 默认虚拟机配置”，把“默认存储目录”改到空间充足的磁盘（例如 D:\VMs）。</li>
      <li>新建虚拟机时也可以在向导里单独指定目录。</li>
      <li>已存在的虚拟机不会自动迁移，需要先导出再导入到新位置。</li>
    </ol>
    <n-button size="small" type="primary" @click="router.push('/settings')">
      打开设置修改存储目录
    </n-button>
  </div>

  <n-modal
    v-model:show="showMemoryHelp"
    preset="card"
    title="内存使用明细"
    style="width: 560px"
  >
    <n-descriptions :column="1" label-placement="left" size="small" bordered>
      <n-descriptions-item label="物理内存总量">
        {{ formatMB(status?.totalMemoryMB ?? 0) }}
      </n-descriptions-item>
      <n-descriptions-item label="CPU">
        {{ status?.cpuName || "—" }}（{{ status?.cpuCores ?? 0 }} 核 /
        {{ status?.logicalProcessors ?? 0 }} 线程）
      </n-descriptions-item>
      <n-descriptions-item label="建议虚拟机启动内存">
        2048 MB（基础办公） / 4096 MB（日常使用） / 8192 MB（开发构建）
      </n-descriptions-item>
      <n-descriptions-item label="建议同时运行数量">
        {{ Math.max(1, Math.floor((status?.totalMemoryMB ?? 8192) / 1024 / 4)) }} 台
        （按每台 4 GB 估算，需为宿主机保留至少 4 GB）
      </n-descriptions-item>
    </n-descriptions>
    <n-alert type="info" :show-icon="true" style="margin-top: 12px">
      在任务管理器 → 性能 → 内存 中可以查看“已提交”和“可用”数值，判断当前是否已经吃紧。
    </n-alert>
  </n-modal>

  <n-modal
    v-model:show="showBiosHelp"
    preset="card"
    title="在 BIOS/UEFI 中开启硬件虚拟化"
    style="width: 640px"
  >
    <ol class="tutorial-steps">
      <li>重启电脑，在品牌 Logo 出现时按 <strong>Del</strong>、<strong>F2</strong>、<strong>F10</strong> 或 <strong>Esc</strong> 进入 BIOS/UEFI（不同品牌按键不同）。</li>
      <li>找到 <strong>Advanced</strong>、<strong>CPU Configuration</strong>、<strong>Security</strong> 或 <strong>Virtualization</strong> 菜单。</li>
      <li>将以下项目设为 Enabled：<strong>Intel Virtualization Technology（VT-x）</strong>、<strong>Intel VT-d</strong>，AMD 平台选择 <strong>AMD-V / SVM Mode</strong>。</li>
      <li>按 <strong>F10</strong> 保存并退出，电脑会自动重启。</li>
      <li>进入 Windows 后，打开任务管理器 → 性能 → CPU，确认“虚拟化：已启用”。</li>
    </ol>
    <n-alert type="info" :show-icon="true">
      如果 Hyper-V 已经在运行，BIOS 中的虚拟化选项可能显示为已开启，此时不需要再修改。
    </n-alert>
  </n-modal>

  <n-modal
    v-model:show="showUpgradeHelp"
    preset="card"
    title="Windows 版本与 Hyper-V"
    style="width: 620px"
  >
    <p class="tutorial-paragraph">
      客户端 Hyper-V 的<b>图形管理界面</b>只在以下版本中提供：Windows 专业版、专业工作站版、
      企业版、教育版，以及对应的 Windows Server 版本。
    </p>
    <n-alert type="info" :show-icon="true" style="margin-bottom: 10px">
      补充说明：Windows 家庭版系统内核里其实保留了 Hyper-V 平台组件，技术上可以通过命令行手动启用，
      但微软官方不支持，升级补丁可能重置配置，而且没有 Hyper-V 管理器界面。
      本应用依赖完整的管理模块，因此把家庭版判定为不支持。
    </n-alert>
    <div class="card-title gpu-section-title">升级到支持 Hyper-V 的版本</div>
    <ol class="tutorial-steps">
      <li>打开 设置 → 系统 → 激活，查看当前版本与升级选项。</li>
      <li>通过 Microsoft Store 购买升级，或用产品密钥在“更改产品密钥”中升级到专业版 / 专业工作站版。</li>
      <li>企业环境请联系 IT 管理员获取合适的版本镜像与批量授权。</li>
      <li>升级完成后重启电脑，回到本页面点击“重新检查”。</li>
    </ol>
    <n-alert type="warning" :show-icon="true">
      升级系统版本前请备份重要数据，并确认设备满足目标版本的要求（TPM 2.0、安全启动、CPU 支持列表等）。
    </n-alert>
    <div class="card-title gpu-section-title">暂时无法升级系统的替代方案</div>
    <ol class="tutorial-steps">
      <li>在另一台支持 Hyper-V 的 Windows（专业版/服务器版）上部署本应用的服务器端，用浏览器远程管理。</li>
      <li>使用虚拟机软件（例如 VirtualBox、VMware Workstation）作为临时替代，但这些方案不支持 Hyper-V 的特有能力。</li>
      <li>如果只是想在虚拟机里运行容器或 Linux，可以考虑 WSL2（家庭版同样支持）。</li>
    </ol>
  </n-modal>

  <n-modal
    v-model:show="showGpuHelp"
    preset="card"
    title="Hyper-V 的显存与 GPU 分配"
    style="width: 720px"
  >
    <n-alert
      :type="status?.gpuAssignmentSupported ? 'success' : 'warning'"
      :show-icon="true"
    >
      {{ status?.gpuDescription || "尚未读取到 GPU 信息。" }}
    </n-alert>

    <div class="card-title gpu-section-title">这台电脑的显示适配器</div>
    <div v-if="status?.gpus?.length" class="gpu-list">
      <div
        v-for="gpu in status.gpus"
        :key="gpu.name + gpu.driverVersion"
        class="gpu-item"
      >
        <div class="gpu-name">{{ gpu.name }}</div>
        <div class="gpu-meta">
          驱动 {{ gpu.driverVersion || "未知" }} · {{ gpu.status || "状态未知" }}
        </div>
      </div>
    </div>
    <div v-else class="form-hint">未检测到显示适配器。</div>

    <template v-if="status?.partitionableGPUs?.length">
      <div class="card-title gpu-section-title">可分区 GPU</div>
      <div
        v-for="gpu in status.partitionableGPUs"
        :key="gpu.name"
        class="gpu-item"
      >
        <div class="gpu-name">
          {{ gpu.paravirtual ? "GPU-PV（共享整块显卡）" : "GPU-P（硬件分区）" }}
        </div>
        <div class="gpu-meta">
          可选分区数：{{ gpu.validPartitionCounts?.join(" / ") || "未知" }}；
          当前分区数：{{ gpu.partitionCount || "未知" }}；
          显存：{{ formatBytes(gpu.totalVRAMBytes) }}
          （可用 {{ formatBytes(gpu.availableVRAMBytes) }}）
        </div>
        <div class="gpu-path mono-text" :title="gpu.name">
          {{ gpuPathLabel(gpu.name) }}
        </div>
      </div>
    </template>

    <div class="card-title gpu-section-title">微软的规则与建议</div>
    <ul class="tutorial-steps">
      <li>
        <strong>默认虚拟显示适配器</strong>没有“显存大小”可调，只负责基本显示，
        不提供 GPU 计算能力。
      </li>
      <li>
        <strong>GPU-P（Windows Server 2025 起官方支持）</strong>：每台虚拟机获得一个
        硬件分区，显存按“显卡总显存 ÷ 分区数”分配。分区数只能从显卡驱动提供的
        ValidPartitionCounts 中选择，不能给单台虚拟机随意指定 8 GB 之类的数值；
        目前一台虚拟机最多分配一个分区。
      </li>
      <li>
        <strong>GPU-PV（Win10/Win11 客户端）</strong>：非官方方式，虚拟机共享整块物理
        显卡，显存动态共享，不能限制或预留；需要手动把宿主机显卡驱动复制到虚拟机，
        微软不支持，驱动或系统更新后可能失效。
      </li>
      <li>
        <strong>DDA 整卡直通</strong>：Windows Server 支持把一整块 GPU 直通给一台
        虚拟机，兼容性最好，但一块 GPU 只能给一台虚拟机；客户端 Windows 不支持 DDA。
      </li>
      <li>
        <strong>推荐</strong>：如果需要“可管理的显存分配”，宿主机使用
        <strong>Windows Server 2025</strong>（单机用 Standard 即可；群集或实时迁移用
        Datacenter），BIOS/UEFI 需开启 SR-IOV 与 IOMMU，并准备受支持的数据中心 GPU
        与厂商 vGPU 驱动。官方列表包括 NVIDIA A2、A10、A16、A40、L2、L4、L40、
        L40S、RTX Pro 6000 Blackwell Server Edition，以及 AMD Radeon PRO V710。
      </li>
      <li>
        如果只是偶尔在 Win10/Win11 上运行图形应用，可以继续使用默认虚拟显示适配器，
        或尝试非官方 GPU-PV，但不建议用于生产环境。
      </li>
    </ul>
  </n-modal>

  <div v-if="status && !setup.ready" class="panel ai-panel">
    <div class="panel-header">
      <div>
        <div class="card-title">需要 AI 帮你排查？</div>
        <div class="card-subtitle">
          复制下面这段完整提示词，发给豆包、元宝等 AI 助手，让它根据这台设备的信息给出图文教程。
        </div>
      </div>
      <div class="spacer"></div>
      <n-button size="small" @click="copyPrompt">
        <template #icon>
          <n-icon :component="CopyOutline" />
        </template>
        复制提示词
      </n-button>
    </div>
    <n-input
      type="textarea"
      readonly
      :value="status.aiHelperPrompt"
      :autosize="{ minRows: 9, maxRows: 20 }"
      class="prompt-box"
    />
  </div>
</template>

<style scoped>
.setup-hero {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 18px 20px;
  border-radius: 10px;
  border: 1px solid var(--border);
  background: var(--surface-inset);
  margin-bottom: 14px;
}

.setup-hero.success {
  border-color: var(--ok-border);
  background: var(--ok-surface);
}

.setup-hero.warning {
  border-color: var(--amber-border);
  background: var(--amber-surface);
}

.setup-hero.danger {
  border-color: var(--err-border);
  background: var(--err-surface);
}

.setup-hero-icon {
  width: 42px;
  height: 42px;
  flex: 0 0 42px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--surface-raised);
  color: var(--text-3);
}

.setup-hero.success .setup-hero-icon {
  background: var(--ok-bg);
  color: var(--ok-fg);
}

.setup-hero.warning .setup-hero-icon {
  background: var(--amber-bg);
  color: var(--amber-fg);
}

.setup-hero.danger .setup-hero-icon {
  background: var(--err-bg);
  color: var(--err-fg);
}

.setup-hero-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: 0 0 auto;
}

.setup-hero-text {
  flex: 1;
  min-width: 0;
}

.setup-hero-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--text-strong);
}

.setup-hero-desc {
  font-size: 12px;
  color: var(--text-3);
  margin-top: 3px;
  line-height: 1.6;
}

.device-card {
  background: var(--surface-inset);
  border: 1px solid var(--border-soft);
  border-radius: 10px;
  padding: 16px 18px;
  margin-bottom: 14px;
}

.check-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 16px;
}

.check-item {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 13px 16px;
  border-radius: 9px;
  border: 1px solid var(--border-soft);
  background: var(--panel);
}

.check-item.status-error {
  border-color: var(--hero-border);
}

.check-icon {
  margin-top: 1px;
  color: var(--muted);
}

.check-icon.icon-ok {
  color: var(--ok-fg);
}

.check-icon.icon-warn {
  color: var(--amber-fg);
}

.check-icon.icon-error {
  color: var(--err-fg);
}

.check-body {
  flex: 1;
  min-width: 0;
}

.check-heading {
  display: flex;
  align-items: center;
  gap: 8px;
}

.check-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-1);
}

.check-detail {
  font-size: 12px;
  color: var(--text-3);
  margin-top: 4px;
  line-height: 1.65;
  word-break: break-word;
}

/* 修复引导：影响、步骤、可复制命令 */
.check-guidance {
  margin-top: 10px;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--surface-sunken);
  border: 1px solid var(--border-soft);
}

.guidance-label {
  font-size: 11px;
  font-weight: 600;
  color: var(--text-2);
  letter-spacing: 0.3px;
  margin-bottom: 6px;
}

.guidance-text {
  font-size: 12px;
  color: var(--text-3);
  line-height: 1.7;
}

.guidance-steps {
  margin: 0;
  padding-left: 18px;
  font-size: 12px;
  color: var(--text-3);
  line-height: 1.8;
}

.guidance-steps li {
  margin-bottom: 3px;
}

.command-row + .command-row {
  margin-top: 8px;
}

.command-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 4px;
}

.command-label {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--text-2);
}

.command-text {
  margin: 0;
  padding: 8px 10px;
  border-radius: 6px;
  background: var(--code-bg);
  border: 1px solid var(--border);
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--text-3);
  white-space: pre-wrap;
  word-break: break-all;
}

.expand-toggle {
  margin-top: 8px;
}

.check-item.expanded {
  background: var(--surface-inset);
}

.check-actions {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
}

.tutorial-panel {
  margin-bottom: 16px;
}

.tutorial-steps {
  margin: 10px 0 16px;
  padding-left: 20px;
  font-size: 12.5px;
  line-height: 1.85;
  color: var(--text-3);
}

.tutorial-steps strong {
  color: var(--text-strong);
}

.tutorial-paragraph {
  font-size: 12.5px;
  line-height: 1.8;
  color: var(--text-3);
  margin: 0 0 10px;
}

.ai-panel {
  margin-top: 16px;
}

.prompt-box :deep(.n-input__textarea-el) {
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11.5px;
  line-height: 1.7;
}

.gpu-section-title {
  margin-top: 16px;
}

.gpu-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 8px;
}

.gpu-item {
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
  background: var(--surface-inset);
}

.gpu-name {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-strong);
}

.gpu-meta {
  margin-top: 3px;
  font-size: 11.5px;
  color: var(--text-3);
  line-height: 1.6;
}

.gpu-path {
  margin-top: 4px;
  font-size: 10.5px;
  color: var(--text-3);
  word-break: break-all;
}
</style>
