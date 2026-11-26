export type DeviceTab = "overview" | "sync" | "files" | "terminal";

export type SettingsSection =
  | "device"
  | "sync"
  | "projects"
  | "access"
  | "terminal"
  | "updates"
  | "maintenance"
  | "logs";

export type NavTarget =
  | "overview"
  | "device"
  | "receive"
  | "history"
  | "netbird"
  | "ayakaleaf"
  | "settings";

export interface HostRef {
  key: string;
  name: string;
  address: string;
  online: boolean;
  projects?: { id: string; name: string }[];
}
