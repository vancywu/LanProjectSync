import { Button, MessageBar, Tab, TabList, makeStyles, tokens } from "@/ui/fluent";
import { Pause24Regular, Play24Regular } from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import { fileQueue, useFileQueue } from "@/files/queue";
import { formatBytes } from "@/lib/format";
import { jobFinished, jobPausable, jobResumable } from "@/lib/jobs";
import { jobStateLabel, percentOf, phaseLabel, progressSummary, remainingText } from "@/lib/progress";
import AppDialog from "@/ui/AppDialog";
import EmptyState from "@/ui/EmptyState";
import TaskRow from "@/ui/TaskRow";

const useStyles = makeStyles({
  body: {
    display: "grid",
    gap: "12px",
    maxHeight: "58vh",
    overflow: "auto",
    scrollbarGutter: "stable",
    paddingRight: "6px",
  },
  toolbar: {
    display: "flex",
    gap: "6px",
    flexWrap: "wrap",
    alignItems: "center",
    padding: "8px 10px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  tabs: { marginBottom: "2px", alignSelf: "start" },
});

export type QueueTab = "network" | "files";

interface Props {
  open: boolean;
  onClose: () => void;
  tab: QueueTab;
  onTab: (tab: QueueTab) => void;
}

function jobTone(state: string) {
  if (state === "failed") return "danger" as const;
  if (state === "paused" || state === "waiting" || state === "resume-waiting") return "warning" as const;
  if (state === "complete") return "success" as const;
  return "informative" as const;
}

/**
 * One transfer center for both queues: network jobs from the engine and local
 * file operations queued in the files workspace.
 */
export default function TransferQueueDialog({ open, onClose, tab, onTab }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const queue = useFileQueue();
  const jobs = state.jobs.filter((job) => !jobFinished(job));
  const activeFiles = queue.tasks.filter((task) => task.status === "pending" || task.status === "running").length;

  return (
    <AppDialog open={open} onClose={onClose} title="传输" size="large" contentClassName={styles.body}>
      <TabList className={styles.tabs} selectedValue={tab} onTabSelect={(_, data) => onTab(data.value as QueueTab)}>
        <Tab value="network">网络传输{jobs.length ? " · " + jobs.length : ""}</Tab>
        <Tab value="files">文件任务{activeFiles ? " · " + activeFiles : ""}</Tab>
      </TabList>

      {tab === "network" ? (
        jobs.length === 0 ? (
          <EmptyState compact title="没有进行中的传输" />
        ) : jobs.map((job) => {
          const percent = job.progress.total > 0 ? percentOf(job.progress) : undefined;
          const summary = job.progress.phase === "transfer" && job.progress.total
            ? formatBytes(job.progress.done) + " / " + formatBytes(job.progress.total)
            : progressSummary(job.progress);
          return (
            <TaskRow
              key={job.id}
              title={job.name}
              badge={jobStateLabel(job.state)}
              tone={jobTone(job.state)}
              value={percent === undefined ? undefined : percent / 100}
              meta={phaseLabel(job.progress, job.message || job.state) + (summary ? " · " + summary : "") + (remainingText(job.progress) ? " · 剩余 " + remainingText(job.progress) : "")}
              actions={<>
                {jobPausable(job) ? <Button size="small" appearance="subtle" icon={<Pause24Regular />} onClick={() => void runCommand(job.outgoing ? { action: "pause-transfer" } : { action: "pause-job", id: job.id })}>暂停</Button> : null}
                {jobResumable(job) ? <Button size="small" appearance="subtle" icon={<Play24Regular />} onClick={() => void runCommand(job.outgoing ? { action: "resume-transfer" } : { action: "resume-job", id: job.id })}>继续</Button> : null}
                <Button size="small" appearance="subtle" onClick={() => void runCommand(job.outgoing ? { action: "cancel-transfer" } : { action: "cancel-job", id: job.id })}>取消</Button>
              </>}
            />
          );
        })
      ) : (
        <>
          <div className={styles.toolbar}>
            <Button size="small" icon={queue.paused ? <Play24Regular /> : <Pause24Regular />} onClick={() => queue.paused ? fileQueue.resume() : fileQueue.pause()}>{queue.paused ? "继续" : "暂停"}</Button>
            <Button size="small" appearance="subtle" onClick={() => void fileQueue.cancelAll()}>全部取消</Button>
            <Button size="small" appearance="subtle" onClick={() => fileQueue.clear()}>清理已完成</Button>
          </div>
          {queue.tasks.length === 0 ? (
            <EmptyState compact title="没有文件任务" />
          ) : queue.tasks.map((task) => (
            <TaskRow
              key={task.id}
              title={task.label}
              badge={task.status === "running" ? "进行中" : task.status === "pending" ? "等待中" : task.status === "done" ? "已完成" : task.status === "failed" ? "失败" : "已取消"}
              tone={task.status === "failed" ? "danger" : task.status === "done" ? "success" : "informative"}
              meta={task.error || undefined}
              actions={task.status === "failed" ? <Button size="small" appearance="subtle" onClick={() => fileQueue.retry(task)}>重试</Button> : null}
            />
          ))}
          {queue.paused ? <MessageBar intent="warning">文件任务已暂停</MessageBar> : null}
        </>
      )}
    </AppDialog>
  );
}
