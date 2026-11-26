import { useState } from "react";
import { Badge, Button, MessageBar, Spinner, Text, makeStyles, tokens } from "@/ui/fluent";
import { runCommand, useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import AppDialog from "@/ui/AppDialog";

const useStyles = makeStyles({
  body: { display: "grid", gap: "10px" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200 },
  list: {
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "9px",
    backgroundColor: tokens.colorNeutralBackground1,
    maxHeight: "42vh",
    overflow: "auto",
  },
  row: { display: "flex", alignItems: "center", gap: "8px", padding: "5px 10px", borderBottom: "1px solid " + tokens.colorNeutralStroke3, fontSize: tokens.fontSizeBase200 },
  path: { flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums" },
  owner: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase100, maxWidth: "30%", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  actions: { display: "flex", gap: "8px", flexWrap: "wrap" },
});

interface Props { open: boolean; onClose: () => void }

export default function ACLRepairDialog({ open, onClose }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { ask } = useShell();
  const [confirming, setConfirming] = useState(false);
  const view = state.acl_repair;
  const candidates = view?.candidates || [];
  const scanning = !!view?.scanning || (state.busy && !!view && !view.done);
  const busy = state.busy || state.receiving || confirming;

  function scan() {
    void runCommand({ action: "acl-repair-scan" });
  }

  function repair() {
    if (!view?.total) return;
    const visible = view.truncated ? "列表仅展示前 2000 项，" : "";
    ask("修复文件权限", `${visible}修复 ${view.total} 项并备份原权限，需要管理员身份`, () => {
      setConfirming(true);
      void runCommand({ action: "acl-repair-apply" }).finally(() => setConfirming(false));
    });
  }

  return (
    <AppDialog
      open={open}
      onClose={onClose}
      size="xlarge"
      title="检查并修复文件权限"
      badge={<Badge appearance="tint" color="warning">0.12.7 临时功能</Badge>}
      footer={<>
        <Button appearance="secondary" onClick={onClose}>关闭</Button>
        <Button appearance="outline" disabled={busy} onClick={scan}>{view?.done ? "重新扫描" : "开始扫描"}</Button>
        <Button appearance="primary" disabled={busy || !view?.total} onClick={repair}>修复全部</Button>
      </>}
    >
      <div className={styles.body}>
        <Text className={styles.hint}>
          管理员创建的文件可能被普通用户拒绝访问
          扫描已添加项目，检查所有者和读写权限
          修复前自动备份权限，需要管理员身份
        </Text>
        {view?.scanning ? <Spinner size="small" label="正在扫描项目" /> : null}
        {view?.errors?.length ? <MessageBar intent="warning">{view.errors.slice(0, 3).join("；")}</MessageBar> : null}
        {view?.last && (view.last.repaired || view.last.failed || view.last.cancelled) ? (
          <MessageBar intent={view.last.failed || view.last.cancelled ? "warning" : "success"}>
            {view.last.cancelled ? "已停止" : "已修复"} {view.last.repaired} 项{view.last.failed ? `，失败 ${view.last.failed} 项` : ""}{view.last.cancelled ? `，未处理 ${view.last.cancelled} 项` : ""}{view.backup ? `；备份位于 ${view.backup}` : ""}
          </MessageBar>
        ) : null}
        {view?.last?.errors?.length ? <MessageBar intent="warning">{view.last.errors.slice(0, 3).join("；")}</MessageBar> : null}
        {view?.done && !view.last?.repaired && !view.last?.failed ? (
          <Text className={styles.hint}>已扫描 {view.projects} 个项目、{view.scanned} 项，发现 {view.total} 项需修复</Text>
        ) : null}
        {candidates.length ? (
          <>
            <Text className={styles.hint}>共 {view?.total} 项{view?.truncated ? "（仅显示前 2000 项）" : ""}</Text>
            <div className={styles.list}>
              {candidates.map((item) => (
                <div key={item.path} className={styles.row}>
                  <Badge size="small" appearance="tint" color={item.kind === "dir" ? "brand" : "subtle"}>{item.kind === "dir" ? "目录" : "文件"}</Badge>
                  <span className={styles.path} title={item.path}>{item.path}</span>
                  <span className={styles.owner} title={item.owner}>{item.owner}</span>
                  <span className={styles.owner} title={item.reason}>{item.reason}</span>
                </div>
              ))}
            </div>
          </>
        ) : view?.done && !view?.last?.repaired && !view?.last?.failed ? (
          <Text className={styles.hint}>没有发现需要修复的项目</Text>
        ) : null}
      </div>
    </AppDialog>
  );
}
