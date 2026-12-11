import { Badge, Button, ProgressBar, Text, Tooltip, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { Desktop24Regular, Dismiss24Regular, Pause24Regular, Play24Regular } from "@fluentui/react-icons";
import { useAppState, runCommand } from "@/app/state";
import { formatBytes } from "@/lib/format";
import { jobPausable, jobResumable, jobRunning } from "@/lib/jobs";
import { percentOf, phaseLabel, progressSummary, remainingText } from "@/lib/progress";
import PresenceDot from "@/ui/PresenceDot";

const useStyles = makeStyles({
  root: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    height: "36px",
    flexShrink: 0,
    padding: "0 14px",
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
  message: {
    minWidth: 0,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200,
  },
  progress: {
    flexGrow: 3,
    flexShrink: 0,
    minWidth: "160px",
    maxWidth: "420px",
    "@media (max-width: 900px)": { flexGrow: 2, minWidth: "130px", maxWidth: "300px" },
    "@media (max-width: 650px)": { flexGrow: 2, minWidth: "100px", maxWidth: "220px" },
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
    minWidth: "24px",
    minHeight: "24px",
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
    padding: "2px 8px",
    borderRadius: tokens.borderRadiusCircular,
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
  },
  hostedBtn: {
    minHeight: "24px",
    paddingInline: "8px",
    borderRadius: "6px",
    gap: "5px",
    fontVariantNumeric: "tabular-nums",
    position: "relative",
  },
  version: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontVariantNumeric: "tabular-nums",
    "@media (max-width: 780px)": { display: "none" },
  },
});

interface Props {
  online: number;
  hosted: number;
  onHosted: () => void;
  onAgentConfirm: () => void;
}

export default function StatusBar({ online, hosted, onHosted, onAgentConfirm }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const busy = state.busy || state.receiving;
  const agentActive = !!state.agent?.active;
  const activeOutgoing = state.active_job ? state.jobs.find((job) => job.id === state.active_job?.id) || null : null;
  const activeIncoming = agentActive ? null : (
    state.jobs.find((job) => !job.outgoing && job.id === state.progress.task_id) ||
    state.jobs.find((job) => !job.outgoing && (jobRunning(job) || job.state === "paused")) ||
    null
  );
  const active = activeOutgoing || activeIncoming;
  const paused = !!active && active.state === "paused";
  const progress = !state.busy && activeIncoming?.progress?.phase ? activeIncoming.progress : state.progress;
  const showProgress = busy || paused;
  const percent = percentOf(progress);
  const label = state.error || (paused ? "已暂停" : showProgress ? phaseLabel(progress, state.message) : "就绪");
  const canPause = !!active && jobPausable(active);
  const canResume = !!active && jobResumable(active);
  const cancelAction = activeOutgoing || (state.busy && !state.agent?.confirmation)
    ? { action: "cancel-transfer" } as const
    : activeIncoming ? { action: "cancel-job", id: activeIncoming.id } as const : null;
  const summary = progressSummary(progress);
  const eta = !paused ? remainingText(progress) : "";
  const speedText = !paused && progress.phase === "transfer" && progress.speed ? " · " + formatBytes(progress.speed) + "/s" : "";
  const statsText = (summary || "准备就绪") + speedText + (eta ? " · 剩余 " + eta : "");
  const waitingRequests = state.terminal?.requests?.filter((item) => item.state === "waiting").length || 0;

  return (
    <footer className={styles.root}>
      <span className={styles.statusPill}>
        <PresenceDot tone={state.error ? "error" : paused ? "warning" : busy ? "connected" : "online"} size="sm" />
        <Text className={styles.message} title={label}>{label}</Text>
      </span>
      {showProgress ? (
        <>
          {paused ? <Badge density="compact" appearance="tint" color="warning" size="small">已暂停</Badge> : null}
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
          {cancelAction ? (
            <Tooltip content="取消任务" relationship="label">
              <Button
                className={styles.actionBtn}
                size="small"
                appearance="subtle"
                icon={<Dismiss24Regular />}
                onClick={() => void runCommand(cancelAction)}
                aria-label="取消任务"
              />
            </Tooltip>
          ) : null}
        </>
      ) : null}
      <span className={styles.grow} />
      <div className={styles.meta}>
        {state.agent?.confirmation ? <Button size="small" appearance="outline" onClick={onAgentConfirm}>确认 Harness 传输</Button>
          : state.agent?.active ? <Badge size="small" appearance="tint" color="informative">Harness</Badge> : null}
        {state.progress.scheduling && state.progress.scheduling.paths.length > 1 ? (
          <Badge density="compact" appearance="tint" size="small" color="informative">{state.progress.scheduling.paths.length} 条链路</Badge>
        ) : null}
        <span className={styles.onlineChip}>
          <PresenceDot tone={online > 0 ? "online" : "offline"} size="sm" />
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
            {waitingRequests > 0 ? <Badge density="compact" size="small" appearance="filled" color="warning">{waitingRequests}</Badge> : null}
          </Button>
        </Tooltip>
        {state.version ? <span className={mergeClasses(styles.version)}>v{state.version}</span> : null}
      </div>
    </footer>
  );
}
