import { Badge, Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle, ProgressBar, Text, makeStyles, tokens } from "@fluentui/react-components";
import { useAppState, runCommand } from "@/app/state";
import { formatBytes } from "@/lib/format";
import { jobStateLabel, phaseLabel } from "@/lib/progress";

const useStyles = makeStyles({
  list: { display: "grid", gap: "8px" },
  row: { display: "grid", gap: "8px", padding: "12px 14px", borderRadius: tokens.borderRadiusMedium, border: "1px solid " + tokens.colorNeutralStroke2 },
  actions: { display: "flex", justifyContent: "flex-end", gap: "6px" },
  head: { display: "flex", alignItems: "center", gap: "8px" },
  name: { flex: 1, minWidth: 0, fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
});

export default function TransferQueueDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const styles = useStyles();
  const state = useAppState();
  const jobs = state.jobs.filter((job) => !["complete", "cancelled", "rejected", "expired"].includes(job.state));
  return (
    <Dialog open={open} onOpenChange={(_, data) => { if (!data.open) onClose(); }}>
      <DialogSurface style={{ maxWidth: 680 }}>
        <DialogBody>
          <DialogTitle>传输队列</DialogTitle>
          <DialogContent>
            {jobs.length === 0 ? <Text>当前没有进行中的任务。</Text> : (
              <div className={styles.list}>
                {jobs.map((job) => {
                  const percent = job.progress.total > 0 ? Math.min(100, (job.progress.done / job.progress.total) * 100) : undefined;
                  return (
                    <div key={job.id} className={styles.row}>
                      <div className={styles.head}>
                        <Text className={styles.name}>{job.name}</Text>
                        <Badge appearance="tint" color={job.state === "paused" ? "warning" : "informative"}>{jobStateLabel(job.state)}</Badge>
                      </div>
                      <ProgressBar value={percent === undefined ? undefined : percent / 100} thickness="medium" />
                      <div className={styles.meta}>{phaseLabel(job.progress, job.message || job.state)} · {formatBytes(job.progress.done)} / {formatBytes(job.progress.total)}</div>
                      <div className={styles.actions}>
                        {["approved", "transferring"].includes(job.state) ? <Button size="small" appearance="outline" onClick={() => void runCommand(job.outgoing ? { action: "pause-transfer" } : { action: "pause-job", id: job.id })}>暂停</Button> : null}
                        {job.state === "paused" && job.can_resume ? <Button size="small" appearance="outline" onClick={() => void runCommand(job.outgoing ? { action: "resume-transfer" } : { action: "resume-job", id: job.id })}>继续</Button> : null}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </DialogContent>
          <DialogActions><Button appearance="secondary" onClick={onClose}>关闭</Button></DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  );
}