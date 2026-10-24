# 界面系统

LanProjectSync 的前端界面现在使用一套统一的设计系统，不再依赖页面里各自定义的十六进制色值和按钮尺寸。

## 技术栈

- Vue 3.5 + TypeScript + Vite 7
- Tailwind CSS v4（`@tailwindcss/vite`，CSS-first 配置）
- shadcn-vue 组件约定（复制到 `src/components/ui`，不是运行时依赖）
- Reka UI 2（Dialog / Select / Dropdown / Tooltip 等无障碍原语）
- Radix Colors（slate / green / red / amber / blue，浅色与深色成对色阶）

## 颜色体系

`src/style.css` 只保留两层：

1. Radix 原始色阶：`--slate-1..12`、`--green-1..12` 等，深色由 `.dark` 覆盖。
2. 语义 token：`--background`、`--foreground`、`--card`、`--popover`、`--primary`、`--secondary`、`--muted`、`--accent`、`--destructive`、`--border`、`--input`、`--ring`。

页面和组件应只使用语义 token 或 Tailwind 的 `bg-background`、`text-muted-foreground`、`border-border` 等类。不要再新增 `#xxxxxx`。

浅色主题：页面 `slate-3`，卡片 `slate-1`，边框 `slate-6`，正文 `slate-12`，次级文字 `slate-11`，主色 `green-10`。
深色主题：页面 `slate-1`，卡片 `slate-2`，边框 `slate-6`，主色 `green-9`（深色文字）。

## 组件

基础组件位于 `src/components/ui/`：

- `Button.vue`：`default / secondary / outline / ghost / destructive / link`，尺寸 `sm / default / lg / icon`
- `Input.vue`
- `Select.vue`：Reka UI Select，支持键盘、Portal、焦点管理
- `Dialog.vue`：Reka UI Dialog，统一遮罩、焦点锁定、Esc 关闭、标题和关闭按钮
- `Badge.vue`

使用原则：

- 主操作只用 `default`，次操作 `outline`，工具栏图标 `ghost + icon`。
- 一屏内主按钮不超过一个。
- 页面不要再单独写按钮高度；尺寸由组件 `size` 决定。
- 弹窗必须使用 `Dialog.vue`，不要新增 `position: fixed` 的遮罩层。

## 已迁移

- 顶栏搜索、主题、设置按钮
- 主机列表的新增、刷新、同步、终端、更多操作
- 同步页顶部操作和项目选择器
- 文件工作区的搜索、队列按钮、文件编辑弹窗、目录同步弹窗
- 系统配置弹窗（Reka Dialog）、字体选择器（带选中指示）
- 命令面板（Reka Dialog，Ctrl+K）
- 终端工作区工具栏、授权状态、断线重连卡片、多行粘贴确认（Reka Dialog）
- 全局按钮、输入框、选择器、卡片、表格和状态标签

## 主题切换

主题保存在 `localStorage["lps.theme"]`，默认 `light`。切换时同时更新：

- `<html data-theme="light|dark">`：兼容旧样式
- `<html class="dark">`：Radix Colors 深色色阶和 Tailwind `dark:` 变体

终端主题仍由 `terminalThemes` 独立管理，默认浅色使用 GitHub Light，深色使用 One Dark。


