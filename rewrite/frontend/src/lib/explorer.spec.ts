import { describe, expect, it } from "vitest";
import { fileIcon, isTextFile, parentLocalPath, parentRemotePath, sortEntries } from "./explorer";
import type { FileEntry } from "../api";

function entry(name: string, dir = false): FileEntry {
  return { name, dir, size: 0, mtime_ns: 0, path: name, sha256: "" } as unknown as FileEntry;
}

describe("parentRemotePath", () => {
  it("去掉最后一段", () => {
    expect(parentRemotePath("proj/src/main.go")).toBe("proj/src");
  });

  it("根目录的上层是空串", () => {
    expect(parentRemotePath("proj")).toBe("");
    expect(parentRemotePath("")).toBe("");
  });

  it("容忍首尾斜杠与反斜杠", () => {
    expect(parentRemotePath("/proj/src/")).toBe("proj");
    expect(parentRemotePath("proj\\src")).toBe("proj");
  });
});

describe("parentLocalPath", () => {
  it("去掉最后一段", () => {
    expect(parentLocalPath("C:\\Users\\me\\proj")).toBe("C:\\Users\\me");
  });

  it("盘符根目录不再上卷", () => {
    expect(parentLocalPath("C:\\")).toBe("C:\\");
    expect(parentLocalPath("C:\\Users")).toBe("C:\\");
  });

  it("接受正斜杠", () => {
    expect(parentLocalPath("C:/Users/me/proj")).toBe("C:/Users/me");
  });

  it("单个目录名保持原样", () => {
    expect(parentLocalPath("proj")).toBe("proj");
  });

  it("POSIX 路径按正斜杠上卷且根目录止步", () => {
    expect(parentLocalPath("/Users/me/proj")).toBe("/Users/me");
    expect(parentLocalPath("/Users")).toBe("/");
    expect(parentLocalPath("/")).toBe("/");
    expect(parentLocalPath("/Users/")).toBe("/");
  });
});

describe("isTextFile", () => {
  it("常见的代码与文本后缀", () => {
    expect(isTextFile(entry("main.go"))).toBe(true);
    expect(isTextFile(entry("README.md"))).toBe(true);
    expect(isTextFile(entry("data.json"))).toBe(true);
  });

  it("大小写不敏感", () => {
    expect(isTextFile(entry("NOTES.TXT"))).toBe(true);
  });

  it("二进制与无后缀不算文本", () => {
    expect(isTextFile(entry("photo.png"))).toBe(false);
    expect(isTextFile(entry("Makefile"))).toBe(false);
  });

  it("目录不按名字判断", () => {
    expect(isTextFile(entry("notes.txt", true))).toBe(true);
  });
});

describe("fileIcon", () => {
  it("目录优先", () => {
    expect(fileIcon(entry("src", true))).toBe("folder");
  });

  it("图片、压缩包、代码、文档分别归类", () => {
    expect(fileIcon(entry("a.PNG"))).toBe("image");
    expect(fileIcon(entry("a.zip"))).toBe("archive");
    expect(fileIcon(entry("a.ts"))).toBe("code");
    expect(fileIcon(entry("a.pdf"))).toBe("file-text");
  });

  it("未知后缀回落为普通文件", () => {
    expect(fileIcon(entry("a.bin"))).toBe("file");
  });
});

describe("sortEntries", () => {
  it("目录排在文件前面，同类按名称自然序", () => {
    const listing = {
      path: "",
      entries: [entry("第10章.md"), entry("src", true), entry("第2章.md"), entry("assets", true)],
    } as never;
    expect(sortEntries(listing).map((item) => item.name)).toEqual([
      "assets",
      "src",
      "第2章.md",
      "第10章.md",
    ]);
  });

  it("空清单返回空数组", () => {
    expect(sortEntries(null)).toEqual([]);
  });
});
