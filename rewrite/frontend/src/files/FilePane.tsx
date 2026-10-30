import { useEffect, useRef, useState } from "react";
import type { DragEvent, MouseEvent as ReactMouseEvent, PointerEvent as ReactPointerEvent, ReactNode } from "react";
import {
  Breadcrumb, BreadcrumbButton, BreadcrumbDivider, BreadcrumbItem, Button, Input, Spinner,
  Text, Tooltip, makeStyles, mergeClasses, tokens,
} from "@fluentui/react-components";
import {
  ArrowClockwise24Regular, ArrowDownload24Regular, ArrowLeft24Regular, ArrowRight24Regular,
  ArrowUp24Regular, ArrowUpload24Regular, ClipboardPaste24Regular, FolderAdd24Regular, Search24Regular,
} from "@fluentui/react-icons";
import type { FileEntry, FileListing } from "@/api";
import { formatBytes, formatShortDateTime } from "@/lib/format";
import { EntryIcon } from "./EntryIcon";

const useStyles = makeStyles({
  pane: { display: "flex", flexDirection: "column", minWidth: 0, minHeight: 0, height: "100%", backgroundColor: tokens.colorNeutralBackground1 },
  head: { display: "flex", alignItems: "center", gap: "10px", padding: "10px 12px 8px", flexWrap: "wrap" },
  label: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, marginInlineEnd: "4px" },
  grow: { flex: 1 },
  toolbar: { display: "flex", alignItems: "center", gap: "3px", padding: "2px 10px 6px", flexWrap: "wrap", minHeight: "32px" },
  search: { width: "190px", minWidth: "120px" },
  crumbs: { display: "flex", alignItems: "center", gap: "2px", padding: "0 12px 10px", overflow: "hidden", flexWrap: "nowrap" },
  crumbScroll: { overflowX: "auto", whiteSpace: "nowrap", minWidth: 0, flex: 1 },
  grid: { position: "relative", flex: 1, minHeight: 0, overflow: "auto", padding: "10px", outlineStyle: "none" },
  tiles: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(118px, 1fr))", gap: "10px", alignContent: "start" },
  tile: {
    position: "relative", display: "flex", flexDirection: "column", alignItems: "flex-start", gap: "4px",
    minHeight: "100px", padding: "12px", borderRadius: tokens.borderRadiusMedium, border: "1px solid transparent",
    cursor: "default", userSelect: "none", contentVisibility: "auto", containIntrinsicSize: "92px",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, border: "1px solid " + tokens.colorNeutralStroke3 },
    ":focus-visible": { outline: "2px solid " + tokens.colorStrokeFocus2, outlineOffset: "-2px" },
  },
  tileSelected: { backgroundColor: tokens.colorBrandBackground2, border: "1px solid " + tokens.colorBrandStroke2, ":hover": { backgroundColor: tokens.colorBrandBackground2Hover, border: "1px solid " + tokens.colorBrandStroke2 } },
  tileDrop: { border: "1px dashed " + tokens.colorBrandStroke2, backgroundColor: tokens.colorBrandBackground2 },
  tileIcon: { color: tokens.colorNeutralForeground3, display: "grid", placeItems: "center", width: "36px", height: "36px", borderRadius: tokens.borderRadiusMedium, backgroundColor: tokens.colorNeutralBackground2 },
  tileIconSelected: { color: tokens.colorBrandForeground2, backgroundColor: tokens.colorBrandBackground2 },
  tileName: { fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, width: "100%", overflow: "hidden", display: "-webkit-box", WebkitLineClamp: 2, WebkitBoxOrient: "vertical", overflowWrap: "anywhere" },
  tileMeta: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", width: "100%" },
  empty: { display: "grid", placeItems: "center", gap: "4px", minHeight: "180px", color: tokens.colorNeutralForeground3, textAlign: "center", padding: "24px" },
  marquee: { position: "fixed", border: "1px solid " + tokens.colorBrandStroke2, backgroundColor: tokens.colorBrandBackground2, opacity: 0.5, pointerEvents: "none", zIndex: 50 },
  status: { display: "flex", alignItems: "center", gap: "10px", padding: "6px 12px", borderTop: "1px solid " + tokens.colorNeutralStroke3, color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, minHeight: "26px" },
});

export interface Crumb { label: string; path: string }

interface Props {
  side: "local" | "remote";
  label: string;
  listing: FileListing | null;
  entries: FileEntry[];
  selection: string[];
  loading: boolean;
  search: string;
  onSearch: (value: string) => void;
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
  onSelect: (index: number, event: ReactMouseEvent) => void;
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

  useEffect(() => {
    const element = gridRef.current;
    if (element) element.scrollTop = 0;
  }, [props.listing?.path, props.search]);

