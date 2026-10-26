# 开发与测试

## 环境要求

- Windows 10/11（x64）
- Go **1.27+**
- Node.js **22+**（当前构建使用 Node 24）
- WebView2 Runtime
- Windows PowerShell 5.1 或 PowerShell 7（脚本命令以 `powershell` 为例，7 可换成 `pwsh`）
- 可选：Python 3.11+（仅用于旧协议互通测试）

项目是 Windows-only：`internal/engine` 的发现、`internal/terminal` 的 ConPTY、`internal/campus` 的 WLAN/DPAPI/计划任务，以及更新安装器都依赖 Windows API。Linux 或 macOS 上无法完成完整编译。

## 获取工具链

开发设备可以使用仓库自带的工具链脚本：

```powershell
.\rewrite\toolchain.ps1
```

它会设置 `GOROOT`、`GOPATH`、`GOBIN`、`GOCACHE` 和 `Path`。如果 `go` 已在 `PATH` 中，可以跳过。

`scripts/verify.ps1` 按以下顺序寻找 Go：

1. 环境变量 `LPS_GO` 指向的 `go.exe`
2. `PATH` 中的 `go`
3. `rewrite/toolchain.ps1`

因此 CI 只需把 Go 放进 `PATH`，本地也可以用 `LPS_GO` 指定私有工具链。

## 常用命令

```powershell
# 安装前端依赖（首次或 package-lock 变化后）
cd rewrite\frontend
npm ci
npm run build

# 启动开发模式（Wails 热重载）
cd ..\..
.\rewrite\toolchain.ps1
cd rewrite
wails dev

# 只跑前端类型检查
cd rewrite\frontend
.\node_modules\.bin\vue-tsc.cmd --noEmit

# 构建并自检（会更新上级目录的 EXE）
.\build.ps1
```

完整发布流程见 [RELEASE.md](RELEASE.md)。

## 统一验证入口

提交前运行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

PowerShell 7 用户可以把命令中的 `powershell` 换成 `pwsh`。

脚本会先构建前端资源，再执行：

1. `npm run build`（包含 Vue/TypeScript 类型检查）
2. `gofmt -l`（排除 `rewrite/output`、`rewrite/build`）
3. `go mod verify`
4. `go vet ./...`
5. `go test ./... -count=1 -timeout 15m`
6. `git diff --check`

参数：

- `-Integration`：设置 `LPS_INTEGRATION=1`，额外运行依赖真实 WebView2/联网的集成测试。
- `-SkipFrontend`：跳过前端构建；仅当 `rewrite/frontend/dist` 已存在时可用。

## 依赖安全扫描

```powershell
cd rewrite
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
```

## 测试分层

| 层级 | 命令 | 说明 |
|---|---|---|
| 单元/组件测试 | `go test ./...` | 默认套件；不依赖真实 WebView2 或外网 |
| WebView2/门户集成 | `$env:LPS_INTEGRATION='1'; go test ./internal/campus` | 需要交互式桌面、WebView2 和网络 |
| 真实 VSS 快照 | `$env:LPS_VSS_INTEGRATION='1'; go test ./internal/engine -run TestVSSSnapshotIntegration -v` | 必须在管理员 Windows 机器运行，执行创建/读取/删除 |
| Python 旧协议互通 | `$env:LPS_TEST_PYTHON='python'; go test ./internal/engine -run TestPythonProtocolInteroperability` | 需要 `pip install -r requirements.txt` |
| 前端类型 | `npm run build` | 检查 `.vue` / `.ts` 类型并生成嵌入资源 |
| 前端 E2E | `cd frontend; npm run test:e2e` | Playwright + Edge；覆盖主要页面交互 |
| EXE 自检 | `LanProjectSync.exe --self-test report.json` | 在隔离目录启动双端内核，执行完整传输 |

真实 WebView2 测试默认跳过，这是为了让无桌面 CI 也能通过 `go test ./...`。需要真实门户回归时显式设置 `LPS_INTEGRATION=1`。

性能基准：

```powershell
go test ./internal/engine -run '^$' -bench . -benchmem
```

## 仓库结构

