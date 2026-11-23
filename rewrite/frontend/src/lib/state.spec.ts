import { describe, expect, it } from "vitest";
import type { State } from "../api";
import { STABLE_STATE_KEYS, stabilizeSnapshot } from "./state";

function state(patch: Record<string, unknown>): State {
  return { name: "本机", ...patch } as unknown as State;
}

describe("stabilizeSnapshot", () => {
  it("内容相同但引用不同时换回旧引用", () => {
    const projects = [{ id: "p1", name: "工程" }];
    const before = state({ projects });
    const next = state({ projects: [{ id: "p1", name: "工程" }] });
    stabilizeSnapshot(before, next);
    expect(next.projects).toBe(projects);
  });

  it("内容不同时保留新值", () => {
    const before = state({ projects: [{ id: "p1", name: "工程" }] });
    const next = state({ projects: [{ id: "p1", name: "工程2" }] });
    stabilizeSnapshot(before, next);
    expect(next.projects).not.toBe(before.projects);
    expect((next.projects as { name: string }[])[0].name).toBe("工程2");
  });

  it("不在稳定键里的字段一律保留新值", () => {
    const before = state({ jobs: [{ id: "a" }] });
    const next = state({ jobs: [{ id: "a" }] });
    stabilizeSnapshot(before, next);
    expect(next.jobs).not.toBe(before.jobs);
  });

  it("同一个引用直接跳过", () => {
    const projects = [{ id: "p1" }];
    const before = state({ projects });
    const next = state({ projects });
    stabilizeSnapshot(before, next);
    expect(next.projects).toBe(projects);
  });

  it("旧快照缺该键时，新值保留", () => {
    const before = state({});
    const next = state({ progress: { done: 1 } });
    stabilizeSnapshot(before, next);
    expect(next.progress).toEqual({ done: 1 });
  });

  it("覆盖全部声明的稳定键", () => {
    expect(STABLE_STATE_KEYS).toContain("projects");
    expect(STABLE_STATE_KEYS).toContain("terminal");
    expect(STABLE_STATE_KEYS.length).toBeGreaterThan(10);
  });
});
