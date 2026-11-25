import type { Job } from "@/api";
import { Badge, Button, ProgressBar, Text, makeStyles, tokens } from "@/ui/fluent";
import { MailInbox24Regular, Pause24Regular } from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { formatBytes, formatDateTime } from "@/lib/format";
import { jobFinished, jobPausable, jobResumable, jobWaiting } from "@/lib/jobs";
import { jobStateLabel, percentOf, phaseLabel, progressSummary, remainingText } from "@/lib/progress";
import EmptyState from "@/ui/EmptyState";
import Panel from "@/ui/Panel";
import MetricStrip from "@/ui/MetricStrip";

const useStyles = makeStyles({
  meta: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  progress: {
    display: "grid",
    gap: "6px",
    padding: "10px 12px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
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
      subtitle="审批来自对端设备的文件与项目同步请求"
      badge={<Badge appearance="tint" color={jobs.length ? "warning" : "subtle"}>{jobs.length} 个任务</Badge>}
    >
      {jobs.length === 0 ? (
        <EmptyState
          icon={<MailInbox24Regular />}
          title="暂无接收申请"
          text="当局域网设备向本机发送文件或请求同步时，申请卡片会出现在这里"
        />
      ) : jobs.map((job) => {
        const progress = job.progress;
        const percent = progress?.total ? percentOf(progress) : undefined;
        const waiting = jobWaiting(job);
        const summary = progress
          ? (progress.phase === "transfer" && progress.total
            ? formatBytes(progress.done) + " / " + formatBytes(progress.total)
            : progressSummary(progress))
          : "";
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
            <MetricStrip compact items={[
              { label: "文件", value: job.summary?.copy || 0 },
              { label: "数据量", value: formatBytes(job.summary?.bytes || 0) },
              ...(job.summary?.delete ? [{ label: "移除项", value: job.summary.delete }] : []),
              ...(job.summary?.mkdir ? [{ label: "文件夹", value: job.summary.mkdir }] : []),
              ...(job.created ? [{ label: "申请时间", value: formatDateTime(job.created).slice(11) }] : []),
            ]} />
            {progress && !waiting && job.state !== "paused" ? (
              <div className={styles.progress}>
                <ProgressBar value={percent === undefined ? undefined : percent / 100} />
                <Text className={styles.meta}>
                  {phaseLabel(progress, jobStateLabel(job.state))}
                  {summary ? " · " + summary : ""}
                  {progress.phase === "transfer" && progress.speed ? " · " + formatBytes(progress.speed) + "/s" : ""}
                  {remainingText(progress) ? " · 剩余 " + remainingText(progress) : ""}
                </Text>
              </div>
            ) : null}
          </Panel>
        );
      })}
    </PageShell>
  );
}
