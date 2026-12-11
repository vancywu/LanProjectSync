import { useState } from "react";
import type { Job } from "@/api";
import * as api from "@/api";
import { Badge, Button, MessageBar, ProgressBar, Text, makeStyles, tokens } from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  MailInbox24Regular,
  Pause24Regular,
  Play24Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { formatBytes, formatDateTime } from "@/lib/format";
import { jobFinished, jobPausable, jobResumable, jobRunning, jobWaiting } from "@/lib/jobs";
import { jobStateLabel, percentOf, phaseLabel, progressSummary, remainingText } from "@/lib/progress";
import EmptyState from "@/ui/EmptyState";
import Panel from "@/ui/Panel";
import MetricStrip from "@/ui/MetricStrip";
import { List, ListRow } from "@/ui/List";
import TransferDetailsPanel, { TransferDetailsToggle, jobDetailsProps } from "@/ui/TransferDetailsPanel";

const useStyles = makeStyles({
  meta: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  progress: {
    display: "grid",
    gap: "6px",
    padding: "9px 12px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  progressHead: {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    gap: "8px",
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
  const who = (job.requester || "对端设备") + (job.initiator === "agent" ? "（Harness）" : "");
  if (job.kind !== "project") return who + " 请求发送" + (job.kind === "single-file" ? "文件" : "文件夹") + "到本机";
  return job.direction === "push" ? who + " 请求写入本机项目" : who + " 请求取回本机项目内容";
}

export default function ReceivePage({ onReview }: { onReview: (job: Job) => void }) {
  const styles = useStyles();
  const state = useAppState();
  const [termError, setTermError] = useState("");
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const toggleExpanded = (id: string) => setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  const jobs = state.jobs.filter((job) => !job.outgoing && !jobFinished(job));
  const waitingJobs = jobs.filter((job) => jobWaiting(job)).length;
  const runningJobs = jobs.filter((job) => jobRunning(job)).length;
  const termRequests = state.terminal.requests.filter((req) => req.state === "waiting");

  async function actTerminal(op: "approve" | "reject", id: string) {
    setTermError("");
    try {
      await api.terminal("", { op, id });
    } catch (error) {
      setTermError(String(error));
    }
  }

  const totalPending = waitingJobs + termRequests.length;

  return (
    <PageShell
      title="接收审批"
      badge={<Badge appearance="tint" color={totalPending ? "warning" : "subtle"}>{totalPending} 项待审批</Badge>}
    >
      <MetricStrip items={[
        { label: "待审批同步", value: waitingJobs, icon: <MailInbox24Regular /> },
        { label: "进行中接收", value: runningJobs, icon: <ArrowDownload24Regular /> },
        { label: "终端访问申请", value: termRequests.length, icon: <WindowConsole20Regular /> },
      ]} />

      {termRequests.length > 0 ? (
        <Panel
          title="远程终端接入申请"
          icon={<WindowConsole20Regular />}
          badge={<Badge appearance="tint" color="warning">{termRequests.length}</Badge>}
        >
          {termError ? <MessageBar intent="error">{termError}</MessageBar> : null}
          <List>
            {termRequests.map((request) => (
              <ListRow
                key={request.id}
                title={request.name || "远程终端请求"}
                subtitle={(request.device || "未知设备") + " · " + formatDateTime(request.created)}
                badge={<Badge density="compact" appearance="tint" color="warning">等待批准</Badge>}
                actions={<>
                  <Button size="small" appearance="outline" onClick={() => void actTerminal("reject", request.id)}>拒绝</Button>
                  <Button size="small" appearance="primary" onClick={() => void actTerminal("approve", request.id)}>允许</Button>
                </>}
              />
            ))}
          </List>
        </Panel>
      ) : null}

      {jobs.length === 0 && termRequests.length === 0 ? (
        <EmptyState
          icon={<MailInbox24Regular />}
          title="暂无待处理请求"
          text="收到文件同步或终端申请时会显示在这里"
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
              {jobResumable(job) ? <Button appearance="outline" icon={<Play24Regular />} onClick={() => runCommand({ action: "resume-job", id: job.id })}>继续</Button> : null}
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
            {progress && !waiting ? (() => {
              const expanded = !!expandedIds[job.id];
              const detailsId = `receive-transfer-details-${job.id}`;
              return (
                <div className={styles.progress}>
                  <ProgressBar value={percent === undefined ? undefined : percent / 100} />
                  <div className={styles.progressHead}>
                    <Text className={styles.meta}>
                      {phaseLabel(progress, jobStateLabel(job.state))}
                      {summary ? " · " + summary : ""}
                      {progress.phase === "transfer" && progress.speed ? " · " + formatBytes(progress.speed) + "/s" : ""}
                      {remainingText(progress) ? " · 剩余 " + remainingText(progress) : ""}
                    </Text>
                    <TransferDetailsToggle
                      expanded={expanded}
                      onToggle={() => toggleExpanded(job.id)}
                      controlsId={detailsId}
                    />
                  </div>
                  {expanded ? <TransferDetailsPanel {...jobDetailsProps(job, detailsId)} /> : null}
                </div>
              );
            })() : null}
          </Panel>
        );
      })}
    </PageShell>
  );
}
