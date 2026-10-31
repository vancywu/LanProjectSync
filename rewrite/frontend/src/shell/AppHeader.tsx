import { useEffect, useState } from "react";
import { Badge, Button, Tooltip, WindowControl, makeStyles, tokens } from "@/ui/fluent";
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
    display: "flex", alignItems: "center", gap: "12px", height: "52px", flexShrink: 0,
    padding: "0 18px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  mark: {
    display: "grid", placeItems: "center", width: "30px", height: "30px", flexShrink: 0,
    borderRadius: "9px", backgroundColor: tokens.colorBrandBackground, color: tokens.colorNeutralForegroundOnBrand,
  },
  identity: { display: "flex", alignItems: "center", gap: "8px", minWidth: 0, flexShrink: 1 },
  name: { fontWeight: tokens.fontWeightSemibold, fontSize: tokens.fontSizeBase400, whiteSpace: "nowrap" },
  status: {
    display: "flex", alignItems: "center", gap: "8px", minHeight: "34px", maxWidth: "280px",
    padding: "5px 16px", border: "1px solid " + tokens.colorBrandStroke2, borderRadius: tokens.borderRadiusCircular,
    backgroundColor: tokens.colorBrandBackground2, color: tokens.colorBrandForeground1,
    fontSize: tokens.fontSizeBase200, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis",
  },
  statusDisconnected: { border: "1px solid " + tokens.colorNeutralStroke2, backgroundColor: tokens.colorNeutralBackground1, color: tokens.colorNeutralForeground2 },
  dot: { width: "8px", height: "8px", borderRadius: "50%", flexShrink: 0 },
  spacer: { flex: 1 },
  actions: { display: "flex", alignItems: "center", gap: "4px" },
  queueButton: { position: "relative" },
  queueIcon: { position: "relative", display: "grid", placeItems: "center", width: "18px", height: "18px" },
  badge: { position: "absolute", top: "-5px", right: "-8px", minWidth: "20px", minHeight: "20px", paddingInline: "5px", paddingBlock: "1px", pointerEvents: "none" },
  windowControls: { display: "flex", alignSelf: "stretch", marginInlineStart: "8px", marginInlineEnd: "-18px", borderLeft: "1px solid " + tokens.colorNeutralStroke2 },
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
        <span className={styles.name}>GeneralStore</span>
        <span className={peer ? styles.status : styles.status + " " + styles.statusDisconnected} title={peer ? peer.name : state.name}>
          <span className={styles.dot} style={{ backgroundColor: peer ? tokens.colorPaletteGreenForeground1 : tokens.colorPaletteYellowForeground1 }} />
          {peer ? "已连接 " + peer.name : "未连接设备"}
        </span>
      </div>
      <div className={styles.spacer} />
      <div className={styles.actions}>
        <Tooltip content="传输队列" relationship="label">
          <Button
            className={styles.queueButton}
            appearance="subtle"
            icon={<span className={styles.queueIcon}><DocumentQueue24Regular />{queueCount > 0 ? <Badge density="compact" className={styles.badge} appearance="filled" color="danger" size="small">{queueCount}</Badge> : null}</span>}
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
          <WindowControl icon={<Subtract24Regular />} title="最小化" aria-label="最小化" onClick={() => { if (canControlWindow) WindowMinimise(); }} />
          <WindowControl icon={maximised ? <SquareMultiple24Regular /> : <Square24Regular />} title={maximised ? "还原" : "最大化"} aria-label={maximised ? "还原" : "最大化"} onClick={toggleMaximise} />
          <WindowControl close icon={<Dismiss24Regular />} title="关闭" aria-label="关闭" onClick={() => { if (canControlWindow) Quit(); }} />
        </div>
      ) : null}
    </header>
  );
}
