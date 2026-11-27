import { useEffect, useState } from "react";
import { Badge, Button, MessageBar, Select, Switch, Text, makeStyles, tokens } from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  ArrowSync24Regular,
  BookOpen24Regular,
  Copy24Regular,
  Delete24Regular,
  DocumentText24Regular,
  FolderOpen24Regular,
  Open24Regular,
  Wifi120Regular,
} from "@fluentui/react-icons";
import { runCommand, useAppSelector } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { copyText } from "@/lib/clipboard";
import { formatDateTime } from "@/lib/format";
import PageShell from "@/app/PageShell";
import { PageColumns, PageStack } from "@/app/PageLayout";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  row: { display: "flex", alignItems: "center", flexWrap: "wrap", gap: "8px" },
  grow: { flex: 1 },
  label: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  value: { fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums", fontSize: tokens.fontSizeBase200, overflowWrap: "anywhere" },
  note: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase300 },
  urlList: { display: "grid", gap: "6px" },
  urlRow: { display: "flex", alignItems: "center", gap: "6px", minWidth: 0 },
  copyBtn: { minWidth: "24px", width: "24px", height: "24px", padding: 0, flexShrink: 0 },
  link: { color: tokens.colorBrandForeground1, fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums", fontSize: tokens.fontSizeBase200, overflowWrap: "anywhere" },
  codeBox: {
    width: "100%",
    minWidth: 0,
    maxWidth: "100%",
    boxSizing: "border-box",
    whiteSpace: "pre-wrap",
    overflowWrap: "anywhere",
    maxHeight: "240px",
    overflow: "auto",
    scrollbarGutter: "stable",
    fontFamily: tokens.fontFamilyMonospace,
    fontSize: tokens.fontSizeBase200,
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    padding: "12px",
    borderRadius: "8px",
    margin: 0,
    lineHeight: "22px",
  },
  envRows: {
    display: "grid",
    gridTemplateColumns: "minmax(110px, 0.45fr) minmax(0, 1.55fr)",
    gap: "8px 12px",
    alignItems: "center",
    padding: "10px 12px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    minWidth: 0,
  },
  dangerBtn: {
    color: tokens.colorPaletteRedForeground1,
  },
  message: { minWidth: 0, width: "100%", maxWidth: "100%", overflowWrap: "anywhere", "& *": { minWidth: 0, whiteSpace: "normal", overflowWrap: "anywhere" } },
});

function cleanPrompt(value: string) {
  return value.replace(/[。]+$/u, "");
}

