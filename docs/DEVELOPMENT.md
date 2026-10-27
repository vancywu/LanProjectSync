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

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

PowerShell 7 用户可以把命令中的 `powershell` 换成 `pwsh`。脚本按档位执行，日常只在需要的档位上花时间：

| 档位 | 命令 | 大约耗时 | 什么时候用 |
|---|---|---|---|
| Quick | `verify.ps1 -Quick` | 30 秒内 | 改完 Go 代码立刻跑：gofmt、`go mod verify`、`go vet ./...`、`go test ./... -short` |
| FrontendOnly | `verify.ps1 -FrontendOnly` | 15 秒 | 只改 Vue/TS：`npm run build`（含 vue-tsc 类型检查）+ vitest 单元测试 |
| Full（默认） | `verify.ps1` | 3~5 分钟 | 收工/发版前：前端构建 + 单元 + E2E + 完整 Go 套件 + `git diff --check` |
| Race | `verify.ps1 -Race` | 2 分钟 | 改动并发/传输/终端后：`go test -race -short` 跑 engine/updater/terminal/app |

`scripts/lint.ps1` 不在这四档里：它有外部依赖（`golangci-lint`、`govulncheck` 要联网拉），
所以只在想检查复杂度和依赖漏洞时手动跑。阈值与现存大函数白名单在 `.golangci.yml`。

重定向日志到文件时脚本会把控制台输出编码切成 UTF-8，中文不会变成乱码。

`-Quick` 走 `testing.Short()`：端到端传输、续传、大文件与真实心跳这些按真实时钟跑的用例会被跳过，只留纯逻辑与协议用例，因此可以在改完代码后反复跑。

`-Race` 需要 C 工具链（cgo）。仓库自带的 `rewrite/toolchain.ps1` 会把 `<toolchain>\mingw64\bin` 加进 `Path` 并设置 `CC`；缺失时该档位会直接给出安装提示，而不是抛一句 `-race requires cgo`。

其他开关：

- `-Integration`：设置 `LPS_INTEGRATION=1`，额外运行依赖真实 WebView2/联网的集成测试。
- `-SkipFrontend`：跳过前端阶段；仅当 `rewrite/frontend/dist` 已存在时可用。
- `-SkipE2E`：在 Full 档里跳过 Playwright。

每个阶段单独计时，超过预算会提示；任一阶段失败即整体失败并打印该阶段耗时。

## 防火墙与测试弹窗

Windows 会为每个新出现的、监听非回环地址的未签名可执行文件询问入站放行。`go test` 每次编译出的 `*.test.exe` 路径都不同，历史上这台机器因此堆了上千条按程序路径匹配的规则。

现在测试二进制默认只绑回环：`internal/engine/network.go` 的 `listenHost()` 检测到当前进程是 `*.test.exe` 时返回 `127.0.0.1`，`NewService` 用它做监听地址；同一文件里的 `testBinary()` 还会让测试进程跳过 UDP 广播发现（广播本来也离不开非回环网卡）。回环流量不受 Windows 防火墙管辖，所以 `go test ./...` 与 `verify.ps1` 不再产生放行弹窗。需要局域网联调的测试可以用环境变量 `LPS_BIND_HOST=0.0.0.0` 覆盖。

`scripts/firewall-clean.ps1` 负责清理历史规则。默认只审计和预览，加 `-Apply`（会自动请求管理员权限）才会：

1. 删掉 `*.test.exe` 与试验版 EXE 的遗留规则；
2. 删掉旧的 `lanprojectsync.exe` 程序规则；
3. 建立 5 条端口规则：传输 TCP 47831、发现 UDP 47832（都只对局域网段），测试回环 TCP/UDP 49152-65535 与浏览器模式控制服务 TCP 49152-65535（都只对 127.0.0.1）。

端口规则不绑定程序路径，所以换目录、换版本、重新构建都不再弹窗。局域网段默认从本机私有网段推断并跳过 WSL/Hyper-V/VPN 虚拟接口，实验室网段不在结果里时用 `-LanSubnets 192.168.3.0/24` 显式指定。

`rewrite/toolchain.ps1` 仍把 `GOTMPDIR` 固定在工具链目录；`-PreauthorizeGoBuild` 保留给旧环境，正常跑测试已经不需要。

## 清理构建产物

```powershell
.scriptsclean.ps1          # 预览：列出将删除的目录与占用空间
.scriptsclean.ps1 -Apply   # 执行
.scriptsclean.ps1 -Apply -Deep  # 连 Go 模块缓存与 npm 缓存一起清
```

## 依赖安全扫描

```powershell
cd rewrite
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
```

## 测试分层

| 层级 | 命令 | 说明 |
|---|---|---|
| 快速 Go 套件 | `go test ./... -short` | 跳过端到端传输/续传/真实心跳等按时钟跑的用例，30 秒内 |
| 单元/组件测试 | `go test ./...` | 默认套件；不依赖真实 WebView2 或外网 |
| 竞态检测 | `go test -race -short ./internal/engine ./internal/terminal ./internal/updater` | 需要 cgo；toolchain.ps1 已把 MinGW 加进 Path |
| 前端单元测试 | `cd frontend; npm run test:unit` | vitest + happy-dom；覆盖 format/terminal/state/队列/api 契约 |
| WebView2/门户集成 | `$env:LPS_INTEGRATION='1'; go test ./internal/campus` | 需要交互式桌面、WebView2 和网络 |
| 真实 VSS 快照 | `$env:LPS_VSS_INTEGRATION='1'; go test ./internal/engine -run TestVSSSnapshotIntegration -v` | 必须在管理员 Windows 机器运行，执行创建/读取/删除 |
| Python 旧协议互通 | `$env:LPS_TEST_PYTHON='python'; go test ./internal/engine -run TestPythonProtocolInteroperability` | 需要 `pip install -r requirements.txt` |
| 前端类型 | `npm run build` | 检查 `.vue` / `.ts` 类型并生成嵌入资源 |
| 前端 E2E | `cd frontend; npm run test:e2e` | Playwright + Edge，起的是 `npm run preview` 的构建产物而非 dev server |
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
│   ├── verify.ps1            # 本地/CI 统一检查入口（四档）
│   ├── clean.ps1             # 清理构建产物（默认预览）
│   ├── firewall-clean.ps1    # 审计/整理测试遗留防火墙规则（默认预览）
│   ├── lint.ps1              # 复杂度闸门 + govulncheck
│   └── version.ps1           # 读 rewrite/VERSION 的公共函数
├── docs/                     # 架构、协议、开发、发布文档
└── rewrite/
    ├── main.go               # 进程入口、CLI 模式、Wails 选项
    ├── bind.go               # 绑定外壳：main.App 嵌入 *app.App
    ├── app_version.go        # 版本单一来源读取与校验（-ldflags 注入）
    ├── internal/
    │   ├── app/              # 应用编排层（原 rewrite/app_*.go）
    │   │   ├── app.go        # 应用类型、启动与生命周期
    │   │   ├── app_state.go  # 状态、事件、日志、历史、后台任务
    │   │   ├── app_peers.go  # 连接、发现、心跳、配对、多路径中继
    │   │   ├── app_sync.go   # 预览、文件列表、提交传输
    │   │   ├── app_actions.go# Action/manage/settings 分发
    │   │   ├── control.go    # 浏览器模式控制服务
    │   │   └── selftest.go   # 双端自检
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
