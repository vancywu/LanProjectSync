import { computed, ref } from "vue";
import type { FileEntry } from "../api";
import { marqueeHits, rangeSelection, type Box, type Rect } from "../lib/grid";

export type ExplorerSide = "local" | "remote";

/**
 * 文件浏览器的选择状态：单击/连选/框选，以及"当前活动面板"。
 *
 * 左右两侧共享同一套规则（锚点、上一次点击、框选起点），差别只在各自的
 * 选择数组；把状态和规则放一起，页面就只剩"选中之后做什么"。
 */
export function useExplorerSelection(ctx: {
  entries: (side: ExplorerSide) => FileEntry[];
  listEl: (side: ExplorerSide) => HTMLElement | null;
}) {
  const activeSide = ref<ExplorerSide>("local");
  const localSelection = ref<string[]>([]);
  const remoteSelection = ref<string[]>([]);
  const marqueeBox = ref<Box | null>(null);
  let marqueeState: { side: ExplorerSide; startX: number; startY: number; base: string[] } | null =
    null;
  const last = { local: -1, remote: -1 };
  const anchor = { local: -1, remote: -1 };

  function selectionOf(side: ExplorerSide) {
    return side === "local" ? localSelection : remoteSelection;
  }

  /** 切目录后清空选择并重置锚点，避免连选跨越两个目录。 */
  function reset(side: ExplorerSide) {
    selectionOf(side).value = [];
    last[side] = -1;
    anchor[side] = -1;
  }

  function selectEntry(side: ExplorerSide, index: number, event: MouseEvent) {
    activeSide.value = side;
    const selected = selectionOf(side);
    const all = ctx.entries(side).map((entry) => entry.path);
    if (!all.length) return;
    if (event.shiftKey && last[side] >= 0) {
      selected.value = rangeSelection(all, last[side], index);
    } else if (event.ctrlKey || event.metaKey) {
      selected.value = selected.value.includes(all[index])
        ? selected.value.filter((path) => path !== all[index])
        : [...selected.value, all[index]];
    } else {
      selected.value = [all[index]];
    }
    last[side] = index;
    if (!event.shiftKey) anchor[side] = index;
  }

  /** 键盘上下/Home/End：返回目标下标，滚动交给页面（页面才知道视口尺寸）。 */
  function selectRange(side: ExplorerSide, index: number, extend = false): number | null {
    const entries = ctx.entries(side);
    if (!entries.length) return null;
    const target = Math.max(0, Math.min(entries.length - 1, index));
    const selection = selectionOf(side);
    if (extend && anchor[side] >= 0) {
      selection.value = rangeSelection(
        entries.map((entry) => entry.path),
        anchor[side],
        target,
      );
    } else {
      selection.value = [entries[target].path];
      anchor[side] = target;
    }
    last[side] = target;
    activeSide.value = side;
    return target;
  }

  function selectAll(side: ExplorerSide) {
    activeSide.value = side;
    selectionOf(side).value = ctx.entries(side).map((entry) => entry.path);
  }

  function startMarquee(event: MouseEvent, side: ExplorerSide) {
    if (event.button !== 0) return;
    const target = event.target as HTMLElement | null;
    if (!target || target.closest(".exp-tile, button, input, select, label, .pane-empty-state"))
      return;
    const list = ctx.listEl(side);
    if (!list) return;
    const rect = list.getBoundingClientRect();
    if (event.clientX > rect.right - 16 || event.clientY > rect.bottom - 16) return;
    activeSide.value = side;
    const additive = event.ctrlKey || event.metaKey;
    const current = selectionOf(side);
    marqueeState = {
      side,
      startX: event.clientX,
      startY: event.clientY,
      base: additive ? [...current.value] : [],
    };
    if (!additive) current.value = [];
    marqueeBox.value = { left: event.clientX, top: event.clientY, width: 0, height: 0 };
    window.addEventListener("mousemove", moveMarquee);
    window.addEventListener("mouseup", endMarquee, { once: true });
    event.preventDefault();
  }

  function moveMarquee(event: MouseEvent) {
    if (!marqueeState) return;
    const { side, startX, startY, base } = marqueeState;
    const left = Math.min(startX, event.clientX);
    const top = Math.min(startY, event.clientY);
    const width = Math.abs(event.clientX - startX);
    const height = Math.abs(event.clientY - startY);
    marqueeBox.value = { left, top, width, height };
    const list = ctx.listEl(side);
    if (!list) return;
    const tiles: Rect[] = [];
    list.querySelectorAll<HTMLElement>(".exp-tile[data-path]").forEach((tile) => {
      const path = tile.dataset.path;
      if (!path) return;
      const rect = tile.getBoundingClientRect();
      tiles.push({ path, left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom });
    });
    const hits = marqueeHits({ left, top, width, height }, tiles);
    selectionOf(side).value = Array.from(new Set([...base, ...hits]));
  }

  function endMarquee() {
    marqueeState = null;
    marqueeBox.value = null;
    window.removeEventListener("mousemove", moveMarquee);
  }

  const activePaths = computed(() =>
    activeSide.value === "local" ? localSelection.value : remoteSelection.value,
  );

  return {
    activeSide,
    localSelection,
    remoteSelection,
    marqueeBox,
    activePaths,
    selectionOf,
    reset,
    selectEntry,
    selectRange,
    selectAll,
    startMarquee,
    moveMarquee,
    endMarquee,
  };
}
