import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Spinner, makeStyles, tokens } from "@/ui/fluent";
import type { TransferResult } from "@/api";
import type { ReviewTarget } from "@/review/ReviewDialog";
import { shallowEqual, useAppSelector, runCommand } from "@/app/state";
import { jobRunning, jobWaiting } from "@/lib/jobs";
import { buildDeviceViews } from "@/lib/devices";
import { DEVICE_ONLINE_SECONDS } from "@/lib/constants";
import { useFileQueue } from "@/files/queue";
import type { DeviceTab, HostRef, NavTarget, SettingsSection } from "@/types";
import AppHeader from "@/shell/AppHeader";
import SideRail from "@/shell/SideRail";
import StatusBar from "@/shell/StatusBar";
import HostOverview from "@/pages/HostOverview";
import DeviceWorkspace from "@/pages/DeviceWorkspace";
import { openTerminal as openTerminalSession, useTerminalStore } from "@/terminal/store";

const PairingDialog = lazy(() => import("@/shell/PairingDialog"));
const TransferQueueDialog = lazy(() => import("@/shell/TransferQueueDialog"));
const HostedTerminalsDialog = lazy(() => import("@/shell/HostedTerminalsDialog"));
const UpdateDialog = lazy(() => import("@/shell/UpdateDialog"));
const AddDeviceDialog = lazy(() => import("@/shell/AddDeviceDialog"));
const CommandPalette = lazy(() => import("@/shell/CommandPalette"));
const SettingsPage = lazy(() => import("@/pages/SettingsPage"));
const ReceivePage = lazy(() => import("@/pages/ReceivePage"));
const HistoryPage = lazy(() => import("@/pages/HistoryPage"));
const NetBirdPage = lazy(() => import("@/pages/NetBirdPage"));
const PapilotPage = lazy(() => import("@/pages/PapilotPage"));
const AssistantPage = lazy(() => import("@/pages/AssistantPage"));
const ReviewDialog = lazy(() => import("@/review/ReviewDialog"));
const ResultDialog = lazy(() => import("@/review/ResultDialog"));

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

type QueueTab = "network" | "files";

export default function App() {
  const styles = useStyles();
  const state = useAppSelector((s) => ({
    devices: s.devices,
    connections: s.connections,
    peer: s.peer,
    pairing: s.pairing,
    preview: s.preview,
    agentConfirmation: s.agent?.confirmation,
    transfer_result: s.transfer_result,
    update: s.update,
    update_notice: s.update_notice,
    jobs: s.jobs,
    terminal: s.terminal,
    retries: s.retries,
    resumes: s.resumes,
    file_transfer: s.file_transfer,
  }), shallowEqual);
  const fileQueue = useFileQueue();
  const terminalTabs = useTerminalStore().tabs;
  const devices = useMemo(() => buildDeviceViews(state), [state.devices, state.connections, state.peer]);

  const [target, setTarget] = useState<NavTarget>("overview");
  const [deviceVisited, setDeviceVisited] = useState(false);
  const [activeDeviceKey, setActiveDeviceKey] = useState<string>("");
  const [deviceTab, setDeviceTab] = useState<DeviceTab>("overview");
  const [preferredProject, setPreferredProject] = useState<string>("");
  const [settingsSection, setSettingsSection] = useState<SettingsSection>("device");

  const [paletteOpen, setPaletteOpen] = useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = useState(false);
  const [queue, setQueue] = useState<{ open: boolean; tab: QueueTab }>({ open: false, tab: "network" });
  const [review, setReview] = useState<ReviewTarget>(null);
  const [hostedOpen, setHostedOpen] = useState(false);
  const [resultCard, setResultCard] = useState<TransferResult | null>(null);
  const [updateOpen, setUpdateOpen] = useState(false);

  const previewSeen = useRef("");
  const agentSeen = useRef("");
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

  const confirmation = state.agentConfirmation;
  function reviewAgentTransfer() {
    if (confirmation) {
      agentSeen.current = confirmation.job_id;
      setReview({ preview: confirmation.preview, incoming: false, agent: confirmation });
    }
  }
  const reviewedAgent = review && !review.incoming ? review.agent : undefined;
  useEffect(() => {
    if (reviewedAgent && reviewedAgent.job_id !== confirmation?.job_id) {
      setReview(null);
    } else if (!review && confirmation && agentSeen.current !== confirmation.job_id) {
      agentSeen.current = confirmation.job_id;
      setReview({ preview: confirmation.preview, incoming: false, agent: confirmation });
    }
  }, [confirmation, review, reviewedAgent]);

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
    setDeviceVisited(true);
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
  const keepDeviceMounted = target === "device" || (deviceVisited && terminalTabs.length > 0);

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

          {keepDeviceMounted ? (
            <div style={{ height: "100%", display: target === "device" ? "block" : "none" }}>
              <DeviceWorkspace
                active={target === "device"}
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
            </div>
          ) : null}

          <Suspense fallback={<div style={{ height: "100%", display: "grid", placeItems: "center" }}><Spinner size="medium" label="正在加载页面…" /></div>}>
            {target === "receive" ? <ReceivePage onReview={(job) => setReview({ preview: job, incoming: true })} /> : null}
            {target === "history" ? <HistoryPage /> : null}
            {target === "netbird" ? (
              <NetBirdPage
                onConnectedDevice={(key) => {
                  if (key) openDevice(key, "overview");
                }}
              />
            ) : null}
            {target === "papilot" ? <PapilotPage /> : null}
            {target === "assistant" ? <AssistantPage confirmationJobId={confirmation?.job_id} onReviewTransfer={reviewAgentTransfer} /> : null}
            {target === "settings" ? (
              <SettingsPage initialSection={settingsSection} onSectionChange={setSettingsSection} />
            ) : null}
          </Suspense>
        </main>
      </div>

      <StatusBar online={online} hosted={hosted} onHosted={() => setHostedOpen(true)} onAgentConfirm={reviewAgentTransfer} />
      <Suspense fallback={null}>
        {state.pairing ? <PairingDialog /> : null}
        {addDeviceOpen ? <AddDeviceDialog open={addDeviceOpen} onClose={() => setAddDeviceOpen(false)} /> : null}
        {paletteOpen ? (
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
        ) : null}
        {queue.open ? (
          <TransferQueueDialog
            open={queue.open}
            onClose={() => setQueue((current) => ({ ...current, open: false }))}
            tab={queue.tab}
            onTab={(tab) => setQueue((current) => ({ ...current, tab }))}
          />
        ) : null}
        {review ? <ReviewDialog target={review} onClose={() => setReview(null)} /> : null}
        {resultCard ? (
          <ResultDialog
            result={resultCard}
            onClose={() => {
              const id = resultCard?.id || "";
              setResultCard(null);
              if (id) void runCommand({ action: "dismiss-transfer-result", id });
            }}
          />
        ) : null}
        {hostedOpen ? (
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
        ) : null}
        {updateOpen ? <UpdateDialog open={updateOpen} update={state.update} notice={state.update_notice} onClose={closeUpdateDialog} /> : null}
      </Suspense>
    </div>
  );
}
