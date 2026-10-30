import type { Job } from "@/api";
import { Badge, Button, Card, ProgressBar, Text, makeStyles, tokens } from "@fluentui/react-components";
import { MailInboxRegular } from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { formatBytes, formatDateTime } from "@/lib/format";
import { jobStateLabel, percentOf, phaseLabel } from "@/lib/progress";

const useStyles = makeStyles({
  card: { display: "grid", gap: "14px", padding: "18px" },
  row: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  name: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, flex: 1, minWidth: "200px" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  summary: { display: "flex", gap: "32px", flexWrap: "wrap", padding: "12px 16px", borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground2, border: "1px solid " + tokens.colorNeutralStroke3 },
  stat: { display: "grid", minWidth: "72px" },
  statValue: { fontWeight: tokens.fontWeightSemibold, fontVariantNumeric: "tabular-nums", fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400 },
  statLabel: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  actions: { display: "flex", gap: "8px", flexWrap: "wrap", paddingTop: "14px", borderTop: "1px solid " + tokens.colorNeutralStroke3 },
  empty: { display: "grid", placeItems: "center", gap: "8px", padding: "60px 20px", color: tokens.colorNeutralForeground3, textAlign: "center" },
});

function stateColor(state: string): "brand" | "danger" | "success" | "warning" | "subtle" {
  if (["waiting", "resume-waiting", "paused"].includes(state)) return "warning";
  if (["approved", "transferring", "checking", "applying"].includes(state)) return "brand";
  if (["failed", "rejected"].includes(state)) return "danger";
  if (state === "complete") return "success";
  return "subtle";
}

function directionLabel(job: Job) { return job.kind !== "project" ? "独立文件" : job.direction === "push" ? "对端写入本机" : "对端取回本机"; }
function description(job: Job) {
  if (job.kind !== "project") return "对端申请发送" + (job.kind === "single-file" ? "文件" : "文件夹") + "到本机";
  return job.direction === "push" ? "对端内容将覆盖本机项目" : "对端申请取回本机项目内容";
}
const isWaiting = (job: Job) => ["waiting", "resume-waiting"].includes(job.state);

export default function ReceivePage({ onReview }: { onReview: (job: Job) => void }) {
  const styles = useStyles();
  const state = useAppState();
  const jobs = state.jobs.filter((job) => !job.outgoing && !["complete", "failed", "cancelled", "rejected", "expired"].includes(job.state));

  return (
    <PageShell
      title="接收申请"
      badge={<Badge appearance="tint" color={jobs.length ? "warning" : "subtle"}>{jobs.length} 个任务</Badge>}
      subtitle="批准后才会写入本机文件；未批准的请求不会产生任何修改。"
    >
        {jobs.length === 0 ? (
          <div className={styles.empty}><MailInboxRegular style={{ fontSize: 28 }} /><Text weight="semibold">暂无接收申请</Text><Text size={200}>对端发起同步或发送文件时会出现在这里。</Text></div>
        ) : jobs.map((job) => {
          const progress = job.progress;
          const percent = progress?.total ? percentOf(progress) || 0 : 0;
          return (
            <Card key={job.id} className={styles.card}>
              <div className={styles.row}>
                <Badge appearance="tint" color={stateColor(job.state)}>{jobStateLabel(job.state)}</Badge>
                <Text className={styles.name}>{job.name}</Text>
                {job.created ? <Text className={styles.meta}>{formatDateTime(job.created)}</Text> : null}
              </div>
              <Text className={styles.meta}>{job.requester || "对端设备"} · {directionLabel(job)}</Text>
              <Text>{description(job)}</Text>
              <div className={styles.summary}>
                <div className={styles.stat}><Text className={styles.statValue}>{job.summary?.copy || 0}</Text><Text className={styles.statLabel}>文件</Text></div>
                <div className={styles.stat}><Text className={styles.statValue}>{formatBytes(job.summary?.bytes || 0)}</Text><Text className={styles.statLabel}>数据量</Text></div>
                {job.summary?.delete ? <div className={styles.stat}><Text className={styles.statValue}>{job.summary.delete}</Text><Text className={styles.statLabel}>移除项</Text></div> : null}
                {job.summary?.mkdir ? <div className={styles.stat}><Text className={styles.statValue}>{job.summary.mkdir}</Text><Text className={styles.statLabel}>文件夹</Text></div> : null}
              </div>
              {progress && !["waiting", "paused"].includes(job.state) ? (
                <div style={{ display: "grid", gap: 4 }}>
                  <ProgressBar value={percent / 100} />
                  <Text className={styles.meta}>{phaseLabel(progress, jobStateLabel(job.state))}{progress.phase === "transfer" ? " · " + formatBytes(progress.done) + " / " + formatBytes(progress.total) + (progress.speed ? " · " + formatBytes(progress.speed) + "/s" : "") : ""}</Text>
                </div>
              ) : null}
              <div className={styles.actions}>
                <Button appearance="outline" disabled={state.busy} onClick={() => runCommand({ action: isWaiting(job) ? "reject" : "cancel-job", id: job.id })}>{isWaiting(job) ? "拒绝" : "取消"}</Button>
                <Button appearance="primary" onClick={() => onReview(job)}>查看{isWaiting(job) ? "并确认" : "详情"}</Button>
                {["approved", "transferring"].includes(job.state) ? <Button appearance="outline" onClick={() => runCommand({ action: "pause-job", id: job.id })}>暂停</Button> : null}
                {job.state === "paused" && job.can_resume ? <Button appearance="outline" onClick={() => runCommand({ action: "resume-job", id: job.id })}>继续</Button> : null}
                {job.state === "paused" && !job.can_resume ? <Text size={200} className={styles.meta}>对方暂停，等待对方继续</Text> : null}
              </div>
            </Card>
          );
        })}
    </PageShell>
  );
}