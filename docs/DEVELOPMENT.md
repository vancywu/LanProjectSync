# 开发与测试

## 环境要求

| 平台 | 工具链 |
| --- | --- |
| Windows 10/11 x64 | WebView2 Runtime、Windows PowerShell 5.1 或 PowerShell 7 |
| Apple Silicon macOS | Xcode Command Line Tools、Bash，构建目标为 `darwin/arm64` |

两端使用 `rewrite/go.mod` 声明的 Go 版本及 Node.js 22 或更高版本。CI 使用 Node 24。旧协议互通测试需要 Python 3.11 或更高版本。

## 获取工具链

Windows 开发设备可使用仓库自带的工具链脚本。

```powershell
.\rewrite\toolchain.ps1
```

它会设置 `GOROOT`、`GOPATH`、`GOBIN`、`GOCACHE` 和 `Path`。如果 `go` 已在 `PATH` 中，可以跳过。

`scripts/verify.ps1` 按以下顺序寻找 Go：

1. 环境变量 `LPS_GO` 指向的 `go.exe`
2. `PATH` 中的 `go`
3. `rewrite/toolchain.ps1`

因此 CI 只需把 Go 放进 `PATH`，本地也可以用 `LPS_GO` 指定私有工具链。

## Windows 常用命令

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
.\node_modules\.bin\tsc.cmd --noEmit

# 构建并自检（会更新上级目录的 EXE）
.\build.ps1
```

完整发布流程见 [RELEASE.md](RELEASE.md)。

## macOS 构建与验证

Apple Silicon 上使用同一个入口完成 Wails 打包、包签名校验、Go 测试、`go vet` 和可执行文件自检。开发验证使用临时输出目录。

```bash
verification_dir="$(mktemp -d "${TMPDIR:-/tmp}/generalstore-verify.XXXXXX")"
bash ./build-macos.sh --no-dmg --no-update-zip --destination "$verification_dir"
rmdir "$verification_dir"
```

GitHub CI 在 Apple Silicon runner 上执行同一入口。Finder 安装、跨设备同步和自动更新验收使用实际安装包与双机环境。

## Windows 验证入口

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

PowerShell 7 用户可以把命令中的 `powershell` 换成 `pwsh`。脚本按档位执行，日常只在需要的档位上花时间：

| 档位 | 命令 | 大约耗时 | 什么时候用 |
|---|---|---|---|
| Quick | `verify.ps1 -Quick` | 30 秒内 | 改完 Go 代码立刻跑：gofmt、`go mod verify`、`go vet ./...`、`go test ./... -short` |
| Core | `verify.ps1 -Core` | 2~4 分钟 | 改了 Go 代码想跑完整测试、又不等前端构建/E2E：gofmt、`go mod verify`、`go vet ./...`、`go test ./...`（不带 `-short`）；要求 `frontend/dist` 已存在 |
| FrontendOnly | `verify.ps1 -FrontendOnly` | 15 秒 | 只改 React/TS：`npm run build`（含 tsc 类型检查）+ vitest + Fluent 令牌对比度（`scripts/contrast.mjs`） |
| Full（默认） | `verify.ps1` | 3~5 分钟 | 收工/发版前：前端构建 + 单元 + 对比度 + E2E + 完整 Go 套件 + `git diff --check` |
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
3. 建立 4 条端口规则：传输 TCP 47831、发现 UDP 47832（都只对局域网段），测试回环 TCP/UDP 49152-65535（都只对 127.0.0.1）。

端口规则不绑定程序路径，所以换目录、换版本、重新构建都不再弹窗。局域网段默认从本机私有网段推断并跳过 WSL/Hyper-V/VPN 虚拟接口，实验室网段不在结果里时用 `-LanSubnets 192.168.3.0/24` 显式指定。
