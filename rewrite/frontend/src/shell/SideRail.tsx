import { Badge, Button, Text, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  ArrowSync24Regular,
  BookOpen24Regular,
  FolderOpen24Regular,
  Globe24Regular,
  History24Regular,
  Home24Regular,
  Laptop20Regular,
  Settings24Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import type { ReactElement } from "react";
import { useAppState } from "@/app/state";
import type { NavTarget } from "@/types";

const useStyles = makeStyles({
  root: {
    width: "228px",
    flex: "0 0 228px",
    height: "100%",
    zIndex: 2,
    padding: "14px 10px 12px",
    borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    display: "flex",
    flexDirection: "column",
    gap: "8px",
    overflowY: "auto",
    overflowX: "hidden",
    boxSizing: "border-box",
  },
  navigation: { display: "flex", flexDirection: "column", gap: "3px", minWidth: 0, flex: 1 },
  footerSection: {
    display: "flex",
    flexDirection: "column",
    gap: "6px",
    minWidth: 0,
    paddingTop: "10px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
  },
  sectionLabel: {
    padding: "6px 10px 3px",
    color: tokens.colorNeutralForeground3,
    fontSize: "11px",
    fontWeight: tokens.fontWeightSemibold,
    letterSpacing: "0.06em",
    textTransform: "uppercase",
  },
  item: {
    position: "relative",
    display: "flex",
    alignItems: "center",
    justifyContent: "flex-start",
    gap: "11px",
    width: "100%",
    minHeight: "40px",
    paddingInline: "12px",
    borderRadius: "10px",
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    backgroundColor: "transparent",
    boxSizing: "border-box",
    transitionDuration: "130ms",
    transitionProperty: "background-color, color",
    ":hover": {
      backgroundColor: tokens.colorNeutralBackground2,
      color: tokens.colorNeutralForeground1,
    },
    "&[aria-current='page']": {
      color: tokens.colorBrandForeground1,
      backgroundColor: tokens.colorBrandBackground2,
      fontWeight: tokens.fontWeightSemibold,
    },
    "&[aria-current='page']::before": {
      content: "\"\"",
      position: "absolute",
      left: "3px",
      top: "50%",
      transform: "translateY(-50%)",
      width: "3px",
      height: "18px",
      borderRadius: tokens.borderRadiusCircular,
      backgroundColor: tokens.colorBrandBackground,
    },
    "&:hover[aria-current='page']": {
      color: tokens.colorBrandForeground1,
      backgroundColor: tokens.colorBrandBackground2,
    },
    "& .fui-Button__icon": {
      width: "20px",
      height: "20px",
      marginInlineEnd: 0,
      flexShrink: 0,
      display: "flex",
      alignItems: "center",
      justifyContent: "center",
    },
    "& svg": { width: "19px", height: "19px" },
  },
  itemText: { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  pendingBadge: { marginInlineStart: "auto" },
  divider: { height: "1px", margin: "6px 10px", backgroundColor: tokens.colorNeutralStroke3 },
  hostCard: {
    display: "flex",
    alignItems: "center",
    gap: "9px",
    padding: "8px 10px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
    minWidth: 0,
  },
  hostIcon: {
    width: "28px",
    height: "28px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground1,
    color: tokens.colorBrandForeground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    display: "grid",
    placeItems: "center",
    flexShrink: 0,
  },
  hostText: { display: "grid", minWidth: 0, gap: "1px" },
  hostName: {
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  hostSub: {
    fontSize: "11px",
    color: tokens.colorNeutralForeground3,
    fontVariantNumeric: "tabular-nums",
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
});

const MAIN_ITEMS: { value: NavTarget; label: string; icon: ReactElement }[] = [
  { value: "center", label: "设备总览", icon: <Home24Regular /> },
  { value: "sync", label: "项目同步", icon: <ArrowSync24Regular /> },
  { value: "files", label: "文件管理", icon: <FolderOpen24Regular /> },
  { value: "receive", label: "接收申请", icon: <ArrowDownload24Regular /> },
];

const TOOL_ITEMS: { value: NavTarget; label: string; icon: ReactElement }[] = [
  { value: "terminal", label: "远程终端", icon: <WindowConsole20Regular /> },
  { value: "history", label: "传输历史", icon: <History24Regular /> },
  { value: "netbird", label: "异地组网", icon: <Globe24Regular /> },
  { value: "ayakaleaf", label: "论文写作", icon: <BookOpen24Regular /> },
];

interface Props {
  active: NavTarget;
  pending: number;
  onSelect: (target: NavTarget) => void;
}

export default function SideRail({ active, pending, onSelect }: Props) {
  const styles = useStyles();
  const state = useAppState();

  function item(value: NavTarget, label: string, icon: ReactElement, badge?: number) {
    return (
      <Button
        type="button"
        key={value}
        appearance="transparent"
        icon={icon}
        onClick={() => onSelect(value)}
        className={styles.item}
        aria-label={label}
        aria-current={active === value ? "page" : undefined}
        title={label}
      >
        <span className={styles.itemText}>{label}</span>
        {badge ? (
          <Badge density="compact" className={styles.pendingBadge} size="small" appearance="filled" color="danger">
            {badge}
          </Badge>
        ) : null}
      </Button>
    );
  }

  return (
    <aside className={mergeClasses(styles.root, "stable-scroll")}>
      <nav className={styles.navigation} aria-label="主导航">
        <div className={styles.sectionLabel}>工作区</div>
        {MAIN_ITEMS.map((entry) => item(entry.value, entry.label, entry.icon, entry.value === "receive" && pending > 0 ? pending : undefined))}
        <div className={styles.divider} role="separator" />
        <div className={styles.sectionLabel}>工具</div>
        {TOOL_ITEMS.map((entry) => item(entry.value, entry.label, entry.icon))}
      </nav>
      <div className={styles.footerSection}>
        <div className={styles.hostCard} title={`${state.name || "本机"} · 端口 ${state.port}`}>
          <span className={styles.hostIcon}><Laptop20Regular /></span>
          <span className={styles.hostText}>
            <Text className={styles.hostName}>{state.name || "本机工作站"}</Text>
            <Text className={styles.hostSub}>{`本机服务 :${state.port}`}</Text>
          </span>
        </div>
        <nav aria-label="偏好设置">
          {item("settings", "软件设置", <Settings24Regular />)}
        </nav>
      </div>
    </aside>
  );
}
