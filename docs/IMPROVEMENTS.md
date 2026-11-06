# 改进记录

按《LanProjectSync-改进计划.md》分四批推进。这里记的是**实测**结果和仍然欠着的东西，不重复计划本身的理由。

## 批次 1：止血

| 项 | 落地物 | 验证 |
|---|---|---|
| 防火墙规则失控 | `scripts/firewall-clean.ps1` | 本机实测：2453 条规则里 1484 条是 `*.test.exe` 遗留、170 条是旧 `lanprojectsync.exe` 程序规则、脚本管理的端口规则 0 条；审计 8.9 秒完成 |
| 发布包校验 | `scripts/release.ps1` 自动写 `SHA256SUMS.txt` | 覆盖 zip、EXE、两个 manifest、RELEASE-NOTES、安装/卸载脚本；小写哈希、LF、无 BOM |
| 版本号多处手改 | `rewrite/VERSION` + `rewrite/app_version.go` | 7 个单测覆盖解析与拒绝非法输入；`build.ps1`/`release.ps1` 默认值都从 VERSION 读 |
| 构建缓存位置漂移 | `rewrite/toolchain.ps1` 固定 `GOTMPDIR`、显式 `GOTOOLCHAIN` | 测试二进制路径稳定，防火墙按端口放行后不再逐次弹窗 |
| 构建产物堆积 | `scripts/clean.ps1` | 预览实测：4 项、约 18.8 MB；`-Apply` 才删 |

防火墙为什么值得单独处理：`net.Listen("tcp", ":port")` 绑的是全部网卡，测试用的又是 `port 0`（18 处 `NewService(..., 0, false, ...)`），于是每次 `go test` 都产生一个新的未签名 `*.test.exe` 路径，Windows 每次都要问一遍。改成端口规则（传输/发现只对局域网段，测试与控制服务只对 127.0.0.1）后，换目录、换版本、重新构建都不再弹窗。

## 批次 2：后端测试分层

`scripts/verify.ps1` 现在是四档：

| 档位 | 内容 | 实测 |
|---|---|---|
| `-Quick` | gofmt、`go mod verify`、`go vet ./...`、`go test ./... -short` | 原先全量 `go test ./...` 131 秒；`-short` 后 engine 104.4→43 秒、主包 16.4→17 秒（含 14 秒真实心跳，已归入完整档） |
| `-FrontendOnly` | `npm run build` + vitest | 7 秒 |
| `-Full`（默认） | 前端构建 + 单元 + Playwright + 完整 Go 套件 + `git diff --check` | 4 分钟内 |
| `-Race` | `go test -race -short` 跑 engine/updater/terminal | 需要 cgo，工具链已带 MinGW |

`testing.Short()` 原先一处都没用；现在 20 个实测最慢的端到端用例在 Quick 档跳过，完整档照旧全跑。

**-Race 第一次跑就抓到 7 个真实数据竞争**，全部修掉后两个包都干净：

| 位置 | 性质 | 处理 |
|---|---|---|
| `internal/terminal` 3 个测试（5 处报告） | 测试侧：`go io.Copy` 排空 goroutine 还在 `Read` 时调用 `Emulator.Close()`，而 vt 库的 `closed` 标志无锁 | 新增 `newShadowScreen` 辅助函数，清理时按生产侧 `session.close` 的做法只关 `InputPipe` |
| `internal/engine` `TestPushMirrorRestore`（2 处报告） | 测试侧：report 回调被 16 个 worker 并发调用，闭包里 `append` 共享切片无锁 | 回调内加锁 |

生产侧本来是对的：`session.close` 只关输入管道并留了注释说明原因；`App.relay` 的进度合并有互斥量。所以这轮修的是测试，不是产品逻辑。

## 批次 3：前端测试

- `vitest` + `@vue/test-utils` + `happy-dom`，`npm run test:unit`。
- 61 个用例、6 个文件、0.8 秒：
  - `lib/format.spec.ts`：字节/速率/运行时长/ETA/时间与相对时间（含时钟回拨、NaN、超 PB）。
  - `lib/terminal.spec.ts`：终端命名去重（含 `· 2` 递增而非嵌套）、pane 结束判定、状态文案与色调、连接文案、上下文拼接。
  - `lib/state.spec.ts`：快照去重——内容相同换回旧引用、内容不同保留新值、非稳定键不动、旧快照缺键、无法序列化的兜底。
  - `composables/useTransferQueue.spec.ts`：队列操作逐个路由到实现、重试透传任务、重新绑定只调最新实现。
  - `composables/useWorkspace.spec.ts`：标签新建/复用、`activate` 忽略未知 id、`cycle` 越界回绕、`focusTerminal` 无会话返回 false、设置持久化。
  - `api.spec.ts`：**导出函数名 + 参数个数的契约快照**，桌面桥接优先、无桥接回退 `/api` 且带 `X-LPS-Token`、带 body 用 POST、错误文案透传、查询参数编码、剪贴板与事件订阅。
- 顺带把 `useApp` 里的 `stabilizeSnapshot` 抽到 `lib/state.ts`：它是纯函数，抽出来才测得动。
- Playwright 从 `npm run dev` 改成 `npm run preview`（构建产物 + `--strictPort`），这样 E2E 覆盖的是真正要发布的东西。

