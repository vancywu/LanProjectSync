# 前端：Vue 到 React + Fluent UI 的完整迁移

## 结论

2026-10-30 完成。前端不再是 Vue 模板加自绘控件，而是 React 19 + Fluent UI React v9 的完整重写：外壳、页面、对话框、表单、图标、主题、终端和智能助手都使用 Fluent 组件与语义令牌。旧 Vue 源码在改造前完整备份到仓库外 `outputs/LanProjectSync/frontend-vue-backup`，只作对照，不参与构建。

## 技术选型

| 层 | 选择 | 说明 |
| --- | --- | --- |
| 框架 | React 19 + TypeScript 5.9 | Wails WebView2 内运行，无 SSR |
| 构建 | Vite 7 | `base: "./"`，产物由 Go embed 打进 EXE |
| 组件 | `@fluentui/react-components` 9.75 | Card、Button、Dialog、Drawer、Menu、Table、TabList、Field、MessageBar、Toast 等 |
| 样式 | Griffel `makeStyles` + `tokens` | 不引入 Tailwind/Radix/reka/lucide；只在 `global.css` 保留重置与滚动条 |
| 图标 | `@fluentui/react-icons` | 统一 20/24 px Regular；个别图标名与直觉不同（如 `MailInboxRegular`） |
| 主题 | `createLightTheme` / `createDarkTheme` | 品牌色阶写在 `src/theme.ts`；主按钮背景取 brand[70] 以满足白字 4.5:1 |
| 编辑器 | CodeMirror 6 | 只用于文本文件预览/编辑 |
| 终端 | xterm 6 + Fit/Search addon | WebGL 不启用，避免多窗格上下文上限 |

## 目录

```text
rewrite/frontend/src/
  App.tsx                 路由状态、审核弹窗自动打开、托管终端入口
  theme.ts                品牌色阶、明暗主题、字体
  api.ts                  Wails 绑定与浏览器 SSE 回退（与框架无关）
  app/                    AppProvider（主题/通知/确认）、state.ts 单仓库、review 上下文
  shell/                  AppHeader、SideRail、StatusBar、PairingDialog、TransferQueueDialog、HostedTerminalsDialog
  pages/                  HostOverview、SyncPage、FilesPage、ReceivePage、HistoryPage、NetworkPage、TerminalPage、AssistantPage、SettingsPage
  files/                  文件队列、图标、双栏浏览器、CodeMirror 封装
  terminal/               store、会话侧栏、xterm 窗格、主题、终端偏好
  review/                 ReviewDialog（预览/审批/分页/目录选择）
  lib/                    纯函数：格式化、状态映射、作业、网格、Markdown、进度
  e2e/                    Playwright 冒烟（Wails 桥接用桩）
```

## 界面尺度

所有非沉浸页面共用 `app/PageShell.tsx`：内容上限 1180 px、左右 32 px 留白、页面间距 16 px。沉浸工作区（文件、终端、助手）保留自己的全宽工具栏，但共享同一套字号与控件高度。

| 层级 | 用途 | 字号 / 行高 | 图标 |
| --- | --- | --- | --- |
| 页面标题 | 每页 h1 | 28 / 36 semibold | — |
| 区块标题 | Card 标题、对话框小节 | 16 / 22 semibold | 20 px（放在 32–36 px 图标框内） |
| 正文 | 表单、消息、表格 | 14 / 20 | 20 px |
| 辅助信息 | 路径、时间、状态、提示 | 12 / 16 | 16–20 px |
| 导航 | 左侧主导航 | 12 / 16 | 24 px |
| 文件缩略图 | 文件/文件夹类型图标 | 14 / 20 名称 | 28 px |

按钮统一使用 Fluent 默认 32 px（`size="small"` 为 24 px）；卡片内边距 16 px、区块间距 12–16 px；状态栏高 34 px，传输进度、暂停/取消、在线设备、托管终端和版本都在这一条内。导航按钮显式设置 `min-width: 0`，避免 Fluent 默认 96 px 最小宽度把 88 px 侧栏撑出边界。

### 颜色与字重

