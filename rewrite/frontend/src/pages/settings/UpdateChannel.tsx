import { Button, MessageBar, ProgressBar, Text, makeStyles, tokens } from "@/ui/fluent";
import type { UpdateState } from "@/api";
import { formatBytes } from "@/lib/format";

const useStyles = makeStyles({
  channel: {
    display: "grid", gap: "8px", padding: "12px 14px",
    border: "1px solid " + tokens.colorNeutralStroke3, borderRadius: tokens.borderRadiusMedium,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  head: { display: "flex", alignItems: "center", gap: "10px", flexWrap: "wrap" },
  copy: { display: "grid", gap: "1px", minWidth: 0, flex: 1 },
  title: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300 },
  status: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  actions: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap" },
  progress: { display: "flex", alignItems: "center", gap: "10px" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap" },
  source: { display: "flex", alignItems: "center", gap: "8px", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
});

interface Props {
  label: string;
  currentVersion: string;
  channel: UpdateState;
  installLabel: string;
  onCheck: () => void;
  onDownload: () => void;
  onInstall: () => void;
  onCancel: () => void;
  onUseGitee?: () => void;
  busy?: boolean;
  extra?: React.ReactNode;
}

function statusText(channel: UpdateState): string {
  const latest = channel.latest_version;
  const current = channel.current_version ? "当前 " + channel.current_version : "";
  const status = channel.status || "";
  const parts: string[] = [];
  if (status.includes("正在")) {
    parts.push(status);
  } else if (channel.downloaded && latest) {
    parts.push("已下载 " + latest);
  } else if (channel.available && latest) {
    parts.push("新版本 " + latest);
  } else {
    parts.push(status || "等待检查");
  }
  if (current) parts.push(current);
  return parts.join(" · ");
}

/**
 * One update channel. Kernel and UI resources have identical lifecycles, so the
 * box, status line and action set are shared; only labels and handlers differ.
 * The check button lives inside this box, never in the panel header.
 */
export default function UpdateChannel({
  label, currentVersion, channel, installLabel, onCheck, onDownload, onInstall, onCancel, onUseGitee, busy, extra,
}: Props) {
  const styles = useStyles();
  const status = channel.status || "";
  const checking = status.includes("正在检查");
  const downloading = status.includes("正在下载");

  return (
    <div className={styles.channel}>
      <div className={styles.head}>
        <div className={styles.copy}>
          <span className={styles.title}>{label}</span>
          <span className={styles.status}>{statusText({ ...channel, current_version: currentVersion || channel.current_version })}</span>
        </div>
        <div className={styles.actions}>
          <Button size="small" disabled={checking || downloading} onClick={onCheck}>检查</Button>
          {channel.available && !channel.can_install ? (
            <Button size="small" disabled={downloading || busy} onClick={onDownload}>{channel.downloaded ? "已下载" : "下载"}</Button>
          ) : null}
          {channel.can_install ? <Button size="small" appearance="primary" disabled={busy} onClick={onInstall}>{installLabel}</Button> : null}
          {checking || downloading ? <Button size="small" appearance="subtle" onClick={onCancel}>取消</Button> : null}
        </div>
      </div>

      {channel.available && channel.total > 0 ? (
        <div className={styles.progress}>
          <ProgressBar style={{ flex: 1 }} value={Math.min(1, channel.progress / channel.total)} />
          <Text className={styles.meta}>{formatBytes(channel.progress)} / {formatBytes(channel.total)}</Text>
        </div>
      ) : null}
      {channel.error ? <MessageBar intent="error">{channel.error}</MessageBar> : null}
      {channel.gitee_available && channel.source !== "gitee" && onUseGitee ? (
        <div className={styles.source}>
          <span>Gitee 正式版 {channel.gitee_version} 可用</span>
          <Button size="small" appearance="transparent" onClick={onUseGitee}>切换</Button>
        </div>
      ) : null}
      {extra}
    </div>
  );
}
