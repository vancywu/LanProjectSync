import { useMemo } from "react";
import { Badge, Button, Text, Tooltip, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import {
  Add20Regular,
  ArrowDownload24Regular,
  BookOpen24Regular,
  Desktop20Regular,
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
import { buildDeviceViews, devicePresenceTone, deviceStatusLabel } from "@/lib/devices";
import PresenceDot from "@/ui/PresenceDot";
import type { NavTarget } from "@/types";

const useStyles = makeStyles({
  root: {
    width: "236px",
    flex: "0 0 236px",
    height: "100%",
    zIndex: 2,
    padding: "10px 8px 10px",
    borderRight: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
    display: "flex",
    flexDirection: "column",
    gap: "6px",
    overflowY: "auto",
    overflowX: "hidden",
    boxSizing: "border-box",
    transitionProperty: "width, flex-basis",
    transitionDuration: "160ms",
    transitionTimingFunction: "cubic-bezier(0.2, 0.8, 0.2, 1)",
  },
  rootCollapsed: {
    width: "58px",
    flex: "0 0 58px",
    padding: "10px 6px",
  },
  navigation: { display: "flex", flexDirection: "column", gap: "2px", minWidth: 0, flex: 1 },
  topRow: {
    display: "flex",
    alignItems: "center",
    gap: "4px",
    minWidth: 0,
  },
  collapseBtn: {
    minWidth: "28px",
    width: "28px",
    height: "28px",
    padding: 0,
    flexShrink: 0,
    color: tokens.colorNeutralForeground3,
  },
  sectionHead: {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    padding: "8px 8px 3px",
    minHeight: "26px",
  },
  sectionLabel: {
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontWeight: tokens.fontWeightSemibold,
    letterSpacing: "0.05em",
    textTransform: "uppercase",
    whiteSpace: "nowrap",
    overflow: "hidden",
  },
  addDeviceBtn: {
    minWidth: "22px",
    width: "22px",
    minHeight: "22px",
    height: "22px",
    padding: 0,
    borderRadius: "6px",
    color: tokens.colorNeutralForeground3,
  },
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
      backgroundColor: tokens.colorNeutralBackground2,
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
  itemCollapsed: {
    justifyContent: "center",
    paddingInline: 0,
  },
  itemText: { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis", minWidth: 0 },
  trailing: { marginInlineStart: "auto", flexShrink: 0 },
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
    minWidth: 0,
    maxHeight: "230px",
    overflowY: "auto",
  },
  deviceEmpty: {
    padding: "6px 10px",
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    color: tokens.colorNeutralForeground3,
  },
  divider: { height: "1px", margin: "6px 8px", backgroundColor: tokens.colorNeutralStroke3 },
  footerSection: {
    display: "flex",
    flexDirection: "column",
    gap: "4px",
    minWidth: 0,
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
    backgroundColor: tokens.colorNeutralBackground2,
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
  hostCardCollapsed: {
    justifyContent: "center",
    padding: "6px",
  },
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
  collapsed: boolean;
  onToggleCollapse: () => void;
  onSelect: (target: NavTarget) => void;
  onSelectDevice: (deviceKey: string) => void;
  onAddDevice: () => void;
  onOpenHostIdentity: () => void;
}

export default function SideRail({
  active, activeDeviceKey, pending, historyBadge, collapsed, onToggleCollapse,
  onSelect, onSelectDevice, onAddDevice, onOpenHostIdentity,
}: Props) {
  const styles = useStyles();
  const state = useAppSelector((s) => ({
    devices: s.devices,
    connections: s.connections,
    peer: s.peer,
    name: s.name,
    port: s.port,
    netbirdActive: s.netbird.active,
    ayakaleafRunning: s.ayakaleaf.running,
  }), shallowEqual);
  const devices = useMemo(() => buildDeviceViews(state), [state.devices, state.connections, state.peer]);

  function navItem(value: Exclude<NavTarget, "device">, label: string, icon: ReactElement, badge?: number, dot?: boolean) {
    const isCurrent = active === value;
    const button = (
      <Button
        type="button"
        key={value}
        appearance="transparent"
        icon={icon}
        onClick={() => onSelect(value)}
        className={mergeClasses(styles.item, collapsed && styles.itemCollapsed)}
        aria-label={label}
        aria-current={isCurrent ? "page" : undefined}
        title={collapsed ? label : undefined}
      >
        {!collapsed ? (
          <>
            <span className={styles.itemText}>{label}</span>
            {badge ? (
              <Badge density="compact" className={styles.trailing} size="small" appearance="filled" color={value === "receive" ? "danger" : "warning"}>
                {badge}
              </Badge>
            ) : dot ? (
              <span className={styles.trailing}><PresenceDot tone="online" size="sm" /></span>
            ) : null}
          </>
        ) : null}
      </Button>
    );
    return collapsed ? <Tooltip key={value} content={label} relationship="label" positioning="after">{button}</Tooltip> : button;
  }

  return (
    <aside className={mergeClasses(styles.root, collapsed && styles.rootCollapsed, "stable-scroll")}>
      <nav className={styles.navigation} aria-label="主导航">
        <div className={styles.topRow}>
          <div style={{ flex: 1, minWidth: 0 }}>
            {navItem("overview", "设备总览", <Home24Regular />)}
          </div>
          {!collapsed ? (
            <Tooltip content="收起导航栏" relationship="label">
              <Button
                type="button"
                appearance="subtle"
                size="small"
                className={styles.collapseBtn}
                icon={<PanelLeftContract20Regular />}
                onClick={onToggleCollapse}
                aria-label="收起导航栏"
              />
            </Tooltip>
          ) : null}
        </div>
        {collapsed ? (
          <Tooltip content="展开导航栏" relationship="label" positioning="after">
            <Button
              type="button"
              appearance="subtle"
              size="small"
              className={styles.item}
              style={{ justifyContent: "center", paddingInline: 0 }}
              icon={<PanelLeftExpand20Regular />}
              onClick={onToggleCollapse}
              aria-label="展开导航栏"
            />
          </Tooltip>
        ) : null}

        {!collapsed ? (
          <div className={styles.sectionHead}>
            <span className={styles.sectionLabel}>协作设备</span>
            <Tooltip content="添加设备" relationship="label">
              <Button
                type="button"
                size="small"
                appearance="subtle"
                className={styles.addDeviceBtn}
                icon={<Add20Regular />}
                onClick={onAddDevice}
                aria-label="侧栏添加设备"
              />
            </Tooltip>
          </div>
        ) : <div className={styles.divider} role="separator" />}

        <div className={styles.deviceList}>
          {devices.length === 0 ? (
            !collapsed ? <div className={styles.deviceEmpty}>暂无设备 · 自动发现中</div> : null
          ) : devices.map((device) => {
            const isCurrent = active === "device" && activeDeviceKey === device.key;
            const statusHint = deviceStatusLabel(device);
            const btn = (
              <Button
                type="button"
                key={device.key}
                appearance="transparent"
                icon={collapsed ? <Desktop20Regular /> : <PresenceDot tone={devicePresenceTone(device)} size="sm" />}
                onClick={() => onSelectDevice(device.key)}
                className={mergeClasses(styles.item, collapsed && styles.itemCollapsed)}
                aria-label={device.name}
                aria-current={isCurrent ? "page" : undefined}
                title={collapsed ? `${device.name} · ${statusHint}` : undefined}
              >
                {!collapsed ? (
                  <>
                    <span className={styles.itemText}>{device.name}</span>
                    {device.activePeer ? <span className={styles.deviceTag}>当前</span> : null}
                  </>
                ) : null}
              </Button>
            );
            return collapsed
              ? <Tooltip key={device.key} content={`${device.name} · ${statusHint}`} relationship="label" positioning="after">{btn}</Tooltip>
              : btn;
          })}
        </div>

        <div className={styles.divider} role="separator" />
        {!collapsed ? (
          <div className={styles.sectionHead}><span className={styles.sectionLabel}>协作工具</span></div>
        ) : null}
        {navItem("receive", "接收审批", <ArrowDownload24Regular />, pending > 0 ? pending : undefined)}
        {navItem("history", "传输历史", <History24Regular />, historyBadge > 0 ? historyBadge : undefined)}
        {navItem("netbird", "异地组网", <Globe24Regular />, undefined, state.netbirdActive)}
        {navItem("ayakaleaf", "论文写作", <BookOpen24Regular />, undefined, state.ayakaleafRunning)}
      </nav>

      <div className={styles.footerSection}>
        <Tooltip content={`${state.name || "本机"} · 端口 :${state.port}（点击查看本机身份）`} relationship="label" positioning={collapsed ? "after" : "above"}>
          <button
            type="button"
            className={mergeClasses(styles.hostCard, collapsed && styles.hostCardCollapsed)}
            onClick={onOpenHostIdentity}
            aria-label="本机身份设置"
          >
            <span className={styles.hostIcon}><Laptop20Regular /></span>
            {!collapsed ? (
              <span className={styles.hostText}>
                <Text className={styles.hostName}>{state.name || "本机工作站"}</Text>
                <Text className={styles.hostSub}>{`本机服务 :${state.port}`}</Text>
              </span>
            ) : null}
          </button>
        </Tooltip>
        <nav aria-label="偏好设置">
          {navItem("settings", "软件设置", <Settings24Regular />)}
        </nav>
      </div>
    </aside>
  );
}
