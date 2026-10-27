import { describe, expect, it } from "vitest";
import type { SuspendedTerminal, WorkspaceTab } from "../composables/useWorkspace";
import {
  MAX_TAB_PANES,
  MAX_TERMINAL_TABS,
  MAX_WEBGL_PANES,
  allPanesEnded,
  suspendedContextText,
  terminalConnectionLabel,
  terminalConnectionTone,
  terminalContextText,
  terminalFlagText,
  terminalStateText,
  terminalTone,
  uniqueTerminalName,
} from "./terminal";

function makeTab(patch: Partial<WorkspaceTab> = {}): WorkspaceTab {
  return {
    id: "t1",
    kind: "terminal",
    title: "终端 1",
    panes: [],
    activePane: "",
    layout: "row",
    ratio: 0.5,
    status: "idle",
    message: "",
    maximized: false,
    createdAt: 0,
    ...patch,
  } as WorkspaceTab;
}

const pane = (state: string) => ({ id: "p1", state }) as never;

describe("上限常量", () => {
  it("与 README 描述的限制一致", () => {
    expect(MAX_TERMINAL_TABS).toBe(8);
    expect(MAX_TAB_PANES).toBe(4);
    expect(MAX_WEBGL_PANES).toBe(6);
  });
});

describe("uniqueTerminalName", () => {
  it("名字没被占用时原样返回", () => {
    expect(uniqueTerminalName("机台 A", [])).toBe("机台 A");
    expect(uniqueTerminalName("机台 A", ["机台 B"])).toBe("机台 A");
  });

  it("空名字回落成“终端”", () => {
    expect(uniqueTerminalName("   ", [])).toBe("终端");
  });

  it("压缩连续空白并截断到 80 字符", () => {
    expect(uniqueTerminalName("  机台   A  ", [])).toBe("机台 A");
    expect(uniqueTerminalName("x".repeat(120), []).length).toBe(80);
  });

  it("重名时追加序号，序号递增而不是嵌套", () => {
    expect(uniqueTerminalName("机台 A", ["机台 A"])).toBe("机台 A · 2");
    expect(uniqueTerminalName("机台 A", ["机台 A", "机台 A · 2"])).toBe("机台 A · 3");
    expect(uniqueTerminalName("机台 A · 2", ["机台 A · 2"])).toBe("机台 A · 3");
  });

  it("比较时忽略大小写", () => {
    expect(uniqueTerminalName("Dev", ["dev"])).toBe("Dev · 2");
  });
});

describe("allPanesEnded", () => {
  it("没有 pane 时不算结束", () => {
    expect(allPanesEnded({ panes: [] } as never)).toBe(false);
  });

  it("running 或 suspended 都算未结束", () => {
    expect(allPanesEnded({ panes: [pane("running")] } as never)).toBe(false);
    expect(allPanesEnded({ panes: [pane("suspended")] } as never)).toBe(false);
    expect(allPanesEnded({ panes: [pane("exited")] } as never)).toBe(true);
    expect(allPanesEnded({ panes: [pane("exited"), pane("failed")] } as never)).toBe(true);
  });
});

describe("terminalTone / terminalStateText / terminalFlagText", () => {
  it("挂起优先", () => {
    const t = makeTab({ status: "suspended", panes: [pane("running")] });
    expect(terminalTone(t)).toBe("sleeping");
    expect(terminalStateText(t)).toBe("已挂起");
  });

  it("等待授权 covers requesting 与 waiting", () => {
    expect(terminalTone(makeTab({ status: "requesting" }))).toBe("waiting");
    expect(terminalStateText(makeTab({ status: "waiting" }))).toBe("等待授权");
    expect(terminalFlagText(makeTab({ status: "requesting" }))).toBe("申请中");
  });

  it("被拒绝与连接异常归到 error 色调", () => {
    expect(terminalTone(makeTab({ status: "rejected" }))).toBe("error");
    expect(terminalStateText(makeTab({ status: "rejected" }))).toBe("授权被拒绝");
    expect(terminalStateText(makeTab({ status: "error" }))).toBe("连接异常");
  });

  it("pane 全部结束 → idle / 已结束", () => {
    const t = makeTab({ panes: [pane("exited")] });
    expect(terminalTone(t)).toBe("idle");
    expect(terminalStateText(t)).toBe("已结束");
  });

  it("有运行中的 pane → running", () => {
    const t = makeTab({ panes: [pane("running")] });
    expect(terminalTone(t)).toBe("running");
    expect(terminalStateText(t)).toBe("运行中");
  });

  it("没有 pane 时状态是待启动", () => {
    expect(terminalTone(makeTab())).toBe("idle");
    expect(terminalStateText(makeTab())).toBe("待启动");
  });
});

describe("connection label 与 tone", () => {
  it("挂起显示已挂起且是 muted", () => {
    const t = makeTab({ status: "suspended" });
    expect(terminalConnectionLabel(t, true)).toBe("已挂起");
    expect(terminalConnectionTone(t, true)).toBe("muted");
  });

  it("运行中的 pane 在线时是已连接", () => {
    const t = makeTab({ panes: [pane("running")] });
    expect(terminalConnectionLabel(t, true)).toBe("已连接");
    expect(terminalConnectionLabel(t, false)).toBe("终端运行中");
    expect(terminalConnectionTone(t, true)).toBe("online");
    expect(terminalConnectionTone(t, false)).toBe("muted");
  });

  it("pane 全部结束时 muted", () => {
    const t = makeTab({ panes: [pane("exited")] });
    expect(terminalConnectionLabel(t, true)).toBe("会话已结束");
    expect(terminalConnectionTone(t, true)).toBe("muted");
  });
});

describe("context 文本", () => {
  it("终端上下文跳过与标题重复的项", () => {
    const t = makeTab({
      title: "机台 A",
      host: { name: "机台 A", address: "192.168.3.11" },
      projectName: "工程",
      dir: "C:/work",
    } as never);
    expect(terminalContextText(t)).toContain("工程");
    expect(terminalContextText(t)).toContain("C:/work");
  });

  it("挂起条目带上会话数量", () => {
    const entry = {
      title: "机台 A",
      host: { name: "机台 A", address: "192.168.3.11" },
      projectName: "工程",
      dir: "C:/work",
      panes: [{}, {}],
    } as unknown as SuspendedTerminal;
    expect(suspendedContextText(entry)).toBe("工程 · C:/work · 2 个会话");
  });
});
