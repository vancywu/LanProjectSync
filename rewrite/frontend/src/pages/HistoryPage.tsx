import { useMemo, useState } from "react";
import type { Job } from "@/api";
import {
  Badge, Button, Tab, TabList, Text, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  ArrowClockwise24Regular,
  ArrowDownload24Regular,
  ArrowUpload24Regular,
  CheckmarkCircle24Regular,
  ChevronDown24Regular,
  ChevronRight24Regular,
  DocumentCopy24Regular,
  History24Regular,
  Warning24Regular,
} from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { PageColumns } from "@/app/PageLayout";
import { useShell } from "@/app/AppProvider";
import { formatBytes, formatDateTime } from "@/lib/format";
import { jobFinished } from "@/lib/jobs";
import { jobStateLabel } from "@/lib/progress";
import EmptyState from "@/ui/EmptyState";
import MetricStrip from "@/ui/MetricStrip";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  item: {
    display: "grid",
    gap: "6px",
    padding: "10px 12px",
    borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  record: {
    borderRadius: "9px",
    border: "1px solid " + tokens.colorNeutralStroke3,
    overflow: "hidden",
    backgroundColor: tokens.colorNeutralBackground1,
  },
  itemHead: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  strong: { fontWeight: tokens.fontWeightSemibold },
  meta: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
    fontVariantNumeric: "tabular-nums",
  },
  path: { fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  grow: { flex: 1, minWidth: "8px" },
  filters: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  list: { display: "grid", gap: "6px" },
  row: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    minHeight: "48px",
    padding: "7px 12px",
    cursor: "pointer",
    transitionDuration: "120ms",
    transitionProperty: "background-color",
    ":hover": { backgroundColor: tokens.colorNeutralBackground2 },
  },
  rowOpen: { backgroundColor: tokens.colorNeutralBackground2 },
  dirIcon: {
    width: "28px",
    height: "28px",
    borderRadius: "7px",
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground2,
    display: "grid",
    placeItems: "center",
    flexShrink: 0,
    "& svg": { width: "16px", height: "16px" },
  },
  rowCopy: { display: "grid", gap: "1px", flex: 1, minWidth: 0 },
  rowName: { fontWeight: tokens.fontWeightSemibold, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  amount: { fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" },
  detail: {
    display: "grid",
    gridTemplateColumns: "repeat(auto-fit, minmax(150px, 1fr))",
    gap: "8px 16px",
    padding: "10px 14px",
    backgroundColor: tokens.colorNeutralBackground2,
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
  },
  detailLabel: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  detailValue: {
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    overflowWrap: "anywhere",
    fontVariantNumeric: "tabular-nums",
  },
  failure: {
    display: "grid",
    gap: "2px",
    paddingTop: "6px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
  },
});

const FILTERS = [
  { id: "all", label: "全部" },
  { id: "complete", label: "完成" },
  { id: "failed", label: "失败" },
  { id: "cancelled", label: "已取消" },
] as const;
type Filter = (typeof FILTERS)[number]["id"];

function backupStateLabel(state: string) {
  if (state === "ready") return "可恢复";
  if (state === "restored") return "已恢复";
  if (state === "rolled_back") return "已回滚";
  return state;
}

function directionLabel(job: Job) {
  if (job.outgoing) return job.direction === "push" ? "发送到对端" : "从对端取回";
  return job.direction === "push" ? "从对端接收" : "发送到对端";
}

function isOutgoingArrow(job: Job) {
  return (job.outgoing && job.direction === "push") || (!job.outgoing && job.direction !== "push");
}

function hint(job: Job, resumeEnabled: boolean) {
  if (job.state === "failed") return "检查网络、权限或文件占用；可到设置页导出诊断";
  if (job.state === "cancelled") return resumeEnabled ? "可续传时，在上方继续" : "传输已取消，可重新检查并同步";
  if (job.state === "rejected") return "接收端拒绝了本次传输";
  return "";
}

