export type NavTarget =
  | "center"
  | "sync"
  | "files"
  | "receive"
  | "terminal"
  | "network"
  | "history"
  | "assistant"
  | "settings";

export interface HostRef {
  key: string;
  name: string;
  address: string;
  online: boolean;
  projects?: { id: string; name: string }[];
}
