import { Badge, Button, ProgressBar, Text, Tooltip, makeStyles, tokens } from "@/ui/fluent";
import { Desktop24Regular, Dismiss24Regular, Pause24Regular, Play24Regular } from "@fluentui/react-icons";
import { useAppState, runCommand } from "@/app/state";
import { formatBytes } from "@/lib/format";
import { jobPausable, jobResumable, jobRunning } from "@/lib/jobs";
import { percentOf, phaseLabel, remainingText } from "@/lib/progress";

const useStyles = makeStyles({
  root: {
    display: "flex", alignItems: "center", gap: "10px", height: "40px", flexShrink: 0,
    padding: "0 16px", borderTop: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1, color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200,
  },
  dot: { width: "8px", height: "8px", borderRadius: "50%", backgroundColor: tokens.colorPaletteGreenForeground1, flexShrink: 0 },
  dotError: { backgroundColor: tokens.colorPaletteRedForeground1 },
  dotBusy: { backgroundColor: tokens.colorBrandForeground1 },
  message: { minWidth: 0, maxWidth: "240px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", flexShrink: 1 },
  progress: { flexGrow: 4, flexShrink: 0, minWidth: "220px", maxWidth: "560px" },
  stats: { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", maxWidth: "230px", fontVariantNumeric: "tabular-nums" },
  grow: { flex: 1 },
  meta: { display: "flex", alignItems: "center", gap: "6px", flexShrink: 0, fontSize: tokens.fontSizeBase200 },
  "@media (max-width: 900px)": {
    message: { maxWidth: "180px" },
    progress: { flexGrow: 4, flexShrink: 0, minWidth: "150px", maxWidth: "380px" },
  },
  "@media (max-width: 650px)": {
    stats: { display: "none" },
    progress: { flexGrow: 4, flexShrink: 0, minWidth: "110px", maxWidth: "260px" },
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
    state.jobs.find((job) => !job.outgoing && (jobRunning(job) || job.state === "paused")) || null;
  const progress = !state.busy && activeIncoming?.progress?.phase ? activeIncoming.progress : state.progress;
  const visible = busy || !!state.error;
  const percent = percentOf(progress);
  const label = state.error || (visible ? phaseLabel(progress, state.message) : "就绪");
  const active = activeOutgoing || activeIncoming;
  const canPause = !!active && jobPausable(active);
  const canResume = !!active && jobResumable(active);

  return (
    <footer className={styles.root}>
      <span className={dot} aria-hidden="true" />
      <Text className={styles.message} title={label}>{label}</Text>
      {visible ? (
        <>
          <ProgressBar className={styles.progress} thickness="medium" value={percent === undefined ? undefined : percent / 100} />
          <span className={styles.stats}>
            {formatBytes(progress.done)} / {formatBytes(progress.total)}{progress.speed ? " · " + formatBytes(progress.speed) + "/s" : ""}{remainingText(progress) ? " · 剩余 " + remainingText(progress) : ""}
          </span>
          {active ? (
            canPause ? (
              <Tooltip content="暂停" relationship="label"><Button size="small" appearance="subtle" icon={<Pause24Regular />} onClick={() => void runCommand(activeOutgoing ? { action: "pause-transfer" } : { action: "pause-job", id: activeIncoming!.id })} aria-label="暂停" /></Tooltip>
            ) : canResume ? (
              <Tooltip content="继续" relationship="label"><Button size="small" appearance="subtle" icon={<Play24Regular />} onClick={() => void runCommand(activeOutgoing ? { action: "resume-transfer" } : { action: "resume-job", id: activeIncoming!.id })} aria-label="继续" /></Tooltip>
            ) : null
          ) : null}
          {active ? (
            <Tooltip content="取消任务" relationship="label"><Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => void runCommand(activeOutgoing ? { action: "cancel-transfer" } : { action: "cancel-job", id: activeIncoming!.id })} aria-label="取消任务" /></Tooltip>
          ) : null}
        </>
      ) : null}
      <span className={styles.grow} />
      <div className={styles.meta}>
        {state.progress.scheduling && state.progress.scheduling.paths.length > 1 ? <Badge appearance="tint" size="small" color="informative">{state.progress.scheduling.paths.length} 条链路</Badge> : null}
        <span>{online} 在线</span>
        <Button className={styles.meta} appearance="subtle" size="small" icon={<Desktop24Regular />} onClick={onHosted} aria-label="本机托管终端">
          {hosted > 0 ? hosted : null}
        </Button>
      </div>
    </footer>
  );
}
