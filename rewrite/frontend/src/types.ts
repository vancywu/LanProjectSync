export type DeviceTab = "overview" | "sync" | "files" | "terminal";

export type SettingsSection =
  | "device"
  | "sync"
  | "projects"
  | "access"
  | "agent"
  | "terminal"
  | "updates"
  | "maintenance"
  | "logs";

export type NavTarget =
  | "overview"
  | "papilot"
  | "assistant"
  | "device"
  | "receive"
  | "history"
  | "netbird"
  | "settings";

export interface HostRef {
  key: string;
  name: string;
  address: string;
  online: boolean;
  projects?: { id: string; name: string }[];
}
