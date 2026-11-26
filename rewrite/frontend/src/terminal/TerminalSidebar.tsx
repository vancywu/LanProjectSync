import { Badge, Button, Tab, TabList, Text, Tooltip, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import { Add24Regular, Dismiss24Regular, WindowConsole20Regular } from "@fluentui/react-icons";
import PresenceDot, { type PresenceTone } from "@/ui/PresenceDot";
import type { TermTab } from "./store";

const useStyles = makeStyles({
  root: {
    width: "240px",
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
    minHeight: "44px",
    padding: "0 10px 0 12px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke3,
  },
  heading: {
    flex: 1,
    fontWeight: tokens.fontWeightSemibold,
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
  },
  scopeBar: {
    padding: "6px 8px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke3,
  },
  scopeTabs: {
    width: "100%",
    display: "grid",
    gridTemplateColumns: "1fr 1fr",
  },
  body: {
    flex: 1,
    minHeight: 0,
    overflow: "auto",
    scrollbarGutter: "stable",
    padding: "8px 6px",
    display: "grid",
    gap: "4px",
    alignContent: "start",
  },
  section: {
    padding: "3px 8px",
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontWeight: tokens.fontWeightSemibold,
    letterSpacing: "0.05em",
    textTransform: "uppercase",
  },
  row: {
    position: "relative",
    display: "grid",
    gridTemplateColumns: "minmax(0, 1fr) 26px",
    alignItems: "center",
    paddingRight: "4px",
    borderRadius: "8px",
    border: "1px solid transparent",
    transitionDuration: "120ms",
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
    gap: "8px",
    padding: "7px 4px 7px 9px",
    background: "transparent",
    border: 0,
    textAlign: "left",
    cursor: "pointer",
    color: tokens.colorNeutralForeground2,
    borderRadius: "8px",
  },
  mainActive: { color: tokens.colorBrandForeground1 },
  copy: { display: "grid", gap: "1px", minWidth: 0 },
  title: {
    fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200,
    fontWeight: tokens.fontWeightSemibold,
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
  },
  meta: {
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    color: tokens.colorNeutralForeground3,
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
  },
  hint: { padding: "12px", fontSize: tokens.fontSizeBase200, color: tokens.colorNeutralForeground3, textAlign: "center" },
});

function tone(tab: TermTab): PresenceTone {
  if (tab.status === "error" || tab.status === "rejected") return "error";
  if (tab.panes.some((pane) => pane.state === "ended")) return "error";
  if (tab.status === "ready") return tab.panes.some((pane) => pane.state === "running") ? "online" : "offline";
  return "warning";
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
  allCount?: number;
  scope?: "device" | "all";
  onScopeChange?: (scope: "device" | "all") => void;
  showScopeSwitch?: boolean;
  active: string | null;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onNew: () => void;
}

export default function TerminalSidebar({
  tabs, allCount, scope = "all", onScopeChange, showScopeSwitch = false, active, onSelect, onClose, onNew,
}: Props) {
  const styles = useStyles();

  return (
    <aside className={styles.root} aria-label="终端列表">
      <div className={styles.head}>
        <WindowConsole20Regular />
        <Text className={styles.heading}>终端</Text>
        <Badge density="compact" size="small" appearance="tint" color="subtle">{tabs.length}</Badge>
        <Tooltip content="新建终端" relationship="label">
          <Button size="small" appearance="subtle" icon={<Add24Regular />} onClick={onNew} aria-label="新建终端" />
        </Tooltip>
      </div>
      {showScopeSwitch && onScopeChange ? (
        <div className={styles.scopeBar}>
          <TabList
            size="small"
            className={styles.scopeTabs}
            selectedValue={scope}
            onTabSelect={(_, data) => onScopeChange(data.value as "device" | "all")}
          >
            <Tab value="device">当前设备</Tab>
            <Tab value="all">全部 {allCount ?? tabs.length}</Tab>
          </TabList>
        </div>
      ) : null}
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
                  <PresenceDot tone={tone(tab)} size="sm" />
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
