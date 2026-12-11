import { useState } from "react";
import { PlugConnected24Regular } from "@fluentui/react-icons";
import type { AgentLaunchConfig, AgentSendGrant, AgentSyncGrant, AgentSettings } from "@/api";
import { useShell } from "@/app/AppProvider";
import { runCommand, useAppState } from "@/app/state";
import { copyText } from "@/lib/clipboard";
import { Badge, Button, Checkbox, Field, MessageBar, Select, Switch, Text, Textarea, makeStyles, tokens } from "@/ui/fluent";
import Panel from "@/ui/Panel";

const useStyles = makeStyles({
  options: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(180px, 1fr))" },
  pushForm: { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(160px, 1fr))", alignItems: "end", gap: "8px" },
  grantRow: { display: "flex", gap: "8px", justifyContent: "space-between", alignItems: "center" },
  remote: { paddingInlineStart: "26px" },
  hint: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  config: { "& textarea": { fontFamily: tokens.fontFamilyMonospace } },
});

function selectProject(projects: string[], id: string, checked: boolean) {
  return checked ? [...projects, id] : projects.filter((project) => project !== id);
}

type AgentOperation = "push" | "pull" | "send";
const operationNames = { push: "推送", pull: "拉取", send: "独立发送" } as const;

function sameSyncGrant(a: AgentSyncGrant, b: AgentSyncGrant) {
  return a.peer_id === b.peer_id && a.local_project_id === b.local_project_id && a.remote_project_id === b.remote_project_id;
}

function isSyncGrant(grant: AgentSendGrant): grant is AgentSyncGrant {
  return "remote_project_id" in grant && typeof grant.remote_project_id === "string";
}

function HarnessClientConfig({ launch }: { launch: AgentLaunchConfig }) {
  const styles = useStyles();
  const { notify } = useShell();
  const [client, setClient] = useState<"codex" | "claude">("codex");
  const codex = client === "codex";
  const config = codex
    ? `[mcp_servers.generalstore]\ncommand = ${JSON.stringify(launch.command)}\nargs = ${JSON.stringify(launch.args)}\n`
    : JSON.stringify({ mcpServers: { generalstore: { type: "stdio", ...launch } } }, null, 2) + "\n";

  async function copy() {
    const copied = await copyText(config);
    notify(copied ? "MCP 配置已复制" : "无法复制配置，可直接选中配置文本", copied ? "success" : "error");
  }

  return (
    <Panel title="MCP 客户端配置" actions={<Button onClick={() => void copy()}>复制配置</Button>}>
      <Field label="MCP 客户端">
        <Select value={client} onChange={(_, data) => setClient(data.value === "claude" ? "claude" : "codex")}>
          <option value="codex">Codex</option>
          <option value="claude">Claude Code</option>
        </Select>
      </Field>
      <Field label={codex ? "Codex 配置" : "Claude Code 配置"}
        hint={codex ? "将配置段合并到 Codex 的 config.toml。" : "将 generalstore 项合并到项目 .mcp.json 的 mcpServers 中，并在 Claude Code 中批准。"}>
        <Textarea className={styles.config} readOnly rows={codex ? 4 : 8} value={config} />
      </Field>
    </Panel>
  );
}