export default function AyakaleafPage() {
  const styles = useStyles();
  const state = useAppSelector((s) => s.ayakaleaf);
  const { ask, notify } = useShell();
  const [restoreID, setRestoreID] = useState("");
  const busy = state.busy;
  const statusColor = !state.checked ? "informative" : state.running ? "success" : state.installed ? "warning" : "informative";
  const localUrl = state.url || `http://127.0.0.1:${state.port}/`;
  const publishedTs = state.published_at ? Math.floor(Date.parse(state.published_at) / 1000) : 0;

  useEffect(() => {
    if (restoreID && !state.backups.some((backup) => backup.id === restoreID)) {
      setRestoreID("");
    }
  }, [restoreID, state.backups]);

  function action(name: string, values: Record<string, unknown> = {}) {
    void runCommand({ action: name, ...values });
  }

  function copyUrl(url: string) {
    void copyText(url).then((ok) => notify(ok ? "地址已复制" : "复制失败", ok ? "success" : "error"));
  }

  function toggleLAN(enabled: boolean) {
    const effect = state.running ? "服务将重启" : "将在下次启动时生效";
    ask(
      enabled ? "开放局域网访问" : "关闭局域网访问",
      enabled
        ? `${effect}并允许局域网访问（TCP ${state.port}）`
        : `${effect}并限制为本机访问`,
      () => action("ayakaleaf-lan-access", { lan_enabled: enabled }),
    );
  }

  function toggleBackgroundCheck(enabled: boolean) {
    action("ayakaleaf-background-check", { background_check_enabled: enabled });
  }

  function update() {
    ask(
      `更新 Ayakaleaf Pro 到 v${state.latest_version}`,
      "将自动备份当前数据并切换版本，确认继续？",
      () => action("ayakaleaf-update"),
    );
  }

  return (
    <PageShell
      title="论文写作"
      badge={<Badge appearance="tint" color={statusColor}>{!state.checked ? "尚未检查" : state.running ? "运行中" : state.installed ? "已安装" : "未安装"}</Badge>}
      actions={<>
        <Button icon={<ArrowSync24Regular />} disabled={busy} onClick={() => action("ayakaleaf-refresh")}>刷新状态</Button>
        <Button appearance="primary" icon={<Open24Regular />} disabled={busy || !state.running} onClick={() => action("ayakaleaf-open")}>打开网页</Button>
      </>}
    >
      {state.error ? <MessageBar className={styles.message} intent="error">{cleanPrompt(state.error)}</MessageBar> : null}
      {!state.checked && !state.busy ? (
        <MessageBar className={styles.message} intent="info">尚未检查环境，点击“刷新状态”检测</MessageBar>
      ) : null}

      <PageColumns>
        <PageStack>
          <Panel
            title="运行环境与服务"
            icon={<BookOpen24Regular />}
            description={cleanPrompt(state.operation || state.status)}
            badge={state.current_version ? <Badge appearance="tint" color="brand">v{state.current_version}</Badge> : undefined}
            actions={
              <div className={styles.row}>
                {!state.distro_installed ? (
                  <Button size="small" appearance="primary" disabled={busy || !state.supported} onClick={() => ask("初始化 Ayakaleaf Pro", "将安装独立 WSL 与运行组件，占用较多磁盘空间", () => action("ayakaleaf-install"))}>初始化并启动</Button>
                ) : !state.docker_installed ? (
                  <Button size="small" appearance="primary" disabled={busy} onClick={() => ask("安装独立 Docker", "仅在独立 WSL 环境安装 Docker，不影响本机其他环境", () => action("ayakaleaf-install-docker"))}>安装 Docker</Button>
                ) : !state.installed ? (
                  <Button size="small" appearance="primary" disabled={busy} onClick={() => ask("初始化 Ayakaleaf Pro", "将下载 Toolkit 并启动论文服务", () => action("ayakaleaf-install"))}>初始化并启动</Button>
                ) : state.running ? (
                  <Button size="small" appearance="secondary" disabled={busy} onClick={() => ask("停止 Ayakaleaf Pro", "停止服务并保留项目数据", () => action("ayakaleaf-stop"))}>停止服务</Button>
                ) : (
                  <Button size="small" appearance="primary" disabled={busy} onClick={() => action("ayakaleaf-start")}>启动服务</Button>
                )}
              </div>
            }
          >
            <div className={styles.envRows}>
              <Text className={styles.label}>部署发行版</Text><Text className={styles.value}>{state.distro || "未检测到"}</Text>
              <Text className={styles.label}>本机地址</Text>
              <div className={styles.urlRow}>
                <Text className={styles.value}>{localUrl}</Text>
                <Button size="small" appearance="subtle" className={styles.copyBtn} icon={<Copy24Regular />} onClick={() => copyUrl(localUrl)} aria-label="复制本机地址" />
              </div>
              <Text className={styles.label}>Toolkit</Text><Text>{!state.checked ? "尚未检查" : state.toolkit_ready ? "已下载" : "尚未初始化"}</Text>
              <Text className={styles.label}>Docker 服务</Text><Text>{!state.checked ? "尚未检查" : !state.docker_installed ? "未安装" : state.docker_ready ? "已连接" : "已停止"}</Text>
            </div>
            {state.busy ? <MessageBar className={styles.message} intent="info">{cleanPrompt(state.operation || "正在处理…")}</MessageBar> : null}
          </Panel>

          <Panel title="访问与后台策略" icon={<Wifi120Regular />}>
            <Switch
              checked={state.background_check_enabled}
              disabled={busy}
              label="启动时自动检查 WSL"
              onChange={(_, data) => toggleBackgroundCheck(data.checked)}
            />
            <Switch
              checked={state.lan_enabled}
              disabled={busy || !state.installed}
              label="允许局域网访问"
              onChange={(_, data) => toggleLAN(data.checked)}
            />
            {state.lan_enabled ? (
              <div className={styles.urlList}>
                {state.lan_urls.length ? state.lan_urls.map((url) => (
                  <div className={styles.urlRow} key={url}>
                    <a className={styles.link} href={url} target="_blank" rel="noreferrer">{url}</a>
                    <Button size="small" appearance="subtle" className={styles.copyBtn} icon={<Copy24Regular />} onClick={() => copyUrl(url)} aria-label={`复制 ${url}`} />
                  </div>
                )) : <Text className={styles.note}>未发现局域网地址</Text>}
                <Text className={styles.note}>需放行防火墙 TCP {state.port}</Text>
              </div>
            ) : null}
          </Panel>

          <Panel title="备份与恢复" icon={<ArrowDownload24Regular />} description="项目、数据库与配置">
            <div className={styles.row}>
              <Button size="small" icon={<ArrowDownload24Regular />} disabled={busy || !state.installed} onClick={() => action("ayakaleaf-backup")}>创建备份</Button>
              <span className={styles.grow} />
              <Select aria-label="选择 Ayakaleaf Pro 备份" value={restoreID} disabled={busy || !state.backups.length} onChange={(event) => setRestoreID(event.target.value)}>
                <option value="">选择备份</option>
                {state.backups.map((backup) => <option value={backup.id} key={backup.id}>{backup.id}</option>)}
              </Select>
              <Button size="small" disabled={busy || !restoreID || !state.installed} onClick={() => ask("恢复 Ayakaleaf Pro 备份", `恢复 ${restoreID} 并覆盖当前数据（恢复前会自动备份）`, () => action("ayakaleaf-restore", { id: restoreID }))}>恢复备份</Button>
            </div>
          </Panel>
        </PageStack>

        <PageStack>
          <Panel
            title="Ayakaleaf Pro 更新"
            icon={<ArrowDownload24Regular />}
            actions={
              <div className={styles.row}>
                <Button size="small" icon={<ArrowSync24Regular />} disabled={busy} onClick={() => action("ayakaleaf-check-updates")}>检查更新</Button>
                {state.update_available ? <Button size="small" appearance="primary" disabled={busy || !state.installed} onClick={update}>备份并更新</Button> : null}
              </div>
            }
          >
            <div className={styles.envRows}>
              <Text className={styles.label}>已安装版本</Text><Text className={styles.value}>{state.current_version ? `v${state.current_version}` : "—"}</Text>
              <Text className={styles.label}>上游最新版本</Text><Text className={styles.value}>{state.latest_version ? `v${state.latest_version}` : "尚未检查"}</Text>
              {publishedTs > 0 ? <><Text className={styles.label}>发布时间</Text><Text className={styles.value}>{formatDateTime(publishedTs)}</Text></> : null}
              {state.last_checked ? <><Text className={styles.label}>上次检查</Text><Text className={styles.value}>{formatDateTime(state.last_checked)}</Text></> : null}
            </div>
            {state.latest_version && !state.update_available ? <Badge appearance="tint" color="success">已是最新版本</Badge> : null}
            {state.release_url ? <a href={state.release_url} target="_blank" rel="noreferrer">在 GitHub 查看发布说明</a> : null}
            {state.release_notes ? <pre className={styles.codeBox}>{state.release_notes}</pre> : null}
          </Panel>

          <Panel title="缓存、依赖与镜像" icon={<FolderOpen24Regular />}>
            <div className={styles.row}>
              <Button size="small" disabled={busy || !state.installed || !state.docker_installed} onClick={() => ask(
                "下载 TeX Live 编译镜像",
                "将下载配置的 TeX Live 编译镜像，耗时与占用空间较大",
                () => action("ayakaleaf-pull-tex-images"),
              )}>下载编译镜像</Button>
              <Button size="small" disabled={busy || !state.installed} onClick={() => ask(
                "清理 Docker 构建缓存",
                "清理 24 小时前的 Docker 构建缓存，不影响项目与镜像",
                () => action("ayakaleaf-clean-cache"),
              )}>清理缓存</Button>
              <Button size="small" disabled={busy || !state.toolkit_ready} onClick={() => ask(
                "清空 Ayakaleaf Toolkit 依赖",
                "将停止服务并删除 Toolkit 目录，保留项目与备份",
                () => action("ayakaleaf-clear-dependencies"),
              )}>清空依赖</Button>
              <Button size="small" disabled={busy || !state.installed} onClick={() => ask(
                "清空 Ayakaleaf 镜像",
                "将停止服务并删除 Ayakaleaf 与 TeX Live 镜像，保留数据与数据库",
                () => action("ayakaleaf-clear-images"),
              )}>清空镜像</Button>
            </div>
          </Panel>

          <Panel
            title="服务日志"
            icon={<DocumentText24Regular />}
            actions={<Button size="small" disabled={busy || !state.installed} onClick={() => action("ayakaleaf-logs")}>读取最新日志</Button>}
          >
            {state.logs.length ? <pre className={styles.codeBox}>{state.logs.join("\n")}</pre> : <Text className={styles.note}>暂无日志</Text>}
          </Panel>

          <Panel title="卸载环境" icon={<Delete24Regular />}>
            <div className={styles.row}>
              <Button size="small" disabled={busy || !state.distro_installed || !state.docker_installed} onClick={() => ask(
                "卸载独立 Docker",
                "删除独立环境中的 Docker 与容器；保留论文项目与备份",
                () => action("ayakaleaf-uninstall-docker"),
              )}>卸载 Docker</Button>
              <Button size="small" className={styles.dangerBtn} disabled={busy || !state.distro_installed} onClick={() => ask(
                "卸载独立 WSL",
                "永久删除独立 WSL 环境与论文数据，不影响本机其他环境",
                () => action("ayakaleaf-uninstall-wsl"),
              )}>卸载独立 WSL</Button>
              <Button size="small" className={styles.dangerBtn} onClick={() => ask(
                "完全卸载 Ayakaleaf Pro",
                "先导出项目至 Ayakaleaf-Projects-Preserved，再彻底清理独立环境",
                () => action("ayakaleaf-uninstall-complete"),
              )} disabled={busy || !state.checked || !state.supported}>完全卸载</Button>
            </div>
          </Panel>
        </PageStack>
      </PageColumns>
    </PageShell>
  );
}
