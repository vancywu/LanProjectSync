import { useEffect, useMemo, useRef, useState } from "react";
import type { DragEvent, MouseEvent as ReactMouseEvent, PointerEvent as ReactPointerEvent, ReactNode } from "react";
import {
  Breadcrumb, BreadcrumbButton, BreadcrumbDivider, BreadcrumbItem, Button, Input, Spinner,
  Text, Tooltip, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  ArrowClockwise24Regular, ArrowDownload24Regular, ArrowLeft24Regular, ArrowRight24Regular,
  ArrowUp24Regular, ArrowUpload24Regular, ChevronDown16Regular, ChevronUp16Regular,
  ClipboardPaste24Regular, Desktop24Regular, FolderAdd24Regular, FolderOpen24Regular,
  Grid24Regular, List24Regular, PlugConnected24Regular, Search24Regular,
} from "@fluentui/react-icons";
import type { FileEntry, FileListing } from "@/api";
import { formatBytes, formatShortDateTime } from "@/lib/format";
import EmptyState from "@/ui/EmptyState";
import { EntryIcon } from "./EntryIcon";
import { STORAGE_KEYS } from "@/lib/constants";

const useStyles = makeStyles({
  pane: {
    display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0, height: "100%",
    overflow: "hidden", border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: tokens.borderRadiusLarge, backgroundColor: tokens.colorNeutralBackground1,
  },
  head: {
    display: "flex", alignItems: "center", gap: "9px", padding: "6px 12px",
    minHeight: "50px", flexShrink: 0, borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  sideIcon: {
    width: "26px", height: "26px", display: "grid", placeItems: "center", flexShrink: 0,
    borderRadius: tokens.borderRadiusSmall, color: tokens.colorBrandForeground1,
    backgroundColor: tokens.colorBrandBackground2,
  },
  label: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, whiteSpace: "nowrap" },
  headerExtra: { minWidth: 0, width: "min(360px, 54%)", maxWidth: "360px", flexShrink: 0 },
  grow: { flex: 1, minWidth: "4px" },
  addressRow: {
    display: "flex", alignItems: "center", gap: "7px", padding: "6px 10px",
    minHeight: "46px", flexShrink: 0, borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  navButtons: { display: "flex", alignItems: "center", gap: "1px", flexShrink: 0 },
  address: {
    display: "flex", alignItems: "center", flex: 1, minWidth: "48px", minHeight: "34px",
    padding: "0 8px", overflow: "hidden", border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground1,
  },
  crumbScroll: { overflowX: "auto", whiteSpace: "nowrap", minWidth: 0, flex: 1 },
  search: { width: "190px", flexShrink: 0, "@media (max-width: 1200px)": { width: "150px" } },
  toolbar: {
    display: "flex", alignItems: "center", gap: "4px", padding: "4px 10px",
    minHeight: "42px", flexShrink: 0, overflowX: "auto", borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
  },
  toolbarButton: { flexShrink: 0, whiteSpace: "nowrap" },
  toolbarDivider: { height: "20px", width: "1px", margin: "0 4px", flexShrink: 0, backgroundColor: tokens.colorNeutralStroke2 },
  toolbarMeta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap" },
  grid: { position: "relative", flex: 1, minHeight: 0, overflow: "auto", outlineStyle: "none", backgroundColor: tokens.colorNeutralBackground1 },
  columns: {
    display: "grid", gridTemplateColumns: "minmax(0, 1fr) 132px 100px 86px", alignItems: "center",
    minHeight: "34px", padding: "0 12px", borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2, color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200, position: "sticky", top: 0, zIndex: 1,
  },
  list: { display: "grid", minWidth: 0 },
  tiles: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(116px, 1fr))", gap: "6px", padding: "10px", alignContent: "start" },
  tile: {
    display: "flex", minWidth: 0, minHeight: "112px", padding: "10px 8px", flexDirection: "column", alignItems: "center", justifyContent: "center", gap: "7px",
    border: "1px solid transparent", borderRadius: tokens.borderRadiusMedium, color: tokens.colorNeutralForeground1,
    fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, cursor: "default", userSelect: "none",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover },
    ":focus-visible": { outline: "2px solid " + tokens.colorStrokeFocus2, outlineOffset: "-2px" },
  },
  tileSelected: { backgroundColor: tokens.colorBrandBackground2, border: "1px solid " + tokens.colorBrandStroke2, ":hover": { backgroundColor: tokens.colorBrandBackground2Hover } },
  tileDrop: { outline: "1px dashed " + tokens.colorBrandStroke2, outlineOffset: "-2px", backgroundColor: tokens.colorBrandBackground2 },
  tileIcon: { display: "grid", placeItems: "center", width: "42px", height: "42px", color: tokens.colorBrandForeground1, flexShrink: 0 },
  tileNameCell: { display: "grid", justifyItems: "center", gap: "2px", width: "100%", minWidth: 0, textAlign: "center" },
  tileName: { width: "100%", overflow: "hidden", textOverflow: "ellipsis", display: "-webkit-box", WebkitBoxOrient: "vertical", WebkitLineClamp: 2, overflowWrap: "anywhere" },
  columnButton: {
    display: "flex", alignItems: "center", gap: "4px", width: "100%", minWidth: 0, minHeight: "30px",
    padding: "0 4px", border: 0, borderRadius: 0, backgroundColor: "transparent", color: "inherit",
    fontFamily: "inherit", fontSize: "inherit", fontWeight: tokens.fontWeightRegular, textAlign: "start", cursor: "default",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover },
  },
  row: {
    display: "grid", gridTemplateColumns: "minmax(0, 1fr) 132px 100px 86px", alignItems: "center",
    minHeight: "35px", padding: "0 12px", borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground1, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300,
    cursor: "default", userSelect: "none", contentVisibility: "auto", containIntrinsicSize: "35px",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover },
    ":focus-visible": { outline: "2px solid " + tokens.colorStrokeFocus2, outlineOffset: "-2px" },
  },
  rowSelected: { backgroundColor: tokens.colorBrandBackground2, ":hover": { backgroundColor: tokens.colorBrandBackground2Hover } },
  rowDrop: { outline: "1px dashed " + tokens.colorBrandStroke2, outlineOffset: "-2px", backgroundColor: tokens.colorBrandBackground2 },
  nameCell: { display: "flex", alignItems: "center", gap: "9px", minWidth: 0, paddingInlineEnd: "10px" },
  fileIcon: { display: "grid", placeItems: "center", width: "22px", height: "22px", flexShrink: 0, color: tokens.colorNeutralForeground2 },
  name: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  modified: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: tokens.colorNeutralForeground2 },
  type: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: tokens.colorNeutralForeground2 },
  size: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", textAlign: "end", color: tokens.colorNeutralForeground2, fontVariantNumeric: "tabular-nums" },
  empty: { display: "grid", placeItems: "center", minHeight: "200px" },
  marquee: { position: "fixed", border: "1px solid " + tokens.colorBrandStroke2, backgroundColor: tokens.colorBrandBackground2, opacity: 0.5, pointerEvents: "none", zIndex: 50 },
  status: {
    display: "flex", alignItems: "center", gap: "10px", padding: "0 12px",
    minHeight: "30px", flexShrink: 0, borderTop: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, backgroundColor: tokens.colorNeutralBackground1,
  },
});

