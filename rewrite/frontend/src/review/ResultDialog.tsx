import { useEffect, useRef, useState } from "react";
import type { FileRow, TransferResult } from "@/api";
import * as api from "@/api";
import { Badge, Button, Input, Spinner, Tab, TabList, Text, makeStyles, tokens } from "@/ui/fluent";
import { ChevronDown24Regular, ChevronRight24Regular, Document24Regular, FolderOpen24Regular } from "@fluentui/react-icons";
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
    maxHeight: "52vh",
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
  error: { color: tokens.colorPaletteRedForeground1, fontSize: tokens.fontSizeBase100, maxWidth: "45%", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  treeAction: { padding: "6px 10px", textAlign: "start", display: "flex", alignItems: "center", gap: "6px" },
});

const PAGE_SIZE = 100;
const ROOT = "";

function resultLabel(state?: string): string {
  switch (state) {
    case "ok": return "成功";
    case "failed": return "失败";
    case "skipped": return "跳过";
    case "notrun": return "未执行";
    default: return "";
  }
}

function resultColor(state?: string): "success" | "danger" | "warning" | "subtle" {
  switch (state) {
    case "ok": return "success";
    case "failed": return "danger";
    case "skipped": return "warning";
    default: return "subtle";
  }
}

interface Props {
  result: TransferResult | null;
  onClose: () => void;
}

