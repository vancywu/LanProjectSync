# 界面迁移到 Fluent：可行性评估与实施计划

本文回答两个问题：邻同步的 Vue 界面能否改成 Fluent 风格，以及在**不改写现有功能**的前提下代价多大。结论是可行，但必须先区分“Fluent 视觉语言”与“Fluent 官方组件库”——这两件事的代价差一个数量级。

## 结论

1. **“Fluent 2 设计语言 + 现有 Vue 组件层”可行且推荐。** Fluent 的设计语言主要由 5 类东西承载：语义色彩令牌（`colorNeutral*` / `colorBrand*` / `colorStatus*`）、字体与字号阶梯、4 px 圆角与控件高度、层叠与阴影、焦点环与动效曲线。这些在 Fluent 2 里都是**纯 CSS 变量**，与框架无关。我们已有完整的 CSS 变量层（`style.css` 中 `--background/--card/--border/--primary/--radius/--control-*` 等），替换令牌来源即可整体换肤，不必动 35 个组件的结构。
2. **“Fluent UI 官方组件”在 Vue 里没有一等公民。** `@fluentui/react-components` 9.75.0 只支持 React（peer 依赖 `react >=16.14 <20`）；`@fluentui/web-components` 3.1.3 是 Web Components 实现，可以在 Vue 里用，但组件覆盖面明显小于 React 版（没有 DataGrid、Breadcrumb、Toast、Combobox），而且需要自定义元素编译配置、属性/事件桥接和 Shadow DOM 样式穿透，属于“能做，但要付长期维护成本”。
3. **不要为了界面重写前端。** 35 个 SFC、约 11 600 行、13 个 vitest 测试文件、Playwright E2E，加 xterm/CodeMirror/Wails 绑定；改成 React + Fluent UI React 的收益只是“组件原生”，代价是 30–50 人日与整轮回归，不建议。
4. **视觉差异是可枚举的，可以先做 3 张样板页再决定。** 现有界面与 Fluent 在“控件高度 32 px、圆角 4 px”上已经一致，真正需要改的是：字族（Segoe UI Variable 优先）、层叠底色（背景/卡片/浮层三级）、描边体系（`colorNeutralStroke` 的 1 px 分隔线）、焦点环、以及浮层的轻阴影。当前全局禁用动效（`animation:none !important`）也要按“仅内容区禁用、浮层保留 150 ms”重新划分。

## 1. 事实核查（2026-10-29）

| 项目 | 事实 | 对我们的含义 |
|---|---|---|
| Fluent UI React v9 | `@fluentui/react-components@9.75.0`，peer 依赖 React 16.14–19 | 现有 Vue 栈无法直接使用 |
| Fluent Web Components | `@fluentui/web-components@3.1.3`（2026-08-25 发布），基于 FAST；组件含 accordion、avatar、badge、button、checkbox、dialog、divider、drawer、dropdown、field、menu、message-bar、progress-bar、radio、slider、spinner、switch、tabs、text、text-input、textarea、tooltip、tree | 无 data-grid、breadcrumb、toast、combobox；对话框/树/菜单可用 |
| Fluent 令牌 | `@fluentui/tokens@1.0.0-alpha.24`（仍是 alpha），提供 `webLightTheme/webDarkTheme` 与品牌色阶 | 可直接依赖，或把令牌表 vendor 进仓库（MIT）规避 alpha 风险 |
| 本项目前端 | Vue 3.5.22、Tailwind 4.3.3、reka-ui 2.11、lucide、CodeMirror 6、xterm 6；Wails v2.15（WebView2） | 自定义元素与 CSS 变量均可用；无需 SSR |
| 现有设计系统 | `style.css` 1 660 行；Radix Colors 语义变量；4 px 圆角；32 px 控件；全局禁用动效与阴影 | 换肤入口集中，迁移面可控 |

## 2. 三条路线

| 路线 | 做法 | 保真度 | 成本 | 风险 | 结论 |
|---|---|---|---|---|---|
| A. Fluent 2 令牌 + 现有 Vue 组件（推荐） | 引入 Fluent 语义令牌，重写 `style.css` 的变量映射与 10 个 `components/ui` 原语，逐页调版式 | 中高（Win11 观感） | 10–14 人日 | 低（不动逻辑与测试） | **采用** |
| B. 引入 Fluent Web Components（混合） | 对话框/菜单/树/下拉/消息条换成 `<fluent-*>`，表格/面包屑/Toast 自研 | 高（真组件） | 18–25 人日 | 中高（自定义元素桥接、Shadow DOM、a11y 回归） | 时间盒试点 |
| C. 前端重写为 React + Fluent UI React | 全部页面与工作区重写 | 最高 | 30–50 人日 | 高（xterm/CodeMirror/Wails 绑定/测试全重做） | 不建议 |

路线 B 只在一种情况下值得升级：用户明确要求“必须使用微软 Fluent 官方组件”。即便如此，也建议混合而不是全量——我们的文件网格（`FilesPage.vue` 2 128 行）、传输队列、历史表都是虚拟化/高密度场景，Fluent Web Components 没有对应组件，硬换只会更差。

