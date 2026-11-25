import { useEffect, useState } from "react";
import { Badge, Button, Tooltip, WindowControl, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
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
    display: "flex",
    alignItems: "center",
    gap: "12px",
    height: "48px",
    flexShrink: 0,
    padding: "0 16px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    userSelect: "none",
    zIndex: 4,
  },
  brand: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    minWidth: 0,
    flexShrink: 0,
  },
  mark: {
    display: "grid",
    placeItems: "center",
    width: "30px",
    height: "30px",
    flexShrink: 0,
    borderRadius: "9px",
    backgroundColor: tokens.colorBrandBackground,
    backgroundImage: "linear-gradient(135deg, var(--gs-accent-from, #1F6FE5), var(--gs-accent-to, #0E4DA4))",
    color: tokens.colorNeutralForegroundOnBrand,
    boxShadow: "var(--gs-primary-shadow, none)",
    "& svg": { width: "18px", height: "18px" },
  },
  titleGroup: {
    display: "flex",
    alignItems: "baseline",
    gap: "8px",
    minWidth: 0,
  },
  name: {
    fontWeight: tokens.fontWeightBold,
    fontSize: tokens.fontSizeBase400,
    letterSpacing: "-0.015em",
    whiteSpace: "nowrap",
    color: tokens.colorNeutralForeground1,
  },
  edition: {
    fontSize: tokens.fontSizeBase100,
    color: tokens.colorNeutralForeground3,
    whiteSpace: "nowrap",
    "@media (max-width: 720px)": { display: "none" },
  },
  status: {
    display: "inline-flex",
    alignItems: "center",
    gap: "8px",
    minHeight: "30px",
    maxWidth: "280px",
    padding: "4px 13px",
    border: "1px solid " + tokens.colorBrandStroke2,
    borderRadius: tokens.borderRadiusCircular,
    backgroundColor: tokens.colorBrandBackground2,
    color: tokens.colorBrandForeground1,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightMedium,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
    transitionDuration: "140ms",
    transitionProperty: "background-color, border-color",
  },
  statusDisconnected: {
    border: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground2,
    fontWeight: tokens.fontWeightRegular,
  },
  dot: {
    width: "8px",
    height: "8px",
    borderRadius: "50%",
    flexShrink: 0,
  },
  dotConnected: {
    backgroundColor: tokens.colorPaletteGreenForeground1,
    boxShadow: "0 0 0 3px " + tokens.colorPaletteGreenBackground1,
  },
  dotIdle: {
    backgroundColor: tokens.colorPaletteYellowForeground1,
  },
  spacer: { flex: 1 },
  actions: {
    display: "flex",
    alignItems: "center",
    gap: "4px",
    padding: "3px",
    borderRadius: "10px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  iconButton: {
    minWidth: "32px",
    minHeight: "30px",
    paddingInline: "8px",
    borderRadius: "7px",
  },
  queueIcon: { position: "relative", display: "grid", placeItems: "center", width: "18px", height: "18px" },
  badge: {
    position: "absolute",
    top: "-6px",
    right: "-9px",
    minWidth: "18px",
    minHeight: "18px",
    paddingInline: "4px",
    paddingBlock: "0px",
    pointerEvents: "none",
  },
  windowControls: {
    display: "flex",
    alignSelf: "stretch",
    marginInlineStart: "6px",
    marginInlineEnd: "-16px",
    borderLeft: "1px solid " + tokens.colorNeutralStroke3,
  },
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
    <header className={mergeClasses(styles.root, "app-header")} onDoubleClick={onDoubleClick}>
      <div className={styles.brand}>
        <div className={styles.mark}><FolderSync24Regular /></div>
        <div className={styles.titleGroup}>
          <span className={styles.name}>GeneralStore</span>
          <span className={styles.edition}>局域网协作工作台</span>
        </div>
      </div>

      <span
        className={mergeClasses(styles.status, !peer && styles.statusDisconnected)}
        title={peer ? peer.name : state.name}
      >
        <span className={mergeClasses(styles.dot, peer ? styles.dotConnected : styles.dotIdle)} />
        {peer ? "已连接 " + peer.name : "未连接设备"}
      </span>

      <div className={styles.spacer} />

      <div className={styles.actions}>
        <Tooltip content="传输队列" relationship="label">
          <Button
            className={styles.iconButton}
            appearance="subtle"
            size="small"
            icon={
              <span className={styles.queueIcon}>
                <DocumentQueue24Regular />
                {queueCount > 0 ? (
                  <Badge density="compact" className={styles.badge} appearance="filled" color="danger" size="small">
                    {queueCount}
                  </Badge>
                ) : null}
              </span>
            }
            onClick={onQueue}
            aria-label="传输队列"
          />
        </Tooltip>
        <Tooltip content={mode === "dark" ? "切换到浅色主题" : "切换到深色主题"} relationship="label">
          <Button
            className={styles.iconButton}
            appearance="subtle"
            size="small"
            icon={mode === "dark" ? <WeatherSunny24Regular /> : <WeatherMoon24Regular />}
            onClick={toggleMode}
            aria-label="切换主题"
          />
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
