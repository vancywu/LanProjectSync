import { describe, expect, it, vi } from "vitest";
import type { State } from "@/api";

vi.mock("@/api", () => ({
  action: vi.fn(),
  state: vi.fn(),
  subscribe: vi.fn(() => () => undefined),
}));

import { normalizeSnapshot } from "./state";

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
