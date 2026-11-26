import { createElement } from "react";
import { describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import type { State } from "@/api";

vi.mock("@/api", () => ({
  action: vi.fn(),
  state: vi.fn(),
  subscribe: vi.fn(() => () => undefined),
}));

import { normalizeSnapshot, shallowEqual, useAppSelector } from "./state";

describe("normalizeSnapshot", () => {
  it("normalizes null top-level and nested subsystem slices to empty arrays", () => {
    const raw = {
      id: "self-1",
      name: "本机",
      mappings: null,
      projects: null,
      devices: null,
      connections: null,
      peer: { id: "p1", name: "对端", projects: null },
      jobs: [
        {
          id: "j1",
          progress: { phase: "transfer", done: 0, total: 0, path: "", speed: 0, scheduling: { state: "active", paths: null } },
        },
      ],
      backups: null,
      conflicts: null,
      retries: null,
      resumes: null,
      auto_sync: null,
      sync_authorizations: null,
      terminal: { supported: true, requests: null, grants: null, sessions: null },
      netbird: { management_url: "", peers: null },
      ayakaleaf: { supported: true, lan_urls: null, backups: null, logs: null },
      progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0, scheduling: { state: "active", paths: null } },
      acl_repair: { projects: 1, scanned: 2, total: 0, done: true, truncated: false, scanning: false, backup: "", candidates: null, errors: null },
    } as unknown as State;

    const normalized = normalizeSnapshot(raw);
    expect(normalized.projects).toEqual([]);
    expect(normalized.devices).toEqual([]);
    expect(normalized.peer?.projects).toEqual([]);
    expect(normalized.terminal.requests).toEqual([]);
    expect(normalized.terminal.grants).toEqual([]);
    expect(normalized.terminal.sessions).toEqual([]);
    expect(normalized.netbird.peers).toEqual([]);
    expect(normalized.ayakaleaf.lan_urls).toEqual([]);
    expect(normalized.ayakaleaf.backups).toEqual([]);
    expect(normalized.ayakaleaf.logs).toEqual([]);
    expect(normalized.progress.scheduling?.paths).toEqual([]);
    expect(normalized.jobs[0].progress.scheduling?.paths).toEqual([]);
    expect(normalized.acl_repair?.candidates).toEqual([]);
    expect(normalized.acl_repair?.errors).toEqual([]);
  });
});

describe("shallowEqual & useAppSelector", () => {
  it("compares primitives, arrays, and plain objects shallowly", () => {
    expect(shallowEqual(1, 1)).toBe(true);
    expect(shallowEqual(1, 2)).toBe(false);
    expect(shallowEqual(null, {})).toBe(false);
    expect(shallowEqual([1, "a"], [1, "a"])).toBe(true);
    expect(shallowEqual([1, "a"], [1, "b"])).toBe(false);
    expect(shallowEqual({ a: 1, b: true }, { a: 1, b: true })).toBe(true);
    expect(shallowEqual({ a: 1, b: true }, { a: 1, b: false })).toBe(false);
    expect(shallowEqual({ a: 1 }, { a: 1, b: undefined })).toBe(false);
  });

  it("caches selected reference across identical renders", () => {
    const snapshots: Array<{ port: number; name: string }> = [];
    function Probe() {
      const selected = useAppSelector((s) => ({ port: s.port, name: s.name }), shallowEqual);
      snapshots.push(selected);
      return null;
    }
    const { rerender } = render(createElement(Probe));
    rerender(createElement(Probe));
    expect(snapshots).toHaveLength(2);
    expect(snapshots[0]).toBe(snapshots[1]);
  });
});