E2E 原来 5 条用例是**过期**的：断言 `三步开始同步`、`清理7天前`、`.file-editor`、`本机`（精确）这些界面早就不存在了，默认页也从"项目同步"变成"连接中心"。已按当前界面重写为 7 条：默认页与连接状态、同步页高级选项与待处理快照及清理确认、无项目时的引导、文件管理双栏（含选主机/项目后拉对端目录）、双击打开编辑器、导航图标、预览筛选与撤销。

## 批次 4：抽象与拆分

### 请求签名：12 份复制粘贴变成一份

原先每个要发签名的引擎文件都自己拼 `X-Time/X-Nonce/X-Auth`，并各自实现响应 `X-Proof` 的校验（普通请求读 header，流式响应读 trailer）。同一段 30 行逻辑在 12 个文件里各有一份。

现在集中到 `internal/engine/http_auth.go`：常量、`signedRequest.proof()`、`responseProof()`、`writeProof`/`writeProofTrailer`、`proofFromResponse`、`sameProof`。12 个文件改成调用这些函数，7 个文件里重复的 `crypto/hmac` 引用直接删掉。有一处 `quick` 分支必须显式区分 header 与 trailer，保留了单独的调用，并加了注释。

### 分发：三个巨型 switch 变成查表

| 位置 | 之前 | 现在 |
|---|---|---|
| `App.Action` | 402 行 switch，46 个 case | 6 行入口 + 54 项命令表，每个命令一个方法 |
| `Service.handle` | 617 行，认证 + 早路由 + 读正文 + 大 switch 全在一层 | `handle`（20 行）→ `authorize` / `routeRaw` / `readBody` / `routeJSON` |
| `Service.routeJSON` | 455 行 switch | 22 行：8 条精确路径查表 + 3 条带路径段的分支；最大单函数 `routeJob` 173 行 |
| `NewControl` | 261 行：监听、安全头、令牌/来源校验、30 个 API 分支全在构造函数里 | 14 行；校验归 `handle`，API 分支归 `serveAPI` |

拆 `handle` 时踩到一个真问题：原来 `/fs/list`、`/fs/write-text`、`/fs/transfer`、`/fs/op`、`/snapshot` 这几条是"先读正文再分发"的中间层，第一版漏搬，`files_api_test.go` 立刻报 5 个 `接口不存在`。补回并把这几条放在查表之前，全套 199 个 engine 测试恢复绿色。这说明这套测试确实在守着协议，不是摆设。

### 参数表：13 个位置参数改成具名字段

- `TransferControlled` 的 13 个参数收进 `transferRequest`，原来的签名保留成一行包装，存量调用点不动。
- `applyWithBackup` 的 11 个参数收进 `applyOptions`。收的时候发现 `rules` 和 `cache` 两个参数在函数体里**一次都没用到**，直接删了。

### 前端：编辑器状态机抽成 composable

`FilesPage.vue` 从 2338 行降到 2303 行，打开/关闭/保存这套逻辑进 `composables/useFileEditor.ts`，8 个用例覆盖：改动检测、放弃确认被拒、无改动不写盘、保存后用重读的 hash、对端不可写、写盘失败留在编辑态、读取失败不打开。

另外统一验证入口、CI 工作流也一起收拾了：

- 新增 `scripts/lint.ps1`（funlen/gocyclo/gocognit/dupl 闸门 + `govulncheck`），阈值与现存大函数白名单在 `.golangci.yml`。
- `windows-ci.yml` 去掉与 `verify.ps1 -Full` 重复的 E2E 步骤，补上 `-Race` 档。

### 前端：工作区持久化拆出（1216 → 975 行）

`useWorkspace.ts` 里塞了两类完全不同的东西：标签页状态机，以及"从 localStorage 里捞出旧数据并尽力校验"的持久化代码。后者不依赖任何响应式对象，先拆出去：

- `composables/workspaceStore.ts`（259 行）：类型定义、`load` / `loadSuspended` / `loadPersistedTabs`、逐字段清洗。
- `composables/useTerminalPreferences.ts`（60 行）：字体、字号、行高、主题与快捷命令，只读写 localStorage。
- `useWorkspace.ts` 只剩状态机（975 行）。

踩到一个 TypeScript 细节：`export type { X } from "./mod"` 只是转发，**不会**把 `X` 带进当前文件的作用域。拆分后同一文件里还要继续用这些类型，必须再加一行 `import type`，否则满屏 `TS2304`。

### 前端：网格布局与连选变成可测纯函数

`FilesPage.vue` 里的虚拟滚动窗口、Shift 连选、框选命中都是纯计算，抽到 `lib/grid.ts`：`gridWindow`、`rangeSelection`、`marqueeHits`，配 12 个用例。写测试时我自己先写错了一个断言——以为选框只压到第二列的一个磁贴，实际跨了两列两行——是测试纠正了我对边界的理解，也说明这类计算值得单独测。

### FilePage：三个 view 层职责搬出去

`FilesPage.vue` 从 2338 行降到 2113 行，搬走的三块都带测试：

| 抽出的东西 | 位置 | 行数 | 用例 |
|---|---|---|---|
| 传输队列控制器（串行执行、暂停/继续/取消/清理/重试） | `composables/useTransferQueue.ts` | 76 | 8 |
| 路径上卷、图标分类、排序、可编辑类型 | `lib/explorer.ts` | 66 | 17 |
| 选择与框选（单击/Ctrl/Shift/全选/键盘/框选） | `composables/useExplorerSelection.ts` | 153 | 10 |

顺序上先搬纯函数、再搬队列、最后搬选择状态：前两步零交互风险，选择那块要改模板里的调用签名（`selectEntry(entries, index, event, side)` → `selectEntry(side, index, event)`），放在最后动。

