import { useState } from "react";
import { Badge, Button, MessageBar, Select, Switch, Text, makeStyles, tokens } from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  ArrowSync24Regular,
  BookOpen24Regular,
  DocumentText24Regular,
  FolderOpen24Regular,
  Open24Regular,
} from "@fluentui/react-icons";
import { runCommand, useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import PageShell from "@/app/PageShell";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  columns: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) minmax(0, 1fr)", gap: "14px", alignItems: "start", "@media (max-width: 1000px)": { gridTemplateColumns: "minmax(0, 1fr)" } },
  stack: { display: "grid", gap: "14px", minWidth: 0 },
  row: { display: "flex", alignItems: "center", flexWrap: "wrap", gap: "8px" },
  grow: { flex: 1 },
  label: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  value: { fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, overflowWrap: "anywhere" },
  note: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase300 },
  urlList: { display: "grid", gap: "6px" },
  link: { color: tokens.colorBrandForeground1, fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, overflowWrap: "anywhere" },
  releaseNotes: { whiteSpace: "pre-wrap", maxHeight: "260px", overflow: "auto", scrollbarGutter: "stable", fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, backgroundColor: tokens.colorNeutralBackground3, padding: "12px", borderRadius: tokens.borderRadiusMedium, margin: 0, lineHeight: "19px" },
  logs: { whiteSpace: "pre-wrap", maxHeight: "280px", overflow: "auto", scrollbarGutter: "stable", fontFamily: tokens.fontFamilyMonospace, fontSize: tokens.fontSizeBase200, backgroundColor: tokens.colorNeutralBackground3, padding: "12px", borderRadius: tokens.borderRadiusMedium, margin: 0, lineHeight: "19px" },
  envRows: { display: "grid", gridTemplateColumns: "minmax(140px, 0.6fr) minmax(0, 1.4fr)", gap: "9px 14px", alignItems: "baseline" },
  help: { display: "grid", gap: "5px", margin: 0, paddingInlineStart: "20px", color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase300 },
});

