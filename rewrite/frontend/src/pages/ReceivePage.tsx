import type { Job } from "@/api";
import { Badge, Button, ProgressBar, Text, makeStyles, tokens } from "@fluentui/react-components";
import { MailInbox24Regular, Pause24Regular } from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { formatBytes, formatDateTime } from "@/lib/format";
import { jobFinished, jobPausable, jobResumable, jobWaiting } from "@/lib/jobs";
import { jobStateLabel, percentOf, phaseLabel } from "@/lib/progress";
import EmptyState from "@/ui/EmptyState";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  summary: {
    display: "flex", gap: "28px", flexWrap: "wrap", padding: "10px 14px",
    borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  stat: { display: "grid", minWidth: "66px" },
  statValue: { fontWeight: tokens.fontWeightSemibold, fontVariantNumeric: "tabular-nums", fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400 },
  statLabel: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  progress: { display: "grid", gap: "4px" },
  actions: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap", paddingTop: "10px", borderTop: "1px solid " + tokens.colorNeutralStroke3 },
  spacer: { flex: 1 },
});

function stateColor(state: string): "brand" | "danger" | "success" | "warning" | "subtle" {
  if (jobWaiting({ state }) || state === "paused") return "warning";
  if (["approved", "transferring", "checking", "applying"].includes(state)) return "brand";
  if (["failed", "rejected"].includes(state)) return "danger";
  if (state === "complete") return "success";
  return "subtle";
}

function describe(job: Job): string {
  const who = job.requester || "对端设备";
  if (job.kind !== "project") return who + " 请求发送" + (job.kind === "single-file" ? "文件" : "文件夹") + "到本机";
  return job.direction === "push" ? who + " 请求写入本机项目" : who + " 请求取回本机项目内容";
}

export default function ReceivePage({ onReview }: { onReview: (job: Job) => void }) {
  const styles = useStyles();
  const state = useAppState();
  const jobs = state.jobs.filter((job) => !job.outgoing && !jobFinished(job));

  return (
    <PageShell
      title="接收申请"
      badge={<Badge appearance="tint" color={jobs.length ? "warning" : "subtle"}>{jobs.length} 个任务</Badge>}
      subtitle="批准后才会写入本机文件。"
    >
      {jobs.length === 0 ? (
        <EmptyState icon={<MailInbox24Regular />} title="暂无接收申请" text="对端发起同步或发送文件时会出现在这里。" />
      ) : jobs.map((job) => {
        const progress = job.progress;
        const percent = progress?.total ? percentOf(progress) || 0 : 0;
        const waiting = jobWaiting(job);
        return (
          <Panel
            key={job.id}
            icon={<MailInbox24Regular />}
            title={job.name}
            badge={<Badge appearance="tint" color={stateColor(job.state)}>{jobStateLabel(job.state)}</Badge>}
            description={describe(job)}
            footer={<>
              <Button appearance="outline" disabled={state.busy} onClick={() => runCommand({ action: waiting ? "reject" : "cancel-job", id: job.id })}>{waiting ? "拒绝" : "取消"}</Button>
              <Button appearance="primary" onClick={() => onReview(job)}>查看{waiting ? "并确认" : "详情"}</Button>
              <span className={styles.spacer} />
              {jobPausable(job) ? <Button appearance="outline" icon={<Pause24Regular />} onClick={() => runCommand({ action: "pause-job", id: job.id })}>暂停</Button> : null}
              {jobResumable(job) ? <Button appearance="outline" onClick={() => runCommand({ action: "resume-job", id: job.id })}>继续</Button> : null}
              {job.state === "paused" && !job.can_resume ? <Text className={styles.meta}>等待对方继续</Text> : null}
            </>}
          >
            <div className={styles.summary}>
              <div className={styles.stat}><Text className={styles.statValue}>{job.summary?.copy || 0}</Text><Text className={styles.statLabel}>文件</Text></div>
              <div className={styles.stat}><Text className={styles.statValue}>{formatBytes(job.summary?.bytes || 0)}</Text><Text className={styles.statLabel}>数据量</Text></div>
              {job.summary?.delete ? <div className={styles.stat}><Text className={styles.statValue}>{job.summary.delete}</Text><Text className={styles.statLabel}>移除项</Text></div> : null}
              {job.summary?.mkdir ? <div className={styles.stat}><Text className={styles.statValue}>{job.summary.mkdir}</Text><Text className={styles.statLabel}>文件夹</Text></div> : null}
              {job.created ? <div className={styles.stat}><Text className={styles.statValue}>{formatDateTime(job.created).slice(11)}</Text><Text className={styles.statLabel}>申请时间</Text></div> : null}
            </div>
            {progress && !waiting && job.state !== "paused" ? (
              <div className={styles.progress}>
                <ProgressBar value={percent / 100} />
                <Text className={styles.meta}>{phaseLabel(progress, jobStateLabel(job.state))}{progress.phase === "transfer" ? " · " + formatBytes(progress.done) + " / " + formatBytes(progress.total) + (progress.speed ? " · " + formatBytes(progress.speed) + "/s" : "") : ""}</Text>
              </div>
            ) : null}
          </Panel>
        );
      })}
    </PageShell>
  );
}
