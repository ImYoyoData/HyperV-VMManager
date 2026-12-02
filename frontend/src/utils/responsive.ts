// 响应式断点与表格适配工具。
//
// 关键约定：窄屏（手机 / 小平板）上不能保留固定的左右列，否则固定的
// 操作列会吃掉大部分可见宽度，中间内容几乎看不到。这里提供统一的
// isNarrow() 判断和表格列裁剪函数，页面在窗口尺寸变化时切换到简化列集。

import { onBeforeUnmount, onMounted, ref, type Ref } from "vue";
import type { DataTableColumns } from "naive-ui";

/** 小于该宽度视为手机竖屏 / 窄窗口。 */
export const MOBILE_MAX = 720;
/** 平板 / 窄笔记本：需要隐藏次要列，但不至于变成卡片。 */
export const TABLET_MAX = 1080;

export type ViewportClass = "mobile" | "tablet" | "desktop";

function classify(width: number): ViewportClass {
  if (width <= MOBILE_MAX) return "mobile";
  if (width <= TABLET_MAX) return "tablet";
  return "desktop";
}

/**
 * 监听视口宽度，返回当前断点。
 * 用 matchMedia 而不是 resize，避免频繁触发重排计算。
 */
export function useViewport(): { view: Ref<ViewportClass>; width: Ref<number> } {
  const width = ref(typeof window === "undefined" ? 1440 : window.innerWidth);
  const view = ref<ViewportClass>(classify(width.value));

  let frame = 0;
  const onResize = () => {
    if (frame) return;
    frame = window.requestAnimationFrame(() => {
      frame = 0;
      width.value = window.innerWidth;
      view.value = classify(width.value);
    });
  };

  onMounted(() => window.addEventListener("resize", onResize, { passive: true }));
  onBeforeUnmount(() => {
    window.removeEventListener("resize", onResize);
    if (frame) window.cancelAnimationFrame(frame);
  });

  return { view, width };
}

/** 某列是否只在大屏显示（窄屏时裁掉）。 */
export interface ResponsiveColumnOptions {
  /** 在手机上隐藏。 */
  hideOnMobile?: boolean;
  /** 在手机和平板上隐藏。 */
  hideOnTablet?: boolean;
}

const responsiveMeta = new WeakMap<object, ResponsiveColumnOptions>();

/** 给列标记响应式策略。 */
export function responsive<T extends { key?: string | number }>(
  column: T,
  options: ResponsiveColumnOptions
): T {
  responsiveMeta.set(column as object, options);
  return column;
}

/**
 * 按当前断点裁剪列，并去掉所有 fixed。
 * fixed 列在窄屏上会把内容挤压到几乎不可见，因此窄屏一律取消固定。
 */
export function adaptColumns<T>(
  columns: DataTableColumns<T>,
  view: ViewportClass
): DataTableColumns<T> {
  const narrow = view !== "desktop";
  const out: DataTableColumns<T> = [];
  for (const column of columns) {
    const meta = responsiveMeta.get(column as object);
    if (meta) {
      if (view === "mobile" && meta.hideOnMobile) continue;
      if (view !== "desktop" && meta.hideOnTablet) continue;
    }
    if (narrow && "fixed" in column && column.fixed) {
      const { fixed: _fixed, ...rest } = column as unknown as Record<string, unknown>;
      out.push(rest as never);
      continue;
    }
    out.push(column);
  }
  return out;
}

/** 表格横向滚动最小宽度：窄屏不设下限，交给表格自动布局。 */
export function tableScrollX(view: ViewportClass, desktopWidth: number): number | undefined {
  if (view === "mobile") return undefined;
  if (view === "tablet") return Math.min(desktopWidth, MOBILE_MAX + 40);
  return desktopWidth;
}

/** 手机上的分页数量更小，避免一屏塞太多行。 */
export function pageSizeForView(view: ViewportClass): number {
  return view === "mobile" ? 10 : 20;
}