export default function AyakaleafPage() {
  const styles = useStyles();
  const state = useAppState().ayakaleaf;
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
        ? `${effect}并监听本机网络接口。局域网地址将允许其他设备访问；Windows 防火墙可能还需要放行 TCP ${state.port}。`
        : `${effect}并改回仅本机监听。其他设备将无法继续访问。`,
      () => action("ayakaleaf-lan-access", { lan_enabled: enabled }),
    );
  }

  function toggleBackgroundCheck(enabled: boolean) {
    action("ayakaleaf-background-check", { background_check_enabled: enabled });
  }

  function update() {
    ask(
      `更新 Ayakaleaf Pro 到 v${state.latest_version}`,
      "更新会先停止服务并备份项目文件、数据库和配置。请先阅读发布说明；如果版本要求手动迁移，请按说明完成迁移后再继续。",
      () => action("ayakaleaf-update"),
    );
  }

  return (
    <PageShell
      title="论文写作"
      subtitle="通过独立的 Ayakaleaf Pro 服务编写和协作 LaTeX 项目。"
      badge={<Badge appearance="tint" color={statusColor}>{!state.checked ? "尚未检查" : state.running ? "运行中" : state.installed ? "已安装" : "未安装"}</Badge>}
      actions={<Button icon={<ArrowSync24Regular />} disabled={busy} onClick={() => action("ayakaleaf-refresh")}>刷新状态</Button>}
    >
      {state.error ? <MessageBar intent="error">{state.error}</MessageBar> : null}
      {!state.checked ? (
        <MessageBar intent="info">
          后台检查默认关闭。点击“刷新状态”只检查环境，不会安装或启动 Ayakaleaf；也可以在下方手动启用后台检查。
        </MessageBar>
      ) : null}
      {state.checked && !state.environment_ready && !state.installed ? (
        <MessageBar intent="warning">
          {state.status}。手动初始化时会在 GeneralStore 数据目录安装独立 Ubuntu 和 Docker，不会启动其他 WSL 或 Docker 环境。
        </MessageBar>
      ) : null}
      {state.checked && state.installed && !state.docker_ready ? (
        <MessageBar intent="info">Docker 默认停止；点击启动服务或执行维护操作时才会启动。</MessageBar>
      ) : null}

      <div className={styles.columns}>
        <div className={styles.stack}>
          <Panel
            title="服务"
            icon={<BookOpen24Regular />}
            description={state.operation || state.status}
            badge={state.current_version ? <Badge appearance="tint" color="brand">v{state.current_version}</Badge> : undefined}
            actions={
              <div className={styles.row}>
                {!state.installed ? (
                <Button appearance="primary" disabled={busy || !state.supported} onClick={() => ask("初始化 Ayakaleaf Pro", "将下载独立 Ubuntu、Docker、官方 Toolkit、服务器、数据库、Git Bridge 和沙箱 TeX Live 镜像。首次启动需要较长时间和较多磁盘空间。", () => action("ayakaleaf-install"))}>初始化并启动</Button>
                ) : state.running ? (
                  <Button appearance="secondary" disabled={busy} onClick={() => ask("停止 Ayakaleaf Pro", "当前协作服务会停止，项目数据会保留。", () => action("ayakaleaf-stop"))}>停止服务</Button>
                ) : (
                  <Button appearance="primary" disabled={busy} onClick={() => action("ayakaleaf-start")}>启动服务</Button>
                )}
                <Button icon={<Open24Regular />} disabled={busy || !state.running} onClick={() => action("ayakaleaf-open")}>打开网页</Button>
              </div>
            }
          >
            <div className={styles.envRows}>
              <Text className={styles.label}>部署发行版</Text><Text className={styles.value}>{state.distro || "未检测到"}</Text>
              <Text className={styles.label}>本机地址</Text><Text className={styles.value}>{state.url || `http://127.0.0.1:${state.port}/`}</Text>
              <Text className={styles.label}>Toolkit</Text><Text>{!state.checked ? "尚未检查" : state.toolkit_ready ? "已下载" : "尚未初始化"}</Text>
              <Text className={styles.label}>Docker 服务</Text><Text>{!state.checked ? "尚未检查" : state.docker_ready ? "已连接" : "已停止，启动操作时开启"}</Text>
            </div>
            {state.busy ? <MessageBar intent="info">{state.operation || "正在处理…"}</MessageBar> : null}
            {!state.installed ? <Text className={styles.note}>首次初始化会下载官方 Toolkit、Ayakaleaf Pro、数据库、Git Bridge 和沙箱编译镜像。服务数据保存在 WSL2 的独立目录，不随邻同步程序更新。</Text> : null}
          </Panel>

          <Panel title="后台检查" icon={<ArrowSync24Regular />} description="默认关闭；开启后立即检查一次，并每分钟检查 Ayakaleaf 运行状态。">
            <Switch
              checked={state.background_check_enabled}
              disabled={busy}
              label={state.background_check_enabled ? "允许后台检查 WSL" : "后台检查已关闭"}
              onChange={(_, data) => toggleBackgroundCheck(data.checked)}
            />
            <Text className={styles.note}>关闭后，论文写作面板不会在 GeneralStore 启动时调用 WSL；你仍可通过刷新状态、启动服务等手动操作按需调用 WSL。关闭时已开始的检查会完成。</Text>
          </Panel>

          <Panel title="局域网访问" icon={<FolderOpen24Regular />} description="默认只允许本机访问；开启后，同一局域网的其他设备也能访问。">
            <Switch checked={state.lan_enabled} disabled={busy || !state.installed} label={state.lan_enabled ? "允许局域网设备访问" : "仅本机访问"} onChange={(_, data) => toggleLAN(data.checked)} />
            {state.lan_enabled ? (
              <div className={styles.urlList}>
                {state.lan_urls.length ? state.lan_urls.map((url) => <a className={styles.link} href={url} target="_blank" rel="noreferrer" key={url}>{url}</a>) : <Text className={styles.note}>未发现可用的局域网 IPv4 地址。</Text>}
                <Text className={styles.note}>如果其他设备无法连接，请在 Windows Defender 防火墙中允许 TCP {state.port}。请只把地址分享给可信任的协作者。</Text>
              </div>
            ) : <Text className={styles.note}>邻同步关闭后，Ayakaleaf 服务继续按当前状态独立运行。</Text>}
          </Panel>

          <Panel title="备份与恢复" icon={<ArrowDownload24Regular />} description="备份包含项目文件、MongoDB、Redis 和 Toolkit 配置。">
            <div className={styles.row}>
              <Button icon={<ArrowDownload24Regular />} disabled={busy || !state.installed} onClick={() => action("ayakaleaf-backup")}>创建备份</Button>
              <span className={styles.grow} />
              <Select aria-label="选择 Ayakaleaf Pro 备份" value={restoreID} disabled={busy || !state.backups.length} onChange={(event) => setRestoreID(event.target.value)}>
                <option value="">选择备份</option>
                {state.backups.map((backup) => <option value={backup.id} key={backup.id}>{backup.id}</option>)}
              </Select>
              <Button disabled={busy || !restoreID || !state.installed} onClick={() => ask("恢复 Ayakaleaf Pro 备份", `将恢复 ${restoreID}，覆盖当前项目和数据库。系统会先自动创建当前状态的安全备份。`, () => action("ayakaleaf-restore", { id: restoreID }))}>恢复备份</Button>
            </div>
            <Text className={styles.note}>更新前会自动创建备份；项目、配置、镜像和备份都保存在 GeneralStore 安装目录下的独立 WSL 环境中。</Text>
          </Panel>

          <Panel title="缓存、依赖和镜像" icon={<FolderOpen24Regular />} description="分别清理 Docker 构建缓存、Toolkit 文件或 Ayakaleaf 专用镜像。">
            <div className={styles.row}>
              <Button disabled={busy || !state.installed} onClick={() => ask(
                "清理 Docker 构建缓存",
                "将按 Docker 的 24 小时规则清理当前构建器中的旧缓存记录。缓存可能由其他项目共用；下次构建时 Docker 可能需要重新下载或构建。不会删除容器、镜像、数据卷或论文文件。",
                () => action("ayakaleaf-clean-cache"),
              )}>清理缓存</Button>
              <Button disabled={busy || !state.toolkit_ready} onClick={() => ask(
                "清空 Ayakaleaf Toolkit 依赖",
                "将停止 Ayakaleaf 服务并删除 Toolkit 程序目录。项目文件、配置和备份会保留在 WSL 的 Ayakaleaf 数据目录中；Docker 镜像和数据卷会保留。之后可重新初始化，并恢复保留的数据与配置。",
                () => action("ayakaleaf-clear-dependencies"),
              )}>清空依赖</Button>
              <Button disabled={busy || !state.installed} onClick={() => ask(
                "清空 Ayakaleaf 镜像",
                "将停止 Ayakaleaf 管理的容器，并尝试删除此 WSL Docker 引擎中的 Ayakaleaf Pro、Git Bridge 和 TeX Live 镜像。MongoDB、Redis 镜像、数据卷、项目文件和配置会保留。若其他容器仍在使用这些镜像，Docker 会阻止删除；以后重新启动或安装时需要再次下载。",
                () => action("ayakaleaf-clear-images"),
              )}>清空镜像</Button>
            </div>
            <Text className={styles.note}>“清理缓存”按 Docker 的 24 小时规则处理当前构建器的旧缓存；“清空依赖”和“清空镜像”会先停止本面板管理的服务。</Text>
          </Panel>
        </div>

        <div className={styles.stack}>
          <Panel
            title="Ayakaleaf Pro 更新"
            icon={<ArrowDownload24Regular />}
            description="独立检查 ayaka-notes/ayakaleaf-pro 发布，不影响邻同步自身更新。"
            actions={
              <div className={styles.row}>
                <Button icon={<ArrowSync24Regular />} disabled={busy} onClick={() => action("ayakaleaf-check-updates")}>检查更新</Button>
                {state.update_available ? <Button appearance="primary" disabled={busy || !state.installed} onClick={update}>备份并更新</Button> : null}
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
            {state.release_notes ? <pre className={styles.releaseNotes}>{state.release_notes}</pre> : <Text className={styles.note}>检查后会显示上游发布说明；升级前请留意迁移要求。</Text>}
          </Panel>

          <Panel
            title="服务日志"
            icon={<DocumentText24Regular />}
            actions={<Button size="small" disabled={busy || !state.installed} onClick={() => action("ayakaleaf-logs")}>读取最新日志</Button>}
          >
            {state.logs.length ? <pre className={styles.logs}>{state.logs.join("\n")}</pre> : <Text className={styles.note}>尚无日志。</Text>}
          </Panel>

          <MessageBar intent="info">
            Ayakaleaf Pro 保持官方容器和官方 Toolkit 原样运行。AI、SSO、OAuth 同步等功能仍需在其官方配置中填写相应凭据；当前面板负责服务生命周期和版本管理。
          </MessageBar>
        </div>
      </div>
    </PageShell>
  );
}
