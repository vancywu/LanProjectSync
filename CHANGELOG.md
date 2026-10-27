# 变更记录

本文件记录每个版本对外可见的变化。发布流程见 [docs/RELEASE.md](docs/RELEASE.md)。

## 未发布

（暂无：发布时本小节会自动归档到下面的版本标题）

## 0.10.7（序号 34，2026-10-27）

### 智能助手

- 新增“智能助手”面板，支持 DeepSeek 网页版（默认）和 OpenAI 兼容 API 两种模式；网页版使用独立浏览器配置与 CDP 连接，不需要 API Key，登录态持久化。
- 新增本地工作区：绑定任意本地目录，对话归属于工作区；侧栏改为 Harness 风格工作区树，当前工作区展开对话，支持搜索、相对时间、会话删除和“展开其余会话”。
- 网页版改用“聚焦输入框 + 回车提交”，增加新建对话、提交、生成三阶段状态，按助手文本稳定判定完成；修复第一步卡住、按钮未启用时无法提交、旧回复误判和工具回复夹带“复制/下载”文本的问题。
- 增加工具调用审批、只读/写入/命令权限、上下文压缩、失败封闭和 Markdown 渲染；API 模式支持原生 function calling。
- 新增消息标签对齐、窄屏隐藏上下文栏、全宽输入区和会话列表溢出修复。
- 新增前端助手 Markdown、工作区树和布局回归验证；Go 助手测试 33 个，前端测试 134 个。

### 新增

- `scripts/verify.ps1` 统一验证入口，四档：`-Quick`（约 30 秒）、`-FrontendOnly`、`-Full`（默认，含 E2E）、`-Race`。
- `scripts/clean.ps1`：默认只预览，`-Apply` 才删构建产物与旧报告。
- `scripts/firewall-clean.ps1`：默认只审计，`-Apply`（自动提权）删除历史遗留的测试程序规则，并建立按端口放行的规则。
- `scripts/lint.ps1` + `.golangci.yml`：复杂度闸门与 `govulncheck`。
- 前端单元测试（vitest + happy-dom），`npm run test:unit`。
- `rewrite/VERSION` 作为版本与序号的唯一来源，`app_version.go` 负责读取与校验。

### 变更

- 版本号默认值不再写在 `main.go`/`build.ps1` 两处；构建与发布脚本统一从 `VERSION` 读取，缺失或非法时直接失败。
- Playwright E2E 改为跑 `npm run preview` 的构建产物，而不是 dev server。
- Playwright 用例按当前界面重写（默认页、同步高级选项、文件管理双栏、内置编辑器）。
- 发布目录新增 `SHA256SUMS.txt`，覆盖 zip/EXE/manifest/说明与安装脚本。
- `windows-ci.yml` 去重并与 `verify.ps1` 对齐，补跑 `-race`。
- `release.ps1` 发布后自动把 `CHANGELOG.md` 的"未发布"小节归档成版本小节（`-SkipChangelog` 可关闭）。

### 修复

- 测试程序每次运行都会触发 Windows 防火墙询问的问题（改为端口规则 + 清理 `*.test.exe` 遗留规则）。
- 7 处数据竞争（`-race` 首次启用时在 terminal/engine 测试中发现，均为测试侧问题）。
- 20 个最慢的端到端用例在 `-short` 下跳过，`go test ./... -short` 从 131 秒降到约 27 秒。

### 内部

- 应用编排层（原 `rewrite/app_*.go`、`control.go`、`selftest.go` 等 42 个文件）迁入 `internal/app`；`main` 只保留入口、版本注入与 `main.App` 绑定外壳，Wails 绑定名不变。

- 请求签名逻辑集中到 `internal/engine/http_auth.go`，删除 12 处重复实现。
- `App.Action`、`Service.handle`/`routeJSON` 改为查表分发。
- `TransferControlled`/`applyWithBackup` 的参数收进结构体（并删掉 `applyWithBackup` 里两个从未使用的参数）。
- 文件编辑器状态机抽成 `composables/useFileEditor.ts`。
