import { afterEach, describe, expect, it, vi } from "vitest";
import * as api from "./api";

const bridge = () => window.go!.main.App;

afterEach(() => {
  delete (window as { go?: unknown }).go;
  delete (window as { runtime?: unknown }).runtime;
  vi.unstubAllGlobals();
});

describe("api 对外契约", () => {
  it("导出的函数集合与参数个数保持稳定", () => {
    const surface = Object.entries(api)
      .filter(([, value]) => typeof value === "function")
      .map(([name, value]) => name + "/" + (value as (...args: unknown[]) => unknown).length)
      .sort();
    expect(surface).toMatchSnapshot();
  });
});

describe("桌面桥接优先，浏览器回退", () => {
  it("state 走桥接", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    (window as { go?: unknown }).go = { main: { App: { State: async () => ({ name: "桥接" }) } } };
    await expect(api.state()).resolves.toEqual({ name: "桥接" });
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("没有桥接时回退到 /api，并带上令牌头", async () => {
    const fetchSpy = vi.fn(async () => ({ ok: true, status: 200, text: async () => JSON.stringify({ name: "浏览器" }) }));
    vi.stubGlobal("fetch", fetchSpy);
    await expect(api.state()).resolves.toEqual({ name: "浏览器" });
    const [path, init] = fetchSpy.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/state");
    expect((init.headers as Record<string, string>)["X-LPS-Token"]).toBe(sessionStorage.getItem("lps-go-token") || "");
    expect(init.method).toBe("GET");
  });

  it("带 body 的调用用 POST", async () => {
    const fetchSpy = vi.fn(async () => ({ ok: true, status: 200, text: async () => "{}" }));
    vi.stubGlobal("fetch", fetchSpy);
    await api.action({ action: "refresh" });
    const [path, init] = fetchSpy.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/action");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ action: "refresh" });
  });

  it("非 2xx 时抛出服务端错误文案", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: false, status: 500, text: async () => JSON.stringify({ error: "端口被占用" }) })));
    await expect(api.logs()).rejects.toThrow("端口被占用");
  });

  it("没有 error 字段时给通用文案", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: false, status: 500, text: async () => "{}" })));
    await expect(api.logs()).rejects.toThrow("操作失败");
  });

  it("查询参数做 URL 编码", async () => {
    const fetchSpy = vi.fn(async () => ({ ok: true, status: 200, text: async () => JSON.stringify({ entries: [] }) }));
    vi.stubGlobal("fetch", fetchSpy);
    await api.localFiles("C:/工作 目录");
    const [path] = fetchSpy.mock.calls[0] as unknown as [string];
    expect(path).toBe("/api/fs/local?path=" + encodeURIComponent("C:/工作 目录"));
  });
});

describe("剪贴板与事件订阅", () => {
  it("优先用桌面剪贴板", async () => {
    (window as { runtime?: unknown }).runtime = {
      ClipboardGetText: async () => "桌面",
      ClipboardSetText: async () => true,
    };
    await expect(api.readLocalClipboard()).resolves.toBe("桌面");
    await expect(api.writeLocalClipboard("x")).resolves.toBeUndefined();
  });

  it("桌面写入失败时报错", async () => {
    (window as { runtime?: unknown }).runtime = { ClipboardSetText: async () => false };
    await expect(api.writeLocalClipboard("x")).rejects.toThrow("无法写入本机剪贴板");
  });

  it("subscribe 在桌面模式下转给 EventsOn", () => {
    const off = vi.fn();
    const on = vi.fn(() => off);
    (window as { runtime?: unknown }).runtime = { EventsOn: on };
    const stop = api.subscribe(() => {});
    expect(on).toHaveBeenCalledWith("state", expect.any(Function));
    stop();
    expect(off).toHaveBeenCalledOnce();
  });
});

describe("桥接方法逐个直通", () => {
  it("action 与 files 都走桥接", async () => {
    const Action = vi.fn(async () => undefined);
    const Files = vi.fn(async () => ({ rows: [], total: 0 }));
    (window as { go?: unknown }).go = { main: { App: { Action, Files } } };
    await api.action({ action: "start" });
    await api.files("job-1", 2);
    expect(Action).toHaveBeenCalledWith({ action: "start" });
    expect(Files).toHaveBeenCalledWith("job-1", 2);
    expect(bridge).toBeTypeOf("function");
  });
});
