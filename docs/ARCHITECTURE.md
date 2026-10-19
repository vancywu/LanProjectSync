# 架构说明

本文描述邻同步（LanProjectSync）当前实现的组件边界、数据流、事务模型和资源限制。它面向维护者，不改变任何运行时行为或默认配置。

## 目标与约束

- **平台**：Windows 10/11；依赖 ConPTY、WLAN API、DPAPI、计划任务和 WebView2。
- **部署**：单文件 EXE，前端资源嵌入二进制；不依赖 Python 或外部服务。
- **网络**：局域网直连，不经过云端；默认 TCP `47831`，UDP 发现 `47832`。
- **安全边界**：配对码是预共享密钥；覆盖/删除默认需要接收端批准；终端需要单独授权。
- **数据安全**：先暂存、再日志化应用；失败或中断可回滚/恢复；备份可选。

## 运行形态

| 形态 | 入口 | 说明 |
|---|---|---|
| 桌面客户端 | 无参数启动 | Wails + WebView2，加载嵌入的 Vue 界面 |
| 浏览器模式 | `--web` | 仍启动 Wails（隐藏窗口），自动打开环回控制服务 |
| 控制服务 | `--serve` | 只启动 `127.0.0.1` 上的本地 HTTP 控制服务 |
| 自检 | `--self-test <report>` | 隔离环境启动双端内核并执行完整传输 |
| 校园网认证 | `--network-check`、`--network-check-now`、`--network-portal` | 由计划任务或用户触发 |
| 更新替换助手 | `--apply-update-helper <args>` | 由更新流程调用，替换正在运行的 EXE |

桌面与浏览器模式共用 [app.go](../rewrite/app.go) 的状态和命令分发；浏览器模式通过 [control.go](../rewrite/control.go) 暴露只读状态、动作、文件列表和终端接口。

前端以 [App.vue](../rewrite/frontend/src/App.vue) 为外壳（导航、设备列表、进度与模态框），`composables/useApp.ts` 保存 UI 状态/逻辑，`pages/` 下的五个页面通过 `provide/inject` 共享同一份上下文；页面切换仍使用原来的 `v-show` 行为。

## 分层

```text
Vue 3 (App.vue / TerminalPanel / NetworkPanel)
        │ Wails bindings                 │ 浏览器: fetch + SSE
        ▼                                ▼
App 编排层 (app.go, app_state.go, app_peers.go, app_sync.go, app_actions.go, control.go, terminal.go)
        │
        ├── engine.Service   入站 TLS/HTTP 服务：发现、审批、作业、落盘
        ├── engine.Client    出站 TLS 客户端：清单、上传、下载、续传、多路径
        ├── campus.Manager   校园网门户认证与计划任务
        ├── terminal.Manager ConPTY 会话与终端授权
        └── updater.Manager  签名更新清单、分块下载、安装助手
```

### 主要包

| 包 | 职责 | 关键文件 |
|---|---|---|
| `main` | 进程入口、Wails 生命周期、CLI 模式、自检 | [main.go](../rewrite/main.go)、[app.go](../rewrite/app.go)、[app_actions.go](../rewrite/app_actions.go)、[app_state.go](../rewrite/app_state.go)、[app_peers.go](../rewrite/app_peers.go)、[app_sync.go](../rewrite/app_sync.go)、[selftest.go](../rewrite/selftest.go) |
| `internal/engine` | 协议、扫描、计划、传输、事务、恢复 | [network.go](../rewrite/internal/engine/network.go)、[network_routes.go](../rewrite/internal/engine/network_routes.go)、[client.go](../rewrite/internal/engine/client.go)、[scan.go](../rewrite/internal/engine/scan.go)、[plan.go](../rewrite/internal/engine/plan.go)、[apply.go](../rewrite/internal/engine/apply.go)、[restore.go](../rewrite/internal/engine/restore.go) |
| `internal/campus` | 校园网门户脚本、WLAN、DPAPI、计划任务 | [campus.go](../rewrite/internal/campus/campus.go) |
| `internal/terminal` | PTY 会话、屏幕仿真、授权与凭据 | [manager.go](../rewrite/internal/terminal/manager.go) |
| `internal/updater` | 清单验签、分块下载、EXE 替换 | [manager.go](../rewrite/internal/updater/manager.go)、[manifest.go](../rewrite/internal/updater/manifest.go) |
| `cmd/release` | 生成 Ed25519 签名更新清单 | [main.go](../rewrite/cmd/release/main.go) |
| `cmd/release-verifier` | 离线校验 EXE 与签名清单 | [main.go](../rewrite/cmd/release-verifier/main.go) |

