import { describe, expect, it, vi } from "vitest";
import { useFileEditor, type EditorIO } from "./useFileEditor";

function makeIO(overrides: Partial<EditorIO> = {}) {
  const io = {
    read: vi.fn(async () => ({ content: "hello", hash: "h1" })),
    write: vi.fn(async () => {}),
    writable: vi.fn(() => true),
    refresh: vi.fn(async () => {}),
    notify: vi.fn(),
    confirm: vi.fn(() => true),
    ...overrides,
  };
  return io;
}

describe("useFileEditor", () => {
  it("打开文件后内容与原始内容一致，初始不是脏状态", async () => {
    const io = makeIO();
    const { editor, dirty, open } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    expect(editor.value?.content).toBe("hello");
    expect(dirty.value).toBe(false);
  });

  it("修改内容后变脏，关闭时若放弃则清空", async () => {
    const io = makeIO();
    const { editor, dirty, open, close } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    editor.value!.content = "changed";
    expect(dirty.value).toBe(true);
    close();
    expect(io.confirm).toHaveBeenCalled();
    expect(editor.value).toBeNull();
  });

  it("放弃修改被拒绝时保持编辑状态", async () => {
    const io = makeIO({ confirm: vi.fn(() => false) });
    const { editor, dirty, open, close } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    editor.value!.content = "changed";
    close();
    expect(dirty.value).toBe(true);
    expect(editor.value).not.toBeNull();
  });

  it("没有改动时保存不写盘", async () => {
    const io = makeIO();
    const { open, save } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    await save();
    expect(io.write).not.toHaveBeenCalled();
  });

  it("保存成功后用重读结果刷新 hash 并刷新列表面板", async () => {
    const read = vi
      .fn()
      .mockResolvedValueOnce({ content: "hello", hash: "h1" })
      .mockResolvedValueOnce({ content: "hello!", hash: "h2" });
    const io = makeIO({ read });
    const { editor, dirty, open, save } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    editor.value!.content = "hello!";
    await save();
    expect(io.write).toHaveBeenCalledWith("local", "a.txt", "hello!", "h1");
    expect(editor.value?.hash).toBe("h2");
    expect(dirty.value).toBe(false);
    expect(io.refresh).toHaveBeenCalledWith("local");
  });

  it("对端目录不可写时提示且不写盘", async () => {
    const io = makeIO({ writable: vi.fn(() => false) });
    const { editor, open, save } = useFileEditor(io);
    await open("remote", { path: "b.txt", name: "b.txt" });
    editor.value!.content = "changed";
    await save();
    expect(io.write).not.toHaveBeenCalled();
    expect(io.notify).toHaveBeenCalledWith("该共享目录不可写，不能保存");
  });

  it("写盘失败时退出保存中状态并提示", async () => {
    const io = makeIO({ write: vi.fn(async () => { throw new Error("拒绝访问"); }) });
    const { editor, open, save } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    editor.value!.content = "changed";
    await save();
    expect(editor.value?.saving).toBe(false);
    expect(io.notify).toHaveBeenCalledWith("Error: 拒绝访问");
  });

  it("读取失败时提示且不打开编辑器", async () => {
    const io = makeIO({ read: vi.fn(async () => { throw new Error("权限不足"); }) });
    const { editor, open } = useFileEditor(io);
    await open("local", { path: "a.txt", name: "a.txt" });
    expect(editor.value).toBeNull();
    expect(io.notify).toHaveBeenCalled();
  });
});
