import { useState } from "react";
import { Badge, Button, MessageBar, Select, Switch, Text, makeStyles, tokens } from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  ArrowSync24Regular,
  BookOpen24Regular,
  Delete24Regular,
  DocumentText24Regular,
  FolderOpen24Regular,
  Open24Regular,
  Wifi120Regular,
} from "@fluentui/react-icons";
import { runCommand, useAppSelector } from "@/app/state";
import { useShell } from "@/app/AppProvider";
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
  link: { color: tokens.colorBrandForeground1, fontFamily: tokens.fontFamilyBase, fontVariantNumeric: "tabular-nums", fontSize: tokens.fontSizeBase200, overflowWrap: "anywhere" },
  releaseNotes: {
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
  logs: {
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
    gridTemplateColumns: "minmax(124px, 0.5fr) minmax(0, 1.5fr)",
    gap: "8px 12px",
    alignItems: "baseline",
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
  const { ask } = useShell();
  const [restoreID, setRestoreID] = useState("");
  const busy = state.busy;
  const statusColor = !state.checked ? "informative" : state.running ? "success" : state.installed ? "warning" : "informative";

  function action(name: string, values: Record<string, unknown> = {}) {
    void runCommand({ action: name, ...values });
  }

  function toggleLAN(enabled: boolean) {
    const effect = state.running ? "正在运行的服务会重启" : "设置会在下次启动服务时生效";
    ask(
      enabled ? "开放局域网访问" : "关闭局域网访问",
      enabled
        ? `${effect}并允许局域网设备访问，请放行 Windows 防火墙 TCP ${state.port}`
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
      "更新会停止服务并自动备份，继续前请查看发布说明中的迁移要求",
      () => action("ayakaleaf-update"),
    );
  }

  return (
    <PageShell
      title="论文写作"
      subtitle="管理独立的 Ayakaleaf Pro 环境与 LaTeX 论文协作项目"
      badge={<Badge appearance="tint" color={statusColor}>{!state.checked ? "尚未检查" : state.running ? "运行中" : state.installed ? "已安装" : "未安装"}</Badge>}
      actions={<>
        <Button icon={<ArrowSync24Regular />} disabled={busy} onClick={() => action("ayakaleaf-refresh")}>刷新状态</Button>
        <Button appearance="primary" icon={<Open24Regular />} disabled={busy || !state.running} onClick={() => action("ayakaleaf-open")}>打开网页</Button>
      </>}
    >
      {state.error ? <MessageBar className={styles.message} intent="error">{cleanPrompt(state.error)}</MessageBar> : null}
      {!state.checked ? (
        <MessageBar className={styles.message} intent="info">后台检查已关闭，点击右上角“刷新状态”检查独立运行环境</MessageBar>
      ) : null}
      {state.checked && !state.environment_ready ? (
        <MessageBar className={styles.message} intent="warning">{cleanPrompt(state.status)}</MessageBar>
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
                  <Button size="small" appearance="primary" disabled={busy || !state.supported} onClick={() => ask("初始化 Ayakaleaf Pro", "将安装独立运行环境并下载所需组件，首次初始化会占用较多磁盘空间", () => action("ayakaleaf-install"))}>初始化并启动</Button>
                ) : !state.docker_installed ? (
                  <Button size="small" appearance="primary" disabled={busy} onClick={() => ask("安装独立 Docker", "只在 GeneralStore-Ayakaleaf 中安装 Docker Engine 和 Compose，不会修改你已有的 Ubuntu 或 Windows Docker 环境", () => action("ayakaleaf-install-docker"))}>安装 Docker</Button>
                ) : !state.installed ? (
                  <Button size="small" appearance="primary" disabled={busy} onClick={() => ask("初始化 Ayakaleaf Pro", "将下载官方 Toolkit、创建配置并启动论文服务", () => action("ayakaleaf-install"))}>初始化并启动</Button>
                ) : state.running ? (
                  <Button size="small" appearance="secondary" disabled={busy} onClick={() => ask("停止 Ayakaleaf Pro", "服务将停止，项目数据会保留", () => action("ayakaleaf-stop"))}>停止服务</Button>
                ) : (
                  <Button size="small" appearance="primary" disabled={busy} onClick={() => action("ayakaleaf-start")}>启动服务</Button>
                )}
              </div>
            }
          >
            <div className={styles.envRows}>
              <Text className={styles.label}>部署发行版</Text><Text className={styles.value}>{state.distro || "未检测到"}</Text>
              <Text className={styles.label}>本机地址</Text><Text className={styles.value}>{state.url || `http://127.0.0.1:${state.port}/`}</Text>
              <Text className={styles.label}>Toolkit</Text><Text>{!state.checked ? "尚未检查" : state.toolkit_ready ? "已下载" : "尚未初始化"}</Text>
              <Text className={styles.label}>Docker 服务</Text><Text>{!state.checked ? "尚未检查" : !state.docker_installed ? "未安装" : state.docker_ready ? "已连接" : "已停止，启动操作时开启"}</Text>
            </div>
            {state.busy ? <MessageBar className={styles.message} intent="info">{cleanPrompt(state.operation || "正在处理…")}</MessageBar> : null}
            <Text className={styles.note}>论文服务使用独立 WSL 环境，停止服务时一并关闭，不会修改个人 Ubuntu 或系统设置</Text>
          </Panel>

          <Panel title="访问与后台策略" icon={<Wifi120Regular />} description="控制启动检查与局域网共享访问">
            <Switch
              checked={state.background_check_enabled}
              disabled={busy}
              label={state.background_check_enabled ? "允许启动时后台检查 WSL" : "后台检查已关闭"}
              onChange={(_, data) => toggleBackgroundCheck(data.checked)}
            />
            <Switch
              checked={state.lan_enabled}
              disabled={busy || !state.installed}
              label={state.lan_enabled ? "允许局域网设备访问" : "仅本机访问"}
              onChange={(_, data) => toggleLAN(data.checked)}
            />
            {state.lan_enabled ? (
              <div className={styles.urlList}>
                {state.lan_urls.length ? state.lan_urls.map((url) => <a className={styles.link} href={url} target="_blank" rel="noreferrer" key={url}>{url}</a>) : <Text className={styles.note}>未发现局域网地址</Text>}
                <Text className={styles.note}>请在 Windows 防火墙中放行 TCP {state.port}，仅向可信设备分享地址</Text>
              </div>
            ) : <Text className={styles.note}>关闭后台检查后，杂货铺启动时不自动检测 WSL；仍可随时手动刷新</Text>}
          </Panel>

          <Panel title="备份与恢复" icon={<ArrowDownload24Regular />} description="包含项目、数据库与 Toolkit 配置">
            <div className={styles.row}>
              <Button size="small" icon={<ArrowDownload24Regular />} disabled={busy || !state.installed} onClick={() => action("ayakaleaf-backup")}>创建备份</Button>
              <span className={styles.grow} />
              <Select aria-label="选择 Ayakaleaf Pro 备份" value={restoreID} disabled={busy || !state.backups.length} onChange={(event) => setRestoreID(event.target.value)}>
                <option value="">选择备份</option>
                {state.backups.map((backup) => <option value={backup.id} key={backup.id}>{backup.id}</option>)}
              </Select>
              <Button size="small" disabled={busy || !restoreID || !state.installed} onClick={() => ask("恢复 Ayakaleaf Pro 备份", `恢复 ${restoreID} 并覆盖当前项目和数据库，系统会先备份当前状态`, () => action("ayakaleaf-restore", { id: restoreID }))}>恢复备份</Button>
            </div>
          </Panel>
        </PageStack>

        <PageStack>
          <Panel
            title="Ayakaleaf Pro 更新"
            icon={<ArrowDownload24Regular />}
            description="检查 Ayakaleaf Pro 上游版本"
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
              {state.published_at ? <><Text className={styles.label}>发布时间</Text><Text>{new Date(state.published_at).toLocaleString()}</Text></> : null}
              {state.last_checked ? <><Text className={styles.label}>上次检查</Text><Text>{new Date(state.last_checked * 1000).toLocaleString()}</Text></> : null}
            </div>
            {state.latest_version && !state.update_available ? <Badge appearance="tint" color="success">已是最新版本</Badge> : null}
            {state.release_url ? <a href={state.release_url} target="_blank" rel="noreferrer">在 GitHub 查看发布说明</a> : null}
            {state.release_notes ? <pre className={styles.releaseNotes}>{state.release_notes}</pre> : <Text className={styles.note}>检查后显示发布说明</Text>}
          </Panel>

          <Panel title="缓存、依赖与镜像" icon={<FolderOpen24Regular />} description="管理构建缓存、Toolkit 和专用镜像">
            <div className={styles.row}>
              <Button size="small" disabled={busy || !state.installed || !state.docker_installed} onClick={() => ask(
                "下载 TeX Live 编译镜像",
                "将启动论文服务并下载配置中的 TeX Live 镜像，可能需要较多磁盘空间和下载时间",
                () => action("ayakaleaf-pull-tex-images"),
              )}>下载编译镜像</Button>
              <Button size="small" disabled={busy || !state.installed} onClick={() => ask(
                "清理 Docker 构建缓存",
                "清理 24 小时前的构建缓存，不影响容器、镜像、数据卷和论文文件",
                () => action("ayakaleaf-clean-cache"),
              )}>清理缓存</Button>
              <Button size="small" disabled={busy || !state.toolkit_ready} onClick={() => ask(
                "清空 Ayakaleaf Toolkit 依赖",
                "将停止服务并删除 Toolkit 程序目录，项目、配置、备份、镜像和数据卷会保留",
                () => action("ayakaleaf-clear-dependencies"),
              )}>清空依赖</Button>
              <Button size="small" disabled={busy || !state.installed} onClick={() => ask(
                "清空 Ayakaleaf 镜像",
                "将停止服务并删除 Ayakaleaf Pro、Git Bridge 和 TeX Live 镜像，项目、配置、数据卷及数据库镜像会保留",
                () => action("ayakaleaf-clear-images"),
              )}>清空镜像</Button>
            </div>
          </Panel>

          <Panel
            title="服务日志"
            icon={<DocumentText24Regular />}
            actions={<Button size="small" disabled={busy || !state.installed} onClick={() => action("ayakaleaf-logs")}>读取最新日志</Button>}
          >
            {state.logs.length ? <pre className={styles.logs}>{state.logs.join("\n")}</pre> : <Text className={styles.note}>暂无日志</Text>}
          </Panel>

          <Panel title="卸载环境" icon={<Delete24Regular />} description="只影响由论文写作面板创建的独立环境">
            <div className={styles.row}>
              <Button size="small" disabled={busy || !state.distro_installed || !state.docker_installed} onClick={() => ask(
                "卸载独立 Docker",
                "删除专用环境中的 Docker、容器、镜像和数据卷；论文项目、数据库、配置和备份保留",
                () => action("ayakaleaf-uninstall-docker"),
              )}>卸载 Docker</Button>
              <Button size="small" className={styles.dangerBtn} disabled={busy || !state.distro_installed} onClick={() => ask(
                "卸载独立 WSL",
                "永久删除专用环境、论文项目、数据库、配置和备份；个人 Ubuntu 与 Windows WSL 不受影响",
                () => action("ayakaleaf-uninstall-wsl"),
              )}>卸载独立 WSL</Button>
              <Button size="small" className={styles.dangerBtn} onClick={() => ask(
                "完全卸载 Ayakaleaf Pro",
                "先导出项目和数据库到 GeneralStore\\Ayakaleaf-Projects-Preserved，再删除专用环境、缓存和备份；个人 Ubuntu 与 Windows WSL 不受影响",
                () => action("ayakaleaf-uninstall-complete"),
              )} disabled={busy || !state.checked || !state.supported}>完全卸载</Button>
            </div>
            <Text className={styles.note}>卸载独立 WSL 会删除论文数据；完全卸载会先导出项目数据</Text>
          </Panel>
        </PageStack>
      </PageColumns>
    </PageShell>
  );
}
