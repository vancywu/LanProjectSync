export type NavTarget =
  | "center"
  | "sync"
  | "files"
  | "receive"
  | "terminal"
  | "netbird"
  | "history"
  | "ayakaleaf"
  | "settings";

export interface HostRef {
  key: string;
  name: string;
  address: string;
  online: boolean;
  projects?: { id: string; name: string }[];
}
