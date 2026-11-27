import { useEffect, useState } from "react";
import { Badge, Button, MessageBar, makeStyles, tokens } from "@/ui/fluent";
import * as api from "@/api";
import { useAppState } from "@/app/state";
import { formatDateTime } from "@/lib/format";
import AppDialog from "@/ui/AppDialog";
import { List, ListRow } from "@/ui/List";
import EmptyState from "@/ui/EmptyState";
import { openHostedView } from "@/terminal/store";

const useStyles = makeStyles({
  section: { display: "grid", gap: "8px" },
  header: { display: "flex", alignItems: "center", gap: "8px" },
  title: {
    fontWeight: tokens.fontWeightSemibold,
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    color: tokens.colorNeutralForeground1,
  },
});

interface Props {
  open: boolean;
  onClose: () => void;
  onView?: () => void;
}

export default function HostedTerminalsDialog({ open, onClose, onView }: Props) {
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

  const running = terminal.sessions.filter((session) => session.state === "running");
  const grants = terminal.grants;
  const requests = terminal.requests.filter((request) => request.state === "waiting");

  return (
    <AppDialog
      open={open}
      onClose={onClose}
      title="本机托管终端"
      size="large"
      footer={<Button appearance="secondary" onClick={onClose}>关闭</Button>}
    >
      {error ? <MessageBar intent="error">{error}</MessageBar> : null}

      <div className={styles.section}>
        <div className={styles.header}>
          <span className={styles.title}>访问申请</span>
          {requests.length ? <Badge appearance="tint" color="warning" size="small">{requests.length}</Badge> : null}
        </div>
        {requests.length === 0 ? <EmptyState compact title="没有待处理的申请" /> : (
          <List>
            {requests.map((request) => (
              <ListRow
                key={request.id}
                title={request.name || "终端请求"}
                subtitle={(request.device || "未知设备") + " · " + formatDateTime(request.created)}
                badge={<Badge appearance="tint" color="warning">等待批准</Badge>}
                actions={<>
                  <Button size="small" appearance="outline" onClick={() => void act("reject", request.id)}>拒绝</Button>
                  <Button size="small" appearance="primary" onClick={() => void act("approve", request.id)}>允许</Button>
                </>}
              />
            ))}
          </List>
        )}
      </div>

      <div className={styles.section}>
        <div className={styles.header}>
          <span className={styles.title}>已授权设备</span>
          {grants.length ? <Badge appearance="tint" color="informative" size="small">{grants.length}</Badge> : null}
        </div>
        {grants.length === 0 ? <EmptyState compact title="尚未授权任何设备" /> : (
          <List>
            {grants.map((grant) => (
              <ListRow
                key={grant.id}
                title={grant.device}
                subtitle={formatDateTime(grant.created)}
                actions={<Button size="small" appearance="outline" onClick={() => void act("revoke", grant.id)}>撤销</Button>}
              />
            ))}
          </List>
        )}
      </div>

      <div className={styles.section}>
        <div className={styles.header}>
          <span className={styles.title}>运行中的会话</span>
          {running.length ? <Badge appearance="tint" color="success" size="small">{running.length}</Badge> : null}
          {terminal.persistent ? <Badge appearance="tint" color="informative" size="small">独立后台托管 · 更新不中断</Badge> : null}
        </div>
        {running.length === 0 ? <EmptyState compact title="当前没有托管会话" /> : (
          <List>
            {running.map((session) => (
              <ListRow
                key={session.id}
                title={session.name}
                subtitle={(session.project || "默认目录") + (session.dir ? " / " + session.dir : "") + " · " + session.shell + " · " + session.cols + "×" + session.rows}
                badge={<Badge appearance="tint" color="success">运行中</Badge>}
                actions={<>
                  <Button
                    size="small"
                    appearance="outline"
                    onClick={() => {
                      void openHostedView(session);
                      onClose();
                      onView?.();
                    }}
                  >
                    查看
                  </Button>
                  <Button size="small" appearance="outline" onClick={() => void act("end-local", session.id)}>结束</Button>
                </>}
              />
            ))}
          </List>
        )}
      </div>
    </AppDialog>
  );
}
