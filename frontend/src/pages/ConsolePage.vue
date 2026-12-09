<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from "vue";
import { useMessage } from "naive-ui";
import { useRoute, useRouter } from "vue-router";
import {
  DesktopOutline,
  KeyOutline,
  RefreshOutline,
  SearchOutline,
  TvOutline,
} from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import {
  errorMessage,
  isBrowserMode,
  removeVMCredential,
  saveVMCredential,
} from "../api";
import type { VM } from "../api";
import { useVMStore } from "../stores/vms";
import { useRdpSessionStore } from "../stores/rdpSessions";
import {
  compareNatural,
  formatMB,
  primaryIPv4,
  vmStateLabel,
  vmStateType,
} from "../utils/format";

const message = useMessage();
const route = useRoute();
const router = useRouter();
const vmStore = useVMStore();
const sessionStore = useRdpSessionStore();

// 浏览器远程桌面依赖网页服务端的中转端点，桌面端使用 VMConnect。
const desktopMode = !isBrowserMode;
const query = ref("");
let refreshTimer: ReturnType<typeof setInterval> | undefined;

// 服务端缩略图：Hyper-V WMI 取当前画面；客户端打开过远程桌面时优先用最后一帧。
const thumbVersion = ref(0);
const serverThumbFailed = reactive<Record<string, boolean>>({});
let thumbTimer: ReturnType<typeof setInterval> | undefined;

function serverThumbUrl(vm: VM): string {
  return `/api/v1/vms/${encodeURIComponent(vm.name)}/thumbnail?size=256&t=${thumbVersion.value}`;
}

function showServerThumb(vm: VM): boolean {
  return (
    vm.state === "Running" &&
    !sessionStore.thumbnails[vm.name] &&
    !serverThumbFailed[vm.name]
  );
}

function onServerThumbError(vm: VM) {
  serverThumbFailed[vm.name] = true;
}

function refreshServerThumbs() {
  thumbVersion.value = Date.now();
  for (const name of Object.keys(serverThumbFailed)) {
    delete serverThumbFailed[name];
  }
}

const filteredVMs = computed(() => {
  const keyword = query.value.trim().toLowerCase();
  const items = [...vmStore.items].sort((a, b) => {
    // 运行中的虚拟机排在前面，方便直接点开。
    if (a.state === "Running" && b.state !== "Running") return -1;
    if (a.state !== "Running" && b.state === "Running") return 1;
    return compareNatural(a.name, b.name);
  });
  if (!keyword) return items;
  return items.filter((vm) => vm.name.toLowerCase().includes(keyword));
});

function openSession(vm: VM) {
  if (vm.state !== "Running") {
    message.warning(`「${vm.name}」当前是${vmStateLabel(vm.state)}，请先启动并登录系统再打开远程桌面`);
    return;
  }
  const existing = sessionStore.byVM(vm.name);
  sessionStore.open(vm);
  if (existing) {
    message.info(`已切换到「${vm.name}」的远程桌面`);
  }
}

function ipText(vm: VM): string {
  const addresses = (vm.networks ?? []).flatMap((adapter) => adapter.ipAddresses ?? []);
  return primaryIPv4(addresses) || "暂无 IP";
}

function credentialsOf(vm: VM) {
  return sessionStore.credentials[vm.name];
}

function stateDotClass(state: string): string {
  return state || "unknown";
}

/** 最后一帧的保存时间，用于卡片右下角提示。 */
function thumbTime(vmName: string): string {
  const thumb = sessionStore.thumbnails[vmName];
  if (!thumb?.at) return "";
  const date = new Date(thumb.at);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}

async function refresh() {
  await vmStore.fetch({ force: true });
  await sessionStore.loadCredentials();
}

// ---------- 账号密码管理 ----------
const showCredential = ref(false);
const credVM = ref<VM | null>(null);
const credSaving = ref(false);
const credForm = reactive({
  username: "",
  password: "",
  domain: "",
});

const credHasSaved = computed(
  () => Boolean(credVM.value && sessionStore.credentials[credVM.value.name]?.hasPassword)
);

function openCredential(vm: VM) {
  const saved = sessionStore.credentials[vm.name];
  credVM.value = vm;
  credForm.username = saved?.username ?? "";
  credForm.domain = saved?.domain ?? "";
  credForm.password = "";
  showCredential.value = true;
}

