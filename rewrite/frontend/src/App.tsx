import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { makeStyles, tokens } from "@/ui/fluent";
import type { Job, Preview, TransferResult } from "@/api";
import { useAppState, runCommand } from "@/app/state";
import { jobRunning, jobWaiting } from "@/lib/jobs";
import { buildDeviceViews } from "@/lib/devices";
import { DEVICE_ONLINE_SECONDS, STORAGE_KEYS } from "@/lib/constants";
import { useFileQueue } from "@/files/queue";
import type { DeviceTab, HostRef, NavTarget, SettingsSection } from "@/types";
import AppHeader from "@/shell/AppHeader";
import SideRail from "@/shell/SideRail";
import StatusBar from "@/shell/StatusBar";
import PairingDialog from "@/shell/PairingDialog";
import TransferQueueDialog, { type QueueTab } from "@/shell/TransferQueueDialog";
import HostedTerminalsDialog from "@/shell/HostedTerminalsDialog";
import UpdateDialog from "@/shell/UpdateDialog";
import AddDeviceDialog from "@/shell/AddDeviceDialog";
import CommandPalette from "@/shell/CommandPalette";
import HostOverview from "@/pages/HostOverview";
import DeviceWorkspace from "@/pages/DeviceWorkspace";
import SettingsPage from "@/pages/SettingsPage";
import ReceivePage from "@/pages/ReceivePage";
import HistoryPage from "@/pages/HistoryPage";
import NetBirdPage from "@/pages/NetBirdPage";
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
    background: "var(--gs-mica-shell, " + tokens.colorNeutralBackground2 + ")",
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground1,
    overflow: "hidden",
  },
  body: { flex: 1, display: "flex", minHeight: 0, overflow: "hidden" },
  main: {
    flex: 1,
    minWidth: 0,
    minHeight: 0,
    overflow: "hidden",
    position: "relative",
  },
});

type ReviewTarget = { preview: Preview; incoming: false } | { preview: Job; incoming: true } | null;

