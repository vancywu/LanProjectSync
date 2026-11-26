import type { State } from "@/api";
import { DEVICE_ONLINE_SECONDS } from "@/lib/constants";
import { formatRelativeTime } from "@/lib/format";
import type { PresenceTone } from "@/ui/PresenceDot";

export interface DeviceView {
  key: string;
  id: string;
  name: string;
  address: string;
  online: boolean;
  verified: boolean;
  favorite: boolean;
  connected: boolean;
  activePeer: boolean;
  seen: number;
  projects: { id: string; name: string; file_write?: boolean; excludes?: string[] }[];
}

/** Merge discovered devices, active connections and active peer into one sorted list. */
export function buildDeviceViews(state: Pick<State, "devices" | "connections" | "peer">): DeviceView[] {
  const map = new Map<string, DeviceView>();
  const nowSec = Date.now() / 1000;

  for (const device of state.devices) {
    const key = device.id || device.address;
    if (!key) continue;
    const activePeer = key === state.peer?.id;
    const conn = state.connections.find((c) => c.id === key);
    const connected = !!(device.connected || activePeer || conn);
    const online = connected || nowSec - (device.seen || 0) < DEVICE_ONLINE_SECONDS;
    map.set(key, {
      key,
      id: device.id,
      name: device.name || device.address,
      address: device.address || conn?.address || "",
      online,
      verified: device.verified,
      favorite: device.favorite,
      connected,
      activePeer,
      seen: device.seen,
      projects: activePeer ? state.peer?.projects ?? [] : conn?.projects ?? [],
    });
  }

  for (const conn of state.connections) {
    if (!conn.id || map.has(conn.id)) continue;
    const activePeer = conn.id === state.peer?.id;
    map.set(conn.id, {
      key: conn.id,
      id: conn.id,
      name: conn.name || conn.address,
      address: conn.address,
      online: true,
      verified: true,
      favorite: false,
      connected: true,
      activePeer,
      seen: nowSec,
      projects: activePeer ? state.peer?.projects ?? [] : conn.projects ?? [],
    });
  }

  if (state.peer && !map.has(state.peer.id)) {
    map.set(state.peer.id, {
      key: state.peer.id,
      id: state.peer.id,
      name: state.peer.name,
      address: "",
      online: true,
      verified: true,
      favorite: false,
      connected: true,
      activePeer: true,
      seen: nowSec,
      projects: state.peer.projects ?? [],
    });
  }

  return [...map.values()].sort((a, b) =>
    Number(b.activePeer) - Number(a.activePeer) ||
    Number(b.connected) - Number(a.connected) ||
    Number(b.online) - Number(a.online) ||
    Number(b.favorite) - Number(a.favorite) ||
    Number(b.verified) - Number(a.verified) ||
    a.name.localeCompare(b.name, "zh-CN"),
  );
}

export function devicePresenceTone(device: DeviceView): PresenceTone {
  if (device.activePeer || device.connected) return "connected";
  if (device.online) return device.verified ? "online" : "warning";
  return "offline";
}

export function deviceStatusLabel(device: DeviceView, latency = 0): string {
  if (device.activePeer || device.connected) {
    return latency ? `已连接 · ${latency} ms` : "已连接";
  }
  if (device.online) {
    if (!device.verified) return "未配对 · 在线";
    return latency ? `已配对 · ${latency} ms` : "已配对 · 在线";
  }
  if (!device.verified) return "未配对 · 离线";
  return device.seen ? "上次在线 " + formatRelativeTime(device.seen) : "已配对 · 离线";
}
