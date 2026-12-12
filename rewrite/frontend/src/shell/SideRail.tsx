import { useMemo, useState } from "react";
import { Badge, Button, Text, Tooltip, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import {
  Add20Regular,
  ArrowDownload24Regular,
  Bot24Regular,
  DocumentEdit24Regular,
  Globe24Regular,
  History24Regular,
  Home24Regular,
  Laptop20Regular,
  PanelLeftContract20Regular,
  PanelLeftExpand20Regular,
  Settings24Regular,
} from "@fluentui/react-icons";
import type { ReactElement } from "react";
import { shallowEqual, useAppSelector } from "@/app/state";
import { STORAGE_KEYS } from "@/lib/constants";
import { buildDeviceViews, devicePresenceTone, deviceStatusLabel } from "@/lib/devices";
import PresenceDot from "@/ui/PresenceDot";
import type { NavTarget } from "@/types";

const useStyles = makeStyles({
  root: {
    width: "220px",
    flex: "0 0 auto",
    height: "100%",
    zIndex: 2,
    padding: "8px",
    borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground2,
    display: "flex",
    flexDirection: "column",
    gap: "8px",
  },
  rootCollapsed: { width: "64px" },
  navigation: {
    display: "flex",
    flexDirection: "column",
    gap: "8px",
    minHeight: 0,
    flex: 1,
  },
  navigationHead: { display: "flex", flexDirection: "row-reverse", alignItems: "center", gap: "4px", flexShrink: 0 },
  navigationHeadCollapsed: { flexDirection: "column", alignItems: "stretch" },
  overview: { flex: 1, minWidth: 0 },
  toggle: {
    alignSelf: "center",
    minWidth: "32px",
    width: "32px",
    height: "32px",
    color: tokens.colorNeutralForeground3,
  },
  deviceSection: { display: "flex", flexDirection: "column", minHeight: 0 },
  toolsSection: {
    display: "flex",
    flexDirection: "column",
    gap: "2px",
    flexShrink: 0,
    paddingTop: "6px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
  },
  sectionHead: {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    padding: "0 8px 4px 10px",
    minHeight: "28px",
    flexShrink: 0,
  },
  sectionHeadCollapsed: {
    justifyContent: "center",
    padding: "0 0 4px",
  },
  sectionLabel: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontWeight: tokens.fontWeightSemibold,
    whiteSpace: "nowrap",
  },
  addDeviceBtn: {
    minWidth: "24px",
    width: "24px",
    minHeight: "24px",
    padding: 0,
    color: tokens.colorNeutralForeground3,
  },
  addDeviceBtnCollapsed: { width: "100%", minHeight: "36px" },
  item: {
    position: "relative",
    display: "flex",
    alignItems: "center",
    justifyContent: "flex-start",
    gap: "10px",
    width: "100%",
    minWidth: 0,
    minHeight: "38px",
    paddingInline: "10px",
    borderRadius: "8px",
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase300,
    lineHeight: tokens.lineHeightBase300,
    backgroundColor: "transparent",
    boxSizing: "border-box",
    transitionDuration: "120ms",
    transitionProperty: "background-color, color",
    ":hover": {
      backgroundColor: tokens.colorNeutralBackground1Hover,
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
      left: "2px",
      top: "50%",
      transform: "translateY(-50%)",
      width: "3px",
      height: "16px",
      borderRadius: tokens.borderRadiusCircular,
      backgroundColor: tokens.colorBrandBackground,
    },
    "&:hover[aria-current='page']": {
      color: tokens.colorBrandForeground1,
      backgroundColor: tokens.colorBrandBackground2,
    },
    "& .fui-Button__icon": {
      width: "18px",
      height: "18px",
      marginInlineEnd: 0,
      flexShrink: 0,
      display: "flex",
      alignItems: "center",
      justifyContent: "center",
    },
    "& svg": { width: "18px", height: "18px" },
  },
  itemCollapsed: { justifyContent: "center", paddingInline: 0 },
  itemText: { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", minWidth: 0 },
  trailing: { marginInlineStart: "auto", flexShrink: 0 },
  trailingCollapsed: { position: "absolute", top: "2px", insetInlineEnd: "2px" },
  deviceIcon: {
    position: "relative",
    display: "grid",
    placeItems: "center",
    width: "22px",
    height: "22px",
    borderRadius: tokens.borderRadiusMedium,
    backgroundColor: tokens.colorNeutralBackground1,
    color: tokens.colorNeutralForeground2,
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
    flexShrink: 0,
  },
  devicePresence: { position: "absolute", bottom: "-1px", insetInlineEnd: "-1px" },
  deviceTag: {
    marginInlineStart: "auto",
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    padding: "1px 6px",
    borderRadius: "4px",
    backgroundColor: tokens.colorPaletteGreenBackground1,
    color: tokens.colorPaletteGreenForeground1,
    fontWeight: tokens.fontWeightSemibold,
    flexShrink: 0,
  },
  deviceList: {
    display: "flex",
    flexDirection: "column",
    gap: "2px",
    minHeight: 0,
    overflowY: "auto",
    padding: "2px 0",
    "& button:focus-visible": { outlineOffset: "-2px" },
  },
  deviceEmpty: {
    padding: "6px 10px",
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    color: tokens.colorNeutralForeground3,
  },
  footerSection: {
    display: "flex",
    flexDirection: "column",
    gap: "4px",
    flexShrink: 0,
    paddingTop: "8px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
  },
  hostCard: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    width: "100%",
    padding: "7px 8px",
    borderRadius: "8px",
    backgroundColor: tokens.colorNeutralBackground1,
    border: "1px solid " + tokens.colorNeutralStroke3,
    cursor: "pointer",
    textAlign: "left",
    minWidth: 0,
    transitionProperty: "background-color, border-color",
    transitionDuration: "120ms",
    ":hover": {
      backgroundColor: tokens.colorNeutralBackground1Hover,
      border: "1px solid " + tokens.colorNeutralStroke2,
    },
  },
  hostCardCollapsed: { justifyContent: "center", padding: "5px 0" },
  hostIcon: {
    width: "26px",
    height: "26px",
    borderRadius: "7px",
    backgroundColor: tokens.colorNeutralBackground1,
    color: tokens.colorBrandForeground1,
    border: "1px solid " + tokens.colorNeutralStroke2,
    display: "grid",
    placeItems: "center",
    flexShrink: 0,
    "& svg": { width: "15px", height: "15px" },
  },
  hostText: { display: "grid", minWidth: 0, gap: "1px", flex: 1 },
  hostName: {
    fontSize: tokens.fontSizeBase200,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground1,
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
  hostSub: {
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    color: tokens.colorNeutralForeground3,
    fontVariantNumeric: "tabular-nums",
    whiteSpace: "nowrap",
    overflow: "hidden",
    textOverflow: "ellipsis",
  },
});

interface Props {
  active: NavTarget;
  activeDeviceKey: string;
  pending: number;
  historyBadge: number;
  onSelect: (target: NavTarget) => void;
  onSelectDevice: (deviceKey: string) => void;
  onAddDevice: () => void;
  onOpenHostIdentity: () => void;
}

export default function SideRail({
  active, activeDeviceKey, pending, historyBadge,
  onSelect, onSelectDevice, onAddDevice, onOpenHostIdentity,
}: Props) {
  const styles = useStyles();
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem(STORAGE_KEYS.sidebarCollapsed) === "1");
  const toggleLabel = collapsed ? "展开侧边栏" : "收起侧边栏";
  const itemClassName = mergeClasses(styles.item, collapsed && styles.itemCollapsed);
  const trailingClassName = mergeClasses(styles.trailing, collapsed && styles.trailingCollapsed);
  const state = useAppSelector((s) => ({
    devices: s.devices,
    connections: s.connections,
    peer: s.peer,
    name: s.name,
    port: s.port,
    netbirdActive: s.netbird.active,
  }), shallowEqual);
  const devices = useMemo(() => buildDeviceViews(state), [state.devices, state.connections, state.peer]);

  function toggleSidebar() {
    const next = !collapsed;
    setCollapsed(next);
    localStorage.setItem(STORAGE_KEYS.sidebarCollapsed, next ? "1" : "0");
  }

  function navItem(value: Exclude<NavTarget, "device">, label: string, icon: ReactElement, badge = 0, dot = false) {
    const statusLabel = badge > 0 ? `${badge} 条${value === "receive" ? "待审批" : "待处理"}` : dot ? "组网已启动" : "";
    const button = (
      <Button
        type="button"
        appearance="transparent"
        icon={icon}
        onClick={() => onSelect(value)}
        className={itemClassName}
        aria-label={label}
        aria-description={statusLabel || undefined}
        aria-current={active === value ? "page" : undefined}
      >
        {!collapsed && <span className={styles.itemText}>{label}</span>}
        {badge > 0 ? (
          <Badge density="compact" className={trailingClassName} size="small" appearance="filled" color={value === "receive" ? "danger" : "warning"}>
            {collapsed && badge > 99 ? "99+" : badge}
          </Badge>
        ) : dot ? (
          <PresenceDot className={trailingClassName} tone="online" size="sm" />
        ) : null}
      </Button>
    );
    if (!collapsed) return button;

    return (
      <Tooltip content={statusLabel ? `${label} · ${statusLabel}` : label} relationship="inaccessible" positioning="after">
        {button}
      </Tooltip>
    );
  }

  return (
    <aside className={mergeClasses(styles.root, collapsed && styles.rootCollapsed)}>
      <nav id="side-rail-navigation" className={styles.navigation} aria-label="主导航">
        <div className={mergeClasses(styles.navigationHead, collapsed && styles.navigationHeadCollapsed)}>
          <Tooltip content={toggleLabel} relationship="label" positioning={collapsed ? "after" : "below"}>
            <Button
              type="button"
              size="small"
              appearance="subtle"
              className={styles.toggle}
              icon={collapsed ? <PanelLeftExpand20Regular /> : <PanelLeftContract20Regular />}
              onClick={toggleSidebar}
              aria-label={toggleLabel}
              aria-expanded={!collapsed}
              aria-controls="side-rail-navigation"
            />
          </Tooltip>
          <div className={styles.overview}>{navItem("overview", "设备总览", <Home24Regular />)}</div>
        </div>

        <div className={styles.deviceSection}>
          <div className={mergeClasses(styles.sectionHead, collapsed && styles.sectionHeadCollapsed)}>
            {!collapsed && <span className={styles.sectionLabel}>协作设备</span>}
            <Tooltip content="添加设备" relationship="label" positioning={collapsed ? "after" : "above"}>
              <Button
                type="button"
                size="small"
                appearance="subtle"
                className={mergeClasses(styles.addDeviceBtn, collapsed && styles.addDeviceBtnCollapsed)}
                icon={<Add20Regular />}
                onClick={onAddDevice}
                aria-label="侧栏添加设备"
              />
            </Tooltip>
          </div>
          <div className={styles.deviceList}>
            {devices.length === 0 && !collapsed && <div className={styles.deviceEmpty}>暂无设备 · 自动发现中</div>}
            {devices.map((device) => (
              <Tooltip
                key={device.key}
                content={`${device.name} · ${deviceStatusLabel(device)}`}
                relationship="description"
                positioning="after"
              >
                <Button
                  type="button"
                  appearance="transparent"
                  onClick={() => onSelectDevice(device.key)}
                  className={itemClassName}
                  aria-label={device.name}
                  aria-current={active === "device" && activeDeviceKey === device.key ? "page" : undefined}
                >
                  <span className={styles.deviceIcon} aria-hidden="true">
                    {Array.from(device.name)[0]}
                    <PresenceDot className={styles.devicePresence} tone={devicePresenceTone(device)} size="sm" />
                  </span>
                  {!collapsed && <span className={styles.itemText}>{device.name}</span>}
                  {!collapsed && device.activePeer && <span className={styles.deviceTag}>当前</span>}
                </Button>
              </Tooltip>
            ))}
          </div>
        </div>

        <div className={styles.toolsSection}>
          {!collapsed && <div className={styles.sectionHead}><span className={styles.sectionLabel}>工具</span></div>}
          {navItem("assistant", "AI 工作台", <Bot24Regular />)}
          {navItem("papilot", "论文写作", <DocumentEdit24Regular />)}
          {navItem("receive", "接收审批", <ArrowDownload24Regular />, pending)}
          {navItem("history", "传输历史", <History24Regular />, historyBadge)}
          {navItem("netbird", "异地组网", <Globe24Regular />, 0, state.netbirdActive)}
        </div>
      </nav>

      <div className={styles.footerSection}>
        <Tooltip content={`${state.name || "本机"} · 本机服务 :${state.port}`} relationship="description" positioning={collapsed ? "after" : "above"}>
          <button
            type="button"
            className={mergeClasses(styles.hostCard, collapsed && styles.hostCardCollapsed)}
            onClick={onOpenHostIdentity}
            aria-label="本机身份设置"
          >
            <span className={styles.hostIcon} aria-hidden="true"><Laptop20Regular /></span>
            {!collapsed && (
              <span className={styles.hostText}>
                <Text className={styles.hostName}>{state.name || "本机工作站"}</Text>
                <Text className={styles.hostSub}>{`本机服务 :${state.port}`}</Text>
              </span>
            )}
          </button>
        </Tooltip>
        <nav aria-label="偏好设置">
          {navItem("settings", "软件设置", <Settings24Regular />)}
        </nav>
      </div>
    </aside>
  );
}
