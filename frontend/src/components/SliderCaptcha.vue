<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { NIcon } from "naive-ui";
import {
  CheckmarkCircleOutline,
  CloseCircleOutline,
  RefreshOutline,
} from "@vicons/ionicons5";
import { getCaptchaChallenge, verifyCaptcha } from "../api";
import type { CaptchaChallenge } from "../api";

const props = withDefaults(
  defineProps<{
    disabled?: boolean;
    resetKey?: number;
  }>(),
  {
    disabled: false,
    resetKey: 0,
  }
);

const emit = defineEmits<{
  (event: "update:token", value: string): void;
}>();

const challenge = ref<CaptchaChallenge | null>(null);
const loading = ref(false);
const verifying = ref(false);
const error = ref("");
const failed = ref(false);
const token = ref("");
const offset = ref(0);
const dragging = ref(false);
const startX = ref(0);
const startOffset = ref(0);

// 画布和轨道的实际渲染尺寸。窄屏上验证码会被父容器压窄，
// 必须按实际尺寸换算，否则拼图块和背景缺口会错位。
const canvasEl = ref<HTMLElement | null>(null);
const trackEl = ref<HTMLElement | null>(null);
const canvasWidth = ref(0);
const canvasHeight = ref(0);
const trackWidth = ref(0);
const HANDLE_WIDTH = 46;
let resizeObserver: ResizeObserver | undefined;

const maxOffset = computed(() =>
  challenge.value ? Math.max(0, challenge.value.width - challenge.value.pieceSize) : 0
);
// 逻辑坐标（challenge.width × challenge.height）到实际像素的缩放比例。
const scaleX = computed(() => {
  const width = challenge.value?.width ?? 0;
  if (width <= 0 || canvasWidth.value <= 0) return 1;
  return Math.min(1, canvasWidth.value / width);
});
const scaleY = computed(() => {
  const height = challenge.value?.height ?? 0;
  if (height <= 0 || canvasHeight.value <= 0) return 1;
  return Math.min(1, canvasHeight.value / height);
});
const pieceStyle = computed(() => {
  const current = challenge.value;
  if (!current) return {};
  return {
    left: `${offset.value * scaleX.value}px`,
    top: `${current.pieceY * scaleY.value}px`,
    width: `${current.pieceSize * scaleX.value}px`,
    height: `${current.pieceSize * scaleY.value}px`,
  };
});
// 手柄末端按自身宽度夹紧，避免在窄屏上被轨道裁掉。
const handleStyle = computed(() => ({
  left: `${Math.min(offset.value * scaleX.value, Math.max(0, trackWidth.value - HANDLE_WIDTH))}px`,
}));
const progress = computed(() =>
  maxOffset.value > 0 ? (offset.value / maxOffset.value) * 100 : 0
);
const trackText = computed(() => {
  if (loading.value) return "正在加载验证码…";
  if (verifying.value) return "正在验证…";
  if (token.value) return "验证通过";
  if (failed.value) return "验证失败，请重试";
  return "向右拖动滑块拼合图片";
});

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

async function load() {
  if (loading.value) return;
  loading.value = true;
  error.value = "";
  failed.value = false;
  token.value = "";
  offset.value = 0;
  emit("update:token", "");
  try {
    challenge.value = await getCaptchaChallenge();
  } catch (err) {
    challenge.value = null;
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    loading.value = false;
  }
}

function onPointerDown(event: PointerEvent) {
  if (props.disabled || token.value || loading.value || !challenge.value) return;
  const target = event.currentTarget as HTMLElement;
  try {
    target.setPointerCapture(event.pointerId);
  } catch {
    // 某些浏览器或合成事件不支持 pointer capture，不影响拖动逻辑。
  }
  dragging.value = true;
  failed.value = false;
  startX.value = event.clientX;
  startOffset.value = offset.value;
}

function onPointerMove(event: PointerEvent) {
  if (!dragging.value) return;
  // 指针位移是屏幕像素，换算回逻辑坐标后再累加。
  const scale = scaleX.value || 1;
  offset.value = clamp(
    startOffset.value + (event.clientX - startX.value) / scale,
    0,
    maxOffset.value
  );
}

