import { Badge, Button, Tooltip, makeStyles, mergeClasses, tokens } from "@fluentui/react-components";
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
    width: "80px", flexShrink: 0, height: "100%", padding: "8px 4px",
    borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2,
    display: "flex", flexDirection: "column", justifyContent: "space-between", gap: "10px", overflow: "hidden",
  },
  group: { display: "flex", flexDirection: "column", gap: "12px" },
  item: {
    position: "relative", display: "flex", flexDirection: "column", alignItems: "center", justifyContent: "center",
    gap: "4px", height: "46px", width: "100%", minWidth: 0, minHeight: 0, padding: "0 4px", boxSizing: "border-box",
    borderRadius: tokens.borderRadiusMedium,
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, whiteSpace: "nowrap",
  },
  itemActive: { color: tokens.colorNeutralForeground1, backgroundColor: tokens.colorBrandBackground2 },
  badge: { position: "absolute", top: "2px", insetInlineEnd: "4px" },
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
  onSettings: () => void;
}

export default function SideRail({ active, pending, onSelect, onSettings }: Props) {
  const styles = useStyles();
  return (
    <nav className={styles.root} aria-label="主导航">
      <div className={styles.group}>
        {ITEMS.map((item) => (
          <Tooltip key={item.value} content={item.label} relationship="label" positioning="after">
            <Button appearance="subtle" className={mergeClasses(styles.item, active === item.value && styles.itemActive)}
              style={{ color: active === item.value ? tokens.colorNeutralForeground1 : tokens.colorNeutralForeground3 }}
              onClick={() => onSelect(item.value)} aria-current={active === item.value ? "page" : undefined}>
              {item.icon}
              <span>{item.label}</span>
              {item.value === "receive" && pending > 0 ? <Badge size="small" appearance="filled" color="important" className={styles.badge}>{pending}</Badge> : null}
            </Button>
          </Tooltip>
        ))}
      </div>
      <div className={styles.group}>
        <Tooltip content="设置" relationship="label" positioning="after">
          <Button appearance="subtle" className={mergeClasses(styles.item, active === "settings" && styles.itemActive)} style={{ color: active === "settings" ? tokens.colorNeutralForeground1 : tokens.colorNeutralForeground3 }} onClick={onSettings} aria-current={active === "settings" ? "page" : undefined}>
            <Settings24Regular />
            <span>设置</span>
          </Button>
        </Tooltip>
      </div>
    </nav>
  );
}