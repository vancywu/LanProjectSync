import { useEffect, useMemo, useState } from "react";
import type { Job, Preview, FileRow, PreviewPage } from "@/api";
import * as api from "@/api";
import {
  Badge, Button, Checkbox, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Input, Select, Spinner, Tab, TabList, Text, makeStyles, tokens,
} from "@fluentui/react-components";
import { ArrowClockwise24Regular, FolderOpen24Regular } from "@fluentui/react-icons";
import { runCommand } from "@/app/state";
import { lastPrepare } from "@/app/review";
import { useShell } from "@/app/AppProvider";
import { formatBytes } from "@/lib/format";

const PAGE_SIZE = 100;
const useStyles = makeStyles({
  surface: { maxWidth: "1080px", width: "94vw" },
  body: { display: "flex", flexDirection: "column", gap: "10px", minHeight: 0 },
  summary: { display: "flex", gap: "14px", flexWrap: "wrap", color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase200 },
  tools: { display: "grid", gridTemplateColumns: "minmax(220px, 1fr) auto auto", gap: "8px", alignItems: "center" },
  tools2: { display: "flex", gap: "8px", alignItems: "center", flexWrap: "wrap" },
  search: { maxWidth: "320px" },
  table: { border: "1px solid " + tokens.colorNeutralStroke2, borderRadius: tokens.borderRadiusMedium, overflow: "auto", minHeight: "220px", maxHeight: "46vh" },
  head: { display: "grid", gridTemplateColumns: "32px minmax(200px, 1fr) 76px 92px 84px", gap: "8px", padding: "6px 10px", position: "sticky", top: 0, backgroundColor: tokens.colorNeutralBackground2, borderBottom: "1px solid " + tokens.colorNeutralStroke2, fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3, zIndex: 1 },
  headIncoming: { gridTemplateColumns: "minmax(200px, 1fr) 76px 92px 84px" },
  row: { display: "grid", gridTemplateColumns: "32px minmax(200px, 1fr) 76px 92px 84px", gap: "8px", alignItems: "center", padding: "4px 10px", borderBottom: "1px solid " + tokens.colorNeutralStroke3, fontSize: tokens.fontSizeBase200, ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover } },
  path: { display: "flex", alignItems: "center", gap: "4px", minWidth: 0 },
  pathText: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  dir: { color: tokens.colorBrandForeground1, cursor: "pointer", textDecoration: "underline" },
  empty: { padding: "30px", textAlign: "center", color: tokens.colorNeutralForeground3 },
  pager: { display: "flex", alignItems: "center", gap: "8px", justifyContent: "flex-end", fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3 },
  footer: { display: "flex", alignItems: "center", gap: "8px", flexWrap: "wrap" },
  status: { padding: "1px 6px", borderRadius: tokens.borderRadiusSmall, backgroundColor: tokens.colorNeutralBackground3, fontSize: tokens.fontSizeBase200 },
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
  const dirs = data?.dirs || [];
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
    runCommand({
      action: "prepare", kind: "project", ...lastPrepare,
      selections: [...selection], reuse: true,
    });
    onClose();
  }

  const summary = preview?.summary || { copy: 0, mkdir: 0, delete: 0, bytes: 0 };
  const deleteCount = incoming ? summary.delete : (data?.all ? counts.delete : summary.delete);
  const canSubmit = incoming
    ? rows.length > 0 && (!deleteCount || deleteOK)
    : rows.length > 0 && selection.size === 0 && (!deleteCount || deleteOK) && !loading;

  return (
    <Dialog open={!!target} onOpenChange={(_, value) => { if (!value.open) onClose(); }}>
      <DialogSurface className={styles.surface}>
        <DialogBody className={styles.body}>
          <DialogTitle>{preview?.name || "同步确认"} <Badge size="small" appearance="tint" color={incoming ? "warning" : "brand"}>{incoming ? "对端请求" : "本机发起"}</Badge></DialogTitle>
          <DialogContent className={styles.body}>
            <div className={styles.summary}>
              <span>{summary.copy} 个文件写入</span>
              <span>{summary.mkdir} 个文件夹</span>
              <span>{formatBytes(summary.bytes)}</span>
              {summary.delete ? <span>移除 {summary.delete} 项</span> : null}
              <span>新增 {counts.new} · 覆盖 {counts.overwrite} · 删除 {counts.delete}{total !== all ? "（筛选后 " + total + " / " + all + "）" : ""}</span>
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
            <div className={styles.tools2}>
              <Input size="small" value={dir} list="review-dirs" onChange={(_, value) => setDir(value.value)} placeholder="跳转到目录，如 src/components" aria-label="跳转目录" style={{ width: 230 }} />
              <datalist id="review-dirs">{dirs.map((item) => <option key={item} value={item} />)}</datalist>
              <Button size="small" onClick={() => { setDir(dir.replace(/\/+$/, "").split("/").slice(0, -1).join("/")); setPage(0); }}>上级</Button>
              <Button size="small" onClick={() => setPage(0)}>跳转</Button>
              <Button size="small" icon={<ArrowClockwise24Regular />} onClick={() => setPage(0)}>刷新筛选</Button>
            </div>

            <div className={styles.table}>
              <div className={styles.head} style={incoming ? { gridTemplateColumns: "minmax(200px, 1fr) 76px 92px 84px" } : undefined}>
                {!incoming ? <span /> : null}
                <span>文件夹 / 文件</span><span>状态</span><span>操作</span><span>大小</span>
              </div>
              {loading && !rows.length ? <div className={styles.empty}><Spinner size="small" label="正在加载变更清单" /></div> : rows.length === 0 ? <div className={styles.empty}>没有匹配的同步项</div> : rows.map((row) => (
                <div key={row.path} className={incoming ? styles.row : styles.row} style={incoming ? { gridTemplateColumns: "minmax(200px, 1fr) 76px 92px 84px" } : undefined}>
                  {!incoming ? (
                    <Checkbox checked={selection.has(row.path) || !!selectedParent(row.path)} disabled={!!selectedParent(row.path)} onChange={() => toggle(row.path, row.kind === "dir")} aria-label={"选择 " + row.path} />
                  ) : null}
                  <div className={styles.path} style={{ paddingInlineStart: ((row.depth || 1) - 1) * 14 }}>
                    <FolderOpen24Regular style={{ color: row.kind === "dir" ? tokens.colorBrandForeground1 : tokens.colorNeutralForeground3, flex: "0 0 auto" }} />
                    {row.kind === "dir" ? <span className={styles.dir + " " + styles.pathText} title={row.path} onClick={() => { setDir(row.path); setPage(0); }}>{row.path}</span>
                      : <span className={styles.pathText} title={row.path}>{row.path}</span>}
                  </div>
                  <span>{row.status ? <Badge size="small" appearance="tint" color={row.status === "new" ? "success" : row.status === "delete" ? "danger" : "warning"}>{row.status === "new" ? "新增" : row.status === "delete" ? "删除" : "覆盖"}</Badge> : "—"}</span>
                  <span className={styles.status}>{row.op === "scope" ? "整个文件夹" : row.op === "copy" ? "写入" : row.op === "mkdir" ? "新建" : row.op === "delete" ? "移除" : row.op}</span>
                  <span>{row.op === "copy" ? formatBytes(row.size) : ""}</span>
                </div>
              ))}
            </div>

            <div className={styles.pager}>
              <span>{total ? page * PAGE_SIZE + 1 : 0}–{Math.min((page + 1) * PAGE_SIZE, total)} / {total} · 第 {page + 1} / {pages} 页</span>
              <Button size="small" disabled={page === 0} onClick={() => setPage(0)}>首页</Button>
              <Button size="small" disabled={page === 0} onClick={() => setPage((value) => value - 1)}>上一页</Button>
              <Button size="small" disabled={(page + 1) * PAGE_SIZE >= total} onClick={() => setPage((value) => value + 1)}>下一页</Button>
              <Button size="small" disabled={(page + 1) * PAGE_SIZE >= total} onClick={() => setPage(pages - 1)}>末页</Button>
            </div>

            {!incoming && preview?.kind === "project" ? (
              <div className={styles.footer}>
                <Text size={200}>已勾选 {selection.size} 项</Text>
                <Button size="small" disabled={!undo.length} onClick={() => { const previous = undo[undo.length - 1]; if (previous) { setSelection(new Set(previous)); setUndo((current) => current.slice(0, -1)); } }}>撤销上一步</Button>
                <Button size="small" disabled={!selection.size} onClick={() => { remember(); setSelection(new Set()); }}>清空选择</Button>
                <Button size="small" disabled={!selection.size} onClick={useSelection}>使用所选范围</Button>
              </div>
            ) : null}

            <div className={styles.footer}>
              {incoming && preview?.kind === "project" ? (
                <Checkbox checked={authorize} onChange={(_, value) => setAuthorize(!!value.checked)} label="以后自动批准此设备对此项目的同步（含覆盖和移除）" />
              ) : null}
              {deleteCount ? <Checkbox checked={deleteOK} onChange={(_, value) => setDeleteOK(!!value.checked)} label={"确认移除目标端多余内容（" + deleteCount + " 项）"} /> : null}
            </div>

            {incoming && (preview as Job)?.state && !["waiting", "resume-waiting"].includes((preview as Job).state) && !(preview as Job)?.auto_approved ? (
              <Text size={200} style={{ color: tokens.colorNeutralForeground3 }}>该请求当前状态：{String((preview as Job).state)}，无需再次批准。</Text>
            ) : null}
          </DialogContent>
          <DialogActions style={{ justifyContent: "flex-end" }}>
            <Button appearance="secondary" onClick={onClose}>关闭</Button>
            <Button appearance="primary" disabled={!canSubmit} onClick={submit}>{incoming ? "批准并接收" : "申请对端批准"}</Button>
          </DialogActions>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  );
}