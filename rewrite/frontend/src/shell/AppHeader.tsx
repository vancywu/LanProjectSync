import { Badge, Button, Tooltip, makeStyles, tokens, Text } from "@fluentui/react-components";
import {
  FolderSync24Regular,
  Settings24Regular,
  WeatherMoon24Regular,
  WeatherSunny24Regular,
} from "@fluentui/react-icons";
import { useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import type { NavTarget } from "@/types";

const useStyles = makeStyles({
  root: {
    display: "flex", alignItems: "center", gap: "10px", height: "48px", flexShrink: 0,
    padding: "0 10px 0 14px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  mark: { display: "grid", placeItems: "center", width: "30px", height: "30px", borderRadius: "8px", backgroundColor: tokens.colorBrandBackground2, color: tokens.colorNeutralForeground2 },
  titles: { display: "flex", flexDirection: "column", lineHeight: "1.15", minWidth: 0 },
  name: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300 },
  subtitle: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", maxWidth: "320px" },
  spacer: { flex: 1 },
  actions: { display: "flex", alignItems: "center", gap: "4px" },
  badge: { marginInlineStart: "4px" },
});

interface Props {
  onNavigate: (target: NavTarget) => void;
  queueCount: number;
  onQueue: () => void;
}

export default function AppHeader({ onNavigate, queueCount, onQueue }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { mode, toggleMode } = useShell();
  const peer = state.peer;
  const subtitle = peer ? "已连接 " + peer.name : state.name + " · 等待连接局域网设备";

  return (
    <header className={styles.root}>
      <div className={styles.mark}><FolderSync24Regular /></div>
      <div className={styles.titles}>
        <span className={styles.name}>邻同步</span>
        <Text className={styles.subtitle}>{subtitle}</Text>
      </div>
      <div className={styles.spacer} />
      <div className={styles.actions}>
        <Button appearance="subtle" onClick={onQueue}>
          队列{queueCount > 0 ? <Badge appearance="filled" color="danger" size="small">{queueCount}</Badge> : null}
        </Button>
        <Tooltip content={mode === "dark" ? "切换到浅色" : "切换到深色"} relationship="label">
          <Button appearance="subtle" icon={mode === "dark" ? <WeatherSunny24Regular /> : <WeatherMoon24Regular />} onClick={toggleMode} aria-label="切换主题" />
        </Tooltip>
        <Tooltip content="设置" relationship="label">
          <Button appearance="subtle" icon={<Settings24Regular />} onClick={() => onNavigate("settings")} aria-label="设置" />
        </Tooltip>
      </div>
    </header>
  );
}