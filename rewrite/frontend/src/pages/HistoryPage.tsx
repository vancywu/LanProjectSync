import { Fragment, useMemo, useState } from "react";
import type { Job } from "@/api";
import {
  Badge, Button, Card, Table, TableBody, TableCell, TableHeader, TableHeaderCell, TableRow, Text,
  makeStyles, tokens,
} from "@fluentui/react-components";
import { ArrowClockwise24Regular, ChevronDown24Regular, ChevronRight24Regular, History24Regular } from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import PageShell from "@/app/PageShell";
import { useShell } from "@/app/AppProvider";
import { formatBytes, formatDateTime } from "@/lib/format";
import { jobFinished } from "@/lib/jobs";
import { jobStateLabel } from "@/lib/progress";

const useStyles = makeStyles({
  card: { padding: "16px", display: "grid", gap: "12px" },
  cardHead: { display: "flex", alignItems: "baseline", gap: "8px", flexWrap: "wrap" },
  cardTitle: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400 },
  count: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  grow: { flex: 1 },
  list: { display: "grid", gap: "8px" },
  item: { display: "grid", gap: "6px", padding: "12px", border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium },
  itemHead: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  strong: { fontWeight: tokens.fontWeightSemibold },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  path: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, fontFamily: tokens.fontFamilyMonospace, overflow: "hidden", textOverflow: "ellipsis" },
  row: { cursor: "pointer" },
  num: { justifyContent: "flex-end", fontVariantNumeric: "tabular-nums" },
  detail: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(180px, 1fr))", gap: "12px", padding: "12px", backgroundColor: tokens.colorNeutralBackground2 },
  detailLabel: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  toolbar: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  empty: { display: "grid", placeItems: "center", gap: "6px", padding: "34px", color: tokens.colorNeutralForeground3, textAlign: "center" },
});

const FILTERS = [{ id: "all", label: "全部" }, { id: "complete", label: "完成" }, { id: "failed", label: "失败" }, { id: "cancelled", label: "已取消" }] as const;
type Filter = (typeof FILTERS)[number]["id"];

