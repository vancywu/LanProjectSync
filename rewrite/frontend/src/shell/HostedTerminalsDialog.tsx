import { useEffect, useState } from "react";
import {
  Badge, Button, Card, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  MessageBar, Text, makeStyles, tokens,
} from "@fluentui/react-components";
import * as api from "@/api";
import { useAppState } from "@/app/state";
import { formatDateTime } from "@/lib/format";

const useStyles = makeStyles({
  content: { display: "grid", gap: "16px", maxHeight: "62vh", overflow: "auto", paddingRight: "2px" },
  card: { padding: "12px 14px", display: "grid", gap: "8px" },
  row: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  section: { display: "grid", gap: "8px" },
  title: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400 },
});

export default function HostedTerminalsDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const styles = useStyles();
  const state = useAppState();
  const terminal = state.terminal;
  const [error, setError] = useState("");

  useEffect(() => { if (open) setError(""); }, [open]);

  async function act(op: string, id: string) {
    try {
      await api.terminal("", { op, id });
    } catch (cause) {
      setError(String(cause));
    }
  }

  const running = (terminal?.sessions || []).filter((session) => session.state === "running");
  const grants = terminal?.grants || [];
  const requests = (terminal?.requests || []).filter((request) => request.state === "waiting");

  return (
    <Dialog open={open} onOpenChange={(_, data) => { if (!data.open) onClose(); }}>
      <DialogSurface style={{ maxWidth: 640 }}>
        <DialogBody>
          <DialogTitle>托管终端</DialogTitle>
          <DialogContent>
            <div className={styles.content}>
              {error ? <MessageBar intent="error">{error}</MessageBar> : null}
              <Text className={styles.meta}>其他设备连接本机终端时的申请、授权和正在运行的会话。批准后对方可在本机执行命令。</Text>

              <div className={styles.section}>
                <Text className={styles.title}>访问申请 {requests.length ? "· " + requests.length : ""}</Text>
                {requests.length === 0 ? <Text className={styles.meta}>没有待处理的申请</Text> : requests.map((request) => (
                  <Card key={request.id} className={styles.card}>
                    <div className={styles.row}>
                      <Badge appearance="tint" color="warning">{request.name || "终端请求"}</Badge>
                      <Text weight="semibold">{request.device}</Text>
                      <Text className={styles.meta}>{formatDateTime(request.created)}</Text>
                      <span style={{ flex: 1 }} />
                      <Button size="small" appearance="outline" onClick={() => void act("reject", request.id)}>拒绝</Button>
                      <Button size="small" appearance="primary" onClick={() => void act("approve", request.id)}>允许</Button>
                    </div>
                  </Card>
                ))}
              </div>

              <div className={styles.section}>
                <Text className={styles.title}>已授权设备</Text>
                {grants.length === 0 ? <Text className={styles.meta}>尚未授权任何设备</Text> : grants.map((grant) => (
                  <Card key={grant.id} className={styles.card}>
                    <div className={styles.row}><Text weight="semibold">{grant.device}</Text><Text className={styles.meta}>{formatDateTime(grant.created)}</Text><span style={{ flex: 1 }} /><Button size="small" appearance="outline" onClick={() => void act("revoke", grant.id)}>撤销</Button></div>
                  </Card>
                ))}
              </div>

              <div className={styles.section}>
                <Text className={styles.title}>运行中的会话</Text>
                {running.length === 0 ? <Text className={styles.meta}>当前没有托管会话</Text> : running.map((session) => (
                  <Card key={session.id} className={styles.card}>
                    <div className={styles.row}><Badge appearance="tint" color="success">运行中</Badge><Text weight="semibold">{session.name}</Text><Text className={styles.meta}>{session.shell} · {session.cols}×{session.rows}</Text></div>
                    <div className={styles.row}><Text className={styles.meta}>{session.project || "默认目录"}{session.dir ? " / " + session.dir : ""}</Text><span style={{ flex: 1 }} /><Button size="small" appearance="outline" onClick={() => void act("end-local", session.id)}>结束</Button></div>
                  </Card>
                ))}
              </div>
            </div>
          </DialogContent>
          <DialogActions><Button appearance="secondary" onClick={onClose}>关闭</Button></DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  );
}