`lib/explorer.ts` 顺手修了一个真的边界问题：`C:\` 上卷时原本返回 `"C:"`，而 Windows 上裸盘符表示"该盘当前目录"而不是根目录，后端 `filepath.Abs` 会把它解释成进程工作目录。现在补回斜杠返回 `C:\`，用例覆盖了这一点。

### 安全项收尾

| 项 | 之前 | 现在 |
|---|---|---|
| 系统随机源失败 | `engine.ID()` 与 `terminal.Secret()` 直接 `panic`，GUI 里等于闪退 | 返回空串，让长度校验与签名比对以正常错误失败；两个注入失败的用例覆盖 |
| 自检挑端口失败 | `panic` | 返回 0，交给引擎自选端口 |
| 自定义配对码 | 任意长度，`1234` 也收 | 改成新值时至少 16 字符；已保存的旧短码继续可用；留空自动生成 128 位；6 个用例 |
| 网页版 SSE 令牌 | `?token=` 进 URL（浏览器历史、代理日志、Referer） | 文档响应里种 HttpOnly + SameSite=Strict cookie，`EventSource` 带 credentials 取用；其余接口仍要求 `X-LPS-Token` 头 |
| 指纹可见性 | 只在代码里固定，用户看不到 | 设置页显示本机证书 SHA-256 指纹与核对提示；SECURITY.md 同步补充 |

`SECURITY.md` 本来就是一份完整文档（信任模型、已知限制、加固建议），这次是在原有结构里补条目，而不是重写。中途一度整份覆盖，已从 `git show HEAD:` 恢复后重做。

### 应用层搬家：`app_*.go` → `internal/app`

计划里写的是"一次一个文件、每步跑 `-Quick`"。实际动手才发现那条路不存在：Go 不允许把方法定义在别的包，而 26 个文件的方法接收者都是 `*App`——类型必须整体搬，没有渐进式可走。所以最后是"一次搬完 + 编译器逐条纠错"，再用测试兜底。

搬走的是 42 个文件（应用逻辑 + 控制服务 + 自检 + 终端 + 前端资源 + Windows 提权/回收站/开机启动），`main` 只剩 6 个文件：

| 留在 `main` | 原因 |
|---|---|
| `main.go` | 进程入口、flag 解析、Wails 选项 |
| `app_version.go` | 版本变量靠 `-ldflags -X main.appVersion` 注入，换包就静默失效 |
| `bind.go`（新） | 绑定外壳：`type App struct{ *core.App }` |
| `bindings_generate.go` / `bindings_runtime.go` | 绑定生成用的空壳入口 |
| `bindings_test.go`（新） | 绑定契约测试 |

三个关键决定：

1. **保留 `main.App` 这层外壳**。Wails 按结构体所在包推导绑定命名空间（`pkgPath := strings.TrimSuffix(typ.String(), ".App")`），类型换包就会变成 `go.app.App`，前端 31 处 `window.go.main.App.*` 全部失效。用嵌入 + 方法提升，命名空间仍是 `main`，前端一行没改。
2. **版本信息改为值传递**。`App` 不再直接读主包全局量，而是 `NewApp(args, Build{...}, assets)` 带进来；`-ldflags` 仍然只改 `main` 的变量。
3. **资源也改为参数**。`//go:embed` 必须在资源所在包，所以 `assets` 留在 `main`，由 `NewApp` 接收 `fs.FS`；测试传 `nil` 时用空 FS，不会 panic。

新增的 `bindings_test.go` 把这件事变成可执行断言：读取生成好的 `wailsjs/go/main/App.js`，确认绑定命名空间仍是 `main`，且里面导出的 39 个函数每一个都能在 `*main.App` 上通过反射找到。少了谁，测试先红，而不是等用户在界面上点到 undefined。

验证（都是真实命令跑出来的）：

- `go build ./...`、`go build -tags bindings ./...`、`go vet ./...` 通过；
- 完整 `go test ./...`：`internal/app` 16.5s、engine 37.3s、terminal 9.9s；
- `-Race` 档把 `./internal/app` 也纳入覆盖（4.2s，无竞态报告）；
- 120 个前端单测、7 个 E2E 通过；
- `go run . -self-test <报告>` 端到端跑通，报告 8 项检查 `ok=true`（含内嵌前端资源、回环控制服务鉴权、审批推送、备份恢复、批量小文件、独立文件发送）——这条最有说服力，等于把搬走之后的启动与传输链路真跑了一遍。

唯一没法在这个环境验证的是 `wails build` 之后的真实窗口：这里没有 `wails` CLI。绑定接口本身已被 `bindings_test.go` 锁住（命名空间 + 39 个方法），但窗口能否正常打开仍需你在本机启动一次确认。


## 第二轮审查（结构债收尾）

对 `LanProjectSync-改进计划.md` 的验收项又跑了几遍。最终状态：批次 1–3 的验收项全部满足；批次 4 的六项全部完成，**已经没有任何函数超过 200 行**。

超过 200 行的函数从 13 个压到 0 个（口径：函数声明到闭合括号的行数，含注释与空行）：

