import { useEffect, useRef, useState } from "react";
import { makeStyles, tokens } from "@/ui/fluent";
import type { Job, Preview, TransferResult } from "@/api";
import { useAppState, runCommand } from "@/app/state";
import { jobRunning, jobWaiting } from "@/lib/jobs";
import { DEVICE_ONLINE_SECONDS } from "@/lib/constants";
import { useFileQueue } from "@/files/queue";
import type { HostRef, NavTarget } from "@/types";
import AppHeader from "@/shell/AppHeader";
import SideRail from "@/shell/SideRail";
import StatusBar from "@/shell/StatusBar";
import PairingDialog from "@/shell/PairingDialog";
import TransferQueueDialog, { type QueueTab } from "@/shell/TransferQueueDialog";
import HostedTerminalsDialog from "@/shell/HostedTerminalsDialog";
import UpdateDialog from "@/shell/UpdateDialog";
import HostOverview from "@/pages/HostOverview";
import SettingsPage from "@/pages/SettingsPage";
import FilesPage from "@/pages/FilesPage";
import SyncPage from "@/pages/SyncPage";
import ReceivePage from "@/pages/ReceivePage";
import HistoryPage from "@/pages/HistoryPage";
import NetBirdPage from "@/pages/NetBirdPage";
import TerminalPage from "@/pages/TerminalPage";
import AyakaleafPage from "@/pages/AyakaleafPage";
import ReviewDialog from "@/review/ReviewDialog";
import ResultDialog from "@/review/ResultDialog";
import { openTerminal as openTerminalSession } from "@/terminal/store";

const useStyles = makeStyles({
  root: {
    height: "100vh",
    display: "flex",
    flexDirection: "column",
    minHeight: 0,
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground1,
    overflow: "hidden",
  },
  body: { flex: 1, display: "flex", minHeight: 0, overflow: "hidden" },
  main: {
    flex: 1,
    minWidth: 0,
    minHeight: 0,
    backgroundColor: tokens.colorNeutralBackground2,
    overflow: "hidden",
    position: "relative",
  },
});

type ReviewTarget = { preview: Preview; incoming: false } | { preview: Job; incoming: true } | null;