```text
LanProjectSync/
├── build.ps1                 # 构建、测试、自检、复制 EXE
├── requirements.txt          # Python 互通测试依赖
├── scripts/
│   └── verify.ps1            # 本地/CI 统一检查入口
├── docs/                     # 架构、协议、开发、发布文档
└── rewrite/
    ├── main.go               # 进程入口与 CLI 模式
    ├── app.go                # 应用类型、启动与生命周期
    ├── app_state.go          # 状态、事件、日志、历史、后台任务
    ├── app_peers.go          # 连接、发现、心跳、配对、多路径中继
    ├── app_sync.go           # 预览、文件列表、提交传输
    ├── app_actions.go        # Action/manage/settings 分发
    ├── control.go            # 浏览器模式控制服务
    ├── selftest.go           # 双端自检
    ├── internal/
    │   ├── engine/           # 协议、扫描、传输、事务
    │   │   ├── network*.go   # 入站服务、路由、作业、传输、生命周期
    │   │   ├── client*.go    # 出站客户端、请求、上传、下载、传输
    │   │   ├── fs.go         # 路径与哈希
    │   │   ├── filestore.go  # 统一的暂存、校验、ACL 与原子替换
    │   │   ├── scan.go       # 扫描
    │   │   ├── plan.go       # 差异计划
    │   │   ├── cache.go      # 扫描缓存
    │   │   ├── apply.go      # 应用事务
    │   │   ├── backup.go     # 备份与校验
    │   │   ├── restore.go    # 恢复
    │   │   ├── staging.go    # 暂存区
    │   │   └── history.go    # 备份历史与清理
    │   ├── campus/           # 校园网认证
    │   ├── terminal/         # 远程终端
    │   └── updater/          # 签名更新
    ├── cmd/
    │   ├── release/          # 生成签名清单
    │   └── release-verifier/ # 离线校验发布包
    └── frontend/             # Vue 3 + Vite
        └── src/
            ├── App.vue       # 外壳、导航、进度与模态框
            ├── composables/  # useApp/usePage 状态与逻辑
            ├── pages/        # Sync/Send/Receive/History/Settings 页面
            ├── TerminalPanel.vue
            └── NetworkPanel.vue
```

## 调试与运行模式

| 参数 | 用途 |
|---|---|
| `--data <dir>` | 使用独立数据目录，避免污染本机配置 |
| `--port <n>` | 覆盖传输端口 |
| `--no-discovery` | 停用 UDP 广播 |
| `--serve` | 只启动本机控制服务，便于浏览器调试 |
| `--web` | 启动浏览器模式 |
| `--self-test <report>` | 隔离自检，输出 JSON 报告 |
| `--ui-test` | 启动隔离 UI 测试夹具（配合自动化） |
| `--network-check-now` | 立即检查并认证校园网 |
| `--network-portal` | 打开校园网认证页 |

数据目录默认 `%LOCALAPPDATA%\LanProjectSync-Go`。测试或调试时优先使用 `--data`，不要直接删除用户的真实数据目录。

## 代码风格

- Go 使用 `gofmt`；不要手工调整对齐。
- 面向用户的错误信息使用中文；代码注释解释“为什么”，优先英文。
- 测试优先覆盖边界：路径安全、取消、失败回滚、并发、大小写/保留名。
- 前端使用 2 空格缩进、TypeScript 严格类型；`vue-tsc --noEmit` 必须通过。
- 不提交 EXE、`frontend/dist`、`node_modules`、签名私钥或任何真实凭据。

## CI

仓库提供 [.github/workflows/windows-ci.yml](../.github/workflows/windows-ci.yml)，在 GitHub 镜像上使用 `windows-latest` 执行同一条 `scripts/verify.ps1`。

如果使用 Gitee Go，请配置 **Windows 主机组**并执行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

Gitee 的托管 Linux 运行器无法编译本项目。

## 常见问题

**`无法加载文件 toolchain.ps1，未对文件进行数字签名`**

PowerShell 执行策略限制。使用：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

或在当前会话临时设置 `Set-ExecutionPolicy -Scope Process Bypass`。

**`go test ./...` 卡在 WebView2**

默认套件不应触发真实 WebView2。确认没有设置 `LPS_INTEGRATION=1`；如果确实要跑集成测试，需要有交互式桌面。

**`vue-tsc` 找不到**

先执行 `cd rewrite\frontend; npm ci`。仓库不提交 `node_modules`。

**端口被占用**

关闭旧版进程，或用 `--port`/设置页更换端口。默认传输端口是 `47831`。

## 相关文档

- [架构说明](ARCHITECTURE.md)
- [协议说明](PROTOCOL.md)
- [发布流程](RELEASE.md)
- [贡献指南](../CONTRIBUTING.md)
- [安全说明](../SECURITY.md)
