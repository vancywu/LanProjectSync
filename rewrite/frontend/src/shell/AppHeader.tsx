import { useEffect, useState } from "react";
import { Badge, Button, Tooltip, makeStyles, tokens } from "@fluentui/react-components";
import {
  DocumentQueue24Regular,
  FolderSync24Regular,
  Square24Regular,
  SquareMultiple24Regular,
  Subtract24Regular,
  Dismiss24Regular,
  WeatherMoon24Regular,
  WeatherSunny24Regular,
} from "@fluentui/react-icons";
import { useAppState } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { Quit, WindowIsMaximised, WindowMinimise, WindowToggleMaximise } from "../../wailsjs/runtime/runtime";

const useStyles = makeStyles({
  root: {
    display: "flex", alignItems: "center", gap: "10px", height: "48px", flexShrink: 0,
    padding: "0 0 0 14px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  mark: {
    display: "grid", placeItems: "center", width: "28px", height: "28px", flexShrink: 0,
    borderRadius: "7px", backgroundColor: tokens.colorBrandBackground2, color: tokens.colorBrandForeground2,
  },
  identity: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0, flexShrink: 1 },
  name: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase300, whiteSpace: "nowrap" },
  divider: { width: "1px", height: "12px", backgroundColor: tokens.colorNeutralStroke1, flexShrink: 0 },
  status: {
    color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200,
    whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  dot: { width: "6px", height: "6px", borderRadius: "50%", flexShrink: 0 },
  spacer: { flex: 1 },
  actions: { display: "flex", alignItems: "center", gap: "2px" },
  queueButton: { position: "relative" },
  queueIcon: { position: "relative", display: "grid", placeItems: "center", width: "18px", height: "18px" },
  badge: { position: "absolute", top: "-5px", right: "-8px", pointerEvents: "none" },
  windowControls: { display: "flex", alignSelf: "stretch", marginInlineStart: "4px", borderLeft: "1px solid " + tokens.colorNeutralStroke2 },
  winButton: {
    width: "46px", height: "100%", minWidth: 0, minHeight: 0, padding: 0, border: 0, borderRadius: 0,
    backgroundColor: "transparent", color: tokens.colorNeutralForeground3, display: "grid", placeItems: "center",
    cursor: "default", ":hover": { backgroundColor: tokens.colorNeutralBackground1Hover, color: tokens.colorNeutralForeground1 },
  },
  winClose: { ":hover": { backgroundColor: "#C42B1C", color: "#FFFFFF" } },
});

interface Props {
  queueCount: number;
  onQueue: () => void;
}

export default function AppHeader({ queueCount, onQueue }: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { mode, toggleMode } = useShell();
  const peer = state.peer;
  const desktopWindow = typeof window !== "undefined"
    ? window as Window & { go?: { main?: { App?: unknown } }; runtime?: { WindowMinimise?: () => void } }
    : null;
  const canControlWindow = !!desktopWindow?.runtime?.WindowMinimise;
  const desktop = !!desktopWindow?.go?.main?.App || canControlWindow;
  const [maximised, setMaximised] = useState(false);

  useEffect(() => {
    if (!canControlWindow) return;
    const sync = () => { void WindowIsMaximised().then(setMaximised).catch(() => undefined); };
    sync();
    window.addEventListener("resize", sync);
    return () => window.removeEventListener("resize", sync);
  }, [canControlWindow]);

  function toggleMaximise() {
    if (!canControlWindow) return;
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
      <div className={styles.identity}>
        <span className={styles.name}>邻同步</span>
        <span className={styles.divider} />
        <span className={styles.dot} style={{ backgroundColor: peer ? tokens.colorPaletteGreenForeground1 : tokens.colorNeutralForeground4 }} />
        <span className={styles.status} title={peer ? peer.name : state.name}>
          {peer ? "已连接 " + peer.name : "未连接设备"}
        </span>
      </div>
      <div className={styles.spacer} />
      <div className={styles.actions}>
        <Tooltip content="传输队列" relationship="label">
          <Button
            className={styles.queueButton}
            appearance="subtle"
            icon={<span className={styles.queueIcon}><DocumentQueue24Regular />{queueCount > 0 ? <Badge className={styles.badge} appearance="filled" color="danger" size="small">{queueCount}</Badge> : null}</span>}
            onClick={onQueue}
            aria-label="传输队列"
          />
        </Tooltip>
        <Tooltip content={mode === "dark" ? "切换到浅色" : "切换到深色"} relationship="label">
          <Button appearance="subtle" icon={mode === "dark" ? <WeatherSunny24Regular /> : <WeatherMoon24Regular />} onClick={toggleMode} aria-label="切换主题" />
        </Tooltip>
      </div>
      {desktop ? (
        <div className={styles.windowControls}>
          <button type="button" className={styles.winButton} title="最小化" aria-label="最小化" onClick={() => { if (canControlWindow) WindowMinimise(); }}><Subtract24Regular style={{ width: 16, height: 16 }} /></button>
          <button type="button" className={styles.winButton} title={maximised ? "还原" : "最大化"} aria-label={maximised ? "还原" : "最大化"} onClick={toggleMaximise}>{maximised ? <SquareMultiple24Regular style={{ width: 16, height: 16 }} /> : <Square24Regular style={{ width: 16, height: 16 }} />}</button>
          <button type="button" className={styles.winButton + " " + styles.winClose} title="关闭" aria-label="关闭" onClick={() => { if (canControlWindow) Quit(); }}><Dismiss24Regular style={{ width: 16, height: 16 }} /></button>
        </div>
      ) : null}
    </header>
  );
}
