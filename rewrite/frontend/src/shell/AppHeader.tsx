import { useEffect, useState } from "react";
import { Badge, Button, Tooltip, makeStyles, tokens, Text } from "@fluentui/react-components";
import {
  FolderSync24Regular,
  Settings24Regular,
  Subtract24Regular,
  Square24Regular,
  SquareMultiple24Regular,
  Dismiss24Regular,
  DocumentQueue24Regular,
  WeatherMoon24Regular,
  WeatherSunny24Regular,
} from "@fluentui/react-icons";
import { useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import type { NavTarget } from "@/types";
import { Quit, WindowIsMaximised, WindowMinimise, WindowToggleMaximise } from "../../wailsjs/runtime/runtime";

const useStyles = makeStyles({
  root: {
    display: "flex", alignItems: "center", gap: "12px", height: "52px", flexShrink: 0,
    padding: "0 0 0 14px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  mark: { display: "grid", placeItems: "center", width: "32px", height: "32px", borderRadius: "8px", backgroundColor: tokens.colorBrandBackground2, color: tokens.colorNeutralForeground2 },
  titles: { display: "flex", flexDirection: "column", lineHeight: "1.15", minWidth: 0 },
  name: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300 },
  subtitle: { color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200, lineHeight: tokens.lineHeightBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", maxWidth: "320px" },
  spacer: { flex: 1 },
  actions: { display: "flex", alignItems: "center", gap: "4px" },
  badge: { position: "absolute", top: "-3px", right: "-3px" },
  queueButton: { position: "relative" },
  windowControls: { display: "flex", alignSelf: "stretch", marginInlineStart: "4px", borderLeft: "1px solid " + tokens.colorNeutralStroke2 },
  winButton: { width: "50px", height: "100%", minWidth: 0, minHeight: 0, padding: 0, border: 0, borderRadius: 0, backgroundColor: "transparent", color: tokens.colorNeutralForeground3, display: "grid", placeItems: "center", cursor: "default", ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground1 } },
  winClose: { ":hover": { backgroundColor: "#C42B1C", color: "#FFFFFF" } },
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
  const desktop = typeof window !== "undefined" && !!(window as Window & { runtime?: { WindowMinimise?: () => void } }).runtime?.WindowMinimise;
  const [maximised, setMaximised] = useState(false);

  useEffect(() => {
    if (!desktop) return;
    const sync = () => { void WindowIsMaximised().then(setMaximised).catch(() => undefined); };
    sync();
    window.addEventListener("resize", sync);
    return () => window.removeEventListener("resize", sync);
  }, [desktop]);

  function toggleMaximise() {
    if (!desktop) return;
    WindowToggleMaximise();
    window.setTimeout(() => { void WindowIsMaximised().then(setMaximised).catch(() => undefined); }, 80);
  }

  function onDoubleClick(event: React.MouseEvent<HTMLElement>) {
    if ((event.target as HTMLElement | null)?.closest("button, input, a")) return;
    toggleMaximise();
  }

  return (
    <header className={styles.root + " app-header"} onDoubleClick={onDoubleClick}>
      <div className={styles.mark}><FolderSync24Regular /></div>
      <div className={styles.titles}>
        <span className={styles.name}>邻同步</span>
        <Text className={styles.subtitle}>{subtitle}</Text>
      </div>
      <div className={styles.spacer} />
      <div className={styles.actions}>
        <Tooltip content="传输队列" relationship="label">
          <Button className={styles.queueButton} appearance="subtle" icon={<DocumentQueue24Regular />} onClick={onQueue} aria-label="传输队列">
            {queueCount > 0 ? <Badge className={styles.badge} appearance="filled" color="danger" size="small">{queueCount}</Badge> : null}
          </Button>
        </Tooltip>
        <Tooltip content={mode === "dark" ? "切换到浅色" : "切换到深色"} relationship="label">
          <Button appearance="subtle" icon={mode === "dark" ? <WeatherSunny24Regular /> : <WeatherMoon24Regular />} onClick={toggleMode} aria-label="切换主题" />
        </Tooltip>
        <Tooltip content="设置" relationship="label">
          <Button appearance="subtle" icon={<Settings24Regular />} onClick={() => onNavigate("settings")} aria-label="设置" />
        </Tooltip>
      </div>
      {desktop ? (
        <div className={styles.windowControls}>
          <button type="button" className={styles.winButton} title="最小化" aria-label="最小化" onClick={() => WindowMinimise()}><Subtract24Regular style={{ fontSize: 10 }} /></button>
          <button type="button" className={styles.winButton} title={maximised ? "还原" : "最大化"} aria-label={maximised ? "还原" : "最大化"} onClick={toggleMaximise}>{maximised ? <SquareMultiple24Regular style={{ fontSize: 10 }} /> : <Square24Regular style={{ fontSize: 10 }} />}</button>
          <button type="button" className={styles.winButton + " " + styles.winClose} title="关闭" aria-label="关闭" onClick={() => Quit()}><Dismiss24Regular style={{ fontSize: 12 }} /></button>
        </div>
      ) : null}
    </header>
  );
}