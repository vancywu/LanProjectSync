import { Badge, Button, makeStyles, mergeClasses, tokens } from "@fluentui/react-components";
import {
  ArrowDownload24Regular,
  ArrowSync24Regular,
  Bot24Regular,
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
    width: "84px", flexShrink: 0, height: "100%", padding: "10px 5px",
    borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2,
    display: "flex", flexDirection: "column", justifyContent: "space-between", overflow: "hidden",
  },
  group: { display: "flex", flexDirection: "column", gap: "4px" },
  item: {
    position: "relative", display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center",
    gap: "6px", height: "62px", width: "100%", minWidth: 0, minHeight: 0, padding: "8px 4px",
    boxSizing: "border-box", borderRadius: tokens.borderRadiusMedium,
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200,
    lineHeight: tokens.lineHeightBase200, whiteSpace: "nowrap", cursor: "default",
  },
  itemActive: { color: tokens.colorNeutralForeground1, backgroundColor: tokens.colorBrandBackground2 },
  badge: { position: "absolute", top: "6px", insetInlineEnd: "8px" },
});

const ITEMS: { value: NavTarget; label: string; icon: ReactElement }[] = [
  { value: "center", label: "主机", icon: <Home24Regular /> },
  { value: "sync", label: "同步", icon: <ArrowSync24Regular /> },
  { value: "files", label: "文件", icon: <FolderOpen24Regular /> },
  { value: "receive", label: "接收", icon: <ArrowDownload24Regular /> },
  { value: "terminal", label: "终端", icon: <WindowConsole20Regular /> },
  { value: "history", label: "历史", icon: <History24Regular /> },
  { value: "network", label: "网络", icon: <Globe24Regular /> },
  { value: "assistant", label: "助手", icon: <Bot24Regular /> },
];

interface Props {
  active: NavTarget;
  pending: number;
  onSelect: (target: NavTarget) => void;
}

export default function SideRail({ active, pending, onSelect }: Props) {
  const styles = useStyles();

  function item(value: NavTarget, label: string, icon: ReactElement, badge?: number) {
    const selected = active === value;
    return (
      <Button
        key={value}
          appearance="subtle"
          className={mergeClasses(styles.item, selected && styles.itemActive)}
          onClick={() => onSelect(value)}
          aria-label={label}
          aria-current={selected ? "page" : undefined}
        >
          {icon}
          <span>{label}</span>
          {badge ? <Badge size="small" appearance="filled" color="important" className={styles.badge}>{badge}</Badge> : null}
      </Button>
    );
  }

  return (
    <nav className={styles.root} aria-label="主导航">
      <div className={styles.group}>
        {ITEMS.map((entry) => item(entry.value, entry.label, entry.icon, entry.value === "receive" && pending > 0 ? pending : undefined))}
      </div>
      <div className={styles.group}>
        {item("settings", "设置", <Settings24Regular />)}
      </div>
    </nav>
  );
}
