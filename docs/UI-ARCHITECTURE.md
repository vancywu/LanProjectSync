# 工作台与终端架构

本文说明 xTerminal 风格工作台的代码边界。协议、同步与事务模型仍以 [ARCHITECTURE.md](ARCHITECTURE.md) 为准。

## 1. 前端分层

```text
App.vue
  ├─ shell/AppHeader.vue        无边框窗口工具条 + 工作区标签 + 窗口控制
  ├─ shell/SideRail.vue         全局导航（主机/终端/同步/文件/历史）
  ├─ shell/HostSidebar.vue      全部主机 / 收藏
  ├─ shell/StatusBar.vue        本机身份、在线数、传输状态、版本
  ├─ shell/CommandPalette.vue   Ctrl+K 命令面板（Teleport）
  ├─ shell/SettingsSheet.vue    系统配置（Teleport）
  ├─ workspace/ConnectionCenter.vue
  ├─ workspace/TerminalWorkspace.vue
  │    ├─ workspace/TerminalPane.vue     一个 xterm 会话
  │    ├─ workspace/QuickCommands.vue    快捷命令 dock
  │    └─ workspace/MonitorDock.vue      主机监控 dock
  └─ pages/*                    现有同步/文件/历史/接收页面（跟随主题）
```

- `composables/useApp.ts`：沿用原有同步状态、动作、评审弹窗、设置。
- `composables/useWorkspace.ts`：新增工作区模型，管理标签、终端窗格、权限、快捷键设置、快捷命令。
- `components/AppIcon.vue`：Lucide 图标映射，禁止再手写 SVG。
- `components/ContextMenu.vue`：Teleport 到 body、自动翻转/夹取的统一右键菜单。

## 2. 工作区模型
```ts
type WorkspaceTab = {
  id: string;
  kind: "center" | "terminal" | "files" | "sync" | "history" | "settings" | "receive";
  title: string;
  host?: HostRef;          // 终端标签的目标主机
  panes: Pane[];           // 1–4 个终端窗格
  activePane: string;
  layout: "row" | "column";
  ratio: number;
  status: "idle" | "requesting" | "waiting" | "rejected" | "ready" | "error";
  message: string;
};
```

- 连接中心是固定标签，不可关闭。
- 文件/同步/历史/接收为单例标签；终端按主机复用，再次点击主机只聚焦，不重复创建 ConPTY。
- `openTerminal` 用 `opening` 集合防并发；`addPane` 用 `paneBusy` 防同一标签并发创建；权限通过后缓存在 `approved`。
- 关闭标签会调用对端 `end` 结束会话；关闭窗格后若为空则关闭标签。
- 终端标签上限 8，单标签窗格上限 4。

## 3. 终端数据流

```text
TerminalPane (xterm)
  ├─ attach: POST /terminal {op:poll, snapshot:true}
  ├─ 输出: 轮询 /terminal {op:poll, offset, snapshot:false}
  │        服务端 long-poll 最长 12s，无输出时挂起
  ├─ 输入: 12ms 合并 → base64 → /terminal {op:input}
  ├─ 尺寸: debounce 120ms → /terminal {op:resize}
  ├─ 断线: 同一 sessionId 自动重试，snapshot 重绘；对端 shell 不销毁
  ├─ 复制/粘贴: 原生 copy/paste 捕获 + Ctrl+C/V + 右键菜单；多行粘贴确认
  └─ 结束: state != running → “新建会话”
```

- 服务端为每个会话保留 1 MiB 环形输出和屏幕仿真器；快照用仿真器重绘，不依赖环形缓冲大小。控制连接断开只停止消费，不影响对端进程。
- 输入合并在 `TerminalPane.queueInput`；单批最多 16 KiB，避免每次按键一个 HTTPS 请求。
- 字体/主题变化会更新 xterm options 并重新 fit；WebGL 上下文失败时回退默认渲染。

## 4. 权限与多主机

后端 `terminal.go`：