function onPointerUp(event: PointerEvent) {
  if (!dragging.value) return;
  dragging.value = false;
  const target = event.currentTarget as HTMLElement;
  try {
    if (target.hasPointerCapture(event.pointerId)) {
      target.releasePointerCapture(event.pointerId);
    }
  } catch {
    // 忽略不支持的 pointer capture。
  }
  // 只是点了一下滑块，不当作一次验证尝试，避免误消耗挑战。
  if (offset.value < 4) {
    offset.value = 0;
    return;
  }
  void submit();
}

function onPointerCancel() {
  // 被系统手势（侧滑返回、下拉通知栏等）打断时不提交，
  // 否则会把拖动到一半的位置当成答案发出去，必然失败。
  dragging.value = false;
}

function onKeyDown(event: KeyboardEvent) {
  if (props.disabled || token.value || loading.value) return;
  if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
    event.preventDefault();
    const step = event.shiftKey ? 10 : 2;
    offset.value = clamp(
      offset.value + (event.key === "ArrowRight" ? step : -step),
      0,
      maxOffset.value
    );
    return;
  }
  if (event.key === "Enter" && offset.value >= 4) {
    event.preventDefault();
    void submit();
  }
}

async function submit() {
  const current = challenge.value;
  if (!current || verifying.value || token.value) return;
  verifying.value = true;
  error.value = "";
  try {
    const value = await verifyCaptcha(current.id, Math.round(offset.value));
    token.value = value;
    failed.value = false;
    emit("update:token", value);
  } catch (err) {
    failed.value = true;
    error.value = err instanceof Error ? err.message : String(err);
    // 每个挑战只能尝试一次，失败后自动换一张图。
    window.setTimeout(() => {
      void load();
    }, 900);
  } finally {
    verifying.value = false;
  }
}

watch(
  () => props.resetKey,
  () => {
    void load();
  }
);

watch(challenge, () => {
  // 图换掉后尺寸可能变化，重新测量一次实际渲染尺寸。
  void nextTick(measure);
});

function measure() {
  canvasWidth.value = canvasEl.value?.clientWidth ?? 0;
  canvasHeight.value = canvasEl.value?.clientHeight ?? 0;
  trackWidth.value = trackEl.value?.clientWidth ?? 0;
}

onMounted(() => {
  void load();
  void nextTick(measure);
  // 父容器宽度可能随屏幕旋转或侧栏变化，跟随实际尺寸重新换算。
  if (typeof ResizeObserver !== "undefined") {
    resizeObserver = new ResizeObserver(measure);
    if (canvasEl.value) resizeObserver.observe(canvasEl.value);
    if (trackEl.value) resizeObserver.observe(trackEl.value);
  }
  window.addEventListener("resize", measure);
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  window.removeEventListener("resize", measure);
});
</script>

<template>
  <div class="captcha" :class="{ failed, verified: !!token }">
    <div ref="canvasEl" class="captcha-canvas" :style="{ width: `${challenge?.width ?? 320}px` }">
      <div
        v-if="challenge"
        class="captcha-image"
        :style="{ backgroundImage: `url(${challenge.background})` }"
      >
        <img
          v-if="challenge.piece"
          class="captcha-piece"
          :src="challenge.piece"
          :style="pieceStyle"
          alt=""
          draggable="false"
        />
      </div>
      <div v-else class="captcha-placeholder">
        <span>{{ loading ? "正在生成验证码…" : error || "验证码加载失败" }}</span>
        <n-button v-if="!loading" size="tiny" quaternary @click="load">重试</n-button>
      </div>
      <div v-if="verifying" class="captcha-mask">验证中…</div>
    </div>

    <div
      ref="trackEl"
      class="captcha-track"
      :class="{ verified: !!token, failed, disabled: props.disabled }"
      :style="{ width: `${challenge?.width ?? 320}px` }"
    >
      <div class="captcha-track-fill" :style="{ width: `${progress}%` }"></div>
      <div class="captcha-track-text">
        <n-icon v-if="token" :component="CheckmarkCircleOutline" />
        <n-icon v-else-if="failed" :component="CloseCircleOutline" />
        <span>{{ trackText }}</span>
      </div>
      <button
        type="button"
        class="captcha-handle"
        :style="handleStyle"
        :disabled="props.disabled || !!token || loading || !challenge"
        aria-label="拖动滑块完成验证"
        @pointerdown="onPointerDown"
        @pointermove="onPointerMove"
        @pointerup="onPointerUp"
        @pointercancel="onPointerCancel"
        @keydown="onKeyDown"
      >
        <n-icon v-if="token" :component="CheckmarkCircleOutline" />
        <n-icon v-else-if="failed" :component="CloseCircleOutline" />
        <span v-else class="captcha-handle-arrow">›</span>
      </button>
    </div>

    <div class="captcha-foot">
      <span v-if="error && !failed" class="captcha-error">{{ error }}</span>
      <span v-else-if="failed" class="captcha-error">{{ error || "位置不正确，已自动刷新" }}</span>
      <span v-else class="captcha-hint">服务端校验，验证通过后才能登录</span>
      <n-button
        size="tiny"
        quaternary
        :disabled="verifying"
        @click="load"
      >
        <template #icon>
          <n-icon :component="RefreshOutline" />
        </template>
        刷新
      </n-button>
    </div>
  </div>