  function startMarquee(event: ReactPointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return;
    const target = event.target as HTMLElement;
    if (target.closest("[data-tile], button, input, a")) return;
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
    grid.querySelectorAll<HTMLElement>("[data-tile]").forEach((tile) => {
      const path = tile.dataset.path;
      if (!path) return;
      const box = tile.getBoundingClientRect();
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
    <section className={styles.pane} aria-label={props.label + "文件面板"}>
      <div className={styles.head}>
        <Text className={styles.label}>{props.label}</Text>
        {props.headerExtra}
        <span className={styles.grow} />
        <Input size="small" className={styles.search} contentBefore={<Search24Regular />} placeholder="筛选当前目录"
          value={props.search} onChange={(_, data) => props.onSearch(data.value)} aria-label={props.label + "搜索"} />
      </div>
      <div className={styles.toolbar}>
        <Tooltip content="后退" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowLeft24Regular />} disabled={!props.canBack} onClick={props.onBack} aria-label="后退" /></Tooltip>
        <Tooltip content="前进" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowRight24Regular />} disabled={!props.canForward} onClick={props.onForward} aria-label="前进" /></Tooltip>
        <Tooltip content="上一级" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowUp24Regular />} onClick={props.onUp} aria-label="上一级" /></Tooltip>
        <Tooltip content="刷新" relationship="label"><Button size="small" appearance="subtle" icon={<ArrowClockwise24Regular />} onClick={props.onRefresh} aria-label="刷新" /></Tooltip>
        <span className={styles.grow} />
        {props.onUpload ? (
          <Tooltip content={"上传选中 " + (props.transferCount || "") + " 项"} relationship="label">
            <Button size="small" appearance="subtle" icon={<ArrowUpload24Regular />} disabled={!props.canWrite} onClick={props.onUpload}>上传</Button>
          </Tooltip>
        ) : null}
        {props.onDownload ? (
          <Tooltip content={"下载选中 " + (props.transferCount || "") + " 项"} relationship="label">
            <Button size="small" appearance="subtle" icon={<ArrowDownload24Regular />} onClick={props.onDownload}>下载</Button>
          </Tooltip>
        ) : null}
        <Tooltip content="新建文件夹" relationship="label"><Button size="small" appearance="subtle" icon={<FolderAdd24Regular />} disabled={!props.canWrite} onClick={props.onNewFolder} aria-label="新建文件夹" /></Tooltip>
        <Tooltip content="粘贴" relationship="label"><Button size="small" appearance="subtle" icon={<ClipboardPaste24Regular />} disabled={!props.canPaste || !props.canWrite} onClick={props.onPaste} aria-label="粘贴" /></Tooltip>
      </div>
      <div className={styles.crumbs}>
        <div className={styles.crumbScroll}>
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
      <div
        ref={gridRef}
        className={styles.grid}
        role="listbox"
        aria-multiselectable="true"
        aria-label={props.label + "文件列表"}
        onPointerDown={startMarquee}
        onPointerMove={moveMarquee}
        onPointerUp={endMarquee}
        onPointerCancel={endMarquee}
        onContextMenu={(event) => { if ((event.target as HTMLElement).closest("[data-tile]")) return; event.preventDefault(); props.onContextMenu(null, event); }}
        onDragOver={(event) => { event.preventDefault(); }}
        onDrop={(event) => { event.preventDefault(); props.onDrop(null, event); }}
      >
        {props.loading ? (
          <div className={styles.empty}><Spinner size="small" label="正在读取目录" /></div>
        ) : props.entries.length === 0 ? (
          <div className={styles.empty}>
            <Text weight="semibold">{props.listing ? "此目录为空" : "选择目录开始浏览"}</Text>
            <Text size={200}>{props.emptyHint}</Text>
          </div>
        ) : (
          <div className={styles.tiles}>
            {props.entries.map((entry, index) => (
              <div
                key={entry.path}
                data-tile
                data-path={entry.path}
                role="option"
                aria-selected={selected.has(entry.path)}
                tabIndex={index === 0 ? 0 : -1}
                className={mergeClasses(styles.tile, selected.has(entry.path) && styles.tileSelected, props.dropTarget === entry.path && styles.tileDrop)}
                onClick={(event) => { event.stopPropagation(); props.onSelect(index, event); }}
                onDoubleClick={(event) => { event.stopPropagation(); props.onOpen(entry); }}
                onContextMenu={(event) => { event.preventDefault(); event.stopPropagation(); props.onSelect(index, event); props.onContextMenu(entry, event); }}
                onDragStart={(event) => props.onDragStart(entry, event)}
                onDragOver={(event) => { if (entry.dir) { event.preventDefault(); event.stopPropagation(); props.onFolderHover?.(entry.path); } }}
                onDrop={(event) => { if (entry.dir) { event.preventDefault(); event.stopPropagation(); props.onDrop(entry, event); } }}
                title={entry.path}
              >
                <span className={selected.has(entry.path) ? styles.tileIcon + " " + styles.tileIconSelected : styles.tileIcon}><EntryIcon entry={entry} size={24} /></span>
                <span className={styles.tileName}>{entry.name}</span>
                <span className={styles.tileMeta}>{entry.dir ? "文件夹" : formatBytes(entry.size)}{entry.modified ? " · " + formatShortDateTime(entry.modified) : ""}</span>
              </div>
            ))}
          </div>
        )}
        {marquee ? <div className={styles.marquee} style={marquee} /> : null}
      </div>
      <div className={styles.status}>
        <span>{props.selection.length ? "已选 " + props.selection.length + " 项" : props.entries.length + " 项"}</span>
        {props.listing?.read_only ? <Text size={200}>只读</Text> : null}
        <span className={styles.grow} />
        {props.listing?.truncated ? <Text size={200}>仅显示前 2000 项</Text> : null}
      </div>
    </section>
  );
}