async function saveCredential() {
  if (!credVM.value) return;
  if (!credForm.username.trim()) {
    message.warning("请输入虚拟机里的 Windows 用户名");
    return;
  }
  if (!credForm.password && !credHasSaved.value) {
    message.warning("首次保存需要填写密码");
    return;
  }
  credSaving.value = true;
  try {
    await saveVMCredential(credVM.value.name, {
      username: credForm.username.trim(),
      domain: credForm.domain.trim(),
      password: credForm.password,
    });
    await sessionStore.loadCredentials();
    showCredential.value = false;
    message.success(`已保存「${credVM.value.name}」的账号密码，下次打开会自动登录`);
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    credSaving.value = false;
  }
}

async function clearCredential() {
  if (!credVM.value) return;
  credSaving.value = true;
  try {
    await removeVMCredential(credVM.value.name);
    await sessionStore.loadCredentials();
    credForm.password = "";
    showCredential.value = false;
    message.success("已删除保存的账号密码");
  } catch (err) {
    message.error(errorMessage(err));
  } finally {
    credSaving.value = false;
  }
}

onMounted(async () => {
  if (desktopMode) return;
  await vmStore.fetch();
  void sessionStore.loadCredentials();
  // 兼容旧链接 /vms/console?vm=名称：直接打开那台虚拟机，然后把参数清掉。
  const requested = typeof route.query.vm === "string" ? route.query.vm : "";
  if (requested) {
    const target = vmStore.byName(requested);
    if (target) openSession(target);
    void router.replace({ name: "console" });
  }
  refreshTimer = setInterval(() => {
    void vmStore.fetch({ silent: true });
  }, 12000);
  refreshServerThumbs();
  thumbTimer = setInterval(refreshServerThumbs, 60000);
});

onBeforeUnmount(() => {
  if (refreshTimer) clearInterval(refreshTimer);
  if (thumbTimer) clearInterval(thumbTimer);
});
</script>