export default function ResultDialog({ result, onClose }: Props) {
  const styles = useStyles();
  const [children, setChildren] = useState<Record<string, FileRow[]>>({});
  const [totals, setTotals] = useState<Record<string, number>>({});
  const [nextPage, setNextPage] = useState<Record<string, number>>({});
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [loaded, setLoaded] = useState<Set<string>>(() => new Set());
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [filterRows, setFilterRows] = useState<FileRow[]>([]);
  const [filterTotal, setFilterTotal] = useState(0);
  const [filterPage, setFilterPage] = useState(0);
  const generation = useRef(0);
  const inFlight = useRef(new Set<string>());

  const id = result?.id || "";
  const counts = result?.result_counts || { ok: 0, failed: 0, skipped: 0, not_run: 0 };
  const total = counts.ok + counts.failed + counts.skipped + counts.not_run;
  const hasFilter = !!search.trim() || !!status;

  useEffect(() => {
    const current = ++generation.current;
    inFlight.current.clear();
    if (!id) { setLoading(false); return; }
    let live = true;
    setLoading(true);
    setChildren({}); setTotals({}); setNextPage({}); setExpanded(new Set()); setLoaded(new Set());
    setSearch(""); setStatus(""); setFilterRows([]); setFilterTotal(0); setFilterPage(0);
    api.resultChildren(id, ROOT, 0).then((page) => {
      if (!live || generation.current !== current) return;
      setChildren({ [ROOT]: page.rows || [] });
      setTotals({ [ROOT]: page.total });
      setNextPage({ [ROOT]: 1 });
      setLoaded(new Set([ROOT]));
    }).catch(() => { /* the summary still renders */ }).finally(() => { if (live && generation.current === current) setLoading(false); });
    return () => { live = false; };
  }, [id]);

  useEffect(() => {
    if (!id || !hasFilter) { setLoading(false); setFilterRows([]); setFilterTotal(0); return; }
    let live = true;
    setLoading(true);
    const timer = window.setTimeout(() => {
      api.resultFiles(id, filterPage, search, status, "").then((page) => {
        if (!live) return;
        setFilterRows(page.rows || []);
        setFilterTotal(page.total);
      }).catch(() => {}).finally(() => { if (live) setLoading(false); });
    }, 120);
    return () => { live = false; window.clearTimeout(timer); };
  }, [id, hasFilter, search, status, filterPage]);

  async function loadChildren(parent: string, page: number, append: boolean) {
    if (!id) return;
    const requestKey = `${id}:${parent}:${page}`;
    if (inFlight.current.has(requestKey)) return;
    inFlight.current.add(requestKey);
    const current = generation.current;
    setLoading(true);
    try {
      const resultPage = await api.resultChildren(id, parent, page);
      if (generation.current !== current) return;
      setChildren((prev) => ({ ...prev, [parent]: append ? [...(prev[parent] || []), ...resultPage.rows] : resultPage.rows }));
      setTotals((prev) => ({ ...prev, [parent]: resultPage.total }));
      setNextPage((prev) => ({ ...prev, [parent]: page + 1 }));
      setLoaded((prev) => new Set(prev).add(parent));
    } catch {
      /* keep rendered summary/tree on transient child-load errors */
    } finally {
      inFlight.current.delete(requestKey);
      if (generation.current === current) setLoading(false);
    }
  }

  function toggle(node: FileRow) {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(node.path)) next.delete(node.path);
      else next.add(node.path);
      return next;
    });
    if (!loaded.has(node.path)) void loadChildren(node.path, 0, false);
  }

  function renderRows(rows: FileRow[], depth: number, filtered: boolean) {
    return rows.map((row) => {
      const isDir = row.kind === "dir";
      const isOpen = expanded.has(row.path);
      const canExpand = !filtered && isDir && (row.count || 0) > 0;
      const childRows = children[row.path] || [];
      const hasMore = (totals[row.path] || 0) > childRows.length;
      return (
        <div key={row.path}>
          <div className={styles.nodeRow} style={{ paddingInlineStart: filtered ? 10 : depth * 20 + 10 }}>
            {canExpand ? (
              <button aria-label={isOpen ? "折叠" : "展开"} onClick={() => toggle(row)} style={{ background: "none", border: "none", cursor: "pointer", padding: 0, color: tokens.colorNeutralForeground2 }}>
                {isOpen ? <ChevronDown24Regular /> : <ChevronRight24Regular />}
              </button>
            ) : <span style={{ width: 20, display: "inline-block" }} />}
            {isDir ? <FolderOpen24Regular style={{ color: tokens.colorBrandForeground1, flex: "0 0 auto" }} /> : <Document24Regular style={{ color: tokens.colorNeutralForeground3, flex: "0 0 auto" }} />}
            <span className={styles.pathText + (isDir ? " " + styles.dirName : "")} title={row.path}>{filtered ? row.path : row.path.slice(row.path.lastIndexOf("/") + 1)}</span>
            {row.result ? <Badge size="small" appearance="tint" color={resultColor(row.result)}>{resultLabel(row.result)}</Badge> : null}
            {row.error ? <span className={styles.error} title={row.error}>{row.error}</span> : null}
          </div>
          {canExpand && isOpen ? (
            <>
              {loading && childRows.length === 0 ? <div className={styles.empty}><Spinner size="small" label="正在加载" /></div> : null}
              {renderRows(childRows, depth + 1, false)}
              {hasMore ? <div className={styles.treeAction}><Button size="small" appearance="subtle" onClick={() => void loadChildren(row.path, nextPage[row.path] || 0, true)}>加载更多</Button></div> : null}
            </>
          ) : null}
        </div>
      );
    });
  }

  const rootRows = children[ROOT] || [];
  const rootHasMore = (totals[ROOT] || 0) > rootRows.length;
  const stateBadge = result?.state === "complete" ? (counts.failed || counts.skipped ? { color: "warning" as const, label: "部分完成" } : { color: "success" as const, label: "传输成功" })
    : result?.state === "cancelled" ? { color: "warning" as const, label: "已取消" }
    : { color: "danger" as const, label: "传输失败" };

  return (
    <AppDialog
      open={!!result}
      onClose={onClose}
      size="xlarge"
      title={result?.name || "传输结果"}
      badge={<Badge appearance="tint" color={stateBadge.color}>{stateBadge.label}</Badge>}
      footer={<Button appearance="primary" onClick={onClose}>关闭</Button>}
    >
      <div className={styles.summary}>
        <Badge appearance="tint" color="success">{counts.ok} 成功</Badge>
        {counts.failed ? <Badge appearance="tint" color="danger">{counts.failed} 失败</Badge> : null}
        {counts.skipped ? <Badge appearance="tint" color="warning">{counts.skipped} 跳过</Badge> : null}
        {counts.not_run ? <Badge appearance="tint" color="subtle">{counts.not_run} 未执行</Badge> : null}
        <Text className={styles.meta}>{result?.message || ""}</Text>
      </div>

      <div className={styles.tools}>
        <Input size="small" className={styles.search} value={search} placeholder="搜索目录 / 文件" aria-label="搜索传输结果" onChange={(_, data) => { setSearch(data.value); setFilterPage(0); }} />
        <TabList selectedValue={status} onTabSelect={(_, data) => { setStatus(data.value as string); setFilterPage(0); }} size="small">
          <Tab value="">全部</Tab><Tab value="failed">失败</Tab><Tab value="skipped">跳过</Tab><Tab value="notrun">未执行</Tab><Tab value="ok">成功</Tab>
        </TabList>
        <Text className={styles.meta}>{counts.ok + counts.failed + counts.skipped + counts.not_run} 项</Text>
      </div>

      <div className={styles.tree}>
        {loading && (hasFilter ? !filterRows.length : !rootRows.length) ? (
          <div className={styles.empty}><Spinner size="small" label="正在加载结果" /></div>
        ) : hasFilter ? (
          filterRows.length ? <>{renderRows(filterRows, 0, true)}<div className={styles.treeAction}><Text className={styles.meta}>{`第 ${filterPage + 1} / ${Math.max(1, Math.ceil(filterTotal / PAGE_SIZE))} 页，共 ${filterTotal} 项`}</Text><Button size="small" appearance="subtle" disabled={filterPage <= 0} onClick={() => setFilterPage((p) => Math.max(0, p - 1))}>上一页</Button><Button size="small" appearance="subtle" disabled={(filterPage + 1) * PAGE_SIZE >= filterTotal} onClick={() => setFilterPage((p) => p + 1)}>下一页</Button></div></> : <div className={styles.empty}>没有匹配的结果</div>
        ) : rootRows.length ? <>{renderRows(rootRows, 0, false)}{rootHasMore ? <div className={styles.treeAction}><Button size="small" appearance="subtle" onClick={() => void loadChildren(ROOT, nextPage[ROOT] || 0, true)}>加载更多</Button></div> : null}</> : <div className={styles.empty}>{loading ? "正在加载结果" : total ? "暂无可显示的结果" : "没有变更"}</div>}
      </div>
    </AppDialog>
  );
}
