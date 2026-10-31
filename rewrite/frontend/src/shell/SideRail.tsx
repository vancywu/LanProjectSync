import { Badge, Button, makeStyles, tokens } from "@/ui/fluent";
import {
  ArrowDownload24Regular,
  ArrowSync24Regular,
  Bot24Regular,
  BookOpen24Regular,
  DeviceMeetingRoomRemote24Regular,
  FolderOpen24Regular,
  Globe24Regular,
  History24Regular,
  Home24Regular,
  Settings24Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import type { ReactElement } from "react";
import type { NavTarget } from "@/types";

const useStyles = makeStyles({
  root: {
    width: "248px", flex: "0 0 248px", height: "100%", zIndex: 2,
    padding: "18px 12px 14px", borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    display: "flex", flexDirection: "column", gap: "8px", overflowY: "auto", overflowX: "hidden",
  },
  navigation: { display: "flex", flexDirection: "column", gap: "4px", minWidth: 0, flex: 1 },
  settingsNavigation: { display: "flex", flexDirection: "column", gap: "4px", minWidth: 0, paddingTop: "9px", borderTop: "1px solid " + tokens.colorNeutralStroke3 },
  sectionLabel: { padding: "8px 10px 4px", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase100, fontWeight: tokens.fontWeightSemibold, letterSpacing: "0.06em", textTransform: "uppercase" },
  item: {
    display: "flex", alignItems: "center", justifyContent: "flex-start", gap: "12px",
    width: "100%", minHeight: "44px", paddingInline: "12px", borderRadius: "10px",
    color: tokens.colorNeutralForeground2, fontSize: tokens.fontSizeBase300, lineHeight: tokens.lineHeightBase300,
    backgroundColor: "transparent",
    ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground2 },
    "&[aria-current='page']": { color: tokens.colorBrandForeground1, backgroundColor: tokens.colorBrandBackground2, fontWeight: tokens.fontWeightSemibold },
    "&:hover[aria-current='page']": { color: tokens.colorBrandForeground1 },
    "& .fui-Button__icon": {
      width: "20px", height: "20px", marginInlineEnd: 0, flexShrink: 0,
      display: "flex", alignItems: "center", justifyContent: "center",
    },
    "& svg": { width: "20px", height: "20px" },
  },
  itemText: { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  pendingBadge: { marginInlineStart: "auto" },
  divider: { height: "1px", margin: "8px 10px", backgroundColor: tokens.colorNeutralStroke3 },
});

const MAIN_ITEMS: { value: NavTarget; label: string; icon: ReactElement }[] = [
  { value: "center", label: "设备总览", icon: <Home24Regular /> },
  { value: "sync", label: "项目同步", icon: <ArrowSync24Regular /> },
  { value: "files", label: "文件管理", icon: <FolderOpen24Regular /> },
  { value: "receive", label: "接收申请", icon: <ArrowDownload24Regular /> },
];

const TOOL_ITEMS: { value: NavTarget; label: string; icon: ReactElement }[] = [
  { value: "terminal", label: "远程终端", icon: <WindowConsole20Regular /> },
  { value: "remote", label: "远程桌面", icon: <DeviceMeetingRoomRemote24Regular /> },
  { value: "history", label: "传输历史", icon: <History24Regular /> },
  { value: "network", label: "网络认证", icon: <Globe24Regular /> },
  { value: "netbird", label: "异地组网", icon: <Globe24Regular /> },
  { value: "assistant", label: "智能助手", icon: <Bot24Regular /> },
  { value: "ayakaleaf", label: "论文写作", icon: <BookOpen24Regular /> },
];

interface Props {
  active: NavTarget;
  pending: number;
  onSelect: (target: NavTarget) => void;
}

export default function SideRail({ active, pending, onSelect }: Props) {
  const styles = useStyles();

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
        {badge ? <Badge density="compact" className={styles.pendingBadge} size="small" appearance="filled" color="danger">{badge}</Badge> : null}
      </Button>
    );
  }

  return (
    <aside className={styles.root + " stable-scroll"}>
      <nav className={styles.navigation} aria-label="主导航">
        <div className={styles.sectionLabel}>工作区</div>
        {MAIN_ITEMS.map((entry) => item(entry.value, entry.label, entry.icon, entry.value === "receive" && pending > 0 ? pending : undefined))}
        <div className={styles.divider} role="separator" />
        <div className={styles.sectionLabel}>工具</div>
        {TOOL_ITEMS.map((entry) => item(entry.value, entry.label, entry.icon))}
      </nav>
      <nav className={styles.settingsNavigation} aria-label="偏好设置">
        {item("settings", "软件设置", <Settings24Regular />)}
      </nav>
    </aside>
  );
}
