import { Badge, Button, ProgressBar, Text, Tooltip, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { Desktop24Regular, Dismiss24Regular, Pause24Regular, Play24Regular } from "@fluentui/react-icons";
import { useAppState, runCommand } from "@/app/state";
import { formatBytes } from "@/lib/format";
import { jobPausable, jobResumable, jobRunning } from "@/lib/jobs";
import { percentOf, phaseLabel, progressSummary, remainingText } from "@/lib/progress";

const useStyles = makeStyles({
  root: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    height: "38px",
    flexShrink: 0,
    padding: "0 16px",
    borderTop: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200,
    zIndex: 3,
  },
  statusPill: {
    display: "inline-flex",
    alignItems: "center",
    gap: "7px",
    minWidth: 0,
    maxWidth: "240px",
    "@media (max-width: 900px)": { maxWidth: "170px" },
  },
  dot: {
    width: "7px",
    height: "7px",
    borderRadius: "50%",
    backgroundColor: tokens.colorPaletteGreenForeground1,
    flexShrink: 0,
  },
  dotError: { backgroundColor: tokens.colorPaletteRedForeground1 },
  dotBusy: {
    backgroundColor: tokens.colorBrandForeground1,
    boxShadow: "0 0 0 3px " + tokens.colorBrandBackground2,
  },
  dotPaused: { backgroundColor: tokens.colorPaletteYellowForeground1 },
  message: {
    minWidth: 0,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
    color: tokens.colorNeutralForeground2,
  },
  progress: {
    flexGrow: 3,
    flexShrink: 0,
    minWidth: "160px",
    maxWidth: "440px",
    "@media (max-width: 900px)": { flexGrow: 2, minWidth: "130px", maxWidth: "320px" },
    "@media (max-width: 650px)": { flexGrow: 2, minWidth: "100px", maxWidth: "240px" },
  },
  stats: {
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
    maxWidth: "250px",
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorNeutralForeground3,
    "@media (max-width: 650px)": { display: "none" },
  },
  actionBtn: {
    minWidth: "26px",
    minHeight: "26px",
    paddingInline: "4px",
  },
  grow: { flex: 1 },
  meta: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    flexShrink: 0,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  onlineChip: {
    display: "inline-flex",
    alignItems: "center",
    gap: "6px",
    padding: "2px 9px",
    borderRadius: tokens.borderRadiusCircular,
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground2,
    fontSize: "11px",
  },
  onlineDot: {
    width: "6px",
    height: "6px",
    borderRadius: "50%",
    backgroundColor: tokens.colorPaletteGreenForeground1,
  },
  hostedBtn: {
    minHeight: "26px",
    paddingInline: "8px",
    borderRadius: "8px",
    gap: "5px",
    fontVariantNumeric: "tabular-nums",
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
  const activeOutgoing = state.active_job ? state.jobs.find((job) => job.id === state.active_job?.id) || null : null;
  const activeIncoming =
    state.jobs.find((job) => !job.outgoing && job.id === state.progress.task_id) ||
    state.jobs.find((job) => !job.outgoing && (jobRunning(job) || job.state === "paused")) ||
    null;
  const active = activeOutgoing || activeIncoming;
  const paused = !!active && active.state === "paused";
  const progress = !state.busy && activeIncoming?.progress?.phase ? activeIncoming.progress : state.progress;
  const visible = busy || paused || !!state.error;
  const percent = percentOf(progress);
  const label = state.error || (paused ? "已暂停" : visible ? phaseLabel(progress, state.message) : "就绪");
  const canPause = !!active && jobPausable(active);
  const canResume = !!active && jobResumable(active);
  const summary = progressSummary(progress);
  const eta = !paused ? remainingText(progress) : "";
  const speedText = !paused && progress.phase === "transfer" && progress.speed ? " · " + formatBytes(progress.speed) + "/s" : "";
  const statsText = (summary || "准备就绪") + speedText + (eta ? " · 剩余 " + eta : "");

  return (
    <footer className={styles.root}>
      <span className={styles.statusPill}>
        <span
          className={mergeClasses(
            styles.dot,
            state.error ? styles.dotError : paused ? styles.dotPaused : busy ? styles.dotBusy : undefined,
          )}
          aria-hidden="true"
        />
        <Text className={styles.message} title={label}>{label}</Text>
      </span>
      {visible ? (
        <>
          {paused ? <Badge appearance="tint" color="warning" size="small">已暂停</Badge> : null}
          <ProgressBar
            className={styles.progress}
            thickness="medium"
            value={percent === undefined ? (paused ? 0 : undefined) : percent / 100}
          />
          <span className={styles.stats}>{statsText}</span>
          {active ? (
            canPause ? (
              <Tooltip content="暂停" relationship="label">
                <Button
                  className={styles.actionBtn}
                  size="small"
                  appearance="subtle"
                  icon={<Pause24Regular />}
                  onClick={() => void runCommand(activeOutgoing ? { action: "pause-transfer" } : { action: "pause-job", id: activeIncoming!.id })}
                  aria-label="暂停"
                />
              </Tooltip>
            ) : canResume ? (
              <Tooltip content="继续" relationship="label">
                <Button
                  className={styles.actionBtn}
                  size="small"
                  appearance="subtle"
                  icon={<Play24Regular />}
                  onClick={() => void runCommand(activeOutgoing ? { action: "resume-transfer" } : { action: "resume-job", id: activeIncoming!.id })}
                  aria-label="继续"
                />
              </Tooltip>
            ) : null
          ) : null}
          {active ? (
            <Tooltip content="取消任务" relationship="label">
              <Button
                className={styles.actionBtn}
                size="small"
                appearance="subtle"
                icon={<Dismiss24Regular />}
                onClick={() => void runCommand(activeOutgoing ? { action: "cancel-transfer" } : { action: "cancel-job", id: activeIncoming!.id })}
                aria-label="取消任务"
              />
            </Tooltip>
          ) : null}
        </>
      ) : null}
      <span className={styles.grow} />
      <div className={styles.meta}>
        {state.progress.scheduling && state.progress.scheduling.paths.length > 1 ? (
          <Badge appearance="tint" size="small" color="informative">{state.progress.scheduling.paths.length} 条链路</Badge>
        ) : null}
        <span className={styles.onlineChip}>
          <span className={styles.onlineDot} aria-hidden="true" />
          {online} 在线
        </span>
        <Tooltip content="查看本机托管终端" relationship="label">
          <Button
            className={styles.hostedBtn}
            appearance="subtle"
            size="small"
            icon={<Desktop24Regular />}
            onClick={onHosted}
            aria-label="本机托管终端"
          >
            {hosted > 0 ? hosted : null}
          </Button>
        </Tooltip>
      </div>
    </footer>
  );
}