export default function HistoryPage() {
  const styles = useStyles();
  const state = useAppState();
  const { ask } = useShell();
  const [filter, setFilter] = useState<Filter>("all");
  const [expanded, setExpanded] = useState<string | null>(null);

  const history = useMemo(() => state.jobs.filter(jobFinished), [state.jobs]);
  const counts = useMemo(() => ({
    all: history.length,
    complete: history.filter((job) => job.state === "complete").length,
    failed: history.filter((job) => job.state === "failed").length,
    cancelled: history.filter((job) => job.state === "cancelled").length,
  }), [history]);
  const filtered = filter === "all" ? history : history.filter((job) => job.state === filter);

  return (
    <PageShell title="传输历史" subtitle="已完成同步记录、异常重传、断点续传、冲突副本与覆盖前备份">
      <MetricStrip items={[
        { label: "历史记录", value: counts.all, icon: <History24Regular /> },
        { label: "已完成", value: counts.complete, icon: <CheckmarkCircle24Regular /> },
        { label: "待重传 / 续传", value: state.retries.length + state.resumes.length, icon: <Warning24Regular /> },
        { label: "可恢复备份", value: state.backups.length, icon: <ArrowClockwise24Regular /> },
      ]} />

      {state.retries.length ? (
        <Panel
          title="未应用文件"
          icon={<Warning24Regular />}
          badge={<Badge appearance="tint" color="warning">{state.retries.length} 组</Badge>}
          description="已写入的文件不会回滚，可仅重试失败部分"
        >
          {state.retries.map((retry) => (
            <div key={retry.id} className={styles.item}>
              <div className={styles.itemHead}>
                <Text className={styles.strong}>{retry.root}</Text>
                <Text className={styles.meta}>{retry.count} 个文件 · {formatDateTime(retry.updated)}</Text>
                <span className={styles.grow} />
                <Button size="small" appearance="primary" disabled={state.busy} onClick={() => runCommand({ action: "retry-failed", id: retry.id })}>重试</Button>
                <Button size="small" appearance="outline" disabled={state.busy} onClick={() => ask("放弃未应用文件", "删除暂存副本并停止重试，已应用文件保持不变", () => runCommand({ action: "discard-failed", id: retry.id }))}>放弃</Button>
              </div>
              {retry.failures?.slice(0, 5).map((failure) => (
                <div key={failure.path} className={styles.failure}>
                  <Text className={mergeClasses(styles.meta, styles.path)} title={failure.path}>{failure.path}</Text>
                  <Text className={styles.meta}>{failure.error} · 已尝试 {failure.attempts} 次</Text>
                </div>
              ))}
              {retry.count > 5 ? <Text className={styles.meta}>另有 {retry.count - 5} 个文件未展开</Text> : null}
            </div>
          ))}
        </Panel>
      ) : null}

      {state.resumes.length ? (
        <Panel
          title="可续传会话"
          icon={<ArrowDownload24Regular />}
          badge={<Badge appearance="tint" color="informative">{state.resumes.length}</Badge>}
          description="仅补传中断前尚未完成的文件"
        >
          {state.resumes.map((resume) => (
            <div key={resume.id} className={styles.item}>
              <div className={styles.itemHead}>
                <Text className={styles.strong}>{resume.project} → {resume.remote}</Text>
                <span className={styles.grow} />
                <Button size="small" appearance="primary" disabled={state.busy} onClick={() => runCommand({ action: "resume-transfer-session", id: resume.id })}>继续传输</Button>
                <Button size="small" appearance="outline" disabled={state.busy} onClick={() => ask("删除续传会话", "放弃未完成传输并删除暂存文件", () => runCommand({ action: "discard-transfer-session", id: resume.id }))}>删除</Button>
              </div>
              <Text className={styles.meta}>{formatBytes(resume.bytes)} · {resume.files} 个动作 · {formatDateTime(resume.created)}</Text>
            </div>
          ))}
        </Panel>
      ) : null}

      <Panel
        title="传输记录"
        icon={<History24Regular />}
        badge={<Badge appearance="tint" color="subtle">{history.length}</Badge>}
        actions={<Button size="small" appearance="outline" disabled={state.busy || !history.length} onClick={() => ask("清空传输记录", "清除已结束的传输记录，不影响项目文件、备份和日志", () => runCommand({ action: "clear-history" }))}>清空记录</Button>}
      >
        {history.length === 0 ? (
          <EmptyState compact icon={<History24Regular />} title="暂无传输记录" />
        ) : (
          <>
            <div className={styles.filters}>
              <TabList selectedValue={filter} onTabSelect={(_, data) => setFilter(data.value as Filter)} size="small">
                {FILTERS.map((item) => (
                  <Tab key={item.id} value={item.id}>{`${item.label} ${counts[item.id]}`}</Tab>
                ))}
              </TabList>
            </div>
            {filtered.length === 0 ? <EmptyState compact title="没有匹配的记录" /> : (
              <div className={styles.list}>
                {filtered.map((job) => (
                  <div key={job.id} className={styles.record}>
                    <div
                      className={mergeClasses(styles.row, expanded === job.id && styles.rowOpen)}
                      onClick={() => setExpanded(expanded === job.id ? null : job.id)}
                    >
                      <span className={styles.dirIcon}>
                        {isOutgoingArrow(job) ? <ArrowUpload24Regular /> : <ArrowDownload24Regular />}
                      </span>
                      <Badge
                        density="compact"
                        size="small"
                        appearance="tint"
                        color={job.state === "complete" ? "success" : job.state === "failed" ? "danger" : job.state === "cancelled" ? "warning" : "subtle"}
                      >
                        {jobStateLabel(job.state)}
                      </Badge>
                      <div className={styles.rowCopy}>
                        <span className={styles.rowName}>{job.name}</span>
                        <span className={styles.meta}>{directionLabel(job)} · {formatDateTime(job.created)}</span>
                      </div>
                      <Text className={mergeClasses(styles.meta, styles.amount)}>{formatBytes(job.summary?.bytes || 0)}</Text>
                      {expanded === job.id ? <ChevronDown24Regular /> : <ChevronRight24Regular />}
                    </div>
                    {expanded === job.id ? (
                      <div className={styles.detail}>
                        <div><div className={styles.detailLabel}>发起方</div><div className={styles.detailValue}>{job.requester || "本机"}</div></div>
                        <div><div className={styles.detailLabel}>变更统计</div><div className={styles.detailValue}>{job.summary?.copy || 0} 复制 / {job.summary?.mkdir || 0} 目录 / {job.summary?.delete || 0} 删除</div></div>
                        <div><div className={styles.detailLabel}>开始时间</div><div className={styles.detailValue}>{formatDateTime(job.created)}</div></div>
                        <div><div className={styles.detailLabel}>任务 ID</div><div className={styles.detailValue}><code>{job.id.slice(0, 12)}</code></div></div>
                        {hint(job, state.resume_enabled) ? <div style={{ gridColumn: "1 / -1" }} className={styles.meta}>{hint(job, state.resume_enabled)}</div> : null}
                      </div>
                    ) : null}
                  </div>
                ))}
              </div>
            )}
          </>
        )}
      </Panel>

      <PageColumns>
        <Panel
          title="可恢复备份"
          icon={<ArrowClockwise24Regular />}
          description="恢复覆盖前保留的版本"
          badge={<Badge appearance="tint" color="subtle">{state.backups.length}</Badge>}
        >
          {state.backups.length === 0 ? (
            <EmptyState compact title="暂无备份" text="在设置中开启历史备份后，覆盖前的文件版本将保留在此处" />
          ) : state.backups.map((backup) => (
            <div key={backup.id} className={styles.item}>
              <div className={styles.itemHead}>
                <Text className={styles.strong}>{backup.root}</Text>
                <span className={styles.grow} />
                <Button
                  size="small"
                  appearance="outline"
                  disabled={state.busy || ["restored", "rolled_back"].includes(backup.state)}
                  onClick={() => ask("恢复备份", "恢复到本次传输之前的状态", () => runCommand({ action: "restore", id: backup.id }))}
                >
                  恢复
                </Button>
              </div>
              <Text className={styles.meta}>{formatDateTime(backup.time)} · {backupStateLabel(backup.state)}{backup.legacy ? " · 旧版备份" : ""}</Text>
            </div>
          ))}
        </Panel>

        <Panel
          title="冲突版本"
          icon={<DocumentCopy24Regular />}
          badge={<Badge appearance="tint" color={state.conflicts.length ? "warning" : "subtle"}>{state.conflicts.length}</Badge>}
          actions={state.conflicts.length ? (
            <Button size="small" appearance="outline" disabled={state.busy} onClick={() => ask("清空冲突记录", "只清空记录，不删除 .lps-conflicts 中的副本文件", () => runCommand({ action: "conflict-clear" }))}>清空记录</Button>
          ) : undefined}
        >
          {state.conflicts.length === 0 ? (
            <EmptyState compact title="暂无冲突副本" text="双向自动同步产生冲突时，覆盖前的本机副本会保留在此处" />
          ) : state.conflicts.map((conflict) => (
            <div key={conflict.id} className={styles.item}>
              <div className={styles.itemHead}>
                <Text className={styles.strong}>{conflict.project_name} · {conflict.path}</Text>
                <span className={styles.grow} />
                <Button
                  size="small"
                  appearance="outline"
                  disabled={state.busy || conflict.restored}
                  onClick={() => ask("恢复冲突版本", "将覆盖当前项目文件；若自动同步已开启，对端可能再次覆盖", () => runCommand({ action: "conflict-restore", id: conflict.id }))}
                >
                  恢复
                </Button>
              </div>
              <Text className={styles.meta}>{formatDateTime(conflict.time)} · {formatBytes(conflict.size)} · {conflict.restored ? "已恢复" : "保留中"}</Text>
              <Text className={mergeClasses(styles.meta, styles.path)} title={conflict.copy}>{conflict.copy}</Text>
            </div>
          ))}
        </Panel>
      </PageColumns>
    </PageShell>
  );
}