## 3. 推荐路线：令牌映射

把 `style.css` 的 `:root` / `.dark` 变量改为 Fluent 语义令牌（或映射到令牌值），组件里的 `bg-background / text-muted-foreground / border-border` 等工具类保持不变：

| 现有变量 | 现值 | Fluent 2 语义令牌 | 备注 |
|---|---|---|---|
| `--background` | slate-2 | `colorNeutralBackground2` | 应用底色 |
| `--card` | slate-1 | `colorNeutralBackground1` | 卡片/列表底 |
| `--secondary` | slate-3 | `colorNeutralBackground3` | 次级容器 |
| `--border` | slate-6 | `colorNeutralStroke2` | 1 px 分隔线 |
| `--input` | slate-7 | `colorNeutralStroke1` | 输入框描边 |
| `--foreground` | slate-12 | `colorNeutralForeground1` | 正文 |
| `--muted-foreground` | slate-11 | `colorNeutralForeground3` | 次要文字 |
| `--primary` | blue-9 | `colorBrandBackground` | 主按钮 |
| `--primary-text` | blue-11 | `colorBrandForeground1` | 链接/强调文字 |
| `--ring` | blue-8 | `colorBrandStroke1` | 焦点环 |
| `--destructive` | red-9 | `colorPaletteRedBackground3` | 危险操作 |
| `--radius` | 4 px | `borderRadiusMedium` | 已一致 |
| `--control-md` | 32 px | Fluent medium 控件 | 已一致 |
| `--font-family` | Microsoft YaHei UI | `"Segoe UI Variable Text", "Segoe UI", "Microsoft YaHei UI", ...` | 中文仍回退到雅黑 |
| `--shadow` | none | `shadow2/16/64` | 仅浮层启用 |

字号阶梯对齐：caption 12/16、body 14/20、subtitle 16/22、title 20/26、display 24/32；现有 `--text-2xs…--text-xl` 基本覆盖，把 17/19 px 两档收敛到 16/20 即可。

动效：`durationFaster 100ms / Fast 150ms / Normal 200ms`，曲线 `curveEasyEase`。当前全局 `animation:none !important` 需要拆成两条规则：终端、进度条、列表等数据面继续禁用；对话框、菜单、抽屉、Toast 允许 150 ms 进出场，并尊重 `prefers-reduced-motion`。

## 4. 迁移清单

### 4.1 阶段 A：令牌与基础层（2–3 人日）

- 新增 `src/theme/fluent/tokens.css`（浅/深两套）与 `src/theme/fluent/elevation.css`；`style.css` 只保留布局与工具类，颜色全部走令牌。
- 重写 `components/ui/` 10 个原语：Button（primary/secondary/subtle/danger 四种 appearance）、Input、SearchField、Select、Dialog、Tooltip、Breadcrumb、StatusDot、EmptyState、CodeEditor（仅外观）。
- 焦点可见性：统一 `:focus-visible { outline: 2px solid var(--ring); outline-offset: 2px }`，删除各组件零散的 ring 类。
- 验收：亮/暗两套对比度抽检（正文 ≥4.5:1，次要文字 ≥3:1）；`npm run build` 与 vitest 全绿；无硬编码颜色残留（grep `#hex`）。

### 4.2 阶段 B：外壳（2–3 人日）

| 文件 | 行数 | 改动 |
|---|---|---|
| `App.vue` | 606 | 背景分层、页面容器留白、滚动区 |
| `shell/AppHeader.vue` | 475 | 标题栏层级、分段控件（segmented）风格、命令按钮 |
| `shell/SideRail.vue` | 119 | 图标导航选中态（左侧 3 px 品牌条） |
| `shell/StatusBar.vue` | 149 | 12 px 状态文字、状态点语义色 |
| `shell/SettingsSheet.vue` | 481 | 设置分组、开关/下拉/输入统一高度与描边 |
| `shell/TransferQueueDialog.vue` | 144 | 浮层阴影 `shadow16`、列表行高 36 px |
| `shell/HostedTerminalsDialog.vue` | 267 | 同上 |
| `shell/TerminalPicker.vue` | 325 | 列表项与选中态 |

### 4.3 阶段 C：页面（4–5 人日）

| 文件 | 行数 | 重点 |
|---|---|---|
| `pages/SyncPage.vue` | 295 | 项目卡、方向选择、进度区；新增“多链路”路径卡（配合 SCHEDULING.md 的遥测） |
| `pages/ReceivePage.vue` | 280 | 审批清单表格、危险操作确认 |
| `pages/HistoryPage.vue` | 548 | 表格密度、行悬停、状态徽章、空状态 |
| `pages/FilesPage.vue` | 2 128 | 仅外观：工具栏、面包屑、列表/网格、右键菜单；不动虚拟化与选择逻辑 |
| `pages/AssistantPage.vue` | 1 192 | 消息气泡、代码块、工具调用卡片 |
| `workspace/*.vue`（5 个） | 3 300 | 仅终端外框与面板标题；终端配色不动 |