export default function App() {
  const styles = useStyles();
  const state = useAppState();
  const fileQueue = useFileQueue();
  const devices = useMemo(() => buildDeviceViews(state), [state]);

  const [target, setTarget] = useState<NavTarget>("overview");
  const [activeDeviceKey, setActiveDeviceKey] = useState<string>("");
  const [deviceTab, setDeviceTab] = useState<DeviceTab>("overview");
  const [preferredProject, setPreferredProject] = useState<string>("");
  const [settingsSection, setSettingsSection] = useState<SettingsSection>("device");

  const [railCollapsed, setRailCollapsed] = useState<boolean>(() => {
    try { return localStorage.getItem(STORAGE_KEYS.sidebarCollapsed) === "1"; } catch { return false; }
  });
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = useState(false);
  const [queue, setQueue] = useState<{ open: boolean; tab: QueueTab }>({ open: false, tab: "network" });
  const [review, setReview] = useState<ReviewTarget>(null);
  const [hostedOpen, setHostedOpen] = useState(false);
  const [resultCard, setResultCard] = useState<TransferResult | null>(null);
  const [updateOpen, setUpdateOpen] = useState(false);

  const previewSeen = useRef("");
  const resultSeen = useRef("");
  const updateVersionSeen = useRef("");
  const updateNoticeSeen = useRef("");
  const pendingSend = useRef<{ key: string; kind: "file" | "directory" } | null>(null);

  const online = state.devices.filter((device) => device.connected || Date.now() / 1000 - device.seen < DEVICE_ONLINE_SECONDS).length;
  const pendingJobs = state.jobs.filter((job) => !job.outgoing && jobWaiting(job) && !job.auto_approved).length;
  const pendingTermRequests = state.terminal.requests.filter((req) => req.state === "waiting").length;
  const pending = pendingJobs + pendingTermRequests;
  const historyBadge = state.retries.length + state.resumes.length;
  const networkQueue = state.jobs.filter(jobRunning).length + (state.file_transfer.active ? 1 : 0);
  const fileQueueCount = fileQueue.tasks.filter((task) => task.status === "pending" || task.status === "running").length;
  const queueCount = networkQueue + fileQueueCount;
  const hosted = state.terminal.sessions.filter((session) => session.state === "running").length;

  useEffect(() => {
    if (!activeDeviceKey && state.peer?.id) {
      setActiveDeviceKey(state.peer.id);
    }
  }, [state.peer?.id, activeDeviceKey]);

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
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setPaletteOpen((open) => !open);
      } else if ((event.ctrlKey || event.metaKey) && event.key === ",") {
        event.preventDefault();
        setTarget("settings");
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  function toggleRail() {
    setRailCollapsed((prev) => {
      const next = !prev;
      try { localStorage.setItem(STORAGE_KEYS.sidebarCollapsed, next ? "1" : "0"); } catch { /* ignore */ }
      return next;
    });
  }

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

  const ensurePeer = useCallback(async (host: HostRef) => {
    if (state.peer?.id !== host.key && host.address) {
      await runCommand({ action: "connect", address: host.address });
    }
  }, [state.peer?.id]);

  const openDevice = useCallback((deviceKey: string, tab: DeviceTab = "overview", remoteProject = "") => {
    setActiveDeviceKey(deviceKey);
    setDeviceTab(tab);
    setPreferredProject(remoteProject);
    setTarget("device");
  }, []);

  async function openDeviceWithConnect(host: HostRef, tab: DeviceTab) {
    openDevice(host.key, tab);
    if (tab !== "overview" && host.online) {
      await ensurePeer(host);
    }
  }

  async function openTerminal(host: HostRef) {
    openDevice(host.key, "terminal");
    await ensurePeer(host);
    await openTerminalSession({ hostKey: host.key, hostName: host.name, address: host.address });
  }

  async function openTerminalAt(hostKey: string, project: string, dir: string) {
    const dev = devices.find((item) => item.key === hostKey);
    const peer = state.peer?.id === hostKey ? state.peer : null;
    openDevice(hostKey, "terminal");
    await openTerminalSession({
      hostKey,
      hostName: peer?.name || dev?.name || "终端",
      address: dev?.address || "",
      project,
      projectName: peer?.projects.find((item) => item.id === project)?.name,
      dir,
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

  const resolvedDeviceKey = activeDeviceKey || state.peer?.id || devices[0]?.key || "";

  return (
    <div className={styles.root}>
      <AppHeader
        target={target}
        activeDeviceKey={resolvedDeviceKey}
        deviceTab={deviceTab}
        pendingCount={pending}
        queueCount={queueCount}
        onQueue={() => openQueue("network")}
        onReceive={() => setTarget("receive")}
        onCommandPalette={() => setPaletteOpen(true)}
      />
      <div className={styles.body}>
        <SideRail
          active={target}
          activeDeviceKey={resolvedDeviceKey}
          pending={pending}
          historyBadge={historyBadge}
          collapsed={railCollapsed}
          onToggleCollapse={toggleRail}
          onSelect={(next) => setTarget(next)}
          onSelectDevice={(key) => openDevice(key, target === "device" ? deviceTab : "overview")}
          onAddDevice={() => setAddDeviceOpen(true)}
          onOpenHostIdentity={() => { setSettingsSection("device"); setTarget("settings"); }}
        />
        <main className={styles.main}>
          {target === "overview" ? (
            <HostOverview
              onOpenDevice={(host, tab) => void openDeviceWithConnect(host, tab || "overview")}
              onOpenTerminal={(host) => void openTerminal(host)}
              onSend={sendToHost}
              onAddDevice={() => setAddDeviceOpen(true)}
              onNavigateGlobal={(page, section) => {
                if (section) setSettingsSection(section);
                setTarget(page);
              }}
            />
          ) : null}

          {target === "device" ? (
            <DeviceWorkspace
              deviceKey={resolvedDeviceKey}
              tab={deviceTab}
              preferredRemoteProject={preferredProject}
              onTabChange={(nextTab, project) => {
                setDeviceTab(nextTab);
                if (project !== undefined) setPreferredProject(project);
              }}
              onBackOverview={() => setTarget("overview")}
              onOpenTerminalAt={(hostKey, project, dir) => void openTerminalAt(hostKey, project, dir)}
              onSend={sendToHost}
            />
          ) : null}

          {target === "receive" ? <ReceivePage onReview={(job) => setReview({ preview: job, incoming: true })} /> : null}
          {target === "history" ? <HistoryPage /> : null}
          {target === "netbird" ? (
            <NetBirdPage
              onConnectedDevice={(key) => {
                if (key) openDevice(key, "overview");
              }}
            />
          ) : null}
          {target === "ayakaleaf" ? <AyakaleafPage /> : null}
          {target === "settings" ? (
            <SettingsPage initialSection={settingsSection} onSectionChange={setSettingsSection} />
          ) : null}
        </main>
      </div>

      <StatusBar online={online} hosted={hosted} onHosted={() => setHostedOpen(true)} />
      <PairingDialog />
      <AddDeviceDialog open={addDeviceOpen} onClose={() => setAddDeviceOpen(false)} />
      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        activeDeviceKey={resolvedDeviceKey}
        onSelectGlobal={(page) => setTarget(page)}
        onSelectDevice={(key, tab) => openDevice(key, tab || "overview")}
        onAddDevice={() => setAddDeviceOpen(true)}
        onQueue={() => openQueue("network")}
        onHosted={() => setHostedOpen(true)}
      />
      <TransferQueueDialog
        open={queue.open}
        onClose={() => setQueue((current) => ({ ...current, open: false }))}
        tab={queue.tab}
        onTab={(tab) => setQueue((current) => ({ ...current, tab }))}
      />
      <ReviewDialog target={review} onClose={() => setReview(null)} />
      <ResultDialog
        result={resultCard}
        onClose={() => {
          const id = resultCard?.id || "";
          setResultCard(null);
          if (id) void runCommand({ action: "dismiss-transfer-result", id });
        }}
      />
      <HostedTerminalsDialog
        open={hostedOpen}
        onClose={() => setHostedOpen(false)}
        onView={() => {
          if (resolvedDeviceKey) {
            openDevice(resolvedDeviceKey, "terminal");
          } else {
            openDevice("__hosted__", "terminal");
          }
        }}
      />
      <UpdateDialog open={updateOpen} update={state.update} notice={state.update_notice} onClose={closeUpdateDialog} />
    </div>
  );
}
