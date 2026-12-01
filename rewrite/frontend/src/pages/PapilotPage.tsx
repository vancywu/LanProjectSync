import { useEffect, useState } from "react";
import {
  Badge,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogBody,
  DialogContent,
  DialogSurface,
  DialogTitle,
  MessageBar,
  ProgressBar,
  Spinner,
  Text,
  makeStyles,
  tokens,
} from "@/ui/fluent";
import {
  ArrowSync24Regular,
  DocumentEdit24Regular,
  Play24Regular,
  Stop24Regular,
} from "@fluentui/react-icons";
import PageBar from "@/ui/PageBar";
import EmptyState from "@/ui/EmptyState";
import {
  papilotCheckUpdate,
  papilotInstall,
  papilotReinstall,
  papilotStart,
  papilotStatus,
  papilotStop,
  papilotUninstall,
  papilotUpdate,
  type PapilotStatus,
} from "@/api";

const useStyles = makeStyles({
  root: { display: "flex", flexDirection: "column", height: "100%", minHeight: 0, backgroundColor: tokens.colorNeutralBackground2 },
  toolbar: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap", padding: "10px 14px", borderBottom: "1px solid " + tokens.colorNeutralStroke2, backgroundColor: tokens.colorNeutralBackground1 },
  state: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0, marginInlineEnd: "auto" },
  details: { display: "grid", gap: "4px", padding: "9px 14px", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase100, lineHeight: tokens.lineHeightBase200, borderBottom: "1px solid " + tokens.colorNeutralStroke2, backgroundColor: tokens.colorNeutralBackground1 },
  progress: { padding: "10px 14px", display: "grid", gap: "6px", borderBottom: "1px solid " + tokens.colorNeutralStroke2, backgroundColor: tokens.colorNeutralBackground1 },
  error: { padding: "10px 14px", backgroundColor: tokens.colorNeutralBackground1 },
  frameWrap: { flex: 1, minHeight: 0, position: "relative", backgroundColor: "#fff" },
  frame: { width: "100%", height: "100%", border: 0, display: "block", backgroundColor: "#fff" },
  empty: { flex: 1, minHeight: 0, display: "grid", placeItems: "center", padding: "28px" },
  emptyContent: { width: "min(620px, 100%)", display: "grid", gap: "18px" },
  installCard: { display: "grid", justifyItems: "center", gap: "14px", padding: "24px", border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: "12px", backgroundColor: tokens.colorNeutralBackground1, boxShadow: "var(--gs-card-shadow)", textAlign: "center" },
  paragraph: { color: tokens.colorNeutralForeground2, maxWidth: "560px" },
  note: { color: tokens.colorNeutralForeground3, maxWidth: "580px", fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase300 },
  dialogSurface: { width: "min(520px, calc(100vw - 32px))", maxWidth: "520px", borderRadius: "12px", boxShadow: "var(--gs-dialog-shadow)" },
});

type ConfirmAction = "reinstall" | "uninstall" | null;

function operationLabel(operation: string): string {
  switch (operation) {
    case "installing": return "正在安装";
    case "starting": return "正在启动";
    case "stopping": return "正在停止";
    case "checking": return "正在检查更新";
    case "updating": return "正在更新";
    case "reinstalling": return "正在重装";
    case "uninstalling": return "正在卸载";
    default: return "处理中";
  }
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message;
  return String(error || "Papilot 操作失败。");
}