<template>
  <div class="console-page">
    <div v-if="desktopMode" class="panel">
      <div class="card-title">浏览器远程桌面仅在网页端可用</div>
      <p class="form-hint" style="margin-top: 8px; line-height: 1.8">
        桌面应用请使用「连接控制台」打开 VMConnect，它支持剪贴板、驱动器重定向和高分辨率。
        如果希望不安装客户端就能操作虚拟机，请用浏览器打开网页控制台（默认地址
        http://127.0.0.1:17890 ），登录后进入「远程桌面」。
      </p>
    </div>

    <template v-else>
      <PageHeader
        title="远程桌面"
        subtitle="点开任意运行中的虚拟机即可在浏览器里操作；切换菜单不会断开，右下角的悬浮点可随时找回窗口"
      >
        <n-button size="small" :loading="vmStore.refreshing" @click="refresh">
          <template #icon><RefreshOutline /></template>
          刷新
        </n-button>
      </PageHeader>

      <div class="console-toolbar">
        <n-input
          v-model:value="query"
          size="small"
          clearable
          placeholder="搜索虚拟机名称"
          style="max-width: 260px"
        >
          <template #prefix>
            <n-icon :component="SearchOutline" />
          </template>
        </n-input>
        <div class="toolbar-stats">
          <span class="stat-item">
            <span class="stat-dot running"></span>
            运行中 {{ vmStore.runningCount }}
          </span>
          <span class="stat-item">
            <span class="stat-dot off"></span>
            已关机 {{ Math.max(0, vmStore.totalCount - vmStore.runningCount) }}
          </span>
          <span v-if="sessionStore.count" class="stat-item sessions">
            <n-icon :component="TvOutline" />
            已打开 {{ sessionStore.count }} 个会话
          </span>
        </div>
      </div>

      <n-alert v-if="vmStore.error" type="error" :show-icon="true">
        读取虚拟机列表失败：{{ vmStore.error }}
      </n-alert>

      <div v-if="vmStore.loading && vmStore.items.length === 0" class="grid-loading">
        <n-spin size="small" />
        <span>正在读取虚拟机列表…</span>
      </div>

      <div v-else-if="filteredVMs.length === 0" class="empty-state">
        <n-icon :component="DesktopOutline" :size="26" />
        <div>{{ query ? "没有匹配的虚拟机" : "还没有虚拟机" }}</div>
        <div class="empty-hint">
          {{ query ? "换个关键词试试" : "可以先去「新建虚拟机」创建一台" }}
        </div>
      </div>

      <div v-else class="vm-grid">
        <div
          v-for="vm in filteredVMs"
          :key="vm.name"
          class="vm-card"
          :class="{ off: vm.state !== 'Running', opened: Boolean(sessionStore.byVM(vm.name)) }"
          @click="openSession(vm)"
        >
          <div
            class="vm-thumb"
            :class="{ empty: !sessionStore.thumbnails[vm.name], off: vm.state !== 'Running' }"
          >
            <img
              v-if="sessionStore.thumbnails[vm.name]"
              :src="sessionStore.thumbnails[vm.name].data"
              alt=""
              loading="lazy"
            />
            <img
              v-else-if="showServerThumb(vm)"
              :src="serverThumbUrl(vm)"
              alt=""
              loading="lazy"
              @error="onServerThumbError(vm)"
            />
            <div v-else class="vm-thumb-empty">
              <n-icon :component="DesktopOutline" :size="24" />
              <span>{{ vm.state === "Running" ? "打开桌面后记录最后一帧" : "虚拟机已关机" }}</span>
            </div>
            <span v-if="sessionStore.thumbnails[vm.name]" class="vm-thumb-time">
              最后画面 {{ thumbTime(vm.name) }}
            </span>
          </div>

          <div class="vm-card-head">
            <span class="vm-state-dot" :class="stateDotClass(vm.state)"></span>
            <span class="vm-name" :title="vm.name">{{ vm.name }}</span>
            <n-tag size="tiny" :type="vmStateType(vm.state)" :bordered="false">
              {{ vmStateLabel(vm.state) }}
            </n-tag>
          </div>

          <div class="vm-meta">
            <span>{{ vm.processorCount }} vCPU</span>
            <span>{{ formatMB(vm.memoryStartupMB) }}</span>
            <span class="vm-ip">{{ ipText(vm) }}</span>
          </div>

          <div class="vm-cred">
            <template v-if="credentialsOf(vm)">
              <span class="cred-label">已保存账号</span>
              <span class="cred-user">
                {{ credentialsOf(vm)?.domain ? `${credentialsOf(vm)?.domain}\\` : "" }}{{
                  credentialsOf(vm)?.username
                }}
              </span>
            </template>
            <template v-else>
              <span class="cred-label muted">首次连接后可记住账号密码，下次自动登录</span>
            </template>
          </div>

          <div class="vm-card-foot">
            <n-button
              size="small"
              :type="vm.state === 'Running' ? 'primary' : 'default'"
              :disabled="vm.state !== 'Running'"
              @click.stop="openSession(vm)"
            >
              <template #icon><TvOutline /></template>
              {{ sessionStore.byVM(vm.name) ? "返回桌面" : "打开桌面" }}
            </n-button>
            <n-button size="small" quaternary @click.stop="openCredential(vm)">
              <template #icon><KeyOutline /></template>
              账号
            </n-button>
            <span v-if="sessionStore.byVM(vm.name)" class="opened-badge">
              {{ sessionStore.statuses[sessionStore.byVM(vm.name)!.id]?.connected ? "已连接" : "已打开" }}
            </span>
            <span v-else-if="vm.state !== 'Running'" class="off-hint">需要先启动虚拟机</span>
          </div>
        </div>
      </div>

      <div class="tips-card">
        <div class="tips-title">使用提示</div>
        <div class="tips-grid">
          <div>可直接把本机文件拖进远程桌面，或复制文件后在窗口里按 Ctrl+V，再在虚拟机里粘贴保存。</div>
          <div>「剪贴板同步」打开后，本机与虚拟机之间的文字复制会自动互通。</div>
          <div>全屏只显示虚拟机桌面，并会自动调整远端分辨率；移动鼠标到顶部可退出全屏。</div>
          <div>Windows 键、Alt+Tab、Ctrl+Alt+Del 会被本机系统截获；打开远程桌面后用工具栏「组合键」发送，全屏时按 Ctrl+Alt+Shift+K。</div>
          <div>右下角的悬浮点列出所有已打开的会话，切换页面后仍可随时返回。</div>
        </div>
      </div>

      <n-modal
        v-model:show="showCredential"
        preset="card"
        :title="credVM ? `账号密码 · ${credVM.name}` : '账号密码'"
        style="width: 440px; max-width: calc(100vw - 32px)"
      >
        <n-form label-placement="top" size="small">
          <n-form-item label="用户名">
            <n-input v-model:value="credForm.username" placeholder="虚拟机里的 Windows 账号" />
          </n-form-item>
          <n-form-item label="密码">
            <n-input
              v-model:value="credForm.password"
              type="password"
              show-password-on="click"
              :placeholder="credHasSaved ? '已保存，留空则保持不变' : '账号密码'"
              @keyup.enter="saveCredential"
            />
          </n-form-item>
          <n-form-item label="域（可选）">
            <n-input v-model:value="credForm.domain" placeholder="本地账号留空" />
          </n-form-item>
        </n-form>
        <n-alert type="info" :show-icon="true">
          密码使用 Windows DPAPI 以本机范围加密后保存在管理服务本机，不会写进虚拟机配置；
          开机后台服务也能使用它自动登录，下次打开这台虚拟机时不需要再输入。
        </n-alert>
        <template #footer>
          <n-space justify="end">
            <n-button
              v-if="credHasSaved"
              size="small"
              tertiary
              type="error"
              :loading="credSaving"
              @click="clearCredential"
            >
              删除已保存
            </n-button>
            <n-button size="small" @click="showCredential = false">取消</n-button>
            <n-button size="small" type="primary" :loading="credSaving" @click="saveCredential">
              保存
            </n-button>
          </n-space>
        </template>
      </n-modal>
    </template>
  </div>