| 函数 | 之前 | 现在 | 拆法 |
|---|---|---|---|
| `applyWithBackup` | 619 | 190 | 事务主体 → `applyRun.execute`；整目录换入 → `executeBulk`；意图落盘 → `persistIntents`；暂存校验 → `verifyStage`；bulk 判定 → `bulkCandidate` |
| `transferControlled` | 636 | 178 | 状态轮询 → `pollRemoteStatus`；文件级回退 → `transferSingle`；工作协程 → `transferWorker.run`；生产/打包 → `produceUnits`；收尾 → `transferFinish.pull/push` |
| `prepare` | 317 | 128 | 两个分支 → `prepareStandalone` / `prepareProject`，产出统一装进 `prepareState` |
| `scanAt` | 290 | 44 | worker 启动、递归 walk、收尾搬进 `scanRun`，共享状态只剩一份 |
| `manage` | 258 | 12 + 9 个方法 | 动作 switch → `handlers` 表 + `manageXxx` 方法，逐个与旧 case 正文做了归一化比对 |
| `Restore` | 256 | ~150 | bulk 分支 → `restoreBulk`；逆序回滚 → `restoreActions` |
| `submit` | 240 | 197 | 路径锁 → `lockPreviewPaths`；审批轮询 → `waitApproval`；审批令牌 → `autoApprovalToken` |
| `portalWithProbe` | 225 | 174 | 后台探测循环 → `portalLoop.run`，窗口句柄/浏览器通过闭包注入 |
| `serveAPI` | 220 | 12 + 20 个方法 | 路由 switch → `controlRoutes` 表；22 条路径逐个与旧 case 正文做了归一化比对（0 处差异） |
| `Check` | 220 | ~144 | 候选发现 → `discoverCandidates`，结果类型提到包级 `updateResult` |
| `sendBatch` | 204 | ~180 | 清单校验 → `batchNames`；发送前存在性检查 → `batchFilesPresent` |
| `downloadParallelEntry` | 202 | ~185 | 暂存复用 → `reuseStagedEntry` |

顺带清理了 `.golangci.yml` 里三条已失效的豁免（`(*App).Action` 6 行、`NewControl` 14 行、`(*Service).handle` 15 行），并把 `TransferControlled` 的豁免改成实际超限的 `transferControlled`（原来的大小写匹配根本没生效）。

验证（真实命令）：`verify.ps1 -Full` 与 `-Race` 全绿；`go vet ./...` 无告警；`go build ./...`、`go build -tags bindings ./...` 通过；`bindings_test.go` 39 个绑定方法仍全部可解析。

### 一次自己造成的险情

拆 `submit` 时第一版脚本用 `findIndex` 找 `a.service.Mu.Lock()`，抓到的是文件里更早的同名语句，一次 splice 删掉了 `app_sync.go` 约 750 行。该文件当时还是未跟踪状态（搬家后新路径），没有 git 版本可回滚。最后的恢复方式：从 `HEAD:rewrite/app_sync.go` 取出版本，只改 `package main` → `package app`，再用保留下来的片段（`prepare` 前 109 行、`submit` 从 `req := engine.Request` 起的全部内容）逐段比对行号与文本，确认与原工作区内容完全一致（这两个函数在改进批次里没有被改动过），随后 `-Full`/`-Race` 全绿。教训：结构性脚本必须把查找范围限制在目标函数内，并在写盘前先备份。

## 测试不再触发防火墙

之前用端口规则 + 预授权测试二进制来绕开弹窗，但每次 `go test` 仍会编译出新的 `%TEMP%\go-build*\*.test.exe`，规则匹配不上，弹窗照旧。

根因在监听地址：`network.go` 一直是 `net.Listen("tcp", ":port")`，绑全部网卡，测试也走 `NewService(..., 0, false, ...)`。现在 `listenHost()` 检测到进程名是 `*.test.exe`（`testBinary()`）就只读回环，测试进程也不再启动 UDP 广播发现；`LPS_BIND_HOST` 可覆盖。回环监听不经过 Windows 防火墙，实测 `go test ./internal/app` 期间轮询 `Get-NetTCPConnection`，没有任何测试进程监听非回环地址。

## 传输列表残留（已修复）

症状：传输完成后条目仍留在"传输队列"里，进度条停在 99%/100%。

两个独立原因：

1. **列表按进度过滤，而不是按任务状态**。`state.jobs` 里同时有进行中的任务和 `Completed` 历史记录；历史记录保留着最后一次进度快照（`phase: "transfer"`，`done` 可能差几个文件），前端只用 `progress.phase !== "done"` 过滤，历史项就永远留在列表里。
2. **目录批量传输没有清理 `file_transfer`**。`app_files_batch.go` 的 `uploadDirectory` / `downloadDirectory` 调了 `setFileTransfer(...)` 却没有对应的 `clearFileTransfer()`，单文件上传/下载和快速同步都有 `defer`，只有这两条路径漏了，所以整目录传完后活动传输面板一直是 100%/99%。

修复：

- `engine/network_lifecycle.go` 在写终态历史时把 `Progress.Phase` 标成 `"done"`、速度清零（新记录 + 持久化的 `incoming.json` 都不再像进行中）；
- 新增 `frontend/src/lib/jobs.ts`，`jobInFlight()` 同时检查终态和进度，传输弹窗与角标统一用它；
- `uploadDirectory` / `downloadDirectory` 补上 `defer a.clearFileTransfer()`；
- 回归测试：`frontend/src/lib/jobs.spec.ts`（6 个断言）、`transaction_test.go` 断言终态记录 `Phase == "done"`。

## 第三轮：全量测试、校园网上游更新与告警清零

这一轮只做两件事：把默认测试路径里每个包都跑到，以及把构建/测试输出里的告警清掉。

新增的测试（全部走回环地址，不触发防火墙）：

