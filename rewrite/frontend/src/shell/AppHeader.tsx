import { useEffect, useMemo, useState } from "react";
import { Badge, Button, Tooltip, WindowControl, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import {
  DocumentQueue24Regular,
  FolderSync24Regular,
  MailInbox24Regular,
  Search24Regular,
  Square24Regular,
  SquareMultiple24Regular,
  Subtract24Regular,
  Dismiss24Regular,
  WeatherMoon24Regular,
  WeatherSunny24Regular,
} from "@fluentui/react-icons";
import { shallowEqual, useAppSelector } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { buildDeviceViews, devicePresenceTone } from "@/lib/devices";
import { percentOf } from "@/lib/progress";
import { formatBytes } from "@/lib/format";
import PresenceDot from "@/ui/PresenceDot";
import type { DeviceTab, NavTarget } from "@/types";
import { Quit, WindowIsMaximised, WindowMinimise, WindowToggleMaximise } from "../../wailsjs/runtime/runtime";

const useStyles = makeStyles({
  root: {
    display: "grid",
    gridTemplateColumns: "auto minmax(180px, 1fr) auto",
    alignItems: "center",
    gap: "12px",
    height: "48px",
    flexShrink: 0,
    padding: "0 14px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    userSelect: "none",
    zIndex: 4,
  },
  brand: {
    display: "flex",
    alignItems: "center",
    gap: "9px",
    minWidth: 0,
    flexShrink: 0,
  },
  mark: {
    display: "grid",
    placeItems: "center",
    width: "26px",
    height: "26px",
    flexShrink: 0,
    borderRadius: "7px",
    backgroundColor: tokens.colorBrandBackground,
    backgroundImage: "linear-gradient(135deg, var(--gs-accent-from, #1860D8), var(--gs-accent-to, #103D8C))",
    color: tokens.colorNeutralForegroundOnBrand,
    boxShadow: "var(--gs-primary-shadow, none)",
    "& svg": { width: "16px", height: "16px" },
  },
  name: {
    fontWeight: tokens.fontWeightBold,
    fontSize: tokens.fontSizeBase300,
    letterSpacing: "-0.015em",
    whiteSpace: "nowrap",
    color: tokens.colorNeutralForeground1,
  },
  centerWrap: {
    display: "flex",
    justifyContent: "center",
    minWidth: 0,
  },
  paletteTrigger: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    width: "100%",
    maxWidth: "420px",
    height: "34px",
    padding: "0 10px",
    borderRadius: "8px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground2,
    cursor: "pointer",
    textAlign: "left",
    fontSize: tokens.fontSizeBase200,
    transitionProperty: "background-color, border-color, color",
    transitionDuration: "130ms",
    ":hover": {
      backgroundColor: tokens.colorNeutralBackground1Hover,
      border: "1px solid " + tokens.colorNeutralStroke1,
      color: tokens.colorNeutralForeground1,
    },
    "& svg": { width: "14px", height: "14px", flexShrink: 0, color: tokens.colorNeutralForeground3 },
  },
  paletteText: {
    flex: 1,
    minWidth: 0,
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
    display: "flex",
    alignItems: "center",
    gap: "6px",
  },
  kbd: {
    padding: "1px 6px",
    borderRadius: "5px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    color: tokens.colorNeutralForeground3,
    fontFamily: tokens.fontFamilyBase,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontVariantNumeric: "tabular-nums",
    flexShrink: 0,
    "@media (max-width: 820px)": { display: "none" },
  },
  rightCluster: {
    display: "flex",
    alignItems: "center",
    gap: "6px",
    justifySelf: "end",
  },
  actions: {
    display: "flex",
    alignItems: "center",
    gap: "3px",
    padding: "2px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground2,
    border: "1px solid " + tokens.colorNeutralStroke3,
  },
  iconButton: {
    minWidth: "28px",
    minHeight: "26px",
    paddingInline: "7px",
    borderRadius: "6px",
  },
  liveQueueBtn: {
    minHeight: "26px",
    paddingInline: "9px",
    borderRadius: "6px",
    gap: "6px",
    fontSize: tokens.fontSizeBase200,
    fontVariantNumeric: "tabular-nums",
    color: tokens.colorBrandForeground1,
    backgroundColor: tokens.colorBrandBackground2,
  },
  iconWrap: { position: "relative", display: "grid", placeItems: "center", width: "16px", height: "16px" },
  badge: {
    position: "absolute",
    top: "-6px",
    right: "-8px",
    minWidth: "16px",
    minHeight: "16px",
    paddingInline: "4px",
    paddingBlock: "0px",
    pointerEvents: "none",
  },
  windowControls: {
    display: "flex",
    alignSelf: "stretch",
    height: "48px",
    marginBlock: "-7px",
    marginInlineStart: "4px",
    marginInlineEnd: "-14px",
    borderLeft: "1px solid " + tokens.colorNeutralStroke3,
  },
});

const DEVICE_TAB_LABELS: Record<DeviceTab, string> = {
  overview: "概览",
  sync: "项目同步",
  files: "文件管理",
  terminal: "远程终端",
};

interface Props {
  target: NavTarget;
  activeDeviceKey: string;
  deviceTab: DeviceTab;
  pendingCount: number;
  queueCount: number;
  onQueue: () => void;
  onReceive: () => void;
  onCommandPalette: () => void;
}

