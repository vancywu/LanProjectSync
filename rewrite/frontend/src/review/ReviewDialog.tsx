import { useEffect, useMemo, useState } from "react";
import type { Job, Preview, FileRow, PreviewPage } from "@/api";
import * as api from "@/api";
import {
  Badge, Button, Checkbox, Input, Select, Spinner, Tab, TabList, Text, makeStyles, tokens,
} from "@/ui/fluent";
import { Dismiss24Regular, Folder24Regular, FolderOpen24Regular } from "@fluentui/react-icons";
import { runCommand } from "@/app/state";
import { lastPrepare } from "@/app/review";
import { useShell } from "@/app/AppProvider";
import { formatBytes } from "@/lib/format";
import AppDialog from "@/ui/AppDialog";
import Pager from "@/ui/Pager";

const PAGE_SIZE = 100;

const useStyles = makeStyles({
  summary: { display: "flex", gap: "6px", flexWrap: "wrap", alignItems: "center" },
  meta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  tools: { display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap" },
  search: { width: "300px", maxWidth: "100%" },
  scope: { display: "flex", alignItems: "center", gap: "6px", flexWrap: "wrap", color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase200 },
  table: { border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: tokens.borderRadiusMedium, overflow: "auto", scrollbarGutter: "stable", minHeight: "220px", maxHeight: "44vh" },
  head: { display: "grid", gridTemplateColumns: "32px minmax(200px, 1fr) 76px 92px 84px", gap: "8px", padding: "6px 10px", position: "sticky", top: 0, backgroundColor: tokens.colorNeutralBackground2, borderBottom: "1px solid " + tokens.colorNeutralStroke2, fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3, zIndex: 1 },
  row: { display: "grid", gridTemplateColumns: "32px minmax(200px, 1fr) 76px 92px 84px", gap: "8px", alignItems: "center", padding: "4px 10px", borderBottom: "1px solid " + tokens.colorNeutralStroke3, fontSize: tokens.fontSizeBase200, ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover } },
  path: { display: "flex", alignItems: "center", gap: "4px", minWidth: 0 },
  pathText: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  dir: { color: tokens.colorBrandForeground1, cursor: "pointer", textDecoration: "underline" },
  empty: { padding: "30px", textAlign: "center", color: tokens.colorNeutralForeground3 },
  selectionBar: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  footerRow: { display: "flex", flexDirection: "column", alignItems: "flex-start", gap: "8px" },
});

interface Props {
  target: { preview: Preview; incoming: false } | { preview: Job; incoming: true } | null;
  onClose: () => void;
}