- `Terminal(host, cmd)` 的 `host` 可以是 peer ID、地址或空（当前同步对端）。
- `terminalPeerFor` 按主机建立独立的 control client，并缓存 peer ID/address 到同一 `terminalPeer`。
- `HostMetrics(host)` 与 `PingHost(host)` 复用该连接。
- `terminalPeerJanitor` 每 2 分钟回收空闲 20 分钟或超过 16 个的控制连接。
- `vault.Get(pin)` 仍按 TLS 指纹保存终端 secret；对端授权仍然是一次性审批、长期记住。

新增路由（均在既有 HMAC/TLS 鉴权之后）：

| 路由 | 方法 | 说明 |
|---|---|---|
| `/ping` | GET | 控制面 RTT，用于连接中心延迟 |
| `/metrics` | GET | 只读主机快照；由 `hostinfo.Snapshot` 提供 |
| `/terminal` | POST | 原有终端会话/授权 |

## 4.1 文件工作区

`pages/FilesPage.vue` 是资源管理器式的双栏：

- 左导航：快速访问（本机项目）、此电脑（磁盘/主目录）、对端共享项目。
- 每栏：后退/前进/上一级/刷新、可横向滚动的面包屑、图标平铺视图、底部计数与路径。
- 命令栏：新建、剪切、复制、粘贴、重命名、删除、上传、下载、同步此目录、终端；搜索框作用于当前活动栏。
- 交互：单击选中、Shift 连选、Ctrl 多选、双击打开、右键菜单、拖拽到目录/空白、F2 重命名、Delete 删除、Ctrl+A/C/X/V、Enter 打开、Backspace 上一级。
- 传输：队列 dock 显示待处理/进行中/完成/失败；支持暂停、继续、取消和清理。
- 对端面板顶部显示“完全控制”；已配对设备在共享项目根内拥有写入、重命名、删除权限。服务端只允许操作共享根内的相对路径，根外路径不可达。

## 5. 监控采集

`internal/hostinfo` 使用 gopsutil：

- 主机信息/CPU 型号/总内存缓存 30 秒；
- 进程表缓存 8 秒，只保留 40 条，且仅前 12 条读取用户名/命令行；
- CPU/内存/网络每次调用采样；
- 磁盘分区/容量每次读取，读写速率用前后计数差；
- 首次进程表约 2.9 秒，之后 25–38 毫秒；应用启动时后台预热一次。

前端 `MonitorDock`：

- 前台 4 秒轮询，后台 12 秒；
- 连续失败 3 次暂停，15 秒后重试；
- 历史 sparkline 只保留 40 个点；
- 关闭 dock 即停止定时器。

## 6. 无边框窗口

`main.go`：

```go
Frameless: true
Title: ""
Windows: &windows.Options{Theme: windows.Dark, DisableWindowIcon: true}
```

`AppHeader`：

- `--wails-draggable: drag` 设置在 header；
- 按钮/输入/右侧区域设置 `no-drag`；
- 双击 header 空白切换最大化；
- 右侧自绘最小化、最大化/还原、关闭，调用 Wails runtime；
- 浏览器模式（`--web`/`--serve`）检测不到 `window.runtime` 时隐藏窗口按钮。

## 7. 主题与图标

- 默认浅色；`data-theme="light|dark"` 作用于 `<html>`，持久化在 `lps.theme`，标题栏一键切换。
- 颜色统一走 `style.css` 的语义 token（`--bg/--surface/--line/--text/--muted/--accent/--selected`），组件不直接写死主题色。
- 终端主题在 `composables/terminalThemes.ts`（6 套，含 16 色 ANSI）；切换界面深浅时默认终端主题联动。
- 字体：全局基础字号 15px；终端默认 16px，可在设置中调整。
- 所有界面图标来自 `lucide-vue-next`；`public/icons` 仅保留旧页面仍在使用的静态图标。
- 不引入渐变 Logo、backdrop blur、装饰动画；只保留功能性 spinner。

## 8. 资源边界

见 [PERFORMANCE.md](PERFORMANCE.md)。关键项：终端 8 标签 × 4 窗格、1 MiB 输出环、5000 行 scrollback、监控 4/12 秒、控制连接 16 个、状态事件 250ms。
