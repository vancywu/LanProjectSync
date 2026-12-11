import { useEffect, useRef, useState } from "react";
import type { AgentConfirmation, Job, Preview, FileRow, PreviewPage } from "@/api";
import * as api from "@/api";
import {
  Badge, Button, Checkbox, Input, Select, Spinner, Tab, TabList, Text, makeStyles, tokens,
} from "@/ui/fluent";
import { ChevronDown24Regular, ChevronRight24Regular, Document24Regular, FolderOpen24Regular } from "@fluentui/react-icons";
import { runCommand } from "@/app/state";
import { lastPrepare } from "@/app/review";
import { useShell } from "@/app/AppProvider";
import { formatBytes } from "@/lib/format";
import AppDialog from "@/ui/AppDialog";

const useStyles = makeStyles({
  summary: {
    display: "flex",
    gap: "6px",
    flexWrap: "wrap",
    alignItems: "center",
    padding: "8px 10px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, fontVariantNumeric: "tabular-nums" },
  tools: { display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap" },
  search: { width: "260px", maxWidth: "100%" },
  tree: {
    border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: "9px",
    overflow: "auto",
    minHeight: "220px",
    maxHeight: "48vh",
    backgroundColor: tokens.colorNeutralBackground1,
  },
  nodeRow: {
    display: "flex",
    alignItems: "center",
    gap: "6px",
    minHeight: "32px",
    padding: "4px 10px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    fontSize: tokens.fontSizeBase200,
    ":hover": { backgroundColor: tokens.colorNeutralBackground2 },
  },
  pathText: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", flex: 1, minWidth: 0 },
  dirName: { color: tokens.colorBrandForeground1, fontWeight: tokens.fontWeightSemibold },
  empty: { padding: "28px", textAlign: "center", color: tokens.colorNeutralForeground3 },
  selectionBar: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    flexWrap: "wrap",
    padding: "7px 10px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  footerRow: { display: "flex", flexDirection: "column", alignItems: "flex-start", gap: "6px" },
  treeAction: { padding: "6px 10px", textAlign: "start", display: "flex", alignItems: "center", gap: "6px" },
});

export type ReviewTarget = { preview: Preview; incoming: false; agent?: AgentConfirmation } | { preview: Job; incoming: true } | null;

interface Props {
  target: ReviewTarget;
  onClose: () => void;
}

const PAGE_SIZE = 100;
const ROOT = "";

function isAtOrBelow(root: string, candidate: string): boolean {
  return root === "" || candidate === root || candidate.startsWith(root + "/");
}

export default function ReviewDialog({ target, onClose }: Props) {
  const styles = useStyles();
  const { notify } = useShell();
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [kind, setKind] = useState("");
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [children, setChildren] = useState<Record<string, FileRow[]>>({});
  const [childTotal, setChildTotal] = useState<Record<string, number>>({});
  const [childNextPage, setChildNextPage] = useState<Record<string, number>>({});
  const [loaded, setLoaded] = useState<Set<string>>(() => new Set());
  const [loadingParents, setLoadingParents] = useState<Set<string>>(() => new Set());
  const [filterRows, setFilterRows] = useState<FileRow[]>([]);
  const [filterTotal, setFilterTotal] = useState(0);
  const [filterPage, setFilterPage] = useState(0);
  const [counts, setCounts] = useState({ new: 0, overwrite: 0, delete: 0 });
  const [selection, setSelection] = useState<Set<string>>(() => new Set());
  const [exceptions, setExceptions] = useState<Set<string>>(() => new Set());
  const [undo, setUndo] = useState<{ sel: Set<string>; exc: Set<string> }[]>([]);
  const [authorize, setAuthorize] = useState(false);
  const [deleteOK, setDeleteOK] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const generation = useRef(0);
  const inFlight = useRef(new Set<string>());

  const incoming = !!target?.incoming;
  const agent = target && !target.incoming ? target.agent : undefined;
  const incomingAgent = target?.incoming && target.preview.initiator === "agent";
  const incomingPull = target?.incoming && target.preview.direction === "pull";
  const incomingSend = target?.incoming && target.preview.kind !== "project";
  const deletionTarget = agent?.direction === "pull" || incoming && !incomingPull ? "本机" : agent || incoming ? "对端" : "目标端";
  const editable = !incoming && !agent;
  const offerAutoApproval = incoming && !incomingAgent && target?.preview.kind === "project";
  const id = target?.preview.id || "";
  const preview = target?.preview;
  const hasFilter = !!search.trim() || !!status || !!kind;

  useEffect(() => {
    const current = ++generation.current;
    inFlight.current.clear();
    setLoading(true);
    setChildren({}); setChildTotal({}); setChildNextPage({}); setLoaded(new Set());
    setLoadingParents(new Set()); setFilterRows([]); setFilterTotal(0); setFilterPage(0);
    setExpanded(new Set()); setSelection(new Set()); setExceptions(new Set()); setUndo([]);
    setCounts({ new: 0, overwrite: 0, delete: 0 });
    setSearch(""); setStatus(""); setKind(""); setAuthorize(false); setDeleteOK(false); setSubmitting(false);
    if (!id) { setLoading(false); return; }
    let live = true;
    api.previewChildren(id, ROOT, 0).then((result) => {
      if (!live || generation.current !== current) return;
      const nodes = result.rows || [];
      setChildren({ [ROOT]: nodes });
      setChildTotal({ [ROOT]: result.total });
      setChildNextPage({ [ROOT]: 1 });
      setLoaded(new Set([ROOT]));
      setCounts(result.counts || { new: 0, overwrite: 0, delete: 0 });
    }).catch((e) => {
      if (live && generation.current === current) notify(String(e), "error");
    }).finally(() => {
      if (live && generation.current === current) setLoading(false);
    });
    return () => { live = false; };
  }, [id, notify]);

  useEffect(() => {
    if (!id || !hasFilter) {
      setLoading(false);
      setFilterRows([]);
      setFilterTotal(0);
      return;
    }
    let live = true;
    setLoading(true);
    const timer = window.setTimeout(() => {
      api.previewFiles(id, filterPage, search, status, kind, "").then((result: PreviewPage) => {
        if (!live) return;
        setFilterRows(result.rows || []);
        setFilterTotal(result.total);
        setCounts(result.counts || { new: 0, overwrite: 0, delete: 0 });
      }).catch((e) => { if (live) notify(String(e), "error"); }).finally(() => { if (live) setLoading(false); });
    }, 120);
    return () => { live = false; window.clearTimeout(timer); };
  }, [id, hasFilter, search, status, kind, filterPage, notify]);

  async function loadChildren(parent: string, page: number, append: boolean) {
    const requestKey = `${id}:${parent}:${page}`;
    if (inFlight.current.has(requestKey)) return;
    inFlight.current.add(requestKey);
    const current = generation.current;
    setLoadingParents((prev) => new Set(prev).add(parent));
    try {
      const result = await api.previewChildren(id, parent, page);
      if (generation.current !== current) return;
      setChildren((prev) => ({ ...prev, [parent]: append ? [...(prev[parent] || []), ...result.rows] : result.rows }));
      setChildTotal((prev) => ({ ...prev, [parent]: result.total }));
      setChildNextPage((prev) => ({ ...prev, [parent]: page + 1 }));
      setLoaded((prev) => new Set(prev).add(parent));
      setCounts(result.counts || { new: 0, overwrite: 0, delete: 0 });
    } catch (e) {
      if (generation.current === current) notify(String(e), "error");
    } finally {
      inFlight.current.delete(requestKey);
      if (generation.current === current) setLoadingParents((prev) => { const next = new Set(prev); next.delete(parent); return next; });
    }
  }

  const summary = preview?.summary || { copy: 0, mkdir: 0, delete: 0, bytes: 0 };
  const deleteCount = incoming || agent ? summary.delete : counts.delete;
  const total = incoming ? summary.copy + summary.mkdir + summary.delete : ((preview as Preview | undefined)?.count || 0);

  function ruleValue(path: string): boolean {
    let include = selection.has(ROOT);
    let depth = selection.has(ROOT) ? 0 : -1;
    for (const root of selection) {
      if (root !== ROOT && isAtOrBelow(root, path) && root.length > depth) { include = true; depth = root.length; }
    }
    for (const root of exceptions) {
      if (isAtOrBelow(root, path) && root.length >= depth) { include = false; depth = root.length; }
    }
    return include;
  }

  function checkValue(path: string): boolean | "mixed" {
    const included = ruleValue(path);
    const hasExcludedDescendant = [...exceptions].some((root) => root !== path && isAtOrBelow(path, root));
    const hasIncludedDescendant = !included && [...selection].some((root) => root !== path && isAtOrBelow(path, root));
    if (hasExcludedDescendant || hasIncludedDescendant) return "mixed";
    return included;
  }

  function remember() { setUndo((u) => [...u.slice(-49), { sel: new Set(selection), exc: new Set(exceptions) }]); }

  function toggleNode(path: string) {
    remember();
    const nextSelection = new Set(selection);
    const nextExceptions = new Set(exceptions);
    const included = ruleValue(path);
    const slash = path.lastIndexOf("/");
    const parent = slash < 0 ? ROOT : path.slice(0, slash);
    if (included) {
      if (nextSelection.has(path) && !ruleValue(parent)) nextSelection.delete(path);
      else nextExceptions.add(path);
      for (const root of [...nextSelection]) if (root !== path && isAtOrBelow(path, root)) nextSelection.delete(root);
      for (const root of [...nextExceptions]) if (root !== path && isAtOrBelow(path, root)) nextExceptions.delete(root);
    } else {
      nextSelection.add(path);
      nextExceptions.delete(path);
      for (const root of [...nextSelection]) if (root !== path && isAtOrBelow(path, root)) nextSelection.delete(root);
      for (const root of [...nextExceptions]) if (root !== path && isAtOrBelow(path, root)) nextExceptions.delete(root);
    }
    setSelection(nextSelection);
    setExceptions(nextExceptions);
  }

  function toggleExpanded(node: FileRow) {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(node.path)) next.delete(node.path);
      else next.add(node.path);
      return next;
    });
    if (!loaded.has(node.path)) void loadChildren(node.path, 0, false);
  }

  async function submit(approve = true) {
    if (!preview || submitting) return;
    setSubmitting(true);
    try {
      const command = agent
        ? { action: approve ? "agent-approve-transfer" : "agent-reject-transfer", id: agent.job_id }
        : { action: incoming ? "approve" : "send", id, authorize_sync: offerAutoApproval && authorize };
      const ok = await runCommand(command);
      if (ok) closeDialog();
    } finally {
      setSubmitting(false);
    }
  }

  function closeDialog() {
    if (id) void api.releasePreview(id).catch(() => {});
    onClose();
  }

  async function useSelection() {
    if (!preview || !lastPrepare || selection.size === 0 || submitting) return;
    setSubmitting(true);
    try {
      const ok = await runCommand({ action: "prepare", kind: "project", ...lastPrepare, selections: [...selection], exclusions: [...exceptions], reuse: true });
      if (ok) closeDialog();
    } finally {
      setSubmitting(false);
    }
  }

  function renderRows(rows: FileRow[], depth: number, filtered: boolean) {
    return rows.map((row) => {
      const isDir = row.kind === "dir";
      const isOpen = expanded.has(row.path);
      const canExpand = !filtered && isDir && (row.count || 0) > 0;
      const childRows = children[row.path] || [];
      const hasMore = (childTotal[row.path] || 0) > childRows.length;
      return (
        <div key={row.path}>
          <div className={styles.nodeRow} style={{ paddingInlineStart: filtered ? 10 : depth * 20 + 10 }}>
            {canExpand ? (
              <button aria-label={isOpen ? "折叠" : "展开"} onClick={() => toggleExpanded(row)} style={{ background: "none", border: "none", cursor: "pointer", padding: 0, color: tokens.colorNeutralForeground2 }}>
                {isOpen ? <ChevronDown24Regular /> : <ChevronRight24Regular />}
              </button>
            ) : <span style={{ width: 20, display: "inline-block" }} />}
            {editable ? <Checkbox checked={checkValue(row.path)} onChange={() => toggleNode(row.path)} aria-label={"选择 " + row.path} /> : null}
            {isDir ? <FolderOpen24Regular style={{ color: tokens.colorBrandForeground1, flex: "0 0 auto" }} /> : <Document24Regular style={{ color: tokens.colorNeutralForeground3, flex: "0 0 auto" }} />}
            <span className={styles.pathText + (isDir ? " " + styles.dirName : "")} title={row.path}>{filtered ? row.path : row.path.slice(row.path.lastIndexOf("/") + 1)}</span>
            {row.status ? <Badge size="small" appearance="tint" color={row.status === "new" ? "success" : row.status === "delete" ? "danger" : "warning"}>{row.status === "new" ? "新增" : row.status === "delete" ? "删除" : "覆盖"}</Badge> : null}
            {row.op === "copy" && row.size > 0 ? <span className={styles.meta}>{formatBytes(row.size)}</span> : null}
          </div>
          {canExpand && isOpen ? (
            <>
              {loadingParents.has(row.path) && childRows.length === 0 ? <div className={styles.empty}><Spinner size="small" label="正在加载" /></div> : null}
              {renderRows(childRows, depth + 1, false)}
              {hasMore ? <div className={styles.treeAction}><Button size="small" appearance="subtle" disabled={loadingParents.has(row.path)} onClick={() => void loadChildren(row.path, childNextPage[row.path] || 0, true)}>加载更多</Button></div> : null}
            </>
          ) : null}
        </div>
      );
    });
  }

  const jobState = incoming ? (preview as Job)?.state : "";
  const incomingWaiting = !jobState || jobState === "waiting" || jobState === "resume-waiting";
  const canSubmit = incoming
    ? incomingWaiting && total > 0 && (!deleteCount || deleteOK) && !submitting
    : total > 0 && selection.size === 0 && exceptions.size === 0 && (!deleteCount || deleteOK) && !loading && !submitting;

  const rootRows = children[ROOT] || [];
  const rootHasMore = (childTotal[ROOT] || 0) > rootRows.length;
  const approvalText = incomingPull ? "批准读取" : incomingSend ? "批准并选择保存位置" : incoming ? "批准并接收" : agent ? "允许一次并申请对端批准" : "申请对端批准";
  const targetText = agent?.source_path ? `发送 ${agent.source_path} 到 ${agent.peer_name} · 接收端选择保存位置`
    : agent?.direction === "pull" ? `从 ${agent.peer_name} / ${agent.remote_name} 读取，写入本机项目 ${agent.preview.name} · ${agent.scope}`
    : agent ? `推送到 ${agent.peer_name} / ${agent.remote_name} · ${agent.scope}` : "";

  return (
    <AppDialog
      open={!!target}
      onClose={closeDialog}
      size="xlarge"
      title={preview?.name || "同步确认"}
      badge={<Badge appearance="tint" color={incoming || agent ? "warning" : "brand"}>{incomingAgent ? "对端 Harness 请求" : agent ? "本机 Harness 请求" : incoming ? "对端请求" : "本机发起"}</Badge>}
      footer={<>
        <Button appearance="secondary" onClick={closeDialog}>关闭</Button>
        {agent ? <Button appearance="outline" disabled={submitting} onClick={() => void submit(false)}>拒绝申请</Button> : null}
        <Button appearance="primary" disabled={!canSubmit} onClick={() => void submit()}>{approvalText}</Button>
      </>}
    >
      {agent ? <Text className={styles.meta}>{`${targetText} · ${new Date(agent.expires_at).toLocaleTimeString()} 前确认`}</Text> : null}
      {incoming ? <Text className={styles.meta}>{incomingPull ? "对端请求读取本机项目" : incomingSend ? "选择本机文件夹作为保存位置" : "对端请求写入本机项目"}</Text> : null}
      <div className={styles.summary}>
        {agent?.mirror ? <Badge appearance="tint" color="warning">镜像</Badge> : null}
        <Badge appearance="tint" color="informative">{summary.copy} 个文件</Badge>
        {summary.mkdir ? <Badge appearance="tint" color="subtle">{summary.mkdir} 个文件夹</Badge> : null}
        <Badge appearance="tint" color="subtle">{formatBytes(summary.bytes)}</Badge>
        {summary.delete ? <Badge appearance="tint" color="danger">移除 {summary.delete} 项</Badge> : null}
        <Text className={styles.meta}>{"新增 " + counts.new + " · 覆盖 " + counts.overwrite}</Text>
        {agent?.skipped ? <Text className={styles.meta}>{"跳过 " + agent.skipped + " 项"}</Text> : null}
      </div>

      <div className={styles.tools}>
        <Input size="small" className={styles.search} value={search} placeholder="搜索目录 / 文件，支持 * 通配符" aria-label="搜索同步项" onChange={(_, value) => { setSearch(value.value); setFilterPage(0); }} />
        <TabList selectedValue={status} onTabSelect={(_, value) => { setStatus(value.value as string); setFilterPage(0); }} size="small">
          <Tab value="">全部</Tab><Tab value="new">新增</Tab><Tab value="overwrite">覆盖</Tab><Tab value="delete">删除</Tab>
        </TabList>
        <Select size="small" value={kind} onChange={(event) => { setKind(event.target.value); setFilterPage(0); }} aria-label="类型">
          <option value="">全部类型</option><option value="file">文件</option><option value="dir">目录</option>
        </Select>
        {!incoming ? <Button size="small" appearance="subtle" onClick={() => setExpanded(new Set())}>全部折叠</Button> : null}
      </div>

      <div className={styles.tree}>
        {loading && (hasFilter ? !filterRows.length : !rootRows.length) ? (
          <div className={styles.empty}><Spinner size="small" label="正在加载变更清单" /></div>
        ) : hasFilter ? (
          filterRows.length ? <>{renderRows(filterRows, 0, true)}<div className={styles.treeAction}><Text className={styles.meta}>{`第 ${filterPage + 1} / ${Math.max(1, Math.ceil(filterTotal / PAGE_SIZE))} 页，共 ${filterTotal} 项`}</Text><Button size="small" appearance="subtle" disabled={filterPage <= 0 || loading} onClick={() => setFilterPage((p) => Math.max(0, p - 1))}>上一页</Button><Button size="small" appearance="subtle" disabled={(filterPage + 1) * PAGE_SIZE >= filterTotal || loading} onClick={() => setFilterPage((p) => p + 1)}>下一页</Button></div></> : <div className={styles.empty}>没有匹配的同步项</div>
        ) : rootRows.length ? <>{renderRows(rootRows, 0, false)}{rootHasMore ? <div className={styles.treeAction}><Button size="small" appearance="subtle" disabled={loadingParents.has(ROOT)} onClick={() => void loadChildren(ROOT, childNextPage[ROOT] || 0, true)}>加载更多</Button></div> : null}</> : <div className={styles.empty}>{loading ? "正在加载变更清单" : "没有同步变更"}</div>}
      </div>

      {editable && preview?.kind === "project" ? (
        <div className={styles.selectionBar}>
          <Text className={styles.meta}>{"已选 " + selection.size + " 项" + (exceptions.size > 0 ? "（含 " + exceptions.size + " 个例外）" : "")}</Text>
          <Button size="small" disabled={!undo.length} onClick={() => { const prev = undo[undo.length - 1]; if (prev) { setSelection(prev.sel); setExceptions(prev.exc); setUndo((u) => u.slice(0, -1)); } }}>撤销</Button>
          <Button size="small" disabled={selection.size === 0 && exceptions.size === 0} onClick={() => { remember(); setSelection(new Set()); setExceptions(new Set()); }}>清空</Button>
          <Button size="small" disabled={!selection.size || !lastPrepare || submitting} onClick={() => void useSelection()}>使用所选范围</Button>
        </div>
      ) : null}

      {offerAutoApproval || deleteCount ? (
        <div className={styles.footerRow}>
          {offerAutoApproval ? <Checkbox checked={authorize} onChange={(_, value) => setAuthorize(!!value.checked)} label="以后自动批准此设备同步此项目" /> : null}
          {deleteCount ? <Checkbox checked={deleteOK} onChange={(_, value) => setDeleteOK(!!value.checked)} label={`确认移除${deletionTarget}多余内容（${deleteCount} 项）`} /> : null}
        </div>
      ) : null}

      {incoming && (preview as Job)?.state && !["waiting", "resume-waiting"].includes((preview as Job).state) && !(preview as Job)?.auto_approved ? (
        <Text className={styles.meta}>{"该请求当前状态：" + String((preview as Job).state) + "，无需再次批准"}</Text>
      ) : null}
    </AppDialog>
  );
}