export default function PapilotPage() {
  const styles = useStyles();
  const [status, setStatus] = useState<PapilotStatus | null>(null);
  const [localError, setLocalError] = useState("");
  const [dialog, setDialog] = useState<ConfirmAction>(null);
  const [purgeData, setPurgeData] = useState(false);

  useEffect(() => {
    let mounted = true;
    let timer = 0;
    const poll = async () => {
      try {
        const next = await papilotStatus();
        if (mounted) setStatus(next);
      } catch (error) {
        if (mounted) setLocalError(errorMessage(error));
      }
      if (mounted) timer = window.setTimeout(poll, 1200);
    };
    void poll();
    return () => {
      mounted = false;
      window.clearTimeout(timer);
    };
  }, []);

  async function run(action: () => Promise<void>) {
    setLocalError("");
    try {
      await action();
    } catch (error) {
      setLocalError(errorMessage(error));
    }
  }

  const working = Boolean(status?.operation);
  const error = localError || status?.error || "";
  const visibleUrl = status?.running ? "/papilot/" : "";

  return (
    <section className={styles.root}>
      <PageBar
        title="论文写作"
        icon={<DocumentEdit24Regular />}
        meta="Papilot · 本机 LaTeX 写作与 PDF 审阅"
      />

      {status ? (
        <div className={styles.toolbar}>
          <div className={styles.state}>
            <Badge appearance="filled" color={status.running ? "success" : status.installed ? "informative" : status.version ? "warning" : "subtle"}>
              {status.running ? "运行中" : status.installed ? "已安装" : status.version ? "需要重装" : "未安装"}
            </Badge>
            <Text>{status.version ? `Papilot ${status.version}` : "Papilot 尚未安装"}</Text>
            {status.update_available ? <Badge appearance="filled" color="warning">有更新 · {status.latest_version}</Badge>
              : status.installed && status.latest_version === status.version ? <Badge appearance="filled">已是最新</Badge> : null}
          </div>
          {status.version ? (
            <>
              {status.installed ? (
                <>
                  {status.running ? (
                    <Button appearance="secondary" icon={<Stop24Regular />} disabled={working} onClick={() => void run(papilotStop)}>停止</Button>
                  ) : (
                    <Button appearance="primary" icon={<Play24Regular />} disabled={working} onClick={() => void run(papilotStart)}>启动</Button>
                  )}
                  <Button appearance="secondary" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run(papilotCheckUpdate)}>检查更新</Button>
                  {status.update_available ? (
                    <Button appearance="primary" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run(papilotUpdate)}>
                      更新到 {status.latest_version}
                    </Button>
                  ) : null}
                </>
              ) : null}
              <Button appearance="subtle" disabled={working} onClick={() => setDialog("reinstall")}>
                重装
              </Button>
              <Button appearance="subtle" disabled={working} onClick={() => { setPurgeData(false); setDialog("uninstall"); }}>
                卸载
              </Button>
            </>
          ) : null}
        </div>
      ) : null}

      {working ? (
        <div className={styles.progress}>
          <Text>{status?.progress || operationLabel(status?.operation || "")}</Text>
          <ProgressBar />
        </div>
      ) : null}

      {error ? (
        <div className={styles.error}>
          <MessageBar intent="error">{error}</MessageBar>
          {status?.log_file ? <Text size={200}>运行日志：{status.log_file}</Text> : null}
        </div>
      ) : null}

      {visibleUrl ? (
        <div className={styles.frameWrap}>
          <iframe className={styles.frame} title="Papilot LaTeX 写作工作区" src={visibleUrl} />
        </div>
      ) : (
        <div className={styles.empty}>
          <div className={styles.emptyContent}>
            {working && !status?.installed ? (
              <EmptyState icon={<Spinner size="medium" />} title={status?.progress || operationLabel(status?.operation || "")} text="Papilot 将安装到 GeneralStore 的用户数据目录。" compact />
            ) : status?.installed ? (
              <EmptyState
                icon={<DocumentEdit24Regular />}
                title="Papilot 已就绪"
                text="启动后，Papilot 会在此页面打开。论文可以保存在任意本地目录。"
                action={<Button appearance="primary" icon={<Play24Regular />} disabled={working} onClick={() => void run(papilotStart)}>启动 Papilot</Button>}
              />
            ) : status?.version ? (
              <EmptyState icon={<DocumentEdit24Regular />} title="Papilot 运行文件不完整" text="可以重装当前版本并保留论文和 Papilot 数据。" />
            ) : (
              <div className={styles.installCard}>
                <DocumentEdit24Regular fontSize={40} />
                <Text size={500} weight="semibold">在本机写作和编译 LaTeX 论文</Text>
                <Text className={styles.paragraph}>GeneralStore 会安装并管理 Papilot 与独立的 Node.js 运行时。论文目录由你选择，Papilot 设置和导入内容保存在 GeneralStore 用户数据目录。</Text>
                <Button appearance="primary" icon={<ArrowSync24Regular />} disabled={working} onClick={() => void run(papilotInstall)}>安装 Papilot</Button>
                <Text className={styles.note}>编译需要 Windows Git 和 TeX 发行版。使用 AI 编辑时，需在 Papilot 中配置 Agent 或服务商；稿件会按该服务商的设置处理。</Text>
              </div>
            )}
          </div>
        </div>
      )}

      {status?.data_dir ? <div className={styles.details}><span>Papilot 数据：{status.data_dir}</span></div> : null}

      <Dialog open={dialog !== null} onOpenChange={(_, data) => { if (!data.open) setDialog(null); }}>
        <DialogSurface className={styles.dialogSurface}>
          <DialogBody>
            <DialogTitle>{dialog === "uninstall" ? "卸载 Papilot" : "重装 Papilot"}</DialogTitle>
            <DialogContent>
              {dialog === "uninstall" ? (
                <div style={{ display: "grid", gap: 12 }}>
                  <Text>卸载会停止 Papilot 并移除它的程序文件和 Node.js 运行时。论文原目录不受影响。</Text>
                  <Checkbox
                    checked={purgeData}
                    onChange={(_, data) => setPurgeData(Boolean(data.checked))}
                    label="同时删除 Papilot 设置、任务记录、导入副本和文献库"
                  />
                </div>
              ) : (
                <Text>GeneralStore 会重新安装当前版本并恢复现有 Papilot 数据。论文源文件不会移动。</Text>
              )}
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setDialog(null)}>取消</Button>
              <Button
                appearance="primary"
                onClick={() => {
                  const action = dialog;
                  setDialog(null);
                  if (action === "uninstall") void run(() => papilotUninstall(purgeData));
                  if (action === "reinstall") void run(papilotReinstall);
                }}
              >
                {dialog === "uninstall" ? "卸载" : "重装"}
              </Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </section>
  );
}
