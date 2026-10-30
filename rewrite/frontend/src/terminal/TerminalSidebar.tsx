import { useMemo, useState } from "react";
import { Badge, Button, Input, Text, Tooltip, makeStyles, tokens } from "@fluentui/react-components";
import {
  Add24Regular, Desktop24Regular, Dismiss24Regular, Search24Regular, WindowConsole20Regular,
} from "@fluentui/react-icons";
import type { TermTab } from "./store";

const useStyles = makeStyles({
  root: {
    width: "248px", flexShrink: 0, minHeight: 0, display: "flex", flexDirection: "column",
    borderRight: "1px solid " + tokens.colorNeutralStroke2, backgroundColor: tokens.colorNeutralBackground2,
  },
  head: { display: "flex", alignItems: "center", gap: "6px", padding: "12px 10px 10px 14px" },
  heading: { flex: 1, fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, lineHeight: tokens.lineHeightBase400 },
  body: { flex: 1, minHeight: 0, overflow: "auto", padding: "4px 10px 14px", display: "grid", gap: "3px", alignContent: "start" },
  search: { padding: "0 8px 8px" },
  section: { display: "flex", alignItems: "center", justifyContent: "space-between", padding: "8px 6px 4px", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, fontWeight: tokens.fontWeightSemibold },
  row: { display: "grid", gridTemplateColumns: "minmax(0, 1fr) 24px", alignItems: "center", borderRadius: tokens.borderRadiusMedium, border: "1px solid transparent" },
  rowActive: { backgroundColor: tokens.colorBrandBackground2, border: "1px solid " + tokens.colorBrandStroke2 },
  main: {
    minWidth: 0, display: "grid", gridTemplateColumns: "10px minmax(0, 1fr)", alignItems: "center", gap: "8px",
    padding: "9px 2px 9px 8px", background: "transparent", border: 0, textAlign: "left", cursor: "pointer",
    color: tokens.colorNeutralForeground2, borderRadius: tokens.borderRadiusMedium,
  },
  mainActive: { color: tokens.colorBrandForeground1 },
  dot: { width: "7px", height: "7px", borderRadius: "50%", backgroundColor: tokens.colorNeutralForeground4 },
  copy: { display: "grid", gap: "1px", minWidth: 0 },
  title: { fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300, fontWeight: tokens.fontWeightSemibold, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  meta: { fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, color: tokens.colorNeutralForeground3, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
  empty: { display: "grid", gap: "6px", justifyItems: "center", textAlign: "center", padding: "28px 12px", color: tokens.colorNeutralForeground3 },
  foot: { borderTop: "1px solid " + tokens.colorNeutralStroke3, padding: "8px" },
});

function tone(tab: TermTab) {
  if (tab.status === "error" || tab.status === "rejected") return tokens.colorPaletteRedForeground1;
  if (tab.status === "ready") return tab.panes.some((pane) => pane.state === "running") ? tokens.colorPaletteGreenForeground1 : tokens.colorNeutralForeground4;
  return tokens.colorPaletteYellowForeground1;
}

function stateText(tab: TermTab) {
  if (tab.status === "requesting") return "申请授权";
  if (tab.status === "waiting") return "等待授权";
  if (tab.status === "rejected") return "已拒绝";
  if (tab.status === "error") return "连接异常";
  const running = tab.panes.filter((pane) => pane.state === "running").length;
  return running ? running + " 个会话" : "已结束";
}

interface Props {
  tabs: TermTab[];
  active: string | null;
  hosted: number;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onNew: () => void;
  onHosted: () => void;
}

export default function TerminalSidebar({ tabs, active, hosted, onSelect, onClose, onNew, onHosted }: Props) {
  const styles = useStyles();
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();
  const filtered = useMemo(() => tabs.filter((tab) => !needle || [tab.title, tab.hostName, tab.projectName, tab.dir, ...tab.panes.map((pane) => pane.name)].join(" ").toLowerCase().includes(needle)), [tabs, needle]);

  return (
    <aside className={styles.root} aria-label="终端列表">
      <div className={styles.head}>
        <WindowConsole20Regular style={{ fontSize: 18 }} />
        <Text className={styles.heading}>终端</Text>
        <Badge size="small" appearance="tint" color="subtle">{tabs.length}</Badge>
        <Tooltip content="新建终端" relationship="label"><Button size="small" appearance="subtle" icon={<Add24Regular />} onClick={onNew} aria-label="新建终端" /></Tooltip>
      </div>
      <div className={styles.search}>
        <Input size="small" style={{ width: "100%" }} contentBefore={<Search24Regular />} placeholder="搜索终端或主机" value={query} onChange={(_, data) => setQuery(data.value)} aria-label="搜索终端" />
      </div>
      <div className={styles.body}>
        {filtered.length ? (
          <>
            <div className={styles.section}><span>终端会话</span><span>{filtered.length}</span></div>
            {filtered.map((tab) => (
              <div key={tab.id} className={tab.id === active ? styles.row + " " + styles.rowActive : styles.row}>
                <button type="button" className={tab.id === active ? styles.main + " " + styles.mainActive : styles.main} onClick={() => onSelect(tab.id)} aria-current={tab.id === active ? "true" : undefined}>
                  <span className={styles.dot} style={{ backgroundColor: tone(tab) }} />
                  <span className={styles.copy}>
                    <span className={styles.title}>{tab.title}</span>
                    <span className={styles.meta}>{tab.hostName}{tab.projectName ? " · " + tab.projectName : ""} · {stateText(tab)}</span>
                  </span>
                </button>
                <Tooltip content="结束终端" relationship="label">
                  <Button size="small" appearance="subtle" icon={<Dismiss24Regular />} aria-label={"结束 " + tab.title} onClick={() => onClose(tab.id)} />
                </Tooltip>
              </div>
            ))}
          </>
        ) : tabs.length ? (
          <div className={styles.empty}><Text weight="semibold">没有匹配的终端</Text><Text size={200}>试试终端名称或主机名。</Text><Button size="small" appearance="outline" onClick={() => setQuery("")}>清除搜索</Button></div>
        ) : (
          <div className={styles.empty}>
            <WindowConsole20Regular style={{ fontSize: 26, color: tokens.colorNeutralForeground3 }} />
            <Text weight="semibold">还没有终端</Text>
            <Text size={200}>新建一个远程终端，它会以项目或主机命名。</Text>
            <Button size="small" appearance="primary" icon={<Add24Regular />} onClick={onNew}>新建终端</Button>
          </div>
        )}
      </div>
      <div className={styles.foot}>
        <Button size="small" appearance="subtle" style={{ width: "100%", justifyContent: "flex-start", minWidth: 0 }} icon={<Desktop24Regular />} onClick={onHosted}>
          本机托管终端{hosted ? " · " + hosted : ""}
        </Button>
      </div>
    </aside>
  );
}