- 边框分成三档：输入/可交互控件用 `colorNeutralStroke1`（仍保证 1.4:1 可见度），卡片与分隔线用 stroke2/stroke3；主题里把三档都调柔，避免“黑框”感。
- 正文/图标不再使用纯黑或纯白：浅色主题前景为 #2B2B2B / #4D4D4D / #6B6B6B，深色为 #E6E6E6 / #C8C8C8 / #A6A6A6。
- 图标统一使用 Regular 线性图标（仅收藏、选中状态用 Filled）；非激活导航图标用 neutral3，激活项用中性前景色，不再整块高饱和蓝。
- 字重只保留两级：页面标题、卡片标题、列表主名称、按钮文字 600；正文、辅助信息 400。导航和原生 list button 也显式设 600，避免与 Fluent Button 不一致。

## 迁移批次与状态

| 批次 | 范围 | 状态 |
| --- | --- | --- |
| B0 | 脚手架、主题、状态仓库、外壳、主机总览、配对/队列 | 完成 |
| B1 | 设置页（设备/传输/项目/批准/清理/日志）、同步页 | 完成 |
| B2 | 文件工作区：双栏、面包屑、框选、右键菜单、上传下载、编辑器、传输队列 | 完成 |
| B3 | 接收审批、历史（重试/续传/冲突/备份） | 完成 |
| B4 | 终端工作区：标签、分屏、xterm、权限申请、快捷命令、主机监视、托管终端 | 完成 |
| B5 | 智能助手：工作区、对话、工具调用/审批、网页版登录、Markdown | 完成 |
| B6 | 测试、对比度、文档、Vue 残留清理 | 完成 |

## 关键实现

### 状态与快照

`app/state.ts` 只有一个模块级快照。Wails 事件到达时合并刷新；页面隐藏时只记脏，可见后再合并；快照内容不变时返回旧对象，避免 `useSyncExternalStore` 触发无意义重渲染。命令统一走 `runCommand`，失败写通知，页面不用各自捕获。

### 主题

Fluent 的 `createLightTheme` 默认主按钮色（brand 80）配白字只有 3.8:1。`theme.ts` 把 `colorBrandBackground` 调到 brand[70]，hover/pressed 依次降到 60/50，链接色同步调整；深色主题同样处理。`scripts/contrast.mjs` 读取 `src/theme.ts` 的品牌色阶，生成与运行时一致的主题对象后检查 14 组语义配对，避免文档与实现漂移。

### 文件工作区

双栏各自维护路径、列表、选择锚点和加载代次；框选用指针坐标与网格几何计算；传输统一进入 `files/queue.ts` 的单例队列，按项聚合并发上传/下载，支持暂停、恢复、取消、重试。文本文件用 CodeMirror 打开，保存时带哈希做乐观并发检查。

### 终端

`terminal/store.ts` 保存会话和窗格，`TerminalSidebar.tsx` 负责会话列表、搜索与新建；首个窗格创建前调用 `request` 申请授权，等待期间轮询 `permission`，批准后本次运行缓存。xterm 用 `poll` + 快照偏移增量写入，输入按 16 KiB 合并、base64 发送；切换页面只卸载屏幕，远端会话保留，回来重新快照。顶部工具栏显示当前会话与窗格操作，底部状态栏统一显示传输进度；托管终端可从终端侧栏或状态栏打开，可批准/拒绝申请、撤销授权、结束会话。

### 智能助手

页面轮询 `AssistantState`（1.2 s，隐藏时暂停），活动对话变化时拉取消息；审批条固定在消息流末尾，允许一次/本次运行/拒绝。设置分模型、安全、工具三个标签；网页版登录窗口与状态检查直接调用 Wails，不把登录态放进前端存储。

## 验证

```powershell
cd rewrite/frontend
npm run build          # tsc --noEmit + vite build
npm run test:unit      # vitest，63 项纯函数测试
npm run test:e2e       # Playwright，需先 build；7 项冒烟（含 1024 px 侧栏越界回归）
node ../../scripts/contrast.mjs
```

再回到仓库根目录运行 `scripts/verify.ps1 -FrontendOnly` 或 `-Full`。迁移期间不提交、不发布，等人工测试通过后再走发布流程。

## 已知边界

- 终端标签/分屏不跨进程恢复；应用重启后需要重新申请终端授权。
- 文件列表仍是 DOM 渲染，超大目录（数万项）依赖后端分页；未做虚拟滚动。
- 助手网页版依赖浏览器自动化，页面改版可能导致暂时不可用；错误会显示在页面内。
- 托盘、原生标题栏与安装器仍由 Go/Wails 负责，不属于本次前端范围。