## 同步数据流

### 项目推送（push）

1. 通过 UDP 广播发现设备，或手动输入 `IP:47831`；配对码不一致时进入配对流程。
2. `GET /info` 获取设备名、项目、并发数和能力表；客户端据此决定快速扫描、批量、多路径等策略。
3. 两端并行扫描：发送端扫描本地项目，接收端通过 `GET /manifest/<project>` 返回目标清单。
4. 发送端用 `BuildPlanMode` 生成 `copy` / `mkdir` / `delete` 动作，并展示预览。
5. 接收端在 `POST /jobs` 中收到计划并进入 `waiting`；用户批准后进入 `checking`，重新校验目标、创建暂存区、按需备份。
6. 发送端逐文件/分块上传；接收端校验摘要、记录已接收文件、维护 range 锁。
7. 接收端 `POST /jobs/<id>/commit` 触发暂存区应用；发送端轮询作业状态，直到完成或失败。
8. 应用完成后清理暂存区；失败时使用 journal 回滚。

### 项目拉取（pull）

接收端发起 `POST /jobs` 请求，方向为 `pull`。对端批准后，本机按计划从对端下载到暂存区，再在本机应用。发送端的 `POST /jobs/<id>/finish` 用于告知对端已完成接收。

### 独立文件/文件夹

`Request.Kind` 支持 `single-file`、`single-directory`。接收端批准时选择保存目录；文件夹可走批量/快速路径。该项目同步复用同一套暂存、校验和应用逻辑，但没有项目映射。

### 链接与保留名称

扫描器不会跟随符号链接、目录联接（junction）或 Windows 保留名。这些路径不会进入清单，而是记录到 `Plan.Skipped`：

- 链接本身不会传输；链接指向的内容也不会被复制，避免循环、越出项目根目录或复制 pnpm/构建工具的全局存储。
- 计划构建会删除落在 `Plan.Skipped` 下的 `copy`、`mkdir` 和镜像 `delete` 动作，防止覆盖目标端链接或误删链接目录中的内容。
- 发送端把 `Plan.Skipped` 随计划传给接收端；新发送端只向声明 `skip_links` 能力的对端发送含跳过项的计划，旧版对端会收到升级提示，避免其重建计划时重新引入危险动作。
- 扫描缓存/快速扫描使用同一规则；恢复事务重建计划时也保留跳过集合。
- 前端会在状态栏和日志中提示跳过数量与示例路径。需要完整同步某个链接目录时，应先将其改为普通目录或显式排除该目录，再执行同步。

## 事务与恢复

应用阶段在项目根目录创建 `.lps-transfer-<job>` 暂存目录，并在数据目录写入 `backups/<job>/`：

- `plan.json`：已批准的差异计划。
- `journal.json`：根目录、状态、摘要、已应用数量、批量目录标识。
- `operations.jsonl`：每 128 个动作一组、先写盘再执行的恢复意图。

应用步骤：

1. 校验暂存文件摘要和大小。
2. 校验目标端当前内容没有被第三方修改。
3. 写入 journal 和 intent。
4. 逐动作执行 `copy` / `mkdir` / `delete`；每批前 fsync。
5. 成功：状态置为 `complete`，清理暂存区和临时回滚数据。
6. 失败/取消：读取 journal，按 intent 逆序恢复；失败则保留 `recovery_required` 供历史页手动恢复。