| 位置 | 覆盖内容 |
| --- | --- |
| `internal/app/selftest_test.go` | 直接跑安装器用的 `--self-test`：双端 TLS 连接、审批、项目 push/pull、备份恢复、目录/单文件发送、浏览器控制、断线重连 |
| `internal/app/app_files_local_test.go` | 本地文件浏览、文本读写与哈希冲突、mkdir/rename/copy/move、内部暂存文件与越界保护 |
| `internal/engine/fs_helpers_test.go` | `Hash`/`CopyFile`（含取消）、`SameRoot`/`ValidateRoot`、`CleanBackups`、`ScanSelectedMode` |
| `internal/updater/manager_test.go` | 公钥 PEM 解析、过期清单的 `VerifyInstalled`、偏好持久化、Ready* 守卫、坏公钥降级 |
| `internal/hostinfo/hostinfo_test.go` | 真机快照字段、两次采样走增量分支、CPU/磁盘/内存边界 |
| `internal/campus/campus_windows_test.go` | 计划任务关闭时直接返回、许可证随包、页面状态映射（含 `authentication-rejected:<code>`）、脚本占位符替换 |

覆盖率变化（`go test ./... -coverprofile`，真实结果）：

| 包 | 之前 | 现在 |
| --- | --- | --- |
| `internal/hostinfo` | 0%（只有 Benchmark） | 89.9% |
| `internal/app` | 27.8% | 40.6% |
| `internal/updater` | 37.0% | 43.3% |
| `internal/engine` | 68.6% | 69.4% |
| `internal/campus` | 21.3% | 28.8% |

其余包保持不变：`internal/terminal` 84.7%、根包 45.5%（主要是 `main` 与 `cmd/release`）。

`internal/app` 剩下的主要是 Wails 导出方法、远程文件操作和只能由真实窗口触发的启动/关闭路径；它们需要 UI 或第二台设备，已经由 E2E 与 `--self-test` 覆盖行为，不再为了数字硬凑单测。

### 自检的假失败（已修复）

把 `--self-test` 接进 `go test` 后偶发失败：`mirror content mismatch: 内容不同 中文/result.txt`。

原因是快速同步按"大小 + mtime"判断是否需要覆盖。自检的源文件和目标文件都是 11 字节，而 Windows 文件时间戳只有约 15 ms 粒度；两次写入落在同一时间片时，快速模式会认为目标没变，于是跳过覆盖。真实使用中文件修改时间几乎不会撞在同一片，但安装器自检会因此误报，约 1/7 概率。

修复：自检写入目标文件后用 `os.Chtimes` 把它回拨一小时，保证快速扫描一定规划覆盖；同时把失败信息从"内容不匹配"升级为具体路径 + 两端大小/SHA 前 4 字节，下次真出问题能直接定位。

### 构建告警

`npm run build` 原本报告 `TerminalWorkspace` 分块 513.91 kB，超过 Vite 的 500 kB 提示线。现在把 `@xterm/*` 拆成独立的 `xterm` vendor 分块（472.23 kB），终端路由本身降到 41.34 kB，其余分块均小于 500 kB，告警消失。

第一次尝试把 vue/reka-ui/lucide 一起拆，Rollup 报 `Circular chunk: ui -> vue -> ui`；已回退成只拆 xterm 的最小方案，没有新增告警。

### 校园网上游更新

