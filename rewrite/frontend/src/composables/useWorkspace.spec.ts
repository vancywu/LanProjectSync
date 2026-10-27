import { effectScope } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useWorkspace } from "./useWorkspace";

// useWorkspace 在组件 scope 注册 onScopeDispose / watch；测试里给一个真实 scope 才不报 Vue 警告。
const scopes: { stop: () => void }[] = [];

function makeWorkspace() {
  const notify = vi.fn();
  const setPage = vi.fn();
  const scope = effectScope();
  const ws = scope.run(() => useWorkspace(notify, setPage))!;
  scopes.push(scope);
  return { ws, notify, setPage };
}

describe("useWorkspace 标签页与导航", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  afterEach(() => {
    while (scopes.length) scopes.pop()!.stop();
  });

  it("默认只有一个连接中心标签", () => {
    const { ws } = makeWorkspace();
    expect(ws.tabs.value).toHaveLength(1);
    expect(ws.activeId.value).toBe("center");
    expect(ws.activeTab.value.kind).toBe("center");
  });

  it("打开工具页会新建标签、激活并把页面切过去", () => {
    const { ws, setPage } = makeWorkspace();
    const tab = ws.openUtility("files");
    expect(ws.tabs.value).toHaveLength(2);
    expect(ws.activeId.value).toBe(tab.id);
    expect(tab.title).toBe("文件管理");
    expect(setPage).toHaveBeenCalledWith("files");
  });

  it("重复打开同一个工具页只复用，不新增", () => {
    const { ws } = makeWorkspace();
    const first = ws.openUtility("history");
    const second = ws.openUtility("history");
    expect(second.id).toBe(first.id);
    expect(ws.tabs.value).toHaveLength(2);
  });

  it("activate 切到存在的标签，忽略不存在的 id", () => {
    const { ws, setPage } = makeWorkspace();
    const files = ws.openUtility("files");
    ws.activate("center");
    expect(ws.activeId.value).toBe("center");
    expect(setPage).toHaveBeenLastCalledWith("center");
    ws.activate("not-there");
    expect(ws.activeId.value).toBe("center");
    ws.activate(files.id);
    expect(ws.activeId.value).toBe(files.id);
  });

  it("cycle 在标签之间循环，越界回绕", () => {
    const { ws } = makeWorkspace();
    ws.openUtility("files");
    ws.openUtility("settings");
    ws.activate("center");
    ws.cycle(1);
    expect(ws.activeTab.value.kind).toBe("files");
    ws.cycle(1);
    expect(ws.activeTab.value.kind).toBe("settings");
    ws.cycle(1);
    expect(ws.activeTab.value.kind).toBe("center");
    ws.cycle(-1);
    expect(ws.activeTab.value.kind).toBe("settings");
  });

  it("terminalTabs 只包含终端标签", () => {
    const { ws } = makeWorkspace();
    ws.openUtility("files");
    expect(ws.terminalTabs.value).toHaveLength(0);
  });

  it("没有终端也没有挂起会话时 focusTerminal 返回 false", () => {
    const { ws } = makeWorkspace();
    expect(ws.focusTerminal()).toBe(false);
  });

  it("快捷命令与设置可持久化", () => {
    const { ws } = makeWorkspace();
    expect(Array.isArray(ws.quickCommands.value)).toBe(true);
    ws.settings.fontSize = 15;
    ws.saveSettings();
    expect(localStorage.length).toBeGreaterThan(0);
  });
});
