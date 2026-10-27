import { beforeEach, describe, expect, it } from "vitest";
import type { FileEntry } from "../api";
import { useExplorerSelection } from "./useExplorerSelection";

function entry(name: string): FileEntry {
  return { name, dir: false, size: 0, mtime_ns: 0, path: name, sha256: "" } as unknown as FileEntry;
}

function click(init: Partial<MouseEvent> = {}) {
  return { shiftKey: false, ctrlKey: false, metaKey: false, ...init } as MouseEvent;
}

const entries = [entry("a"), entry("b"), entry("c"), entry("d")];

function setup() {
  const sel = useExplorerSelection({
    entries: (side) => (side === "local" ? entries : []),
    listEl: () => null,
  });
  return sel;
}

describe("useExplorerSelection", () => {
  beforeEach(() => {
    // 每个用例重新建实例，避免共享状态。
  });

  it("普通点击只选中一项", () => {
    const sel = setup();
    sel.selectEntry("local", 1, click());
    expect(sel.localSelection.value).toEqual(["b"]);
    expect(sel.activeSide.value).toBe("local");
  });

  it("Ctrl 点击切换单项", () => {
    const sel = setup();
    sel.selectEntry("local", 0, click());
    sel.selectEntry("local", 2, click({ ctrlKey: true }));
    expect(sel.localSelection.value).toEqual(["a", "c"]);
    sel.selectEntry("local", 0, click({ ctrlKey: true }));
    expect(sel.localSelection.value).toEqual(["c"]);
  });

  it("Shift 点击从锚点连选到目标", () => {
    const sel = setup();
    sel.selectEntry("local", 0, click());
    sel.selectEntry("local", 2, click({ shiftKey: true }));
    expect(sel.localSelection.value).toEqual(["a", "b", "c"]);
  });

  it("Shift 连选可以从下往上", () => {
    const sel = setup();
    sel.selectEntry("local", 3, click());
    sel.selectEntry("local", 1, click({ shiftKey: true }));
    expect(sel.localSelection.value).toEqual(["b", "c", "d"]);
  });

  it("切目录后重置选择与锚点", () => {
    const sel = setup();
    sel.selectEntry("local", 0, click());
    sel.reset("local");
    expect(sel.localSelection.value).toEqual([]);
    sel.selectEntry("local", 2, click({ shiftKey: true }));
    // 锚点已清空，Shift 点击退化为普通点击。
    expect(sel.localSelection.value).toEqual(["c"]);
  });

  it("全选当前面板", () => {
    const sel = setup();
    sel.selectAll("local");
    expect(sel.localSelection.value).toEqual(["a", "b", "c", "d"]);
    expect(sel.activeSide.value).toBe("local");
    expect(sel.activePaths.value).toHaveLength(4);
  });

  it("键盘选择返回目标下标并夹到边界", () => {
    const sel = setup();
    expect(sel.selectRange("local", 2)).toBe(2);
    expect(sel.localSelection.value).toEqual(["c"]);
    expect(sel.selectRange("local", 99)).toBe(3);
    expect(sel.selectRange("local", -5)).toBe(0);
  });

  it("空目录时键盘选择返回 null", () => {
    const sel = setup();
    expect(sel.selectRange("remote", 0)).toBeNull();
    expect(sel.remoteSelection.value).toEqual([]);
  });

  it("键盘连选从锚点展开", () => {
    const sel = setup();
    sel.selectRange("local", 1);
    sel.selectRange("local", 3, true);
    expect(sel.localSelection.value).toEqual(["b", "c", "d"]);
  });

  it("框选在列表元素不存在时安全退出", () => {
    const sel = setup();
    const event = {
      button: 0,
      target: { closest: () => null } as unknown as HTMLElement,
      clientX: 10,
      clientY: 10,
      ctrlKey: false,
      metaKey: false,
      preventDefault: () => {},
    } as unknown as MouseEvent;
    expect(() => sel.startMarquee(event, "local")).not.toThrow();
    expect(sel.marqueeBox.value).toBeNull();
  });
});
