/**
 * 文件浏览器的网格布局与框选计算。
 *
 * 这些是纯函数：给定总数、滚动位置、视口尺寸，算出该渲染哪一段；给定矩形
 * 集合与框选范围，算出命中哪些路径。抽出来的目的不只是减小 FilesPage，
 * 更是让「虚拟滚动窗口」「Shift 连选」「框选命中」这三件事能被单测覆盖——
 * 它们都是靠鼠标和滚动条才能观察到的行为，靠点界面回归太贵。
 */

export const GRID_GAP = 2;
export const GRID_PAD = 8;
export const TILE_HEIGHT = 94;
export const GRID_MIN_TILE = 96;

export interface GridWindow {
  columns: number;
  start: number;
  end: number;
  top: number;
  bottom: number;
}

export interface Viewport {
  width: number;
  height: number;
}

/**
 * 计算虚拟滚动窗口：按视口宽度算列数，按滚动位置上下各多渲染几行，
 * 避免快速滚动时出现空白。
 */
export function gridWindow(total: number, scroll: number, viewport: Viewport): GridWindow {
  const width = viewport.width || 600;
  const columns = Math.max(
    1,
    Math.floor((width - GRID_PAD * 2 + GRID_GAP) / (GRID_MIN_TILE + GRID_GAP)),
  );
  const rowHeight = TILE_HEIGHT + GRID_GAP;
  const rows = Math.ceil(total / columns);
  const offset = Math.max(0, scroll - GRID_PAD);
  const first = Math.max(0, Math.floor(offset / rowHeight) - 2);
  const visible = Math.ceil((viewport.height || 600) / rowHeight) + 4;
  const last = Math.min(rows, first + visible);
  return {
    columns,
    start: Math.min(total, first * columns),
    end: Math.min(total, last * columns),
    top: first * rowHeight,
    bottom: Math.max(0, (rows - last) * rowHeight),
  };
}

/** Shift 连选：返回从 from 到 to（含两端）的路径，顺序与列表一致。 */
export function rangeSelection(paths: string[], from: number, to: number): string[] {
  const start = Math.max(0, Math.min(from, to));
  const end = Math.min(paths.length - 1, Math.max(from, to));
  if (start > end) return [];
  return paths.slice(start, end + 1);
}

export interface Rect {
  path: string;
  left: number;
  top: number;
  right: number;
  bottom: number;
}

export interface Box {
  left: number;
  top: number;
  width: number;
  height: number;
}

/** 框选命中：返回与选框相交的路径，去重后保持输入顺序。 */
export function marqueeHits(box: Box, tiles: Rect[]): string[] {
  const bottom = box.top + box.height;
  const right = box.left + box.width;
  const hits: string[] = [];
  const seen = new Set<string>();
  for (const tile of tiles) {
    if (tile.right < box.left || tile.left > right || tile.bottom < box.top || tile.top > bottom) continue;
    if (seen.has(tile.path)) continue;
    seen.add(tile.path);
    hits.push(tile.path);
  }
  return hits;
}