### 4.4 阶段 D：验证（1–2 人日）

- Playwright 截图对比（亮/暗、1280×800 与 1920×1080），人工过一遍清单。
- 键盘可达性：Tab 顺序、对话框焦点陷阱、Esc 关闭、`aria-*` 不变。
- 体积预算：CSS 增量 ≤15 KB（gzip），不新增运行时依赖。
- 回归：`.\scripts\verify.ps1 -FrontendOnly` 与 `-Full`。

## 5. 风险与护栏

| 风险 | 说明 | 护栏 |
|---|---|---|
| 暗色对比度不足 | Fluent 暗色令牌与我们的 slate 暗色观感不同 | 令牌层单独维护，阶段 A 就做对比度脚本 |
| 浮层阴影与“扁平”冲突 | 现有产品刻意无阴影 | 只给对话框/菜单/Toast 加 `shadow16/64`，内容区保持扁平 |
| 动效回归 | 全局禁用动效是刻意选择 | 只对浮层开 150 ms，终端与进度条继续禁用 |
| 选择器失效 | E2E 依赖结构与文案 | 统一 `data-testid` 后再改样式 |
| Fluent Web Components 试点超期 | 自定义元素在 Vue 中的 `v-model`/事件差异 | 时间盒 2 人日，产出可行性结论即停 |

## 6. 建议的决策点

1. 目标是“Fluent 视觉语言”（路线 A）还是“必须使用 Fluent 官方组件”（路线 B）？前者 10–14 人日，后者 18–25 人日且需接受组件缺口。
2. 是否接受“内容区扁平 + 浮层轻阴影”的折中？这是 Win11 观感与现有产品调性之间最省事的交集。
3. 是否需要保留现有 6 套终端主题与自定义配色的兼容？令牌化后终端主题不受影响，但强调色需要重新映射到 `colorBrand` 色阶。

排期、人员假设与验收清单见 [工作计划](PLAN-SCHEDULING-FLUENT.md)。

## 7. 实施结果（2026-10-29，路线 A）

用户选定路线 A，并明确本轮不做真机验证、不发布。实际落地如下：

| 项 | 结果 |
|---|---|
| 令牌层 | 新增 `src/theme/fluent/tokens.css`：Fluent 2 浅/深两套中性色与品牌色，映射到现有 `--slate-*` / `--blue-*` 等变量名，页面无需改类名即可换肤 |
| 组件视觉 | 新增 `src/theme/fluent/components.css`：按钮（普通/primary/danger/subtle）、输入与下拉、卡片、对话框、进度条、表格、Toast、任务面板、多链路徽标 |
| 焦点环 | 统一 `:focus-visible` 2 px 品牌描边 + 1 px 间隙 |
| 动效 | **保持全局关闭**（沿用 `style.css` 的 reduced-motion 策略）；未给浮层开 150 ms，避免与既有“降开销视觉效果”的取舍冲突 |
| 对比度 | 新增 `scripts/contrast.mjs`，浅/深两套共 22 组：正文 15.5:1 / 16.5:1，次要文字 6.2:1 / 11.3:1，品牌文字 7.9:1 / 5.9:1，白字压品牌色 5.4:1 / 6.7:1，全部达标 |
| 体积 | 新增 CSS 原始 11.7 KB、gzip 约 2.7 KB，低于 15 KB 预算；未新增运行时依赖 |
| 多链路展示 | 任务进度面板显示状态与每路徽标（链路、速率、占比、状态点）；单路径传输不渲染 |
| 走查 | Playwright E2E 7 项通过；另截取总览/同步/文件/历史/设置/深色同步 6 张页面逐张检查，未发现遮挡、错位或对比度问题 |
| 未做 | 未逐个重写 `components/ui` 的 10 个原语（现有类名已覆盖外观，重写会引入无收益回归）；未做逐像素截图基线与键盘逐项走查（留给用户手工验收） |

与原计划的偏差及原因：

1. **原语没有逐一重写**：现有页面的按钮/输入/卡片都走全局元素样式，先把这些样式升到 Fluent 规格的收益与“重写 10 个原语”相同，但改动面小得多；后续若要做 Fluent 的 appearance 变体，再在 `components/ui` 里增量添加。
2. **动效保持关闭**：项目此前为了降低开销明确禁用了全局动效，本轮不改这一决策；Fluent 的 duration/curve 令牌已定义，需要时可按控件开启。
3. **暗色沿用 `.dark` 类**：现有主题切换写的是 `documentElement.classList.toggle("dark")`，令牌层跟随该类而不再重复监听 `data-theme`。

验证：`npm run build`（含 `vue-tsc --noEmit`）、`vitest` 13 个文件 134 个用例、`node scripts/contrast.mjs` 全部通过；`go test ./... -short` 与 `go vet ./...` 通过。