export default function AppHeader({
  target, activeDeviceKey, deviceTab, pendingCount, queueCount, onQueue, onReceive, onCommandPalette,
}: Props) {
  const styles = useStyles();
  const state = useAppSelector((s) => ({
    platform: s.platform,
    devices: s.devices,
    connections: s.connections,
    peer: s.peer,
    busy: s.busy,
    receiving: s.receiving,
    progress: s.progress,
    file_transfer: s.file_transfer,
  }), shallowEqual);
  const { mode, toggleMode } = useShell();
  const devices = useMemo(() => buildDeviceViews(state), [state.devices, state.connections, state.peer]);
  const focusedDevice = target === "device"
    ? devices.find((d) => d.key === activeDeviceKey) || null
    : devices.find((d) => d.activePeer) || null;

  const desktopWindow = typeof window !== "undefined"
    ? window as Window & { go?: { main?: { App?: unknown } }; runtime?: { WindowMinimise?: () => void } }
    : null;
  const canControlWindow = !!desktopWindow?.runtime?.WindowMinimise;
  const desktop = !!desktopWindow?.go?.main?.App || canControlWindow;
  const isMac = state.platform === "darwin" || (typeof navigator !== "undefined" && /Mac/i.test(navigator.platform || navigator.userAgent));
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
    if (isMac || (event.target as HTMLElement | null)?.closest("button, input, a")) return;
    toggleMaximise();
  }

  const transferring = state.busy || state.receiving || state.file_transfer.active;
  const progressPct = state.file_transfer.active && state.file_transfer.file_total > 0
    ? Math.round((state.file_transfer.file_done / state.file_transfer.file_total) * 100)
    : percentOf(state.progress);
  const speed = state.file_transfer.active ? state.file_transfer.speed : state.progress.speed;

  return (
    <header className={mergeClasses(styles.root, "app-header")} onDoubleClick={onDoubleClick}>
      <div className={styles.brand}>
        <div className={styles.mark}><FolderSync24Regular /></div>
        <span className={styles.name}>GeneralStore</span>
      </div>

      <div className={styles.centerWrap}>
        <button
          type="button"
          className={styles.paletteTrigger}
          onClick={onCommandPalette}
          aria-label="打开命令面板"
          title={isMac ? "快速搜索设备、工作区或操作 (⌘K)" : "快速搜索设备、工作区或操作 (Ctrl+K)"}
        >
          <Search24Regular />
          <span className={styles.paletteText}>
            {focusedDevice ? (
              <>
                <PresenceDot tone={devicePresenceTone(focusedDevice)} size="sm" />
                <span>{focusedDevice.name}</span>
                {target === "device" ? <span style={{ opacity: 0.65 }}>· {DEVICE_TAB_LABELS[deviceTab]}</span> : null}
              </>
            ) : (
              <span>搜索设备、切换页面或运行操作…</span>
            )}
          </span>
          <span className={styles.kbd}>{isMac ? "⌘ K" : "Ctrl K"}</span>
        </button>
      </div>

      <div className={styles.rightCluster}>
        <div className={styles.actions}>
          <Tooltip content={pendingCount > 0 ? `${pendingCount} 项待审批请求` : "接收审批"} relationship="label">
            <Button
              className={styles.iconButton}
              appearance="subtle"
              size="small"
              icon={
                <span className={styles.iconWrap}>
                  <MailInbox24Regular />
                  {pendingCount > 0 ? (
                    <Badge density="compact" className={styles.badge} appearance="filled" color="danger" size="small">
                      {pendingCount}
                    </Badge>
                  ) : null}
                </span>
              }
              onClick={onReceive}
              aria-label="接收审批"
            />
          </Tooltip>

          <Tooltip content="传输队列" relationship="label">
            {transferring ? (
              <Button
                className={styles.liveQueueBtn}
                appearance="subtle"
                size="small"
                icon={<DocumentQueue24Regular />}
                onClick={onQueue}
                aria-label="传输队列"
              >
                {progressPct !== undefined ? `${Math.round(progressPct)}%` : "传输中"}
                {speed > 0 ? ` · ${formatBytes(speed)}/s` : ""}
              </Button>
            ) : (
              <Button
                className={styles.iconButton}
                appearance="subtle"
                size="small"
                icon={
                  <span className={styles.iconWrap}>
                    <DocumentQueue24Regular />
                    {queueCount > 0 ? (
                      <Badge density="compact" className={styles.badge} appearance="filled" color="brand" size="small">
                        {queueCount}
                      </Badge>
                    ) : null}
                  </span>
                }
                onClick={onQueue}
                aria-label="传输队列"
              />
            )}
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

        {desktop && !isMac ? (
          <div className={styles.windowControls}>
            <WindowControl icon={<Subtract24Regular />} title="最小化" aria-label="最小化" onClick={() => { if (canControlWindow) WindowMinimise(); }} />
            <WindowControl icon={maximised ? <SquareMultiple24Regular /> : <Square24Regular />} title={maximised ? "还原" : "最大化"} aria-label={maximised ? "还原" : "最大化"} onClick={toggleMaximise} />
            <WindowControl close icon={<Dismiss24Regular />} title="关闭" aria-label="关闭" onClick={() => { if (canControlWindow) Quit(); }} />
          </div>
        ) : null}
      </div>
    </header>
  );
}
