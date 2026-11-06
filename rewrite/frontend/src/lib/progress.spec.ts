import { describe, expect, it } from "vitest";
import type { Progress } from "@/api";
import { remainingText } from "./progress";

function progress(overrides: Partial<Progress>): Progress {
  return { phase: "transfer", done: 0, total: 100, path: "", speed: 0, ...overrides };
}

describe("remainingText", () => {
  it("uses the server-computed eta for non-transfer phases", () => {
    expect(remainingText(progress({ phase: "apply", done: 20, total: 100, eta: 95 }))).toBe("1 分 35 秒");
    expect(remainingText(progress({ phase: "verify", done: 5, total: 10, eta: 60 }))).toBe("1 分");
    expect(remainingText(progress({ phase: "apply", done: 1, total: 10, eta: 45 }))).toBe("45 秒");
  });

  it("prefers the server eta over a speed-based estimate", () => {
    // Speed would imply (90-10)/1 = 80 s; the eta of 30 s wins.
    expect(remainingText(progress({ phase: "transfer", done: 10, total: 90, speed: 1, eta: 30 }))).toBe("30 秒");
  });

  it("falls back to the transfer speed when no eta is present", () => {
    expect(remainingText(progress({ phase: "transfer", done: 1_000_000, total: 4_000_000, speed: 1_000_000 }))).toBe("3 秒");
  });

  it("returns empty when neither eta nor transfer speed is available", () => {
    expect(remainingText(progress({ phase: "apply", done: 20, total: 100 }))).toBe("");
    expect(remainingText(progress({ phase: "verify", done: 5, total: 10, speed: 999 }))).toBe("");
  });

  it("returns empty when the work is finished or unmeasured", () => {
    expect(remainingText(progress({ done: 100, total: 100, eta: 5 }))).toBe("");
    expect(remainingText(progress({ total: 0, eta: 5 }))).toBe("");
  });

  it("formats hour-scale etas", () => {
    expect(remainingText(progress({ phase: "apply", done: 1, total: 100, eta: 5400 }))).toBe("1 小时 30 分");
    expect(remainingText(progress({ phase: "apply", done: 1, total: 100, eta: 7200 }))).toBe("2 小时");
  });

  it("rounds fractional etas up to whole seconds", () => {
    expect(remainingText(progress({ phase: "apply", done: 1, total: 10, eta: 0.4 }))).toBe("1 秒");
  });
});