export default function ReviewDialog({ target, onClose }: Props) {
  const styles = useStyles();
  const { notify } = useShell();
  const [page, setPage] = useState(0);
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [kind, setKind] = useState("");
  const [dir, setDir] = useState("");
  const [data, setData] = useState<PreviewPage | null>(null);
  const [loading, setLoading] = useState(false);
  const [selection, setSelection] = useState<Set<string>>(() => new Set());
  const [undo, setUndo] = useState<Set<string>[]>([]);
  const [authorize, setAuthorize] = useState(false);
  const [deleteOK, setDeleteOK] = useState(false);

  const incoming = !!target?.incoming;
  const id = target?.preview.id || "";
  const preview = target?.preview;

  useEffect(() => {
    setPage(0); setSearch(""); setStatus(""); setKind(""); setDir("");
    setSelection(new Set()); setUndo([]); setAuthorize(false); setDeleteOK(false); setData(null);
  }, [id]);

  useEffect(() => {
    if (!id) return;
    let live = true;
    setLoading(true);
    void api.previewFiles(id, page, search, status, kind, dir).then((result) => {
      if (live) setData(result);
    }).catch((error) => { if (live) notify(String(error), "error"); }).finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [id, page, search, status, kind, dir, notify]);

  const rows: FileRow[] = data?.rows || [];
  const total = data?.total || 0;
  const all = data?.all || 0;
  const counts = data?.counts || { new: 0, overwrite: 0, delete: 0 };
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  const selectedParent = useMemo(() => (path: string) => {
    let parent = path;
    while (parent.includes("/")) {
      parent = parent.slice(0, parent.lastIndexOf("/"));
      if (selection.has(parent)) return parent;
    }
    return "";
  }, [selection]);

  function remember() { setUndo((current) => [...current.slice(-49), new Set(selection)]); }

  function toggle(path: string, folder: boolean) {
    if (selectedParent(path)) return;
    remember();
    const next = new Set(selection);
    if (next.has(path)) next.delete(path);
    else {
      next.add(path);
      if (folder) for (const chosen of [...next]) if (chosen !== path && chosen.startsWith(path + "/")) next.delete(chosen);
    }
    setSelection(next);
  }

  function submit() {
    if (!preview) return;
    runCommand({ action: incoming ? "approve" : "send", id, authorize_sync: incoming && authorize });
    onClose();
  }

  function useSelection() {
    if (!preview || !lastPrepare) return;
    runCommand({ action: "prepare", kind: "project", ...lastPrepare, selections: [...selection], reuse: true });
    onClose();
  }

  function openDir(path: string) { setDir(path); setPage(0); }

  const summary = preview?.summary || { copy: 0, mkdir: 0, delete: 0, bytes: 0 };
  const deleteCount = incoming ? summary.delete : (data?.all ? counts.delete : summary.delete);
  const canSubmit = incoming
    ? rows.length > 0 && (!deleteCount || deleteOK)
    : rows.length > 0 && selection.size === 0 && (!deleteCount || deleteOK) && !loading;

  return (
    <AppDialog
      open={!!target}
      onClose={onClose}
      size="xlarge"
      title={preview?.name || "同步确认"}
      badge={<Badge appearance="tint" color={incoming ? "warning" : "brand"}>{incoming ? "对端请求" : "本机发起"}</Badge>}
      footer={<>
        <Button appearance="secondary" onClick={onClose}>关闭</Button>
        <Button appearance="primary" disabled={!canSubmit} onClick={submit}>{incoming ? "批准并接收" : "申请对端批准"}</Button>
      </>}
    >
      {incoming ? <Text className={styles.meta}>{`${(preview as Job).requester || "对端"} 请求同步到本机，批准后才会写入。`}</Text> : null}
      <div className={styles.summary}>
        <Badge appearance="tint" color="informative">{summary.copy} 个文件</Badge>
        {summary.mkdir ? <Badge appearance="tint" color="subtle">{summary.mkdir} 个文件夹</Badge> : null}
        <Badge appearance="tint" color="subtle">{formatBytes(summary.bytes)}</Badge>
        {summary.delete ? <Badge appearance="tint" color="danger">移除 {summary.delete} 项</Badge> : null}
        <Text className={styles.meta}>新增 {counts.new} · 覆盖 {counts.overwrite}{total !== all ? "（筛选后 " + total + " / " + all + "）" : ""}</Text>
      </div>

      <div className={styles.tools}>
        <Input size="small" className={styles.search} value={search} placeholder="搜索目录 / 文件，支持 * 通配符" aria-label="搜索同步项" onChange={(_, value) => { setSearch(value.value); setPage(0); }} />
        <TabList selectedValue={status} onTabSelect={(_, value) => { setStatus(value.value as string); setPage(0); }} size="small">
          <Tab value="">全部</Tab><Tab value="new">新增</Tab><Tab value="overwrite">覆盖</Tab><Tab value="delete">删除</Tab>
        </TabList>
        <Select size="small" value={kind} onChange={(event) => { setKind(event.target.value); setPage(0); }} aria-label="类型">
          <option value="">全部类型</option><option value="file">文件</option><option value="dir">目录</option>
        </Select>
      </div>

      {dir ? (
        <div className={styles.scope}>
          <Folder24Regular />
          <span>仅看 <b>{dir}</b></span>
          <Button size="small" appearance="subtle" onClick={() => openDir(dir.includes("/") ? dir.slice(0, dir.lastIndexOf("/")) : "")}>上一级</Button>
          <Button size="small" appearance="subtle" icon={<Dismiss24Regular />} onClick={() => openDir("")}>显示全部</Button>
        </div>
      ) : null}

      <div className={styles.table}>
        <div className={styles.head} style={incoming ? { gridTemplateColumns: "minmax(200px, 1fr) 76px 92px 84px" } : undefined}>
          {!incoming ? <span /> : null}
          <span>文件夹 / 文件</span><span>状态</span><span>操作</span><span>大小</span>
        </div>
        {loading && !rows.length ? <div className={styles.empty}><Spinner size="small" label="正在加载变更清单" /></div> : rows.length === 0 ? <div className={styles.empty}>没有匹配的同步项</div> : rows.map((row) => (
          <div key={row.path} className={styles.row} style={incoming ? { gridTemplateColumns: "minmax(200px, 1fr) 76px 92px 84px" } : undefined}>
            {!incoming ? (
              <Checkbox checked={selection.has(row.path) || !!selectedParent(row.path)} disabled={!!selectedParent(row.path)} onChange={() => toggle(row.path, row.kind === "dir")} aria-label={"选择 " + row.path} />
            ) : null}
            <div className={styles.path} style={{ paddingInlineStart: ((row.depth || 1) - 1) * 14 }}>
              <FolderOpen24Regular style={{ color: row.kind === "dir" ? tokens.colorBrandForeground1 : tokens.colorNeutralForeground3, flex: "0 0 auto" }} />
              {row.kind === "dir" ? <span className={styles.dir + " " + styles.pathText} title={row.path} onClick={() => openDir(row.path)}>{row.path}</span>
                : <span className={styles.pathText} title={row.path}>{row.path}</span>}
            </div>
            <span>{row.status ? <Badge size="small" appearance="tint" color={row.status === "new" ? "success" : row.status === "delete" ? "danger" : "warning"}>{row.status === "new" ? "新增" : row.status === "delete" ? "删除" : "覆盖"}</Badge> : "—"}</span>
            <span className={styles.meta}>{row.op === "scope" ? "整个文件夹" : row.op === "copy" ? "写入" : row.op === "mkdir" ? "新建" : row.op === "delete" ? "移除" : row.op}</span>
            <span className={styles.meta}>{row.op === "copy" ? formatBytes(row.size) : ""}</span>
          </div>
        ))}
      </div>

      <Pager page={page} pages={pages} total={total} pageSize={PAGE_SIZE} onChange={setPage} />

      {!incoming && preview?.kind === "project" ? (
        <div className={styles.selectionBar}>
          <Text className={styles.meta}>已选 {selection.size} 项</Text>
          <Button size="small" disabled={!undo.length} onClick={() => { const previous = undo[undo.length - 1]; if (previous) { setSelection(new Set(previous)); setUndo((current) => current.slice(0, -1)); } }}>撤销</Button>
          <Button size="small" disabled={!selection.size} onClick={() => { remember(); setSelection(new Set()); }}>清空</Button>
          <Button size="small" disabled={!selection.size} onClick={useSelection}>使用所选范围</Button>
        </div>
      ) : null}

      {incoming || deleteCount ? (
        <div className={styles.footerRow}>
          {incoming && preview?.kind === "project" ? <Checkbox checked={authorize} onChange={(_, value) => setAuthorize(!!value.checked)} label="以后自动批准此设备同步此项目" /> : null}
          {deleteCount ? <Checkbox checked={deleteOK} onChange={(_, value) => setDeleteOK(!!value.checked)} label={"确认移除目标端多余内容（" + deleteCount + " 项）"} /> : null}
        </div>
      ) : null}

      {incoming && (preview as Job)?.state && !["waiting", "resume-waiting"].includes((preview as Job).state) && !(preview as Job)?.auto_approved ? (
        <Text className={styles.meta}>该请求当前状态：{String((preview as Job).state)}，无需再次批准。</Text>
      ) : null}
    </AppDialog>
  );
}