备份关闭时，不复制旧文件，而是在同一卷的 `.lps-rollback-<job>` 中使用 rename 暂存旧文件：

- rename 只移动目录项，不产生大文件复制，应用速度更快。
- 成功后删除回滚目录；失败时 rename 回原位。
- 崩溃后 journal 仍在，历史页可基于临时旧文件恢复。
- 回滚目录名属于引擎保留名，扫描会跳过。

## 并发与资源边界

| 资源 | 当前限制 |
|---|---|
| 传输端口 | TCP `47831`（可由设置修改） |
| 发现端口 | UDP `47832` |
| 入站连接 | 最多 256 个并发连接 |
| 作业槽 | 同时 1 个活动作业（`JobSlots`） |
| 批量上传槽 | 8 个（`BatchSlots`） |
| 数据请求槽 | 32 个（`DataSlots`） |
| 文件清单 | 单端最多 2,000,000 项；计划最多 3,000,000 项；选择最多 100,000 项 |
| JSON 请求体 | 最大 1 GiB |
| 非重放窗口 | 130 秒；最多缓存 250,000 个 nonce |
| 认证失败 | 每分钟 8 次后封禁 1 分钟 |
| 并行分块 | 8 MiB/块；worker 数受并发设置和缓冲区预算约束 |
| 终端 | 最多 8 个会话；每会话输出缓冲 2 MiB |
| 更新 | 资产最大 512 MiB；清单最大 256 KiB；分块 1 MiB |

传输路径（`TransferPaths`）同时维护连接槽和数据缓冲区预算；控制请求不等待大文件缓冲区。多网卡路径按探测结果和失败历史调度，瞬时 range 冲突不会直接禁用健康网卡。

## 数据目录

默认 `%LOCALAPPDATA%\LanProjectSync-Go`（`--data` 可覆盖）：

| 文件/目录 | 内容 |
|---|---|
| `settings.json` | 设备 ID/名称/配对码、端口、并发、备份开关、项目、收藏、映射、自动批准授权 |
| `device.crt`、`device.key` | 设备自签名 TLS 证书与私钥 |
| `scan-cache.bolt` | bbolt 扫描缓存 |
| `backups/<job>/` | 事务 journal、计划、旧版本备份 |
| `staging/<job>/external.json` | 暂存区注册表，用于启动清理 |
| `incoming.json`、`outgoing.json` | 接收/发出的作业视图 |
| `activity.log` | 最近 200 条活动日志 |
| `terminal-permissions.json` | 终端授权（服务端保存哈希） |
| `terminal-credentials.dat` | 终端客户端凭据（DPAPI 加密） |
| `network-auth.dat` | 校园网凭据（DPAPI 加密） |
| `network-status.json` | 最近一次认证结果 |
| `updates/` | 更新偏好、下载分块、就绪的 EXE |

项目文件本身不在数据目录中；数据目录与项目目录的重叠会被拒绝。

## 扩展点

- **协议能力**：在 `/info` 的 `Capabilities` 中新增布尔能力，旧端会忽略未知键。见 [PROTOCOL.md](PROTOCOL.md)。
- **新路由**：在 [network_routes.go](../rewrite/internal/engine/network_routes.go) 的 `handle` 中增加鉴权后的路由；客户端在 [client.go](../rewrite/internal/engine/client.go) 中封装调用。
- **终端**：`terminal.Manager` 通过 `SetTerminal` 注入到 engine；`remote_terminal` 能力按平台是否支持动态给出。
- **更新**：`engine.UpdateProvider` 只暴露清单和分块读取；实际下载/安装由 `updater.Manager` 负责。
- **界面**：页面在 [App.vue](../rewrite/frontend/src/App.vue) 中按 `page` 切换；终端与网络面板为异步组件。

## 非目标

当前实现不提供云同步、跨平台客户端、断点续传之外的增量内容算法（如 rsync delta）、文件锁语义或 ACL 继承。这些属于独立设计议题，不应在未更新协议文档的情况下隐式加入。