</template>

<style scoped>
.console-page {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.console-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.toolbar-stats {
  display: flex;
  align-items: center;
  gap: 16px;
  font-size: 12px;
  color: var(--muted);
  flex-wrap: wrap;
}

.stat-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.stat-item.sessions {
  color: var(--primary, #4f8cff);
}

.stat-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #7e879c;
}

.stat-dot.running {
  background: #49c78b;
}

.stat-dot.off {
  background: #7e879c;
}

.grid-loading,
.empty-state {
  min-height: 220px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--muted);
  font-size: 13px;
  border: 1px dashed var(--border);
  border-radius: 12px;
}

.empty-hint {
  font-size: 12px;
  opacity: 0.7;
}

.vm-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(268px, 1fr));
  gap: 12px;
}

.vm-card {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px 15px;
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: 12px;
  cursor: pointer;
  transition: border-color var(--dur-fast, 0.15s) ease, transform var(--dur-fast, 0.15s) ease,
    box-shadow var(--dur-fast, 0.15s) ease;
}

.vm-card:hover {
  border-color: var(--primary, #4f8cff);
  transform: translateY(-1px);
  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.18);
}

.vm-card.off {
  opacity: 0.78;
}

.vm-thumb {
  position: relative;
  width: 100%;
  aspect-ratio: 1 / 1;
  border-radius: 9px;
  overflow: hidden;
  background: #0b0e13;
  border: 1px solid var(--border-soft);
}

.vm-thumb img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.vm-thumb.empty {
  display: flex;
  align-items: center;
  justify-content: center;
  border-style: dashed;
}

.vm-thumb.off img {
  filter: grayscale(1);
  opacity: 0.72;
}

.vm-thumb-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 12px;
  color: var(--muted);
  font-size: 11px;
  text-align: center;
}

.vm-thumb-time {
  position: absolute;
  left: 8px;
  bottom: 8px;
  padding: 2px 6px;
  border-radius: 4px;
  background: rgba(0, 0, 0, 0.58);
  color: #fff;
  font-size: 10px;
  line-height: 1.5;
  backdrop-filter: blur(4px);
}

.vm-card.opened {
  border-color: rgba(79, 140, 255, 0.55);
}

.vm-card-head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.vm-state-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #7e879c;
  flex: none;
}

.vm-state-dot.Running {
  background: #49c78b;
}

.vm-state-dot.Paused {
  background: #5aa9ff;
}

.vm-state-dot.Saved {
  background: #e0a95e;
}

.vm-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-strong);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  flex: 1;
}

.vm-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 11.5px;
  color: var(--muted);
  flex-wrap: wrap;
}

.vm-ip {
  font-variant-numeric: tabular-nums;
  color: var(--text-2);
}

.vm-cred {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  min-height: 18px;
}

.cred-label {
  color: var(--muted);
}

.cred-label.muted {
  opacity: 0.8;
}

.cred-user {
  color: var(--text-2);
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.vm-card-foot {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 2px;
}

.opened-badge {
  font-size: 10.5px;
  color: var(--primary, #4f8cff);
}

.off-hint {
  font-size: 10.5px;
  color: var(--muted);
}

.tips-card {
  padding: 12px 15px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--panel-soft, rgba(255, 255, 255, 0.02));
}

.tips-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-strong);
  margin-bottom: 6px;
}

.tips-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 4px 18px;
  font-size: 11.5px;
  color: var(--muted);
  line-height: 1.7;
}
</style>
