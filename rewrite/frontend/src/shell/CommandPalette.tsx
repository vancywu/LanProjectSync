import { useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { Dialog, DialogBody, DialogSurface, Input, Text, makeStyles, mergeClasses, tokens } from "@/ui/fluent";
import {
  Add24Regular,
  ArrowDownload24Regular,
  ArrowSync24Regular,
  Bot24Regular,
  Copy24Regular,
  Desktop24Regular,
  DocumentEdit24Regular,
  DocumentQueue24Regular,
  FolderOpen24Regular,
  Globe24Regular,
  History24Regular,
  Home24Regular,
  Search24Regular,
  Settings24Regular,
  WeatherMoon24Regular,
  WeatherSunny24Regular,
  WindowConsole20Regular,
} from "@fluentui/react-icons";
import { useAppState, runCommand } from "@/app/state";
import { useShell } from "@/app/AppProvider";
import { copyText } from "@/lib/clipboard";
import { buildDeviceViews, devicePresenceTone, deviceStatusLabel } from "@/lib/devices";
import PresenceDot from "@/ui/PresenceDot";
import type { DeviceTab, NavTarget } from "@/types";

const useStyles = makeStyles({
  surface: {
    width: "min(560px, calc(100vw - 32px))",
    maxWidth: "560px",
    padding: 0,
    borderRadius: "12px",
    border: "1px solid " + tokens.colorNeutralStroke2,
    boxShadow: "var(--gs-dialog-shadow)",
    overflow: "hidden",
    alignSelf: "start",
    marginTop: "min(11vh, 88px)",
  },
  body: {
    display: "flex",
    flexDirection: "column",
    gap: 0,
    padding: 0,
    margin: 0,
  },
  searchWrap: {
    display: "flex",
    alignItems: "center",
    gap: "8px",
    padding: "10px 12px",
    borderBottom: "1px solid " + tokens.colorNeutralStroke2,
    backgroundColor: tokens.colorNeutralBackground1,
  },
  searchInput: {
    flex: 1,
    border: "none",
    backgroundColor: "transparent",
    "&::after": { display: "none" },
  },
  list: {
    maxHeight: "360px",
    overflowY: "auto",
    padding: "6px",
    display: "grid",
    gap: "2px",
  },
  group: {
    padding: "6px 10px 3px",
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
    fontWeight: tokens.fontWeightSemibold,
    color: tokens.colorNeutralForeground3,
    letterSpacing: "0.04em",
  },
  row: {
    display: "flex",
    alignItems: "center",
    gap: "10px",
    width: "100%",
    padding: "7px 10px",
    border: "1px solid transparent",
    borderRadius: "8px",
    backgroundColor: "transparent",
    color: tokens.colorNeutralForeground1,
    cursor: "pointer",
    textAlign: "left",
    ":hover": { backgroundColor: tokens.colorNeutralBackground2 },
  },
  rowActive: {
    backgroundColor: tokens.colorBrandBackground2,
    border: "1px solid " + tokens.colorBrandStroke2,
    color: tokens.colorBrandForeground1,
  },
  icon: {
    width: "26px",
    height: "26px",
    borderRadius: "7px",
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground2,
    display: "grid",
    placeItems: "center",
    flexShrink: 0,
    "& svg": { width: "15px", height: "15px" },
  },
  copy: { flex: 1, minWidth: 0, display: "grid", gap: "1px" },
  title: { fontSize: tokens.fontSizeBase300, fontWeight: tokens.fontWeightSemibold, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  sub: { fontSize: tokens.fontSizeBase100, lineHeight: tokens.lineHeightBase100, color: tokens.colorNeutralForeground3, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" },
  empty: { padding: "24px", textAlign: "center", color: tokens.colorNeutralForeground3, fontSize: tokens.fontSizeBase200 },
  footer: {
    display: "flex",
    alignItems: "center",
    gap: "12px",
    padding: "7px 12px",
    borderTop: "1px solid " + tokens.colorNeutralStroke3,
    backgroundColor: tokens.colorNeutralBackground2,
    color: tokens.colorNeutralForeground3,
    fontSize: tokens.fontSizeBase100,
    lineHeight: tokens.lineHeightBase100,
  },
});

interface PaletteCommand {
  id: string;
  group: string;
  title: string;
  subtitle?: string;
  keywords: string;
  icon: ReactNode;
  run: () => void;
}

interface Props {
  open: boolean;
  onClose: () => void;
  activeDeviceKey: string;
  onSelectGlobal: (target: Exclude<NavTarget, "device">) => void;
  onSelectDevice: (deviceKey: string, tab?: DeviceTab) => void;
  onAddDevice: () => void;
  onQueue: () => void;
  onHosted: () => void;
}

export default function CommandPalette({
  open, onClose, activeDeviceKey, onSelectGlobal, onSelectDevice, onAddDevice, onQueue, onHosted,
}: Props) {
  const styles = useStyles();
  const state = useAppState();
  const { mode, toggleMode, notify } = useShell();
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);

  const devices = useMemo(() => buildDeviceViews(state), [state]);
  const focusedDevice = devices.find((d) => d.key === activeDeviceKey) || devices.find((d) => d.activePeer) || null;

  const commands = useMemo<PaletteCommand[]>(() => {
    const items: PaletteCommand[] = [];

    for (const device of devices) {
      items.push({
        id: "dev-" + device.key,
        group: "协作设备",
        title: device.name,
        subtitle: `${device.address || "已连接"} · ${deviceStatusLabel(device)}`,
        keywords: `${device.name} ${device.address} 设备`,
        icon: <PresenceDot tone={devicePresenceTone(device)} size="md" />,
        run: () => onSelectDevice(device.key),
      });
    }

    if (focusedDevice) {
      items.push(
        {
          id: "ctx-overview",
          group: `当前设备 · ${focusedDevice.name}`,
          title: `${focusedDevice.name} · 设备概览`,
          subtitle: "查看实时 CPU/内存/磁盘指标与共享项目",
          keywords: "概览 状态 指标 监控 overview",
          icon: <Desktop24Regular />,
          run: () => onSelectDevice(focusedDevice.key, "overview"),
        },
        {
          id: "ctx-sync",
          group: `当前设备 · ${focusedDevice.name}`,
          title: `${focusedDevice.name} · 项目同步`,
          subtitle: "对比差异与自动同步配置",
          keywords: "同步 sync 项目 推送 拉取",
          icon: <ArrowSync24Regular />,
          run: () => onSelectDevice(focusedDevice.key, "sync"),
        },
        {
          id: "ctx-files",
          group: `当前设备 · ${focusedDevice.name}`,
          title: `${focusedDevice.name} · 文件管理`,
          subtitle: "双栏浏览、上传下载与文本编辑",
          keywords: "文件 files 上传 下载 目录",
          icon: <FolderOpen24Regular />,
          run: () => onSelectDevice(focusedDevice.key, "files"),
        },
        {
          id: "ctx-terminal",
          group: `当前设备 · ${focusedDevice.name}`,
          title: `${focusedDevice.name} · 远程终端`,
          subtitle: "打开或管理远程 PowerShell / CMD",
          keywords: "终端 terminal shell powershell",
          icon: <WindowConsole20Regular />,
          run: () => onSelectDevice(focusedDevice.key, "terminal"),
        },
      );
    }

    items.push(
      { id: "nav-overview", group: "页面导航", title: "设备总览", subtitle: "查看所有局域网与异地设备", keywords: "设备总览 首页 home overview", icon: <Home24Regular />, run: () => onSelectGlobal("overview") },
      { id: "nav-papilot", group: "页面导航", title: "论文写作", subtitle: "打开本机 LaTeX 写作工作区", keywords: "论文 写作 latex tex papilot", icon: <DocumentEdit24Regular />, run: () => onSelectGlobal("papilot") },
      { id: "nav-assistant", group: "页面导航", title: "智能助手", subtitle: "DeepSeek Harness 工作台与本机项目助手", keywords: "对话 AI assistant harness 智能助手 AI 工作台", icon: <Bot24Regular />, run: () => onSelectGlobal("assistant") },
      { id: "nav-receive", group: "页面导航", title: "接收审批", subtitle: "处理同步请求与终端访问申请", keywords: "接收 审批 inbox receive", icon: <ArrowDownload24Regular />, run: () => onSelectGlobal("receive") },
      { id: "nav-history", group: "页面导航", title: "传输历史", subtitle: "历史记录、断点续传、冲突与备份", keywords: "历史 记录 备份 history", icon: <History24Regular />, run: () => onSelectGlobal("history") },
      { id: "nav-netbird", group: "页面导航", title: "异地组网", subtitle: "管理 NetBird 加密隧道", keywords: "异地组网 netbird vpn", icon: <Globe24Regular />, run: () => onSelectGlobal("netbird") },
      { id: "nav-settings", group: "页面导航", title: "软件设置", subtitle: "设备身份、项目、权限与终端外观", keywords: "设置 偏好 settings", icon: <Settings24Regular />, run: () => onSelectGlobal("settings") },
      { id: "act-add", group: "快捷操作", title: "添加协作设备", subtitle: "输入 IP 与端口手动连接", keywords: "添加 设备 连接 ip", icon: <Add24Regular />, run: onAddDevice },
      { id: "act-queue", group: "快捷操作", title: "打开传输队列", subtitle: "查看网络传输与文件队列进度", keywords: "队列 传输 queue", icon: <DocumentQueue24Regular />, run: onQueue },
      { id: "act-hosted", group: "快捷操作", title: "本机托管终端", subtitle: "管理对端接入本机的终端会话与授权", keywords: "托管 终端 授权 hosted", icon: <WindowConsole20Regular />, run: onHosted },
      {
        id: "act-copy-code",
        group: "快捷操作",
        title: "复制本机配对码",
        subtitle: "便于其他设备首次配对本机",
        keywords: "配对码 复制 copy code",
        icon: <Copy24Regular />,
        run: () => {
          void copyText(state.code).then((ok) => {
            if (ok) notify("配对码已复制", "success");
            else void runCommand({ action: "copy-code" });
          });
        },
      },
      {
        id: "act-theme",
        group: "快捷操作",
        title: mode === "dark" ? "切换到浅色主题" : "切换到深色主题",
        subtitle: "切换外观主题",
        keywords: "主题 深色 浅色 theme dark light",
        icon: mode === "dark" ? <WeatherSunny24Regular /> : <WeatherMoon24Regular />,
        run: toggleMode,
      },
    );

    return items;
  }, [devices, focusedDevice, mode, notify, onAddDevice, onHosted, onQueue, onSelectDevice, onSelectGlobal, state.code, toggleMode]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return commands;
    return commands.filter((cmd) => `${cmd.title} ${cmd.subtitle || ""} ${cmd.keywords}`.toLowerCase().includes(q));
  }, [commands, query]);

  useEffect(() => {
    if (open) {
      setQuery("");
      setIndex(0);
    }
  }, [open]);

  useEffect(() => {
    if (index >= filtered.length) setIndex(0);
  }, [filtered.length, index]);

  function execute(cmd: PaletteCommand | undefined) {
    if (!cmd) return;
    onClose();
    cmd.run();
  }

  let lastGroup = "";

  return (
    <Dialog open={open} onOpenChange={(_, data) => { if (!data.open) onClose(); }}>
      <DialogSurface className={styles.surface}>
        <DialogBody className={styles.body}>
          <div className={styles.searchWrap}>
            <Search24Regular style={{ color: tokens.colorNeutralForeground3, width: 18, height: 18 }} />
            <Input
              autoFocus
              className={styles.searchInput}
              appearance="underline"
              value={query}
              placeholder="输入设备名、页面或快捷操作…"
              aria-label="命令面板搜索"
              onChange={(_, data) => { setQuery(data.value); setIndex(0); }}
              onKeyDown={(event) => {
                if (event.key === "ArrowDown") {
                  event.preventDefault();
                  setIndex((i) => filtered.length ? (i + 1) % filtered.length : 0);
                } else if (event.key === "ArrowUp") {
                  event.preventDefault();
                  setIndex((i) => filtered.length ? (i - 1 + filtered.length) % filtered.length : 0);
                } else if (event.key === "Enter") {
                  event.preventDefault();
                  execute(filtered[index]);
                } else if (event.key === "Escape") {
                  event.preventDefault();
                  onClose();
                }
              }}
            />
          </div>

          <div className={mergeClasses(styles.list, "stable-scroll")} role="listbox" aria-label="命令列表">
            {filtered.length === 0 ? (
              <div className={styles.empty}>没有匹配的设备或命令</div>
            ) : filtered.map((cmd, idx) => {
              const showGroup = cmd.group !== lastGroup;
              lastGroup = cmd.group;
              return (
                <div key={cmd.id}>
                  {showGroup ? <div className={styles.group}>{cmd.group}</div> : null}
                  <button
                    type="button"
                    role="option"
                    aria-selected={idx === index}
                    className={mergeClasses(styles.row, idx === index && styles.rowActive)}
                    onMouseEnter={() => setIndex(idx)}
                    onClick={() => execute(cmd)}
                  >
                    <span className={styles.icon}>{cmd.icon}</span>
                    <span className={styles.copy}>
                      <Text className={styles.title}>{cmd.title}</Text>
                      {cmd.subtitle ? <Text className={styles.sub}>{cmd.subtitle}</Text> : null}
                    </span>
                  </button>
                </div>
              );
            })}
          </div>

          <div className={styles.footer}>
            <span>↑↓ 选择</span>
            <span>Enter 确认</span>
            <span>Esc 关闭</span>
          </div>
        </DialogBody>
      </DialogSurface>
    </Dialog>
  );
}
