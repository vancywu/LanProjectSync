import { describe, expect, it } from "vitest";
import { buildDeviceViews, devicePresenceTone, deviceStatusLabel } from "./devices";
import type { State } from "@/api";

function mockState(patch: Partial<State> = {}): State {
  return {
    id: "self-1",
    name: "工作机",
    mappings: {},
    projects: [],
    devices: [],
    connections: [],
    peer: null,
    pairing: null,
    active_job: null,
    busy: false,
    receiving: false,
    message: "",
    error: "",
    progress: { phase: "idle", done: 0, total: 0, path: "", speed: 0 },
    preview: null,
    jobs: [],
    backups: [],
    conflicts: [],
    retries: [],
    transfer_result: null,
    acl_repair: null,
    file_transfer: { active: false, op: "", current: "", done: 0, total: 0, bytes: 0, file_done: 0, file_total: 0, speed: 0, remaining: 0 },
    resumes: [],
    auto_sync: [],
    parallel: 16,
    backup_enabled: false,
    full_check: false,
    resume_enabled: false,
    code: "",
    fingerprint: "",
    port: 47831,
    version: "0.13.2",
    sync_authorizations: [],
    terminal: { supported: true, requests: [], grants: [], sessions: [] },
    update: {
      current_version: "0.13.2", latest_version: "0.13.2", source: "", source_name: "",
      gitee_version: "", gitee_sequence: 0, gitee_available: false, downgrade: false,
      available: false, status: "ready", error: "", notes: "", progress: 0, total: 0,
      downloaded: false, can_install: false, has_key: false, last_checked: 0,
      preferences: { auto_check: true, auto_download: false },
    },
    update_notice: null,
    ayakaleaf: {
      supported: false, checked: false, background_check_enabled: false, environment_ready: false,
      distro: "", distro_installed: false, docker_installed: false, docker_ready: false,
      toolkit_ready: false, installed: false, running: false, busy: false, operation: "",
      status: "", error: "", url: "", lan_urls: [], lan_enabled: false, port: 18080,
      current_version: "", latest_version: "", update_available: false, release_url: "",
      release_notes: "", published_at: "", last_checked: 0, backups: [], logs: [],
    },
    netbird: {
      management_url: "", device_name: "", has_identity: false, active: false, busy: false,
      management_connected: false, signal_connected: false, ip: "", status: "", error: "", peers: [], updated: 0,
    },
    ...patch,
  };
}

describe("buildDeviceViews", () => {
  it("merges peer projects and prioritizes active peer over online and offline devices", () => {
    const now = Date.now() / 1000;
    const views = buildDeviceViews(mockState({
      devices: [
        { id: "d2", name: "离线台式机", address: "10.0.0.2:47831", connected: false, favorite: true, seen: now - 3600, verified: true },
        { id: "d1", name: "书房主机", address: "192.168.1.20:47831", connected: true, favorite: false, seen: now - 1, verified: true },
        { id: "d3", name: "新设备", address: "192.168.1.50:47831", connected: false, favorite: false, seen: now - 2, verified: false },
      ],
      peer: {
        id: "d1",
        name: "书房主机",
        projects: [{ id: "p1", name: "Demo", excludes: [], file_write: true }],
      },
    }));

    expect(views.map((v) => v.key)).toEqual(["d1", "d3", "d2"]);
    expect(views[0].activePeer).toBe(true);
    expect(views[0].projects).toHaveLength(1);
    expect(devicePresenceTone(views[0])).toBe("connected");
    expect(deviceStatusLabel(views[0], 4)).toBe("已连接 · 4 ms");
    expect(devicePresenceTone(views[1])).toBe("warning");
    expect(deviceStatusLabel(views[1])).toBe("未配对 · 在线");
    expect(devicePresenceTone(views[2])).toBe("offline");
  });

  it("synthesizes a device entry when peer exists outside devices array", () => {
    const views = buildDeviceViews(mockState({
      peer: { id: "d9", name: "临时对端", projects: [] },
    }));
    expect(views).toHaveLength(1);
    expect(views[0].name).toBe("临时对端");
    expect(views[0].activePeer).toBe(true);
  });
});