export default function AgentAccessSection() {
  const styles = useStyles();
  const { agent, projects, connections, devices } = useAppState();
  const { notify } = useShell();
  const [draft, setDraft] = useState<AgentSettings | null>(null);
  const [excludesDraft, setExcludesDraft] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [operation, setOperation] = useState<AgentOperation>("push");
  const [transferGrant, setTransferGrant] = useState<AgentSyncGrant>({ peer_id: "", local_project_id: "", remote_project_id: "" });
  const settings = draft ?? agent?.settings ?? { enabled: false };
  const local = settings.local_projects ?? [];
  const grants = settings.peers ?? {};
  const peers = new Set([...connections.map((peer) => peer.id), ...Object.keys(grants)]);
  const savedPush = (settings.push_grants ?? []).filter((grant) => local.includes(grant.local_project_id) && grants[grant.peer_id]?.includes(grant.remote_project_id));
  const savedPull = (settings.pull_grants ?? []).filter((grant) => local.includes(grant.local_project_id) && grants[grant.peer_id]?.includes(grant.remote_project_id));
  const savedSend = (settings.send_grants ?? []).filter((grant) => local.includes(grant.local_project_id) && grants[grant.peer_id] !== undefined);
  const send = operation === "send";
  const syncKey = operation === "pull" ? "pull_grants" : "push_grants";
  const syncGrants = operation === "pull" ? savedPull : savedPush;
  const transferPeers = connections.filter((peer) => send ? grants[peer.id] !== undefined : grants[peer.id]?.length);
  const selectedPeer = transferPeers.find((peer) => peer.id === transferGrant.peer_id);
  const selectedRemote = selectedPeer?.projects.filter((project) => grants[selectedPeer.id].includes(project.id)) ?? [];
  const sourceGrant = { peer_id: transferGrant.peer_id, local_project_id: transferGrant.local_project_id };
  const sameSendGrant = (grant: AgentSendGrant) => grant.peer_id === sourceGrant.peer_id && grant.local_project_id === sourceGrant.local_project_id;
  const canAdd = local.includes(transferGrant.local_project_id) && !!selectedPeer && (send
    ? !savedSend.some(sameSendGrant)
    : selectedRemote.some((project) => project.id === transferGrant.remote_project_id) && !syncGrants.some((grant) => sameSyncGrant(grant, transferGrant)));

  function grantPeer(id: string, checked: boolean) {
    const next = { ...grants };
    if (checked) next[id] = [];
    else delete next[id];
    setDraft({ ...settings, peers: next });
  }

  async function save() {
    setSaving(true);
    const agent = { ...settings };
    if (excludesDraft !== null) agent.excludes = excludesDraft.split(/\r?\n/).map((rule) => rule.trim()).filter(Boolean);
    if (agent.push_grants) agent.push_grants = savedPush;
    if (agent.pull_grants) agent.pull_grants = savedPull;
    if (agent.send_grants) agent.send_grants = savedSend;
    const ok = await runCommand({ action: "agent-settings", agent });
    setSaving(false);
    if (ok) {
      setDraft(null);
      setExcludesDraft(null);
      notify("AI 接入设置已保存", "success");
    }
  }

  return (
    <>
      <Panel
        title="Harness 访问"
        icon={<PlugConnected24Regular />}
        badge={<Badge appearance="tint" color={agent?.running ? "success" : "subtle"}>{agent?.running ? "运行中" : agent?.settings.enabled ? "未运行" : "已关闭"}</Badge>}
        actions={<Button appearance="primary" disabled={saving || (!draft && excludesDraft === null && !agent?.error)} onClick={() => void save()}>保存接入设置</Button>}
      >
        <Switch checked={settings.enabled} disabled={saving} label="允许本机 AI 接入" onChange={(_, data) => setDraft({ ...settings, enabled: data.checked })} />
        <Field label="额外排除规则" hint="每行一条，应用于 Harness 的目录浏览与同步预览，例如 .env 或 secrets/keys">
          <Textarea disabled={saving} value={excludesDraft ?? settings.excludes?.join("\n") ?? ""} onChange={(_, data) => setExcludesDraft(data.value)} />
        </Field>
        {agent?.error ? <MessageBar intent="error">{agent.error}</MessageBar> : null}
      </Panel>
      {agent?.launch ? <HarnessClientConfig launch={agent.launch} /> : null}
      <Panel title="本机项目" description="允许查询项目并生成同步预览">
        {projects.length === 0 ? <Text className={styles.hint}>尚无共享项目</Text> : (
          <div className={styles.options}>
            {projects.map((project) => (
              <Checkbox key={project.id} label={project.name} checked={local.includes(project.id)} disabled={saving} onChange={(_, data) => setDraft({ ...settings, local_projects: selectProject(local, project.id, data.checked === true) })} />
            ))}
          </div>
        )}
      </Panel>
      <Panel title="对端设备" description="允许查询设备状态、浏览已选项目和生成同步预览">
        {peers.size === 0 ? <Text className={styles.hint}>连接已配对设备后可选择授权项目</Text> : [...peers].map((id) => {
          const connection = connections.find((peer) => peer.id === id);
          const name = connection?.name || devices.find((peer) => peer.id === id)?.name || id;
          const selected = grants[id];
          return (
            <div key={id}>
              <Checkbox label={name} checked={selected !== undefined} disabled={saving} onChange={(_, data) => grantPeer(id, data.checked === true)} />
              {selected && (
                <div className={styles.remote}>
                  {connection ? (
                    <div className={styles.options} role="group" aria-label={`${name}的共享项目`}>
                      {connection.projects.map((project) => (
                        <Checkbox key={project.id} label={project.name} checked={selected.includes(project.id)} disabled={saving} onChange={(_, data) => setDraft({ ...settings, peers: { ...grants, [id]: selectProject(selected, project.id, data.checked === true) } })} />
                      ))}
                    </div>
                  ) : <Text className={styles.hint}>重新连接后可调整此设备的项目授权</Text>}
                </div>
              )}
            </div>
          );
        })}
      </Panel>
      <Panel title="传输授权" description="按设备和项目授权，每次传输由发起端和对端分别批准">
        <Switch checked={!!settings.push_enabled} disabled={saving} label="允许 Harness 请求推送" onChange={(_, data) => setDraft({ ...settings, push_enabled: data.checked })} />
        <Switch checked={!!settings.pull_enabled} disabled={saving} label="允许 Harness 请求拉取" onChange={(_, data) => setDraft({ ...settings, pull_enabled: data.checked })} />
        <Switch checked={!!settings.send_enabled} disabled={saving} label="允许 Harness 请求独立发送" onChange={(_, data) => setDraft({ ...settings, send_enabled: data.checked })} />
        <div className={styles.pushForm}>
          <Field label="操作">
            <Select disabled={saving} value={operation} onChange={(event) => {
              setOperation(event.target.value as AgentOperation);
              setTransferGrant({ ...transferGrant, peer_id: "", remote_project_id: "" });
            }}>
              {Object.entries(operationNames).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </Select>
          </Field>
          <Field label={operation === "push" ? "推送项目" : "本机项目"}>
            <Select disabled={saving} value={transferGrant.local_project_id} onChange={(event) => setTransferGrant({ ...transferGrant, local_project_id: event.target.value })}>
              <option value="">选择本机项目</option>
              {projects.filter((project) => local.includes(project.id)).map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
            </Select>
          </Field>
          <Field label={operation === "pull" ? "来源设备" : "目标设备"}>
            <Select disabled={saving} value={transferGrant.peer_id} onChange={(event) => setTransferGrant({ ...transferGrant, peer_id: event.target.value, remote_project_id: "" })}>
              <option value="">选择设备</option>
              {transferPeers.map((peer) => <option key={peer.id} value={peer.id}>{peer.name}</option>)}
            </Select>
          </Field>
          {!send ? <Field label={operation === "pull" ? "来源项目" : "目标项目"}>
            <Select disabled={saving || !selectedPeer} value={transferGrant.remote_project_id} onChange={(event) => setTransferGrant({ ...transferGrant, remote_project_id: event.target.value })}>
              <option value="">选择对端项目</option>
              {selectedRemote.map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
            </Select>
          </Field> : null}
          <Button disabled={saving || !canAdd} onClick={() => setDraft(send
            ? { ...settings, send_grants: [...savedSend, sourceGrant] }
            : { ...settings, [syncKey]: [...syncGrants, transferGrant] })}>{`添加${operationNames[operation]}授权`}</Button>
        </div>
        {(send ? savedSend : syncGrants).map((grant) => {
          const peer = connections.find((item) => item.id === grant.peer_id);
          const name = peer?.name ?? devices.find((item) => item.id === grant.peer_id)?.name ?? grant.peer_id;
          const localName = projects.find((item) => item.id === grant.local_project_id)?.name ?? grant.local_project_id;
          const syncGrant = isSyncGrant(grant) ? grant : null;
          const remoteName = syncGrant ? peer?.projects.find((item) => item.id === syncGrant.remote_project_id)?.name ?? syncGrant.remote_project_id : "";
          const target = remoteName ? `${name} / ${remoteName}` : name;
          return (
            <div key={`${grant.peer_id}:${grant.local_project_id}:${syncGrant?.remote_project_id ?? ""}`} className={styles.grantRow}>
              <Text>{operation === "pull" ? `${target} → ${localName}` : `${localName} → ${target}`}</Text>
              {syncGrant ? <Checkbox label="允许镜像删除" checked={!!syncGrant.mirror} disabled={saving} onChange={(_, data) => setDraft({
                ...settings, [syncKey]: syncGrants.map((item) => sameSyncGrant(item, syncGrant) ? { ...item, mirror: !!data.checked } : item),
              })} /> : null}
              <Button size="small" disabled={saving} onClick={() => setDraft(syncGrant
                ? { ...settings, [syncKey]: syncGrants.filter((item) => !sameSyncGrant(item, syncGrant)) }
                : { ...settings, send_grants: savedSend.filter((item) => item !== grant) })}>撤销</Button>
            </div>
          );
        })}
      </Panel>
    </>
  );
}