export default function App() {
  const styles = useStyles();
  const state = useAppState();
  const fileQueue = useFileQueue();
  const [target, setTarget] = useState<NavTarget>("center");
  const [queue, setQueue] = useState<{ open: boolean; tab: QueueTab }>({ open: false, tab: "network" });
  const [review, setReview] = useState<ReviewTarget>(null);
  const [hostedOpen, setHostedOpen] = useState(false);
  const previewSeen = useRef("");
  const resultSeen = useRef("");
  const updateVersionSeen = useRef("");
  const updateNoticeSeen = useRef("");
  const [resultCard, setResultCard] = useState<TransferResult | null>(null);
  const [updateOpen, setUpdateOpen] = useState(false);
  const pendingSend = useRef<{ key: string; kind: "file" | "directory" } | null>(null);

  const online = state.devices.filter((device) => device.connected || Date.now() / 1000 - device.seen < DEVICE_ONLINE_SECONDS).length;
  const pending = state.jobs.filter((job) => !job.outgoing && jobWaiting(job) && !job.auto_approved).length;
  const networkQueue = state.jobs.filter(jobRunning).length + (state.file_transfer.active ? 1 : 0);
  const fileQueueCount = fileQueue.tasks.filter((task) => task.status === "pending" || task.status === "running").length;
  const queueCount = networkQueue + fileQueueCount;
  const hosted = state.terminal.sessions.filter((session) => session.state === "running").length;

  useEffect(() => {
    const preview = state.preview;
    if (!preview || preview.id === previewSeen.current) return;
    previewSeen.current = preview.id;
    setReview({ preview, incoming: false });
  }, [state.preview]);

  useEffect(() => {
    const result = state.transfer_result;
    const key = result ? result.id + ":" + result.created : "";
    if (result && key !== resultSeen.current) {
      resultSeen.current = key;
      setResultCard(result);
    }
  }, [state.transfer_result]);

  useEffect(() => {
    if (state.update_notice) {
      const key = `${state.update_notice.time}:${state.update_notice.message}`;
      if (key !== updateNoticeSeen.current) {
        updateNoticeSeen.current = key;
        if (state.update.available) updateVersionSeen.current = state.update.latest_version;
        setUpdateOpen(true);
      }
      return;
    }
    const version = state.update.available ? state.update.latest_version : "";
    if (version && version !== updateVersionSeen.current) {
      updateVersionSeen.current = version;
      setUpdateOpen(true);
    }
  }, [state.update_notice?.time, state.update_notice?.message, state.update.available, state.update.latest_version]);

  useEffect(() => {
    const pendingItem = pendingSend.current;
    if (!pendingItem || state.peer?.id !== pendingItem.key) return;
    pendingSend.current = null;
    void runCommand({ action: "prepare", kind: pendingItem.kind });
  }, [state.peer?.id]);

  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if ((event.ctrlKey || event.metaKey) && event.key === ",") {
        event.preventDefault();
        setTarget("settings");
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  function openQueue(tab: QueueTab) {
    setQueue({ open: true, tab });
  }

  function closeUpdateDialog() {
    if (state.update_notice) {
      void runCommand({ action: "dismiss-update-notice" }).then((ok) => { if (ok) setUpdateOpen(false); });
      return;
    }
    setUpdateOpen(false);
  }

  /** Every host action needs the same "connect first" step. */
  async function ensurePeer(host: HostRef) {
    if (state.peer?.id !== host.key) await runCommand({ action: "connect", address: host.address });
  }

  async function openSync(host: HostRef) {
    await ensurePeer(host);
    setTarget("sync");
  }

  async function openFiles(host: HostRef) {
    await ensurePeer(host);
    setTarget("files");
  }

  async function openTerminal(host: HostRef) {
    await ensurePeer(host);
    setTarget("terminal");
    await openTerminalSession({ hostKey: host.key, hostName: host.name, address: host.address });
  }

  async function openTerminalAt(hostKey: string, project: string, dir: string) {
    const device = state.devices.find((item) => item.id === hostKey);
    const peer = state.peer?.id === hostKey ? state.peer : null;
    setTarget("terminal");
    await openTerminalSession({
      hostKey, hostName: peer?.name || device?.name || "终端", address: device?.address || "",
      project, projectName: peer?.projects.find((item) => item.id === project)?.name, dir,
    });
  }

  function sendToHost(host: HostRef, kind: "file" | "directory") {
    if (state.peer?.id === host.key) {
      void runCommand({ action: "prepare", kind });
      return;
    }
    pendingSend.current = { key: host.key, kind };
    void runCommand({ action: "connect", address: host.address });
  }

  return (
    <div className={styles.root}>
      <AppHeader queueCount={queueCount} onQueue={() => openQueue("network")} />
      <div className={styles.body}>
        <SideRail active={target} pending={pending} onSelect={setTarget} />
        <main className={styles.main}>
          {target === "center" ? <HostOverview onOpenSync={openSync} onOpenFiles={openFiles} onOpenTerminal={openTerminal} onSend={sendToHost} /> : null}
          {target === "sync" ? <SyncPage /> : null}
          {target === "files" ? <FilesPage onOpenTerminal={(hostKey, project, dir) => void openTerminalAt(hostKey, project, dir)} /> : null}
          {target === "receive" ? <ReceivePage onReview={(job) => setReview({ preview: job, incoming: true })} /> : null}
          {target === "terminal" ? <TerminalPage /> : null}
          {target === "netbird" ? <NetBirdPage /> : null}
          {target === "history" ? <HistoryPage /> : null}
          {target === "ayakaleaf" ? <AyakaleafPage /> : null}
          {target === "settings" ? <SettingsPage /> : null}
        </main>
      </div>
      <StatusBar online={online} hosted={hosted} onHosted={() => setHostedOpen(true)} />
      <PairingDialog />
      <TransferQueueDialog open={queue.open} onClose={() => setQueue((current) => ({ ...current, open: false }))} tab={queue.tab} onTab={(tab) => setQueue((current) => ({ ...current, tab }))} />
      <ReviewDialog target={review} onClose={() => setReview(null)} />
      <ResultDialog result={resultCard} onClose={() => { const id = resultCard?.id || ""; setResultCard(null); if (id) void runCommand({ action: "dismiss-transfer-result", id }); }} />
      <HostedTerminalsDialog open={hostedOpen} onClose={() => setHostedOpen(false)} onView={() => setTarget("terminal")} />
      <UpdateDialog open={updateOpen} update={state.update} notice={state.update_notice} onClose={closeUpdateDialog} />
    </div>
  );
}
