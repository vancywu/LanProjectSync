import { Badge, Button, Text, Tooltip, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { Add24Regular, Dismiss24Regular, WindowConsole20Regular } from "@fluentui/react-icons";
import type { TermTab } from "./store";

const useStyles = makeStyles({
  root: {
    width: "236px",
    flexShrink: 0,
    minHeight: 0,
    display: "flex",
    flexDirection: "column",
    borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  head: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    minHeight: "50px",
    padding: "0 10px 0 14px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke3,
  },
  heading: {
    flex: 1,
    fontWeight: tokens.fontWeightSemibold,
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  body: {
    flex: 1,
    minHeight: 0,
    overflow: "auto",
    scrollbarGutter: "stable",
    padding: "10px 8px",
    display: "grid",
    gap: "4px",
    alignContent: "start",
  },
  section: {
    padding: "4px 8px",
    color: tokens.colorNeutralForeground3,
    fontSize: "11px",
    fontWeight: tokens.fontWeightSemibold,
    letterSpacing: "0.06em",
    textTransform: "uppercase",
  },
  row: {
    position: "relative",
    display: "grid",
    gridTemplateColumns: "minmax(0, 1fr) 26px",
    alignItems: "center",
    paddingRight: "4px",
    borderRadius: "10px",
    border: "1px solid transparent",
    transitionDuration: "130ms",
    transitionProperty: "background-color, border-color",
    ":hover": { backgroundColor: tokens.colorNeutralBackground2 },
  },
  rowActive: {
    backgroundColor: tokens.colorBrandBackground2,
    border: "1px solid " + tokens.colorBrandStroke2,
    ":hover": { backgroundColor: tokens.colorBrandBackground2 },
  },
  main: {
    minWidth: 0,
    display: "grid",
    gridTemplateColumns: "8px minmax(0, 1fr)",
    alignItems: "center",
    gap: "9px",
    padding: "8px 4px 8px 10px",
    background: "transparent",
    border: 0,
    textAlign: "left",
    cursor: "pointer",
    color: tokens.colorNeutralForeground2,
    borderRadius: "10px",
  },
  mainActive: { color: tokens.colorBrandForeground1 },
  dot: { width: "7px", height: "7px", borderRadius: "50%", backgroundColor: tokens.colorNeutralForeground4 },
  copy: { display: "grid", gap: "1px", minWidth: 0 },
  title: {
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    fontWeight: tokens.fontWeightSemibold,
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
  },
  meta: {
    fontSize: "11px",
    lineHeight: "16px",
    color: tokens.colorNeutralForeground3,
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
  },
  hint: { padding: "12px", fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground4, textAlign: "center" },
});

function tone(tab: TermTab) {
  if (tab.status === "error" || tab.status === "rejected") return tokens.colorPaletteRedForeground1;
  if (tab.panes.some((pane) => pane.state === "ended")) return tokens.colorPaletteRedForeground1;
  if (tab.status === "ready") return tab.panes.some((pane) => pane.state === "running") ? tokens.colorPaletteGreenForeground1 : tokens.colorNeutralForeground4;
  return tokens.colorPaletteYellowForeground1;
}

function stateText(tab: TermTab) {
  if (tab.status === "requesting") return "申请授权";
  if (tab.status === "waiting") return "等待授权";
  if (tab.status === "rejected") return "已拒绝";
  if (tab.status === "error") return "连接异常";
  const running = tab.panes.filter((pane) => pane.state === "running").length;
  return running ? running + " 个会话" : tab.panes.some((pane) => pane.state === "ended") ? "对端已终止" : "已结束";
}

interface Props {
  tabs: TermTab[];
  active: string | null;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onNew: () => void;
}

export default function TerminalSidebar({ tabs, active, onSelect, onClose, onNew }: Props) {
  const styles = useStyles();

  return (
    <aside className={styles.root} aria-label="终端列表">
      <div className={styles.head}>
        <WindowConsole20Regular />
        <Text className={styles.heading}>终端</Text>
        <Badge size="small" appearance="tint" color="subtle">{tabs.length}</Badge>
        <Tooltip content="新建终端" relationship="label">
          <Button size="small" appearance="subtle" icon={<Add24Regular />} onClick={onNew} aria-label="新建终端" />
        </Tooltip>
      </div>
      <div className={mergeClasses(styles.body, "stable-scroll")}>
        {tabs.length ? (
          <>
            <div className={styles.section}>会话</div>
            {tabs.map((tab) => (
              <div key={tab.id} className={mergeClasses(styles.row, tab.id === active && styles.rowActive)}>
                <Button
                  type="button"
                  size="small"
                  appearance="transparent"
                  className={mergeClasses(styles.main, tab.id === active && styles.mainActive)}
                  onClick={() => onSelect(tab.id)}
                  aria-current={tab.id === active ? "true" : undefined}
                >
                  <span className={styles.dot} style={{ backgroundColor: tone(tab) }} />
                  <span className={styles.copy}>
                    <span className={styles.title}>{tab.title}</span>
                    <span className={styles.meta}>{tab.hostName} · {stateText(tab)}</span>
                  </span>
                </Button>
                <Tooltip content="结束终端" relationship="label">
                  <Button
                    size="small"
                    appearance="subtle"
                    icon={<Dismiss24Regular />}
                    aria-label={"结束 " + tab.title}
                    onClick={() => onClose(tab.id)}
                  />
                </Tooltip>
              </div>
            ))}
          </>
        ) : (
          <div className={styles.hint}>暂无终端</div>
        )}
      </div>
    </aside>
  );
}