</template>

<style scoped>
.captcha {
  width: 100%;
  margin: 2px 0 14px;
}

.captcha-canvas {
  position: relative;
  width: 320px;
  max-width: 100%;
  height: 160px;
  border-radius: 10px;
  overflow: hidden;
  border: 1px solid var(--border);
  background: var(--surface-inset);
}

.captcha-image {
  position: absolute;
  inset: 0;
  /* 窄屏上画布会被压窄，必须按 100%×100% 映射，
     否则 background-size: cover 会把缺口横向裁掉，拼图块永远对不上。 */
  background-size: 100% 100%;
  background-position: center;
}

.captcha-piece {
  position: absolute;
  pointer-events: none;
  filter: drop-shadow(0 0 2px rgba(0, 0, 0, 0.45));
  will-change: left;
}

.captcha-placeholder {
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--muted);
  font-size: 12px;
}

.captcha-mask {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(8, 10, 14, 0.4);
  color: #fff;
  font-size: 12.5px;
  backdrop-filter: blur(1px);
}

.captcha-track {
  position: relative;
  width: 320px;
  max-width: 100%;
  height: 40px;
  margin-top: 10px;
  border-radius: 9px;
  background: var(--surface-inset);
  border: 1px solid var(--border);
  overflow: hidden;
  user-select: none;
}

.captcha-track-fill {
  position: absolute;
  inset: 0 auto 0 0;
  background: var(--chip-blue-bg);
  transition: width 0.05s linear;
}

.captcha-track.verified .captcha-track-fill {
  background: var(--ok-bg);
}

.captcha-track.failed {
  border-color: var(--err-border);
  animation: captcha-shake 0.28s ease;
}

.captcha-track-text {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  font-size: 12px;
  color: var(--muted);
  pointer-events: none;
}

.captcha-track.verified .captcha-track-text {
  color: var(--success);
}

.captcha-track.failed .captcha-track-text {
  color: var(--danger);
}

.captcha-handle {
  position: absolute;
  top: -1px;
  width: 46px;
  height: 41px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--panel-strong);
  color: var(--text-strong);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: grab;
  touch-action: none;
  transition: background 0.12s ease, border-color 0.12s ease;
  z-index: 2;
}

.captcha-handle:hover:not(:disabled) {
  background: var(--panel-hover);
  border-color: var(--primary);
}

.captcha-handle:active {
  cursor: grabbing;
}

.captcha-handle:disabled {
  cursor: default;
}

.captcha-track.verified .captcha-handle {
  color: var(--success);
  border-color: var(--ok-border);
  background: var(--ok-surface);
}

.captcha-track.failed .captcha-handle {
  color: var(--danger);
  border-color: var(--err-border);
}

.captcha-handle-arrow {
  font-size: 22px;
  line-height: 1;
  transform: translateY(-1px);
}

.captcha-foot {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 26px;
  margin-top: 4px;
}

.captcha-hint,
.captcha-error {
  flex: 1;
  min-width: 0;
  font-size: 11px;
  color: var(--muted);
}

.captcha-error {
  color: var(--danger);
}

@keyframes captcha-shake {
  0%, 100% { transform: translateX(0); }
  25% { transform: translateX(-4px); }
  75% { transform: translateX(4px); }
}
</style>