function directionLabel(value: string) { return value === "push" ? "发送到另一台" : "从另一台取回"; }
function hint(job: Job) {
  if (job.state === "failed") return "检查网络、权限或文件占用；可导出诊断。";
  if (job.state === "cancelled") return "可续传时，在上方继续。";
  if (job.state === "rejected") return "接收端拒绝了本次传输。";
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
    <PageShell title="传输历史" subtitle="未应用文件、可续传会话、传输记录、冲突版本与可恢复备份。">
        {(state.retries || []).length ? (
          <Card className={styles.card}>
            <div className={styles.cardHead}><Text className={styles.cardTitle}>未应用文件</Text><Text className={styles.count}>{state.retries.length} 组</Text><span className={styles.grow} /><Text className={styles.meta}>已写入的文件不会回滚</Text></div>
            {state.retries.map((retry) => (
              <div key={retry.id} className={styles.item}>
                <div className={styles.itemHead}><Text className={styles.strong}>{retry.root}</Text><Text className={styles.meta}>{retry.count} 个文件 · {formatDateTime(retry.updated)}</Text></div>
                {retry.failures?.length ? <div className={styles.list}>{retry.failures.slice(0, 5).map((failure) => (
                  <Text key={failure.path} className={styles.meta}><span className={styles.path}>{failure.path}</span> · {failure.error}（{failure.attempts} 次尝试）</Text>
                ))}</div> : null}
                {retry.count > 5 ? <Text className={styles.meta}>还有 {retry.count - 5} 个文件未展开</Text> : null}
                <div className={styles.toolbar}>
                  <Button size="small" disabled={state.busy} onClick={() => runCommand({ action: "retry-failed", id: retry.id })}>重试失败文件</Button>
                  <Button size="small" appearance="outline" disabled={state.busy} onClick={() => ask("放弃未应用文件", "将删除这些文件的暂存副本，不再重试；已经应用的文件保持不变。", () => runCommand({ action: "discard-failed", id: retry.id }))}>放弃</Button>
                </div>
              </div>
            ))}
          </Card>
        ) : null}

        {(state.resumes || []).length ? (
          <Card className={styles.card}>
            <div className={styles.cardHead}><Text className={styles.cardTitle}>可续传</Text><Text className={styles.count}>{state.resumes.length}</Text><span className={styles.grow} /><Text className={styles.meta}>继续只补未完成文件；删除会清理暂存内容</Text></div>
            {state.resumes.map((resume) => (
              <div key={resume.id} className={styles.item}>
                <div className={styles.itemHead}><Text className={styles.strong}>{resume.project} → {resume.remote}</Text><Text className={styles.meta}>{formatBytes(resume.bytes)} · {resume.files} 个动作 · {formatDateTime(resume.created)}</Text></div>
                <div className={styles.toolbar}>
                  <Button size="small" disabled={state.busy} onClick={() => runCommand({ action: "resume-transfer-session", id: resume.id })}>继续传输</Button>
                  <Button size="small" appearance="outline" disabled={state.busy} onClick={() => ask("删除续传会话", "将放弃未完成传输，并删除暂存区和一致性快照。", () => runCommand({ action: "discard-transfer-session", id: resume.id }))}>删除</Button>
                </div>
              </div>
            ))}
          </Card>
        ) : null}

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>传输记录</Text><span className={styles.grow} />
            <div className={styles.toolbar}>
              {FILTERS.map((item) => <Button key={item.id} size="small" appearance={filter === item.id ? "primary" : "subtle"} onClick={() => setFilter(item.id)}>{item.label} {counts[item.id]}</Button>)}
              <Button size="small" appearance="outline" disabled={state.busy || !history.length} onClick={() => ask("清空传输记录", "清除已结束的传输记录，不影响项目文件、备份和日志", () => runCommand({ action: "clear-history" }))}>清空记录</Button>
            </div>
          </div>
          {history.length === 0 ? <div className={styles.empty}><History24Regular style={{ fontSize: 32 }} /><Text>暂无传输记录</Text></div> : filtered.length === 0 ? <div className={styles.empty}><Text>没有匹配的记录</Text></div> : (
            <Table size="small" aria-label="传输记录">
              <TableHeader><TableRow><TableHeaderCell>状态</TableHeaderCell><TableHeaderCell>任务</TableHeaderCell><TableHeaderCell>方向</TableHeaderCell><TableHeaderCell className={styles.num}>数据量</TableHeaderCell><TableHeaderCell>时间</TableHeaderCell><TableHeaderCell /></TableRow></TableHeader>
              <TableBody>
                {filtered.map((job) => (
                  <Fragment key={job.id}>
                    <TableRow className={styles.row} onClick={() => setExpanded(expanded === job.id ? null : job.id)}>
                      <TableCell><Badge size="small" appearance="tint" color={job.state === "complete" ? "success" : job.state === "failed" ? "danger" : job.state === "cancelled" ? "warning" : "subtle"}>{jobStateLabel(job.state)}</Badge></TableCell>
                      <TableCell><Text weight="semibold">{job.name}</Text>{job.message ? <div className={styles.meta}>{job.message}</div> : null}</TableCell>
                      <TableCell><Text className={styles.meta}>{directionLabel(job.direction)}</Text></TableCell>
                      <TableCell className={styles.num}><Text className={styles.meta}>{formatBytes(job.summary?.bytes || 0)}</Text></TableCell>
                      <TableCell><Text className={styles.meta}>{formatDateTime(job.created)}</Text></TableCell>
                      <TableCell>{expanded === job.id ? <ChevronDown24Regular /> : <ChevronRight24Regular />}</TableCell>
                    </TableRow>
                    {expanded === job.id ? (
                      <TableRow>
                        <TableCell colSpan={6}>
                          <div className={styles.detail}>
                            <div><div className={styles.detailLabel}>方向</div>{directionLabel(job.direction)}</div>
                            <div><div className={styles.detailLabel}>发起方</div>{job.requester || "本机"}</div>
                            <div><div className={styles.detailLabel}>文件</div>{job.summary?.copy || 0} 复制 / {job.summary?.mkdir || 0} 目录 / {job.summary?.delete || 0} 删除</div>
                            <div><div className={styles.detailLabel}>数据量</div>{formatBytes(job.summary?.bytes || 0)}</div>
                            <div><div className={styles.detailLabel}>开始时间</div>{formatDateTime(job.created)}</div>
                            <div><div className={styles.detailLabel}>任务 ID</div><code>{job.id.slice(0, 12)}</code></div>
                          </div>
                          {hint(job) ? <Text className={styles.meta}>{hint(job)}</Text> : null}
                        </TableCell>
                      </TableRow>
                    ) : null}
                  </Fragment>
                ))}
              </TableBody>
            </Table>
          )}
        </Card>

        {(state.conflicts || []).length ? (
          <Card className={styles.card}>
            <div className={styles.cardHead}><Text className={styles.cardTitle}>冲突版本</Text><Text className={styles.count}>{state.conflicts.length}</Text><span className={styles.grow} />
              <Button size="small" appearance="outline" disabled={state.busy} onClick={() => ask("清空冲突记录", "只清空记录，不删除 .lps-conflicts 中的副本文件", () => runCommand({ action: "conflict-clear" }))}>清空记录</Button>
            </div>
            {state.conflicts.map((conflict) => (
              <div key={conflict.id} className={styles.item}>
                <div className={styles.itemHead}><Text className={styles.strong}>{conflict.project_name} · {conflict.path}</Text></div>
                <Text className={styles.meta}>{formatDateTime(conflict.time)} · {formatBytes(conflict.size)} · {conflict.restored ? "已恢复" : "保留中"}</Text>
                <Text className={styles.path}>{conflict.copy}</Text>
                <div className={styles.toolbar}><Button size="small" appearance="outline" disabled={state.busy || conflict.restored} onClick={() => ask("恢复冲突版本", "将用这份副本覆盖当前项目文件；若自动同步已开启，可能再次被对端覆盖。建议先关闭自动同步。", () => runCommand({ action: "conflict-restore", id: conflict.id }))}>恢复我的版本</Button></div>
              </div>
            ))}
          </Card>
        ) : null}

        <Card className={styles.card}>
          <div className={styles.cardHead}><Text className={styles.cardTitle}>可恢复备份</Text><Text className={styles.count}>{state.backups.length}</Text></div>
          {state.backups.length === 0 ? <div className={styles.empty}><Text>暂无备份</Text><Text size={200}>开启备份后显示覆盖前的版本</Text></div> : state.backups.map((backup) => (
            <div key={backup.id} className={styles.item}>
              <div className={styles.itemHead}><Text className={styles.strong}>{backup.root}</Text><span className={styles.grow} /><Button size="small" appearance="outline" disabled={state.busy || ["restored", "rolled_back"].includes(backup.state)} onClick={() => ask("恢复备份", "恢复到本次传输之前的状态", () => runCommand({ action: "restore", id: backup.id }))}>恢复</Button></div>
              <Text className={styles.meta}>{formatDateTime(backup.time)} · {jobStateLabel(backup.state)}{backup.legacy ? " · 旧版备份" : ""}</Text>
            </div>
          ))}
        </Card>
    </PageShell>
  );
}