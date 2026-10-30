import { Badge, Button, ProgressBar, Text, Tooltip, makeStyles, tokens } from "@fluentui/react-components";
import { Desktop24Regular, Dismiss24Regular, Pause24Regular, Play24Regular } from "@fluentui/react-icons";
import { useAppState, runCommand } from "@/app/state";
import { formatBytes } from "@/lib/format";
import { percentOf, phaseLabel, progressSummary, remainingText } from "@/lib/progress";

const useStyles = makeStyles({
  root: {
    display: "flex", alignItems: "center", gap: "10px", height: "34px", flexShrink: 0,
    padding: "0 10px 0 12px", borderTop: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2, color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
  },
  dot: { width: "7px", height: "7px", borderRadius: "50%", backgroundColor: tokens.colorPaletteGreenForeground1, flexShrink: 0 },
  dotError: { backgroundColor: tokens.colorPaletteRedForeground1 },
  dotBusy: { backgroundColor: tokens.colorBrandForeground1 },
  message: { minWidth: 0, maxWidth: "260px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", flexShrink: 1 },
  progress: { width: "180px", minWidth: "120px", flexShrink: 0 },
  stats: { color: tokens.colorNeutralForeground3, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", maxWidth: "300px" },
  grow: { flex: 1 },
  meta: { display: "flex", alignItems: "center", gap: "8px", flexShrink: 0 },
  hosted: { minWidth: 0 },
  "@media (max-width: 900px)": {
    message: { maxWidth: "120px" },
    progress: { width: "120px", minWidth: "80px" },
    stats: { display: "none" },
  },
});

interface Props {
  online: number;
  hosted: number;
  onHosted: () => void;
}

export default function StatusBar({ online, hosted, onHosted }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const busy = state.busy || state.receiving;
  const dot = state.error ? styles.dotError : busy ? styles.dotBusy : styles.dot;
  const activeOutgoing = state.active_job ? state.jobs.find((job) => job.id === state.active_job?.id) || null : null;
  const activeIncoming = state.jobs.find((job) => !job.outgoing && job.id === state.progress.task_id) ||
    state.jobs.find((job) => !job.outgoing && ["checking", "approved", "transferring", "applying", "paused"].includes(job.state)) || null;
  const progress = !state.busy && activeIncoming?.progress?.phase ? activeIncoming.progress : state.progress;
  const visible = busy || !!state.error;
  const percent = percentOf(progress);
  const remaining = remainingText(progress);
  const label = state.error || (visible ? phaseLabel(progress, state.message) : state.message || "准备就绪");
  const canPause = (activeOutgoing && ["approved", "transferring"].includes(activeOutgoing.state)) || (activeIncoming && ["approved", "transferring"].includes(activeIncoming.state));
  const canResume = (activeOutgoing?.state === "paused" && state.active_job?.can_resume) || (activeIncoming?.state === "paused" && activeIncoming.can_resume);

  return (
    <footer className={styles.root}>
      <span className={dot} aria-hidden="true" />
      <Text className={styles.message} title={label}>{label}</Text>
      {visible ? (
        <>
          <ProgressBar className={styles.progress} style={{ width: 180, minWidth: 180 }} thickness="medium" value={percent === undefined ? undefined : percent / 100} />
          <span className={styles.stats}>
            {progressSummary(progress)}{progress.speed ? " · " + formatBytes(progress.speed) + "/s" : ""}{remaining ? " · 剩余 " + remaining : ""}
          </span>
          {canPause ? (
            <Tooltip content="暂停" relationship="label"><Button size="small" appearance="subtle" icon={<Pause24Regular />} onClick={() => void runCommand(activeOutgoing ? { action: "pause-transfer" } : { action: "pause-job", id: activeIncoming!.id })} aria-label="暂停" /></Tooltip>
          ) : canResume ? (
            <Tooltip content="继续" relationship="label"><Button size="small" appearance="subtle" icon={<Play24Regular />} onClick={() => void runCommand(activeOutgoing ? { action: "resume-transfer" } : { action: "resume-job", id: activeIncoming!.id })} aria-label="继续" /></Tooltip>
          ) : null}
          {activeOutgoing || activeIncoming ? (
            <Tooltip content="取消任务" relationship="label"><Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => void runCommand(activeOutgoing ? { action: "cancel-transfer" } : { action: "cancel-job", id: activeIncoming!.id })} aria-label="取消任务" /></Tooltip>
          ) : null}
        </>
      ) : null}
      <span className={styles.grow} />
      <div className={styles.meta}>
        {state.progress.scheduling && state.progress.scheduling.paths.length > 1 ? <Badge appearance="tint" size="small" color="informative">{state.progress.scheduling.paths.length} 条链路</Badge> : null}
        <span>{online} 台设备在线</span>
        <Tooltip content="本机托管终端" relationship="label">
          <Button className={styles.hosted} appearance="transparent" size="small" icon={<Desktop24Regular />} onClick={onHosted}>
            托管终端{hosted > 0 ? " · " + hosted : ""}
          </Button>
        </Tooltip>
        <span>v{state.version || "—"}</span>
      </div>
    </footer>
  );
}