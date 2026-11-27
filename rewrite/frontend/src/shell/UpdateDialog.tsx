import { useState } from "react";
import { Badge, Button, MessageBar, ProgressBar, Text, makeStyles, tokens } from "@/ui/fluent";
import type { UpdateNotice, UpdateState } from "@/api";
import { runCommand, shallowEqual, useAppSelector } from "@/app/state";
import { formatBytes } from "@/lib/format";
import AppDialog from "@/ui/AppDialog";

const useStyles = makeStyles({
  intro: {
    display: "grid",
    gap: "5px",
    padding: "10px 12px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  versionRow: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  version: { fontSize: tokens.fontSizeBase500, fontWeight: tokens.fontWeightBold, fontVariantNumeric: "tabular-nums" },
  detail: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  notes: {
    whiteSpace: "pre-wrap",
    overflowWrap: "anywhere",
    maxHeight: "240px",
    overflowY: "auto",
    padding: "10px 12px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    lineHeight: tokens.lineHeightBase300,
    fontSize: tokens.fontSizeBase200,
  },
  progress: { display: "grid", gap: "6px" },
  progressDetail: {
    display: "flex",
    justifyContent: "space-between",
    gap: "8px",
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
  },
  footer: { display: "flex", alignItems: "center", justifyContent: "flex-end", gap: "8px", width: "100%" },
});

interface Props {
  open: boolean;
  update: UpdateState;
  notice: UpdateNotice;
  onClose: () => void;
}

export default function UpdateDialog({ open, update, notice, onClose }: Props) {
  const styles = useStyles();
  const [installing, setInstalling] = useState(false);
  const { persistentTerminals, runningTerminals } = useAppSelector((s) => ({
    persistentTerminals: !!s.terminal?.persistent,
    runningTerminals: s.terminal?.sessions?.filter((item) => item.state === "running").length || 0,
  }), shallowEqual);
  const downloading = update.status.includes("正在下载");
  const checking = update.status.includes("正在检查");

  async function primaryAction() {
    if (update.can_install) {
      setInstalling(true);
      if (!await runCommand({ action: "install-update" })) setInstalling(false);
      return;
    }
    void runCommand({ action: "download-update" });
  }

  return (
    <AppDialog
      open={open}
      onClose={onClose}
      title={notice ? "更新未完成" : "发现新版本"}
      size="medium"
      footer={(
        <div className={styles.footer}>
          {downloading ? <Button appearance="subtle" onClick={() => void runCommand({ action: "cancel-update" })}>取消下载</Button> : null}
          <Button onClick={onClose}>{notice ? "知道了" : "稍后"}</Button>
          {update.available ? (
            <Button appearance="primary" disabled={checking || installing || downloading} onClick={() => void primaryAction()}>
              {installing ? "正在重启…" : update.can_install ? "安装并重启" : "下载更新"}
            </Button>
          ) : null}
        </div>
      )}
    >
      {notice ? <MessageBar intent="error">{notice.message}</MessageBar> : null}
      {update.available ? (
        <>
          <div className={styles.intro}>
            <div className={styles.versionRow}>
              <Text className={styles.version}>{update.latest_version}</Text>
              <Badge appearance="tint" color="brand" size="small">新版本可用</Badge>
            </div>
            <Text className={styles.detail}>当前版本 {update.current_version || "未知"}{update.source_name ? ` · 来源 ${update.source_name}` : ""}</Text>
          </div>
          {downloading && update.total > 0 ? (
            <div className={styles.progress}>
              <ProgressBar value={Math.min(1, update.progress / update.total)} />
              <div className={styles.progressDetail}>
                <span>{update.status}</span>
                <span>{formatBytes(update.progress)} / {formatBytes(update.total)}</span>
              </div>
            </div>
          ) : <Text className={styles.detail}>{update.status}</Text>}
          {update.notes ? <div className={styles.notes}>{update.notes}</div> : null}
          {persistentTerminals && runningTerminals > 0 ? (
            <MessageBar intent="info">
              当前有 {runningTerminals} 个本机托管终端正在运行，更新重启期间将在后台保持运行，远程界面重连后自动恢复。
            </MessageBar>
          ) : null}
        </>
      ) : !notice ? <Text className={styles.detail}>正在获取更新信息…</Text> : null}
      {update.error ? <MessageBar intent="error">{update.error}</MessageBar> : null}
    </AppDialog>
  );
}