export interface Crumb { label: string; path: string }
type SortKey = "name" | "modified" | "type" | "size";
type VisibleEntry = { entry: FileEntry };

function entryType(entry: FileEntry): string {
  if (entry.dir) return "文件夹";
  const extension = entry.name.includes(".") ? entry.name.split(".").pop() : "";
  return extension ? extension.toUpperCase() + " 文件" : "文件";
}

interface Props {
  side: "local" | "remote";
  label: string;
  listing: FileListing | null;
  entries: FileEntry[];
  selection: string[];
  loading: boolean;
  crumbs: Crumb[];
  onCrumb: (path: string) => void;
  onBack: () => void;
  onForward: () => void;
  onUp: () => void;
  canBack: boolean;
  canForward: boolean;
  onRefresh: () => void;
  canWrite: boolean;
  canPaste: boolean;
  onNewFolder: () => void;
  onPaste: () => void;
  onUpload?: () => void;
  onDownload?: () => void;
  transferCount?: number;
  onSelect: (entry: FileEntry, event: ReactMouseEvent, visiblePaths: string[]) => void;
  onSelectPaths: (paths: string[], additive: boolean) => void;
  onOpen: (entry: FileEntry) => void;
  onContextMenu: (entry: FileEntry | null, event: ReactMouseEvent) => void;
  onDragStart: (entry: FileEntry, event: DragEvent) => void;
  onDrop: (entry: FileEntry | null, event: DragEvent) => void;
  onFolderHover?: (path: string) => void;
  dropTarget?: string;
  headerExtra?: ReactNode;
  emptyHint: string;
}

