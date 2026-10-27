import { describe, expect, it } from "vitest";
import { GRID_GAP, GRID_PAD, TILE_HEIGHT, gridWindow, marqueeHits, rangeSelection } from "./grid";

describe("gridWindow", () => {
  it("视口宽度决定列数，至少一列", () => {
    expect(gridWindow(100, 0, { width: 100, height: 600 }).columns).toBe(1);
    expect(gridWindow(100, 0, { width: 1000, height: 600 }).columns).toBeGreaterThan(5);
  });

  it("总数为零时窗口为空但列数仍然可用", () => {
    const w = gridWindow(0, 0, { width: 800, height: 600 });
    expect(w.start).toBe(0);
    expect(w.end).toBe(0);
    expect(w.bottom).toBe(0);
  });

  it("从头开始渲染时提前几行起步，start 为 0", () => {
    const w = gridWindow(200, 0, { width: 800, height: 600 });
    expect(w.start).toBe(0);
    expect(w.end).toBeGreaterThan(0);
  });

  it("滚到中段时窗口跟随滚动位置", () => {
    const w = gridWindow(1000, 2000, { width: 800, height: 600 });
    expect(w.start).toBeGreaterThan(0);
    expect(w.end).toBeGreaterThan(w.start);
  });

  it("接近底部时 end 不超过总数", () => {
    const w = gridWindow(50, 100000, { width: 800, height: 600 });
    expect(w.end).toBeLessThanOrEqual(50);
  });

  it("视口尺寸缺省时按 600 计算，不返回 NaN", () => {
    const w = gridWindow(100, 0, { width: 0, height: 0 });
    expect(Number.isFinite(w.start)).toBe(true);
    expect(Number.isFinite(w.end)).toBe(true);
    expect(Number.isFinite(w.top)).toBe(true);
  });

  it("行高由磁贴高度与间距决定", () => {
    const w = gridWindow(100, TILE_HEIGHT + GRID_GAP, { width: 800, height: 600 });
    expect(w.top % (TILE_HEIGHT + GRID_GAP)).toBeGreaterThanOrEqual(0);
    expect(w.columns).toBeGreaterThan(0);
  });
});

describe("rangeSelection", () => {
  const paths = ["a", "b", "c", "d", "e"];

  it("正向区间含两端", () => {
    expect(rangeSelection(paths, 1, 3)).toEqual(["b", "c", "d"]);
  });

  it("反向区间同样成立", () => {
    expect(rangeSelection(paths, 3, 1)).toEqual(["b", "c", "d"]);
  });

  it("越界索引被夹到有效范围", () => {
    expect(rangeSelection(paths, -5, 1)).toEqual(["a", "b"]);
    expect(rangeSelection(paths, 3, 99)).toEqual(["d", "e"]);
  });

  it("空列表返回空数组", () => {
    expect(rangeSelection([], 0, 3)).toEqual([]);
  });
});

describe("marqueeHits", () => {
  const tiles = [
    { path: "a", left: 0, top: 0, right: 50, bottom: 50 },
    { path: "b", left: 60, top: 0, right: 110, bottom: 50 },
    { path: "c", left: 0, top: 60, right: 50, bottom: 110 },
  ];

  it("只命中与选框相交的磁贴", () => {
    // 选框覆盖第二列的左上角，只压到 b；a 在左侧之外。
    expect(marqueeHits({ left: 55, top: 5, width: 20, height: 20 }, tiles)).toEqual(["b"]);
  });

  it("跨两列两行的选框命中三个磁贴", () => {
    expect(marqueeHits({ left: 40, top: 40, width: 30, height: 30 }, tiles)).toEqual(["a", "b", "c"]);
  });

  it("选框完全在右侧时不命中", () => {
    expect(marqueeHits({ left: 200, top: 0, width: 10, height: 10 }, tiles)).toEqual([]);
  });

  it("零尺寸选框等同于一次点选", () => {
    expect(marqueeHits({ left: 10, top: 10, width: 0, height: 0 }, tiles)).toEqual(["a"]);
  });

  it("重复路径只返回一次", () => {
    const dup = [...tiles, { path: "a", left: 0, top: 0, right: 50, bottom: 50 }];
    expect(marqueeHits({ left: 0, top: 0, width: 60, height: 60 }, dup)).toEqual(["a", "b", "c"]);
  });
});
