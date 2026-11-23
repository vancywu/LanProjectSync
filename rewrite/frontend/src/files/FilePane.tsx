import { useMemo, useRef, useState } from "react";
import type { DragEvent, MouseEvent as ReactMouseEvent, PointerEvent as ReactPointerEvent } from "react";
import {
  Breadcrumb, BreadcrumbButton, BreadcrumbDivider, BreadcrumbItem, Button, MessageBar, Spinner,
  Text, Tooltip, makeStyles, mergeClasses, tokens,
} from "@/ui/fluent";
import {
  ArrowClockwise24Regular, ArrowLeft24Regular, ArrowRight24Regular, ArrowUp24Regular,
  ChevronDown16Regular, ChevronUp16Regular, Desktop24Regular, FolderAdd24Regular,
  FolderOpen24Regular, PlugConnected24Regular, Search24Regular,
} from "@fluentui/react-icons";
import type { FileEntry, FileListing } from "@/api";
import { formatBytes, formatShortDateTime } from "@/lib/format";
import EmptyState from "@/ui/EmptyState";
import { EntryIcon } from "./EntryIcon";

const useStyles = makeStyles({
  pane: {
    display: "flex", flex: 1, flexDirection: "column", minWidth: 0, minHeight: 0, height: "100%",
    overflow: "hidden", border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: tokens.borderRadiusLarge, backgroundColor: tokens.colorNeutralBackground1,
  },
  head: {
    display: "flex", alignItems: "center", gap: "9px", padding: "7px 12px",
    minHeight: "48px", flexShrink: 0, borderBottom: "1px solid " + tokens.colorNeutralStroke3,
  },
  sideIcon: {
    width: "28px", height: "28px", display: "grid", placeItems: "center", flexShrink: 0,
    borderRadius: tokens.borderRadiusMedium, color: tokens.colorBrandForeground1,
    backgroundColor: tokens.colorBrandBackground2,
  },
  title: { minWidth: 0, flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", fontWeight: tokens.fontWeightSemibold },
  addressRow: {
    display: "flex", alignItems: "center", gap: "4px", padding: "5px 8px",
    minHeight: "42px", flexShrink: 0, borderBottom: "1px solid " + tokens.colorNeutralStroke3,
  },
  nav: { display: "flex", alignItems: "center", gap: "1px", flexShrink: 0 },
  address: {
    display: "flex", alignItems: "center", flex: 1, minWidth: 0, minHeight: "32px",
    padding: "0 7px", overflow: "hidden", border: "1px solid " + tokens.colorNeutralStroke2,
    borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground1,
  },
  crumbs: { overflowX: "auto", whiteSpace: "nowrap", minWidth: 0, flex: 1 },
  content: { position: "relative", flex: 1, minHeight: 0, overflow: "auto", outlineStyle: "none" },
  columns: {
    display: "grid", gridTemplateColumns: "minmax(0, 1fr) 142px 88px", alignItems: "center",
    minHeight: "34px", padding: "0 12px", borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2, color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200, position: "sticky", top: 0, zIndex: 1,
  },
  columnButton: {
    display: "flex", alignItems: "center", gap: "4px", width: "100%", minHeight: "30px", minWidth: 0,
    padding: "0 4px", border: 0, borderRadius: 0, backgroundColor: "transparent", color: "inherit",
    fontFamily: "inherit", fontSize: "inherit", textAlign: "start", cursor: "default",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover },
  },
  sizeHead: { justifyContent: "flex-end" },
  list: { display: "grid", minWidth: 0 },
  row: {
    display: "grid", gridTemplateColumns: "minmax(0, 1fr) 142px 88px", alignItems: "center",
    minHeight: "38px", padding: "0 12px", borderBottom: "1px solid " + tokens.colorNeutralStroke3,
    color: tokens.colorNeutralForeground1, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300,
    cursor: "default", userSelect: "none", contentVisibility: "auto", containIntrinsicSize: "38px",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover },
    ":focus-visible": { outline: "2px solid " + tokens.colorStrokeFocus2, outlineOffset: "-2px" },
  },
  rowSelected: { backgroundColor: tokens.colorBrandBackground2, ":hover": { backgroundColor: tokens.colorBrandBackground2Hover } },
  rowDrop: { outline: "1px dashed " + tokens.colorBrandStroke2, outlineOffset: "-2px", backgroundColor: tokens.colorBrandBackground2 },
  nameCell: { display: "flex", alignItems: "center", gap: "9px", minWidth: 0, paddingInlineEnd: "10px" },
  fileIcon: { display: "grid", placeItems: "center", width: "22px", height: "22px", flexShrink: 0 },
  name: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  modified: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase200 },
  size: { minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", textAlign: "end", color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase200, fontVariantNumeric: "tabular-nums" },
  empty: { display: "grid", placeItems: "center", minHeight: "220px", padding: "16px" },
  error: { margin: "10px 12px 0" },
  marquee: { position: "fixed", border: "1px solid " + tokens.colorBrandStroke2, backgroundColor: tokens.colorBrandBackground2, opacity: 0.5, pointerEvents: "none", zIndex: 50 },
  status: {
    display: "flex", alignItems: "center", gap: "10px", padding: "0 12px", minHeight: "30px", flexShrink: 0,
    borderTop: "1px solid " + tokens.colorNeutralStroke3, color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase200,
  },
  grow: { flex: 1 },
});

