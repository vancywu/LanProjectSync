import { afterEach, describe, expect, it, vi } from "vitest";
import {
  formatBytes,
  formatDateTime,
  formatEta,
  formatRelativeTime,
  formatShortDateTime,
  formatSpeed,
  formatUptime,
} from "./format";

describe("formatBytes", () => {
  it("把 0、负数与非有限值统一成 0 B", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(-1)).toBe("0 B");
    expect(formatBytes(Number.NaN)).toBe("0 B");
    expect(formatBytes(Number.POSITIVE_INFINITY)).toBe("0 B");
  });

  it("按 1024 进位并保留一位小数", () => {
    expect(formatBytes(1)).toBe("1 B");
    expect(formatBytes(1023)).toBe("1023 B");
    expect(formatBytes(1024)).toBe("1.0 KB");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(1024 * 1024)).toBe("1.0 MB");
    expect(formatBytes(1024 ** 4)).toBe("1.0 TB");
  });

  it("支持自定义小数位与去掉空格", () => {
    expect(formatBytes(1536, 2)).toBe("1.50 KB");
    expect(formatBytes(1536, 0)).toBe("2 KB");
    expect(formatBytes(1024, 1, false)).toBe("1.0KB");
  });

  it("超出最大单位时停在 PB", () => {
    expect(formatBytes(1024 ** 7)).toBe("1048576.0 PB");
  });
});

describe("formatSpeed", () => {
  it("在字节速率后加 /s", () => {
    expect(formatSpeed(0)).toBe("0 B/s");
    expect(formatSpeed(2048)).toBe("2.0 KB/s");
  });
});

describe("formatUptime", () => {
  it("无值或非有限值显示破折号", () => {
    expect(formatUptime(0)).toBe("—");
    expect(formatUptime(Number.NaN)).toBe("—");
  });

  it("按天/小时/分钟三档取最大单位", () => {
    expect(formatUptime(59)).toBe("0 分");
    expect(formatUptime(60)).toBe("1 分");
    expect(formatUptime(3600)).toBe("1 小时 0 分");
    expect(formatUptime(3660)).toBe("1 小时 1 分");
    expect(formatUptime(86400)).toBe("1 天 0 小时");
    expect(formatUptime(90000)).toBe("1 天 1 小时");
  });
});

describe("formatEta", () => {
  it("无值或负数返回空串", () => {
    expect(formatEta(0)).toBe("");
    expect(formatEta(-5)).toBe("");
  });

  it("秒、分钟、小时三档向上取整", () => {
    expect(formatEta(59)).toBe("59 秒");
    expect(formatEta(60)).toBe("1 分钟");
    expect(formatEta(61)).toBe("2 分钟");
    expect(formatEta(3600)).toBe("1 小时 0 分");
    expect(formatEta(3661)).toBe("1 小时 2 分");
  });
});

describe("时间格式化", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("没有时间戳时返回空串", () => {
    expect(formatDateTime()).toBe("");
    expect(formatShortDateTime(0)).toBe("");
  });

  it("秒级时间戳按毫秒解释", () => {
    const seconds = Date.UTC(2026, 0, 2, 3, 4, 5) / 1000;
    expect(formatDateTime(seconds)).toContain("2026");
    expect(formatShortDateTime(seconds)).toMatch(/\d{2}\/\d{2}/);
  });

  it("相对时间分五档", () => {
    vi.useFakeTimers();
    const now = Date.UTC(2026, 0, 2, 12, 0, 0) / 1000;
    vi.setSystemTime(now * 1000);
    expect(formatRelativeTime()).toBe("从未连接");
    expect(formatRelativeTime(now - 5)).toBe("在线");
    expect(formatRelativeTime(now - 30)).toBe("30 秒前");
    expect(formatRelativeTime(now - 120)).toBe("2 分钟前");
    expect(formatRelativeTime(now - 7200)).toBe("2 小时前");
    expect(formatRelativeTime(now - 172800)).toBe("2 天前");
  });

  it("时钟回拨时不出现负值", () => {
    vi.useFakeTimers();
    const now = Date.UTC(2026, 0, 2, 12, 0, 0) / 1000;
    vi.setSystemTime(now * 1000);
    expect(formatRelativeTime(now + 600)).toBe("在线");
  });
});