export default function FilePane(props: Props) {
  const styles = useStyles();
  const gridRef = useRef<HTMLDivElement>(null);
  const [marquee, setMarquee] = useState<{ left: number; top: number; width: number; height: number } | null>(null);
  const marqueeRef = useRef<{ startX: number; startY: number; base: string[] } | null>(null);
  const [query, setQuery] = useState("");
  const [view, setView] = useState<"details" | "icons">(() => localStorage.getItem(STORAGE_KEYS.filesViewPrefix + props.side) === "icons" ? "icons" : "details");
  const [sort, setSort] = useState<{ key: SortKey; descending: boolean }>({ key: "name", descending: false });

  useEffect(() => {
    const element = gridRef.current;
    if (element) element.scrollTop = 0;
    setQuery("");
  }, [props.listing?.path]);

  useEffect(() => {
    localStorage.setItem(STORAGE_KEYS.filesViewPrefix + props.side, view);
  }, [props.side, view]);

  const visibleEntries = useMemo<VisibleEntry[]>(() => {
    const needle = query.trim().toLocaleLowerCase();
    const rows = props.entries
      .map((entry) => ({ entry }))
      .filter(({ entry }) => !needle || entry.name.toLocaleLowerCase().includes(needle));
    rows.sort((left, right) => {
      const a = left.entry;
      const b = right.entry;
      if (a.dir !== b.dir) return a.dir ? -1 : 1;
      let comparison = 0;
      switch (sort.key) {
        case "modified": comparison = a.modified - b.modified; break;
        case "type": comparison = entryType(a).localeCompare(entryType(b), "zh-CN"); break;
        case "size": comparison = a.size - b.size; break;
        default: comparison = a.name.localeCompare(b.name, "zh-CN", { numeric: true, sensitivity: "base" });
      }
      return sort.descending ? -comparison : comparison;
    });
    return rows;
  }, [props.entries, query, sort]);
  const visiblePaths = useMemo(() => visibleEntries.map(({ entry }) => entry.path), [visibleEntries]);

  function sortBy(key: SortKey) {
    setSort((current) => current.key === key
      ? { key, descending: !current.descending }
      : { key, descending: false });
  }

  function sortButton(label: string, key: SortKey) {
    const active = sort.key === key;
    return (
      <Button
        type="button"
        size="small"
        appearance="subtle"
        className={styles.columnButton}
        onClick={() => sortBy(key)}
        aria-label={"按" + label + (active && sort.descending ? "降序" : "升序") + "排列"}
        aria-sort={active ? (sort.descending ? "descending" : "ascending") : "none"}
      >
        <span>{label}</span>
        {active ? (sort.descending ? <ChevronDown16Regular /> : <ChevronUp16Regular />) : null}
      </Button>
    );
  }

  function startMarquee(event: ReactPointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return;
    const target = event.target as HTMLElement;
    if (target.closest("[data-entry], button, input, a")) return;
    if (event.pointerType === "touch") return;
    const grid = gridRef.current;
    if (!grid) return;
    const rect = grid.getBoundingClientRect();
    if (event.clientX > rect.right - 12 || event.clientY > rect.bottom - 12) return;
    const additive = event.ctrlKey || event.metaKey;
    marqueeRef.current = { startX: event.clientX, startY: event.clientY, base: additive ? [...props.selection] : [] };
    if (!additive) props.onSelectPaths([], false);
    setMarquee({ left: event.clientX, top: event.clientY, width: 0, height: 0 });
    (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
  }

  function moveMarquee(event: ReactPointerEvent<HTMLDivElement>) {
    const state = marqueeRef.current;
    if (!state) return;
    const left = Math.min(state.startX, event.clientX);
    const top = Math.min(state.startY, event.clientY);
    const width = Math.abs(event.clientX - state.startX);
    const height = Math.abs(event.clientY - state.startY);
    setMarquee({ left, top, width, height });
    const grid = gridRef.current;
    if (!grid) return;
    const hits: string[] = [];
    grid.querySelectorAll<HTMLElement>("[data-entry]").forEach((row) => {
      const path = row.dataset.path;
      if (!path) return;
      const box = row.getBoundingClientRect();
      if (box.right < left || box.left > left + width || box.bottom < top || box.top > top + height) return;
      if (!hits.includes(path)) hits.push(path);
    });
    props.onSelectPaths([...new Set([...state.base, ...hits])], true);
  }

  function endMarquee() {
    marqueeRef.current = null;
    setMarquee(null);
  }

  const selected = new Set(props.selection);

  return (
    <section className={styles.pane + " file-pane"} aria-label={props.label + "文件面板"}>
      <div className={styles.head}>
        <span className={styles.sideIcon}>{props.side === "local" ? <Desktop24Regular /> : <PlugConnected24Regular />}</span>
        <Text className={styles.label}>{props.label}</Text>
        <div className={styles.headerExtra}>{props.headerExtra}</div>
        <span className={styles.grow} />
      </div>
      <div className={styles.addressRow}>
        <div className={styles.navButtons}>
          <Tooltip content="后退" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowLeft24Regular />} disabled={!props.canBack} onClick={props.onBack} aria-label="后退" /></Tooltip>
          <Tooltip content="前进" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowRight24Regular />} disabled={!props.canForward} onClick={props.onForward} aria-label="前进" /></Tooltip>
          <Tooltip content="上一级" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowUp24Regular />} onClick={props.onUp} aria-label="上一级" /></Tooltip>
        </div>
        <div className={styles.address}>
          <div className={styles.crumbScroll + " file-path-scroll"}>
            <Breadcrumb aria-label={props.label + "路径"}>
              <BreadcrumbItem><BreadcrumbButton onClick={() => props.onCrumb("")}>{props.side === "local" ? "此电脑" : "共享根"}</BreadcrumbButton></BreadcrumbItem>
              {props.crumbs.map((crumb) => (
                <BreadcrumbItem key={crumb.path}>
                  <BreadcrumbDivider />
                  <BreadcrumbButton current={crumb.path === props.listing?.path} onClick={() => props.onCrumb(crumb.path)}>{crumb.label}</BreadcrumbButton>
                </BreadcrumbItem>
              ))}
            </Breadcrumb>
          </div>
        </div>
        <Tooltip content="刷新" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowClockwise24Regular />} onClick={props.onRefresh} aria-label="刷新" /></Tooltip>
        <Input
          className={styles.search}
          value={query}
          contentBefore={<Search24Regular />}
          placeholder={"搜索" + props.label + "文件"}
          aria-label={"搜索" + props.label + "文件"}
          onChange={(_, data) => setQuery(data.value)}
        />
      </div>
      <div className={styles.toolbar + " file-pane-toolbar-scroll"}>
        <Button className={styles.toolbarButton} size="small" appearance="subtle" icon={<FolderAdd24Regular />} disabled={!props.canWrite} onClick={props.onNewFolder}>新建文件夹</Button>
        <Button className={styles.toolbarButton} size="small" appearance="subtle" icon={<ClipboardPaste24Regular />} disabled={!props.canPaste || !props.canWrite} onClick={props.onPaste}>粘贴</Button>
        <span className={styles.toolbarDivider} />
        {props.onUpload ? (
          <Tooltip content={"上传选中 " + (props.transferCount || "") + " 项"} relationship="label">
            <Button className={styles.toolbarButton} size="small" appearance="subtle" icon={<ArrowUpload24Regular />} disabled={!props.canWrite || props.transferCount === 0} onClick={props.onUpload}>上传到对端</Button>
          </Tooltip>
        ) : null}
        {props.onDownload ? (
          <Tooltip content={"下载选中 " + (props.transferCount || "") + " 项"} relationship="label">
            <Button className={styles.toolbarButton} size="small" appearance="subtle" icon={<ArrowDownload24Regular />} disabled={props.transferCount === 0} onClick={props.onDownload}>下载到本机</Button>
          </Tooltip>
        ) : null}
        <span className={styles.grow} />
        <Text className={styles.toolbarMeta}>{props.selection.length ? "已选 " + props.selection.length + " 项" : props.entries.length + " 项"}</Text>
        <Tooltip content={view === "details" ? "图标视图" : "详细信息视图"} relationship="label">
          <Button className={styles.toolbarButton} size="small" appearance="subtle" icon={view === "details" ? <Grid24Regular /> : <List24Regular />} onClick={() => setView((current) => current === "details" ? "icons" : "details")} aria-label={view === "details" ? "切换到图标视图" : "切换到详细信息视图"} aria-pressed={view === "icons"} />
        </Tooltip>
      </div>
      <div
        ref={gridRef}
        className={styles.grid + " stable-scroll"}
        onPointerDown={startMarquee}
        onPointerMove={moveMarquee}
        onPointerUp={endMarquee}
        onPointerCancel={endMarquee}
        onContextMenu={(event) => { if ((event.target as HTMLElement).closest("[data-entry]")) return; event.preventDefault(); props.onContextMenu(null, event); }}
        onDragOver={(event) => { event.preventDefault(); }}
        onDrop={(event) => { event.preventDefault(); props.onDrop(null, event); }}
      >
        {props.loading ? (
          <div className={styles.empty}><Spinner size="small" label="正在读取目录" /></div>
        ) : props.entries.length === 0 ? (
          <div className={styles.empty}>
            <EmptyState
              compact
              icon={<FolderOpen24Regular />}
              title={props.listing ? "此目录为空" : "选择目录开始浏览"}
              text={props.listing ? props.emptyHint : undefined}
            />
          </div>
        ) : visibleEntries.length === 0 ? (
          <div className={styles.empty}>
            <EmptyState compact icon={<Search24Regular />} title="没有匹配的文件" text="尝试修改搜索内容" />
          </div>
        ) : (
          <>
            {view === "details" ? <div className={styles.columns + " file-pane-columns"}>
              <div>{sortButton("名称", "name")}</div>
              <div className="file-column-modified">{sortButton("修改日期", "modified")}</div>
              <div className="file-column-type">{sortButton("类型", "type")}</div>
              <div>{sortButton("大小", "size")}</div>
            </div> : null}
            <div className={view === "details" ? styles.list : styles.tiles} role="listbox" aria-multiselectable="true" aria-label={props.label + "文件列表"}>
            {visibleEntries.map(({ entry }, index) => (
              <div
                key={entry.path}
                data-entry
                data-path={entry.path}
                role="option"
                aria-selected={selected.has(entry.path)}
                tabIndex={selected.has(entry.path) || (index === 0 && props.selection.length === 0) ? 0 : -1}
                draggable
                className={mergeClasses(view === "details" ? styles.row : styles.tile, view === "details" && "file-pane-columns", view === "details" && selected.has(entry.path) && styles.rowSelected, view === "icons" && selected.has(entry.path) && styles.tileSelected, view === "details" && props.dropTarget === entry.path && styles.rowDrop, view === "icons" && props.dropTarget === entry.path && styles.tileDrop)}
                onClick={(event) => { event.stopPropagation(); props.onSelect(entry, event, visiblePaths); }}
                onDoubleClick={(event) => { event.stopPropagation(); props.onOpen(entry); }}
                onKeyDown={(event) => {
                  if (event.key === "Enter") { event.preventDefault(); props.onOpen(entry); return; }
                  if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
                  event.preventDefault();
                  const next = Math.max(0, Math.min(visibleEntries.length - 1, index + (event.key === "ArrowDown" ? 1 : -1)));
                  gridRef.current?.querySelectorAll<HTMLElement>("[data-entry]")[next]?.focus();
                }}
                onContextMenu={(event) => { event.preventDefault(); event.stopPropagation(); if (!selected.has(entry.path)) props.onSelect(entry, event, visiblePaths); props.onContextMenu(entry, event); }}
                onDragStart={(event) => props.onDragStart(entry, event)}
                onDragOver={(event) => { if (entry.dir) { event.preventDefault(); event.stopPropagation(); props.onFolderHover?.(entry.path); } }}
                onDrop={(event) => { if (entry.dir) { event.preventDefault(); event.stopPropagation(); props.onDrop(entry, event); } }}
                title={entry.path}
              >
                <span className={view === "details" ? styles.nameCell : styles.tileNameCell}>
                  <span className={view === "details" ? styles.fileIcon : styles.tileIcon}><EntryIcon entry={entry} size={view === "details" ? 20 : 36} /></span>
                  <span className={view === "details" ? styles.name : styles.tileName}>{entry.name}</span>
                </span>
                {view === "details" ? <>
                  <span className={styles.modified + " file-column-modified"} title={formatShortDateTime(entry.modified)}>{formatShortDateTime(entry.modified)}</span>
                  <span className={styles.type + " file-column-type"} title={entryType(entry)}>{entryType(entry)}</span>
                  <span className={styles.size}>{entry.dir ? "" : formatBytes(entry.size)}</span>
                </> : <Text size={200} className={styles.size}>{entry.dir ? "文件夹" : formatBytes(entry.size)}</Text>}
              </div>
            ))}
            </div>
          </>
        )}
        {marquee ? <div className={styles.marquee} style={marquee} /> : null}
      </div>
      <div className={styles.status}>
        <span>{props.selection.length ? "已选 " + props.selection.length + " 项" : props.entries.length + " 个项目"}</span>
        {props.listing?.read_only ? <Text size={200}>只读</Text> : null}
        <span className={styles.grow} />
        {props.listing?.truncated ? <Text size={200}>显示前 2000 项</Text> : null}
      </div>
    </section>
  );
}