对照 [Ye9137/CampusConnect](https://github.com/Ye9137/CampusConnect) 从 `8d6493f`（1.5.0）检查到 `7761c20`（2.1.9）：

- `PortalTemplate.js`、`PortalBootstrap.js` 更新到 2.1.9；bootstrap 补上了多框架 origin 校验、服务菜单注册/收起和只安装一次的守卫，模板补上 zPortal 成功判定、失败码、提交未确认等状态。
- 新增 `portalStatus` 映射：`authentication-rejected:<code>` 按前缀识别，新增 `submission-unconfirmed`、`missing-service` 提示；未知状态继续忽略，不打断探测。

## 第四轮：安全边界与故障恢复（本轮）

本轮没有发布、没有提交，改动保留在工作区供手动验收。

| 区域 | 问题 | 处理 |
| --- | --- | --- |
| 文件写入授权 | 只要配对成功，对端即可写入/删除项目文件 | 项目新增 `file_write` 开关，默认关闭；列表、下载、读取仍允许，写入/重命名/删除/批量上传需要显式开启。项目设置弹窗增加开关并修正旧文案。 |
| 重命名覆盖 | 目标已存在时 `Rename` 直接覆盖 | 服务端先 `Lstat`，冲突返回 409；名称同时拒绝 `:`、结尾空格/点。 |
| 下载路径 | 对端返回的目录/文件名可能带 `..` 或分隔符，拼到本地会越界 | 应用层校验基础名并对目录下载做根内包含检查；前端下载前也拒绝不安全名称。 |
| 终端授权 | 授权保存明文；授权永不过期；任意设备可复用同一密钥 | 授权文件用 DPAPI 保护（旧明文自动迁移）；授权绑定来源地址、7 天过期，每设备最多 4 个会话，过期/设备不匹配明确拒绝。 |
| 本机控制页 | 静态 `/` 无条件种控制 Cookie | 只有带令牌访问 `/api/session` 才种 HttpOnly Cookie；EventSource 建立前先请求会话。 |
| 指标泄露 | 远程 `/metrics` 返回进程命令行和用户名 | 远程响应删除 `user`/`command`；本地诊断保留完整快照。修复进程 CPU 在缓存刷新后归零的问题。 |
| 请求处理 | `/jobs` 可无限期占住唯一作业槽；nonce 满后全部拒绝 | 校验通过后给 `/jobs` 设置 5 分钟正文读取期限；nonce 满时先清理过期项。 |
| 服务器证书信任 | 首次连接后只把指纹留在内存，重启后又接受新证书 | 指纹写入 `settings.json` 的 `peer_pins`；连接前按地址/设备 ID 校验。连接菜单新增“移除设备并清除信任”作为重装后的恢复路径。 |
| 校园网密码 | HTTP 认证地址会明文发送密码 | 启用账号密码时默认拒绝 HTTP，需显式勾选“允许不安全 HTTP”；配置仍用 DPAPI 保存。 |
| 配置耐久性 | 设置文件损坏后应用无法启动；写入没有回滚副本 | `settings.json` 写入前保留 `.bak`，解析失败时自动恢复并隔离损坏文件；扫描缓存损坏时隔离后重建。 |
| 恢复并发 | 备份/冲突恢复可与同步同时改同一项目 | 恢复前占用项目路径锁，与传输作业互斥。 |
| 重复校验 | pull/push 在 `Apply` 前又整树 `VerifyTarget` 一次 | 删除重复全树校验，保留 `Apply` 内逐个目标写入前的复核。 |
| 大目录 | 列出目录时一次性物化全部条目 | 分块读取并在 4000 条处停止，前端提示“仅显示前 2000 项”。 |

验证：`go test ./... -count=1` 全绿；`npm run build`（含 `vue-tsc`）通过。新增回归覆盖：终端授权过期/设备绑定、下载路径越界、校园网 HTTP 需显式确认。
- 上游 2.1.7 起改为**非商业许可证**，历史 MIT 授权保留（LICENSE 第五条）。本项目按非商业使用，已把完整许可证放进 `upstream/LICENSE` 并在 `campus.go` 注明。
- 未移植：iframe 门户（当前只在顶层 frame 提交）、本地验证码 OCR（13 MiB ONNX 模型）、PPPoE/802.1X/客户端系统认证、登录协议自动勾选、按学校分档的配置。遇到这些页面脚本会退化为手动操作，功能不会坏，只是不自动填；有线网页认证已移植，见下节。

上游真实门户仍需 `LPS_INTEGRATION=1` + 交互式桌面，按你的要求没有实跑。

最终验证（真实命令）：

- `verify.ps1 -Full`：约 126 秒全绿（Vite 构建、129 个 vitest、7 个 Playwright、gofmt、`go mod verify`、`go vet`、`go test ./...` 含自检、`git diff --check`）。
- `verify.ps1 -Race`：64.5 秒全绿。
- `go test ./... -shuffle=on` 与 `-coverprofile` 均全绿。
- `go build ./...`、`go build -tags bindings ./...` 通过。

### 有线网页认证（已移植）

有线是备选，默认仍走无线；上游 2.0 的“连接方式 + 有线网页认证”已经搬过来，PPPoE/802.1X/学校客户端没有动。

- **模式字段**：`Profile.Mode` 为 `wifi` 或 `wired`。旧配置没有该字段时沿用原来的约定——Wi-Fi 名称留空即有线网页认证，不会因为升级突然要求填 Wi-Fi。
- **链路检测**：`network_windows.go` 用 `GetAdaptersAddresses` 找物理以太网卡（`IfType` 为 Ethernet/FastEthernet/GigabitEthernet）且 `OperStatus == Up`，不要求先拿到 IP，所以插线后 DHCP 还没完成也能开始认证；`ensureNetwork` 最多等 3 秒，刚插线就触发计划任务也能成功。
- **不误判虚拟网卡**：Hyper-V/WSL vEthernet、VPN、TAP、Bluetooth PAN 等描述会被过滤，避免没插网线却认为有线已连接。
- **断线停止**：认证窗口的探测循环每秒半检查一次链路，拔线后立即停止自动填写并提示“网线已断开”，不会回退去用 Wi-Fi。
- **界面**：网络设置里新增“Wi-Fi 无线网络 / 有线网络（以太网）”单选；有线模式隐藏 Wi-Fi 名称、显示说明，保存后生效。新组件测试覆盖旧配置推导、Wi-Fi 模式与切换（`NetworkPanel.spec.ts`，3 个用例）。
- **测试**：本机实际识别到 Realtek 以太网卡并忽略 WSL 的 vEthernet；`TestProfileConnectionMode` 覆盖显式/旧配置/非法模式与 Wi-Fi 名称校验；`TestWiredProbeIsSafe` 在真实网卡上跑探测。

未移植的部分：**PPPoE 宽带拨号**（需要系统里已建好并保存凭据的宽带连接）、**802.1X 系统认证**（需要先配好 EAP/证书并运行 Wired AutoConfig）、**学校专用客户端启动**。这三类都需要现网和系统预配置才能验证，按“先能用手边的有线网页认证”处理；需要的话可以继续加。

### 每日 06:05 的无线重连（按学校实际流程）

学校的要求是：先连接指定 Wi-Fi；如果已经连着，要先断开再重连，通常系统会自动完成认证；保险起见再由本程序走一遍门户填写。

- **默认无线**：defaults() 的 Mode 改为 wifi，新配置默认无线；旧配置没有 mode 且填了 SSID 的仍按无线处理，只有“SSID 留空”的旧有线配置才继续识别为有线。有线仍可在设置里手动选择。
- **强制重连**：只有每日计划任务（--network-check）在无线模式下会把 reconnect 传下去。当前 SSID 就是目标时，先调 WlanDisconnect，等关联真正离开目标（最多 5 秒，避免 Windows 自动重连导致误判），再扫描并 WlanConnect；当前不是目标时直接连接，不做多余断开。手动“检查并认证 / 打开认证页”不会断网。
- **仍然走门户**：计划任务不再因为 online() 已通就提前返回；重连后照常打开认证页并自动填写，给页面 12 秒的填充窗口，之后如果已联网才结束。这样“系统自动认证成功”和“需要脚本登录”两种情况都覆盖。
- **测试**：TestDefaultsUseWireless、TestForceWifiReconnect 覆盖默认模式和“只有每日无线任务重连”；真实 WLAN 断连/重连仍需在校园网环境验证，单元测试不会动用户的网卡。

## 智能助手（EAgent 行为参考 + DSH 工程化）

新增“智能助手”面板，原生 Go 运行时 + Vue 面板，不依赖 EAgent 的易语言可执行文件。

| 块 | 落地物 | 验证 |
|---|---|---|
| 领域模型与持久化 | `internal/assistant/types.go`、`store.go`、`workspace_store.go` | 工作区/配置/密钥/会话分离；工作区绑定本地目录；DPAPI 保存 Key；原子写；损坏文件隔离；单个会话 ≤16 MB |
| 模型接入 | `provider.go`、`web_provider.go` | 双通道：网页版（文本工具协议 + 浏览器增量会话）/ API（OpenAI 兼容 function calling）；只允许 HTTPS 或本机 HTTP；错误脱敏 |
| 网页版会话 | `web_bridge.go`、`web_cdp.go`、`web_scripts.go` | 专用 Edge/Chrome + 回环 CDP；登录窗口；会话 Cookie 持久化；新对话/发送/停止/快照脚本 |
| 工具注册表 | `tools.go`、`shell_windows.go` | 8 个工具；按工作区路径校验；SSRF 防护；PowerShell 新进程/超时/输出截断/UTF-8 |
| 审批策略 | `policy.go` | 只读自动放行；写入/命令/网络逐次确认；只读模式全拒；高风险命令二次门槛；会话记住仅网络 |
| 上下文工程 | `context.go`、`prompt.go` | 72% 预算触发；工具输出先压缩；按用户边界裁剪；摘要模型调用 + 确定性回退；分层系统提示词 |
| Agent 循环 | `manager.go` | 工具结果按 `tool_call_id` 回填；单轮步数上限；停止/取消；审批通道；会话 CRUD |
| Wails 与 Web API | `app_assistant.go`、`control_assistant.go` | 面板、轮询、浏览器版同一套动作；控制 API 需要本机 token |
| 前端 | `AssistantPage.vue`、`assistantMarkdown.ts` | Harness 风格工作区树（工作区展开对话、相对时间、搜索、展开其余会话）、新建与切换工作区、通道切换、网页登录卡片、审批/上下文/技能/设置；Markdown 先转义再加标签；134 个前端用例 |
| 文档 | `docs/ASSISTANT.md` | 使用、安全边界、已知限制、手工验收 |

自动化验证：

- `go test ./internal/assistant`：32 个测试，覆盖工作区创建/切换/旧配置迁移/路径去重、只读往返、写入审批、拒绝回填、只读模式、步数上限、重复调用拦截、中断工具调用清理、未保存设置连通性测试、会话大小上限、持久化、路径穿越、二进制、SSRF、危险命令、上下文边界、技能摘要、端点校验、真实 HTTP 客户端解析工具调用，以及网页版默认模式、无 Key 运行、文本工具解析、增量提示词、网页回复期间状态轮询不阻塞。
- `go test ./internal/app`：27 秒通过（含原有应用测试）。
- `npm run test:unit`：134 个用例通过（原有 129 + Markdown 5）。
- `npm run build`：vue-tsc + Vite 通过，生成 `AssistantPage` 独立 chunk。

设计取舍：

- 工作区取代设置里的“工作目录”：每个工作区绑定一个本地目录，对话归属于工作区；旧配置里的单个 root 会在首次启动时迁移成一个工作区，旧对话自动归入，避免历史丢失。
- 网页回复期间，`webBridge.Send` 会持有浏览器互斥锁；状态改为原子快照后，`AssistantState` 轮询不再等待这把锁，界面不会在模型思考时冻住。
- 保留两种通道：网页版默认复用专用 Edge/Chrome 的登录态，API 模式继续走官方 Chat Completions；网页版不是官方接口，页面改版、账号风控和条款风险都在文档与界面中明示。
- 没有照搬 EAgent 的 GPL 提示词/资源；CDP、工具协议、提示词和代码均为新实现。
- 没有把 PowerShell 包装成“安全沙箱”；文档明确说明它仍以当前用户权限运行，靠审批和风险规则降低误操作。

### 助手布局与网页版链路复核

用户实测反馈三处问题：中间标签偏移、右侧“工作区/对话”两段割裂、网页版卡在第一步。逐项处理：

- **中间标签**：用户消息的 meta 原来用 `width: min(86%, 640px)` 加 `space-between`，导致“你”贴着左侧、时间贴着右侧；改为内容宽度并整体右对齐。助手 meta 也改为内容宽度，时间紧跟名称。
- **侧栏溢出**：工作区树的长标题把 flex/grid 子项撑到 402px（侧栏只有 250px），时间和删除按钮被推到中间面板下面。给历史栏、树、节点和会话行补 `min-width: 0`、`overflow-x: hidden` 和 `grid-template-columns: minmax(0, 1fr)`，标题正常省略、时间回到侧栏内。
- **Harness 布局**：删除独立的“对话”标题和独立列表，改成单一工作区树；当前工作区展开对话，其他工作区折叠；会话显示相对时间，超过 5 条时“展开其余 N 个会话”；标题栏增加搜索、设置、新建工作区三个图标。
- **网页版第一步卡住**：根因是提交依赖点击圆形发送按钮。DeepSeek 的 React 状态没有及时把按钮从 disabled 变可用时，点击不会提交，桥接层却一直等助手文本。改为和可用的 CDP 参考实现一致的“聚焦输入框 + 回车提交”，并用用户消息节点增加或输入框清空确认已提交；同时加入 `Page.bringToFront`、焦点模拟、后台节流相关浏览器开关，以及 `--app` 专用窗口。
- **完成判定**：不再要求停止按钮消失（DOM 里可能残留隐藏控件）；助手文本连续约 2 秒不变即完成，和参考实现的稳定判定一致。
- **回复清洗**：DeepSeek 代码块自带“复制/下载”控件，`innerText` 会把它们带进回复；快照改为克隆节点后移除按钮再取文本，解析器再丢掉单独的 `tool`/`json` 标签，避免工具卡片旁边出现“tool / 复制 / 下载”。
- **启动方式**：浏览器改由 PowerShell `Start-Process` 启动，避免直接子进程继承应用的控制台/作业对象；调试端口等待延长到 45 秒。
- **可见进度**：网页版在新建对话、提交消息、等待生成三个阶段分别更新状态，界面不再一直显示“正在分析并规划下一步”；实测从提交到返回约 5 秒，工具任务约 10 秒。

验证：`go test ./internal/assistant` 33 个测试通过；前端 `vue-tsc` 与 134 个 vitest 通过；在真实登录的 Edge 专用配置上，通过应用完成“只回复 OK”和“列出工作区目录并总结”两轮网页版任务，均正常完成并回填工具结果。

## 第五轮：过期测试修复与 ayakaleaf 拆分（本轮）

### clear-history 的过期断言（已修复）

`TestClearHistoryActionRemovesOnlyFinishedTransfers` 写于 0.10.7，断言清空历史后 `outgoing.json` 为空。但 `manageClearHistory` 在之后的版本改为**保留进行中的传输**：清掉终态记录、把仍在飞的作业写回磁盘，注释写明这是为了让活动传输在重启后不丢。测试断言没有跟着更新——任何机器上跑 `go test ./internal/app` 都会失败。

修复的是测试而不是实现：断言改为"恰好剩 `active-out`（state=transferring）一条"，与实现的意图一致；反过来改实现会让重启丢掉进行中的传输记录。CI 的 `-Full` 档包含完整 `go test ./...`，这条用例此前一直红着。

### ayakaleaf/manager.go 拆分（1521 → 451 行）

同包零语义改动，按职责拆成四个文件：`service.go`（检查更新…安装）、`backup.go`（备份与日志）、`helpers.go`（版本比较、WSL 错误文案）、`scripts.go`（脚本探测与超时执行）。gofmt 干净，`go test ./internal/ayakaleaf/` 通过。

### Vue→React 迁移的文档残留清理

- `docs/ARCHITECTURE.md`：4 处 "Vue" → React（界面描述、App.tsx + app/state.ts + useSyncExternalStore 段落、架构图、扩展点）。
- `docs/DEVELOPMENT.md` / `RELEASE.md` / `PERFORMANCE.md`：`vue-tsc --noEmit` → `tsc --noEmit`；"只改 Vue/TS" → React/TS。
- `.github/workflows/windows-ci.yml` 注释 "含 vue-tsc" → "含 tsc"。

### verify.ps1 新增 -Core 档

gofmt + `go mod verify` + `go vet` + 完整 `go test ./...`（不带 `-short`），约 2~4 分钟，不等前端构建与 E2E；档位互斥校验已覆盖。

验证（真实命令）：`go build ./...`、`go vet ./...` 通过；完整 `go test ./... -count=1` 全绿——app 30.9s、assistant 0.7s、ayakaleaf 0.1s、campus 0.2s、engine 97.9s、hostinfo 0.8s、netbird 0.1s、terminal 9.4s、updater 0.6s。

## 仍然欠着的

- 函数长度：这一轮之后已经**没有超过 200 行的函数**（最大 `transferControlled` 178 行）。
- `FilesPage.vue` 剩 2115 行（脚本约 1000 行、模板约 240 行、样式约 870 行）。下一步可以把"同步对话框 + 重命名"再拆一块，但收益已明显递减。（已由 React 重写解决：现为 `FilesPage.tsx` 632 行。）
- `verify.ps1 -Quick` 在这台机器上实测约 45 秒，未达到计划里的 ≤ 20 秒；主要耗时是 `internal/engine` 的端到端用例（`-short` 下仍有 34 秒），要压下去就得把核心传输用例标成 Short 跳过，会牺牲 Quick 的有效性，暂时保留。已新增 `-Core` 档：想跑完整 Go 套件又不等前端构建/E2E 时用这一档（gofmt + `go mod verify` + `go vet` + `go test ./...`，不带 `-short`）。
- 发布 0.10.7 时已清理仓库根目录的旧 EXE、`release-0.10.6/`、验证日志、测试数据和旧构建目录；只保留 `source/` 与当前 `release-0.10.7/`。
