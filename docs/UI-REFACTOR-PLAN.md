# 前端重构计划（0.9.5 → 0.10.0）

> 依据：[UI-REDESIGN-RESEARCH.md](../../research/UI-REDESIGN-RESEARCH.md) ｜ 开始：2026-10-24 ｜ 目标：保留 Wails + Go + Vue，重做表现层

## 1. 目标与约束

**目标**

- 视觉达到 shadcn-vue / Vben 5 的完成度：统一字号、间距、圆角、焦点态、空态、加载态。
- 交互覆盖键盘、框选、右键、拖拽、批量操作；文件区与终端区不再依赖页面内手写控件。
- 性能达标：首屏 JS < 350 KB（gzip）、1,000 项文件滚动 ≥ 55 fps、传输中 state 事件 ≤ 4 次/秒。

**约束**

- 不迁 React、不换 Tauri、不整包 fork Electron 应用。
- 每阶段必须可运行、可构建、可回滚；每个阶段独立提交。
- 旧 UI 逐步替换，不一次性删除可用功能。

## 2. 基线（2026-10-24）

| 指标 | 重构前 | 当前（P0 部分完成） |
| --- | ---: | ---: |
| 首屏 JS | 853 KB / 254 KB gzip | **352 KB / 121 KB gzip** |
| 终端 JS | 打进首屏 | **501 KB / 133 KB gzip，按需加载** |
| 首屏 CSS | 103 KB / 20 KB gzip | **85 KB / 17 KB gzip** |
| 文件网格 | 全量渲染，无虚拟滚动 | 待 P2 |
| state 推送 | 250 ms 全量快照 | 待 P1 |

## 3. 阶段计划

### P0 紧急修复与止血（进行中）

- [x] 托管终端无法结束导致无法退出（提交 `8efc6f8`）
- [x] 本机托管终端管理弹窗：列表、单个结束、全部结束、审批、撤销授权
- [x] 关闭提示：统计托管终端/传输，确认后全部终止并强制退出
- [x] 终端工作区改为 `defineAsyncComponent` 懒加载
- [ ] 文件网格虚拟滚动
- [ ] 双栏可拖拽分隔
- [ ] 全局焦点态与对比度修正

**验收**：能人为制造“远端终端占住本机”的场景并正常退出；首屏不再加载 xterm。

### P1 设计系统与外壳（第 1–2 周）

- [x] P1.1 Tokens：字号 11/12/13/15/18、间距 4px 网格、控件高度 28/32/36、焦点环、危险态。
- [ ] P1.2 组件：DropdownMenu、ContextMenu、Tooltip、Tabs、ScrollArea、Skeleton、Empty、Breadcrumb、Command、Sonner、Resizable（Reka Splitter）、Table。
  - 已完成：Tooltip、Skeleton、EmptyState、Breadcrumb（4/11）
- [x] P1.3 外壳：顶栏 44px、标签栏 34px、Chrome 式标签、悬停关闭、中键关闭、指针拖拽排序、溢出滚动；独立 AppShell 组件待抽取。
- [ ] P1.4 状态通道：已把 `logs` 移出 250ms state，改为按需 `/api/logs`（state 约 2.5KB）；hosts/jobs/progress 细分通道与 `shallowRef` 待做。
- [ ] P1.5 清理重复 CSS 与页面内联样式，建立 `components/ui` 单一来源。

**验收**：新外壳在 1024/1440/1920 三档宽度无溢出；所有控件有 hover/focus/disabled 三态。

### P2 文件工作区（第 3–4 周）

- [x] P2.1 网格窗口化渲染：按视口计算可见行 + 上下 spacer，10,000 项目录只渲染约 55 个单元；列表视图待补。
- [x] P2.2 可拖拽双栏 + 宽度记忆（本地指针实现，7px 命中区），空态使用 EmptyState。
- [x] P2.3 Breadcrumb 组件替换灰底输入框；路径过长省略。
- [x] P2.4 选择模型：单击/框选/Shift/Ctrl、方向键、Home/End、Shift 扩选、Enter、F2、Delete。
- [ ] P2.5 右键菜单（ContextMenu）统一文件操作；拖拽上传/下载。
- [x] P2.6 传输队列重做：状态徽标、进度条、暂停/取消/重试、EmptyState；Inspector 侧栏待做。
- [x] P2.7 文本编辑器替换为 CodeMirror 6（懒加载 389KB chunk），保留哈希冲突检测与 Ctrl+S。

**验收**：10,000 项目录首屏 < 300 ms，滚动 ≥ 55 fps；键盘可完成打开/重命名/删除。

### P3 终端、同步、历史与设置（第 5–6 周）

- [x] P3.1 终端工作区：连接状态胶囊、新建终端、窗格头/关闭、分屏分隔条、空态；标签复用顶部工作区标签。
- [x] P3.2 命令面板：分组、最近使用（localStorage）、匹配高亮、键盘提示。
- [ ] P3.3 同步向导：已加步骤条、项目/选项/自动同步卡片重构；清单弹窗与独立进度通道待迁。
- [x] P3.4 历史页重做：状态筛选、计数、可展开详情、EmptyState；使用原生语义表格，未引入 TanStack Table。
- [x] P3.5 设置弹窗重做：主题卡片固定 92px、细滑块、去掉重复标签、分区标题与描述；沿用左侧导航而非 Tabs。
- [ ] P3.6 托管终端管理并入终端工作区入口，保留状态栏快捷入口。
- [x] P3.7 连接中心改为卡片式主机工作台：统计卡、主机卡、空态、添加主机 Dialog。
- [x] P3.8 接收申请页卡片化：状态徽标、摘要、进度条、EmptyState；命令面板新增入口。

**验收**：终端 4 分屏切换不掉线；设置页无重复标签、无高度跳动。

### P4 性能与收尾（第 7 周）

- [x] P4.1 页面级拆包：首屏 379 KB / 128 KB gzip，终端与编辑器按需加载。
- [ ] P4.2 state 增量事件：logs 已移出（state 约 2.5KB）；hosts/jobs/progress 细分通道待做。
- [x] P4.3 首屏 CSS 19.7 KB gzip（未按页拆分，总量已达标）。
- [x] P4.4 可访问性：主页可见文本在明暗两套主题下审计均无 <4.5:1；右键菜单键盘化与焦点环已完成。
- [ ] P4.5 冒烟：干净 Windows 设备安装、同步、终端、退出。

## 4. 目标目录

~~~text
src/
  components/ui/          # shadcn-vue 全量组件（源码复制）
  components/blocks/      # sidebar / command / data-table / empty
  layouts/AppShell.vue
  features/hosts/
  features/files/
  features/terminal/
  features/sync/
  features/monitor/
  features/settings/
  composables/
~~~

## 5. 提交策略

每个阶段一个提交，消息格式：

- `fix: ...` 紧急缺陷
- `perf: ...` 性能
- `feat(ui): ...` 新外壳/组件
- `refactor(files): ...` 文件区重写

每次提交前必须通过：`npm run build`、`go test ./...`、`go vet ./...`、Wails 构建自检。

## 6. 风险

| 风险 | 应对 |
| --- | --- |
| 旧页面与新组件混用导致样式冲突 | 新组件全部走 shadcn token；旧页面保留到 P2/P3 替换 |
| 虚拟滚动破坏框选/拖拽 | 先做列表视图，再做网格；保留全量索引，仅渲染视口 |
| 状态拆分影响旧页面 | 保留兼容的 `state` 聚合字段，新页面订阅细分通道，逐步迁移 |
| Wails v3 仍为 beta | 继续使用 v2.15；P4 后再评估 |