export interface Crumb { label: string; path: string }
type SortKey = "name" | "modified" | "size";

interface Props {
  side: "local" | "remote";
  label: string;
  listing: FileListing | null;
  entries: FileEntry[];
  selection: string[];
  loading: boolean;
  error: string;
  search: string;
  crumbs: Crumb[];
  canWrite: boolean;
  canBack: boolean;
  canForward: boolean;
  onCrumb: (path: string) => void;
  onBack: () => void;
  onForward: () => void;
  onUp: () => void;
  onRefresh: () => void;
  onNewFolder: () => void;
  onSelect: (entry: FileEntry, event: ReactMouseEvent, visiblePaths: string[]) => void;
  onSelectPaths: (paths: string[], additive: boolean) => void;
  onOpen: (entry: FileEntry) => void;
  onContextMenu: (entry: FileEntry | null, event: ReactMouseEvent) => void;
  onDragStart: (entry: FileEntry, event: DragEvent) => void;
  onDrop: (entry: FileEntry | null, event: DragEvent) => void;
  onFolderHover: (path: string) => void;
  dropTarget: string;
  emptyHint: string;
}

export default function FilePane(props: Props) {
  const styles = useStyles();
  const gridRef = useRef<HTMLDivElement>(null);
  const [marquee, setMarquee] = useState<{ left: number; top: number; width: number; height: number } | null>(null);
  const marqueeRef = useRef<{ startX: number; startY: number; base: string[] } | null>(null);
  const [sort, setSort] = useState<{ key: SortKey; descending: boolean }>({ key: "name", descending: false });

  const visibleEntries = useMemo(() => {
    const needle = props.search.trim().toLocaleLowerCase();
    const rows = props.entries.filter((entry) => !needle || entry.name.toLocaleLowerCase().includes(needle));
    rows.sort((left, right) => {
      if (left.dir !== right.dir) return left.dir ? -1 : 1;
      const comparison = sort.key === "modified" ? left.modified - right.modified
        : sort.key === "size" ? left.size - right.size
          : left.name.localeCompare(right.name, "zh-CN", { numeric: true, sensitivity: "base" });
      return sort.descending ? -comparison : comparison;
    });
    return rows;
  }, [props.entries, props.search, sort]);
  const visiblePaths = useMemo(() => visibleEntries.map((entry) => entry.path), [visibleEntries]);
  const selected = new Set(props.selection);

  function sortBy(key: SortKey) {
    setSort((current) => current.key === key ? { key, descending: !current.descending } : { key, descending: false });
  }

  function sortButton(label: string, key: SortKey) {
    const active = sort.key === key;
    return (
      <Button type="button" size="small" appearance="subtle" className={mergeClasses(styles.columnButton, key === "size" && styles.sizeHead)}
        onClick={() => sortBy(key)} aria-label={"按" + label + (active && sort.descending ? "降序" : "升序") + "排列"}
        aria-sort={active ? (sort.descending ? "descending" : "ascending") : "none"}>
        <span>{label}</span>{active ? (sort.descending ? <ChevronDown16Regular /> : <ChevronUp16Regular />) : null}
      </Button>
    );
  }

  function startMarquee(event: ReactPointerEvent<HTMLDivElement>) {
    if (event.button !== 0 || event.pointerType === "touch") return;
    const target = event.target as HTMLElement;
    if (target.closest("[data-entry], button, input, a")) return;
    const grid = gridRef.current;
    if (!grid) return;
    const additive = event.ctrlKey || event.metaKey;
    marqueeRef.current = { startX: event.clientX, startY: event.clientY, base: additive ? [...props.selection] : [] };
    if (!additive) props.onSelectPaths([], false);
    setMarquee({ left: event.clientX, top: event.clientY, width: 0, height: 0 });
    event.currentTarget.setPointerCapture(event.pointerId);
  }

  function moveMarquee(event: ReactPointerEvent<HTMLDivElement>) {
    const state = marqueeRef.current;
    if (!state) return;
    const left = Math.min(state.startX, event.clientX);
    const top = Math.min(state.startY, event.clientY);
    const width = Math.abs(event.clientX - state.startX);
    const height = Math.abs(event.clientY - state.startY);
    setMarquee({ left, top, width, height });
    const hits: string[] = [];
    gridRef.current?.querySelectorAll<HTMLElement>("[data-entry]").forEach((row) => {
      const path = row.dataset.path;
      const box = row.getBoundingClientRect();
      if (path && box.right >= left && box.left <= left + width && box.bottom >= top && box.top <= top + height) hits.push(path);
    });
    props.onSelectPaths([...new Set([...state.base, ...hits])], false);
  }

  function endMarquee() {
    marqueeRef.current = null;
    setMarquee(null);
  }

  return (
    <section className={styles.pane + " file-pane"} aria-label={props.label + "文件面板"}>
      <div className={styles.head}>
        <span className={styles.sideIcon}>{props.side === "local" ? <Desktop24Regular /> : <PlugConnected24Regular />}</span>
        <Text className={styles.title}>{props.label}</Text>
        {props.loading && props.listing ? <Spinner size="tiny" label="正在刷新" /> : null}
        <Tooltip content="新建文件夹" relationship="label">
          <Button size="small" appearance="subtle" icon={<FolderAdd24Regular />} disabled={!props.canWrite || !props.listing}
            onClick={props.onNewFolder} aria-label="新建文件夹" />
        </Tooltip>
      </div>
      <div className={styles.addressRow}>
        <div className={styles.nav}>
          <Tooltip content="后退" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowLeft24Regular />} disabled={!props.canBack} onClick={props.onBack} aria-label="后退" /></Tooltip>
          <Tooltip content="前进" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowRight24Regular />} disabled={!props.canForward} onClick={props.onForward} aria-label="前进" /></Tooltip>
          <Tooltip content="上一级" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowUp24Regular />} disabled={!props.listing?.parent} onClick={props.onUp} aria-label="上一级" /></Tooltip>
        </div>
        <div className={styles.address}>
          <div className={styles.crumbs + " file-path-scroll"}>
            <Breadcrumb aria-label={props.label + "路径"}>
              <BreadcrumbItem><BreadcrumbButton onClick={() => props.onCrumb("")}>{props.side === "local" ? "此电脑" : "共享根"}</BreadcrumbButton></BreadcrumbItem>
              {props.crumbs.map((crumb) => (
                <BreadcrumbItem key={crumb.path}>
                  <BreadcrumbDivider /><BreadcrumbButton current={crumb.path === props.listing?.path} onClick={() => props.onCrumb(crumb.path)}>{crumb.label}</BreadcrumbButton>
                </BreadcrumbItem>
              ))}
            </Breadcrumb>
          </div>
        </div>
        <Tooltip content="刷新" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowClockwise24Regular />} onClick={props.onRefresh} aria-label="刷新" /></Tooltip>
      </div>
      <div ref={gridRef} className={styles.content + " stable-scroll"}
        onPointerDown={startMarquee} onPointerMove={moveMarquee} onPointerUp={endMarquee} onPointerCancel={endMarquee}
        onContextMenu={(event) => { if ((event.target as HTMLElement).closest("[data-entry]")) return; event.preventDefault(); props.onContextMenu(null, event); }}
        onDragOver={(event) => event.preventDefault()} onDrop={(event) => { event.preventDefault(); props.onDrop(null, event); }}>
        {props.error ? <MessageBar className={styles.error} intent="error">{props.error}</MessageBar> : null}
        {props.loading && !props.listing ? (
          <div className={styles.empty}><Spinner size="small" label="正在读取目录" /></div>
        ) : !props.listing ? (
          <div className={styles.empty}>
            {props.error ? <Button appearance="secondary" onClick={props.onRefresh}>重试</Button>
              : <EmptyState compact icon={<FolderOpen24Regular />} title="选择目录开始浏览" text={props.emptyHint} />}
          </div>
        ) : visibleEntries.length === 0 ? (
          <div className={styles.empty}>
            <EmptyState compact icon={props.search ? <Search24Regular /> : <FolderOpen24Regular />}
              title={props.search ? "没有匹配的文件" : "此目录为空"}
              text={props.search ? "尝试修改顶部的搜索内容" : props.emptyHint} />
          </div>
        ) : (
          <>
            <div className={styles.columns + " file-pane-columns"}>
              <div>{sortButton("名称", "name")}</div><div className="file-column-modified">{sortButton("修改时间", "modified")}</div><div className="file-column-size">{sortButton("大小", "size")}</div>
            </div>
            <div className={styles.list} role="listbox" aria-multiselectable="true" aria-label={props.label + "文件列表"}>
              {visibleEntries.map((entry, index) => (
                <div key={entry.path} data-entry data-path={entry.path} role="option" aria-selected={selected.has(entry.path)}
                  tabIndex={selected.has(entry.path) || (index === 0 && props.selection.length === 0) ? 0 : -1} draggable
                  className={mergeClasses(styles.row, selected.has(entry.path) && styles.rowSelected, props.dropTarget === entry.path && styles.rowDrop, "file-pane-columns")}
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
                  onDragOver={(event) => { if (entry.dir) { event.preventDefault(); event.stopPropagation(); props.onFolderHover(entry.path); } }}
                  onDrop={(event) => { if (entry.dir) { event.preventDefault(); event.stopPropagation(); props.onDrop(entry, event); } }}
                  title={entry.path}>
                  <span className={styles.nameCell}><span className={styles.fileIcon}><EntryIcon entry={entry} size={20} /></span><span className={styles.name}>{entry.name}</span></span>
                  <span className={styles.modified + " file-column-modified"} title={formatShortDateTime(entry.modified)}>{formatShortDateTime(entry.modified)}</span>
                  <span className={styles.size + " file-column-size"}>{entry.dir ? "" : formatBytes(entry.size)}</span>
                </div>
              ))}
            </div>
          </>
        )}
        {marquee ? <div className={styles.marquee} style={marquee} /> : null}
      </div>
      <div className={styles.status}>
        <span>{props.selection.length ? "已选 " + props.selection.length + " 项" : props.search ? visibleEntries.length + " / " + (props.listing?.entries.length || 0) + " 项" : (props.listing?.entries.length || 0) + " 项"}</span>
        {props.listing && (props.listing.read_only || !props.canWrite) ? <Text size={200}>只读</Text> : null}
        <span className={styles.grow} />
        {props.listing?.truncated ? <Text size={200}>目录过大，仅显示前 2000 项</Text> : null}
      </div>
    </section>
  );
}
