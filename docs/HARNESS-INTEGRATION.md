# GeneralStore 的 Harness 接入设计

GeneralStore 让运行在同一台电脑上的 Harness 调用已配对设备的协作能力。首发交付设备与项目查询、目录与主机状态浏览、同步预览、推拉、独立发送、任务查询与取消。桌面端负责连接、权限、批准和任务。终端接入排在同步与发送通过双端验收之后。 [开发计划](HARNESS-IMPLEMENTATION-PLAN.md)

内置助手复用本机 Harness 运行时，通过此处的 MCP 接口使用协作能力。 [内置 Harness 和网页桥接](LOCAL-HARNESS.md)

## 1. 实现位置

```mermaid
flowchart LR
    Harness["本机 Harness"] -->|MCP stdio| Adapter["GeneralStore --mcp"]
    CLI["GeneralStore ctl"] --> IPC["本机 IPC"]
    Adapter --> IPC
    IPC --> App["运行中的 GeneralStore"]
    App --> Approval["桌面确认与任务状态"]
    App --> Engine["现有同步引擎与连接"]
    Engine -->|局域网或 NetBird| Peer["对端 GeneralStore"]
```

| 现有边界 | 接入要求 |
| --- | --- |
| `app.NewApp` 创建同步服务，持有设备发现、连接、活动作业和数据目录。`engine.OpenCache` 打开 bbolt 扫描缓存 | 桌面实例继续持有这些资源。`--mcp` 和 `ctl` 在 `runtimeAssets()` 前分流，只连接指定数据目录对应的桌面实例 |
| `prepare` 读取 `a.client` 和 `a.peer`，写入 `a.preview`。`prepareProject` 更新项目映射和扫描缓存，`prepareStandalone` 可能唤起文件选择框 | 提取以明确设备连接和项目路径为输入的扫描、计划和提交入口。桌面适配层继续处理当前设备、窗口、映射与预览，Harness 调用有自己的会话和预览 |
| `submit` 校验预览、创建 `Request`、读取桌面自动批准令牌，再处理申请、续传记录和结果 | 提取共用任务驱动，令牌的选择留在调用侧。Agent 来源显式进入作业请求和审批流程 |
| `engine.Service` 在服务端控制任务槽与路径锁。`a.runTask` 管理本机活动任务及退出、更新前的空闲检查 | Agent 作业复用这些占用规则，桌面端、自动同步与 Agent 争用时统一返回忙碌状态 |
| 终端采用授权过的 PTY 会话，输出以增量流和影子屏幕呈现 | 终端接入单独交付，复用宿主生命周期和权限。批量执行采用由对端用户定义的项目任务 |

实现依据见 [桌面入口](../rewrite/main.go)、[应用初始化](../rewrite/internal/app/app.go)、[同步与发送](../rewrite/internal/app/app_sync.go)、[引擎作业](../rewrite/internal/engine/network_jobs.go)、[终端配对与缓存](../rewrite/internal/app/terminal.go)。

### 包与接口

| 位置 | 职责 |
| --- | --- |
| `internal/agentapi` | 本机监听与客户端、会话、消息边界和结构化错误。平台代码复用现有终端宿主的管道及 socket 设计 |
| `internal/mcpserver` | 使用官方 Go SDK 注册 Stdio 工具，把协议请求映射到 `agentapi`。`stdout` 专用于 MCP 消息，诊断写入 `stderr` |
| `internal/app` | 处理项目授权、显式寻址、预览、桌面确认与任务。共用函数接收上下文、项目与设备连接，返回结果或进度 |
| `internal/engine` | 复用现有加密传输、暂存、事务、续传和路径校验。增加 Agent 来源和对应的对端审批规则 |
| 桌面 React 界面 | 「AI 接入」设置、待确认任务和活动指示。全量差异继续使用现有审阅界面 |
| `main` | 在启动桌面实例前分流 `--mcp`、`ctl` 和现有启动模式 |

MCP 迁移与版本协商由 SDK 负责。开发开始时锁定实际通过客户端联调的 SDK 版本和工具 Schema。MCP 注解帮助客户端展示风险，执行权限以 GeneralStore 本机与对端的策略为准。 [MCP Stdio 规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) · [MCP 工具规范](https://modelcontextprotocol.io/specification/2025-11-25/server/tools) · [官方 Go SDK](https://github.com/modelcontextprotocol/go-sdk)

## 2. 本机控制通道

- macOS 使用当前用户私有目录内的 Unix socket，目录权限为 `0700`，socket 为 `0600`。连接后检查对端 UID。沿用终端宿主对 `sun_path` 长度和短临时目录的处理。
- Windows 使用按当前用户 SID 设置 DACL 的命名管道并拒绝远程客户端。PID 用于审计。IPC 的登录账户校验与项目操作权限各自生效。
- 启用时向 `<data>/agent-control.json` 原子写入控制协议版本、本次启动的随机实例 ID 和端点名称。数据目录与进程、配置示例之间使用绝对路径。描述文件由桌面端写入，命令行只读。每次启动使用新端点，旧描述文件只会得到连接失败或实例失效。
- 同一操作系统账户内，本机 IPC 可以识别调用进程所属账户。项目范围、写入审批、终端许可和可返回的内容均由桌面策略限定。接入描述文件只存定位信息，配对码、证书与终端凭据继续由原有组件持有。
- 沿用现有长度前缀 JSON 写法。单条请求上限 256 KiB，单条响应上限 1 MiB。客户端检查描述文件中的协议版本，桌面校验请求中的实例 ID。同一连接上的查询逐条应答。工具结果按页返回，完整计划留在桌面端。
- `--mcp` 启动后可完成工具发现。桌面未运行、接入关闭和旧实例失效在第一次业务调用时返回结构化错误。退出、总开关关闭或用户停止接入时，关闭监听和已有会话，并清理本次实例的描述文件。

查询通道见 [macOS socket](../rewrite/internal/agentapi/pipe_darwin.go)、[Windows 命名管道](../rewrite/internal/agentapi/pipe_windows.go)、[帧传输](../rewrite/internal/agentapi/frame.go)。

## 3. 寻址、权限与数据范围

### 3.1 设备和项目

工具通过 `peer_id`、`local_project_id` 和 `remote_project_id` 寻址。界面和结果返回显示名称，设备名重复或地址变化都通过 ID 解析。重用已验证连接时检查设备 ID，重新连接时沿用配对和证书固定流程。连接结果属于本次调用，当前桌面选中的设备与同步范围由桌面端单独管理。

设置中的授权条目以已配对设备为起点，选择它可以浏览的共享项目、可以参与同步的本机和对端项目对，以及可独立发送的本机项目。授权区分浏览、推送、拉取、发送和镜像删除。主开关出厂关闭，授权列表初始为空。配置、审批、更新、重置、配对和权限管理通过桌面界面操作。

本机和对端路径均使用项目相对路径。复用现有 `engine.Relative`、`os.Root` 检查、链接跳过与 `overlapsData`。应用数据与当前账户的密钥、凭据目录不属于可授权项目范围。Agent 使用项目原排除规则及用户在「AI 接入」中设置的额外排除项，选择子路径也遵循这些规则。设置页应显示 `.env` 等项目敏感文件的排除设置。独立发送以已授权的本机项目作为锚点，由现有独立发送流程让对端选择保存位置。

### 3.2 确认点

同步和发送先入队等待发起端桌面确认，确认内容包括设备、方向、项目、范围、预计字节数和覆盖、删除、跳过数量。完整差异可展开。允许一次或拒绝都绑定同一个预览或发送申请，确认有效窗口为 60 秒。

接收方继续使用现有人工审批。推送的对端审批写入，拉取的对端审批读取。应用在 `engine.Request` 固定 `initiator=agent`，普通 JSON 与 `large_json.go` 的紧凑请求都携带该字段。对端通过 `agent_sync_origin` 表明能展示来源及处理代理审批。设备身份沿用现有配对认证。Agent 请求进入人工批准队列，批准一次后可取得本作业 grant。桌面自动批准令牌由桌面路径持有，代理审批不发长期授权。

非镜像推送需要对端支持 `agent_sync_origin`。拉取、镜像和独立发送还需要 `agent_transfer`。浏览与预览继续使用已有能力。镜像授权按推送或拉取的项目对单独设置，缺少镜像许可时执行返回 `SCOPE_DENIED`。拉取预览显示写入本机的范围，镜像删除在发起端确认时列出实际删除项及位置。

### 3.3 输出与审计

列目录只返回相对路径、名称、条目类型、大小和修改时间。主机状态返回 CPU、内存、磁盘与网络聚合数据。同步预览及作业结果返回计数和有界路径样本。完整内容在桌面端查看。接口错误输出保留可用于处理的简短信息，文件绝对路径、凭据、配对信息和终端授权留在原进程。

审计关联时间、操作、权限判定、两端审批结果、设备和项目 ID、`job_id` 与最终状态。记录可通过桌面日志定位。关闭接入会保存关闭状态，撤销会话及未提交的确认，并向 Agent 所属活动任务发出取消。已进入应用阶段的任务仍由引擎完成回滚或报告部分结果，状态栏持续展示真实阶段。

## 4. 预览、确认与作业

1. `gs_sync_preview` 提交扫描任务并返回 `job_id`。桌面复用两端清单与 `BuildPlanModeSkippedExcluded`，生成一份不可变预览，绑定发起会话、对端设备、项目、方向和计划。预览扫描占用桌面与自动同步共用的任务槽。每个桌面实例保留一个 Agent 预览，自完成起有效 10 分钟，新扫描受理后替换旧预览。完成结果含 `preview_id`、计数和最多 12 条动作样本。
2. `gs_sync_execute` 接受 `preview_id` 与 `request_id`。它在受理时占用预览、登记确认，分配贯穿两端的 `job_id`。发起方确认时查看已锁定的计划。批准后桌面复核授权范围、对端身份与排除规则，再提交远端申请。任务槽占用时返回 `BUSY` 并保留预览。
3. `request_id` 是客户端生成的 32 位小写十六进制操作编号。相同会话和参数的重试返回原 `job_id` 和当前状态，相同编号更换预览、发送来源或操作类型会返回 `REQUEST_CONFLICT`。发给对端的 `RequestID` 固定为 `job_id`，对端按同一个编号确认受理。
4. 等待、进度和结果通过 `gs_job_status` 查询。作业计数在所属会话中可查。失败和跳过路径沿用桌面最近一次传输的结果数据，`cursor` 从 0 开始，按 `next_cursor` 分页。已受理作业由 `gs_job_cancel` 取消。
5. `gs_send` 固定设备、项目和相对路径，扫描选中的文件或目录后才提示发起端确认。路径与项目内的拼写一致，排除规则按原项目路径匹配。对端从审批界面选择保存位置，已有相同内容计为跳过。

| 作业状态 | 含义 |
| --- | --- |
| `preparing` | 连接设备、扫描两端或生成差异，`phase` 标识当前阶段 |
| `pending_local_confirmation` | 等待发起端确认 |
| `waiting_peer_approval` | 已请求对端批准，等待授权或保存位置 |
| `transferring`、`paused`、`applying` | 复用引擎实际阶段，返回完成量和总量 |
| `interrupted` | 当前中断，按引擎能力标识可在桌面历史中继续 |
| `cancel_requested` | 已发出取消，等待引擎退出应用或回滚 |
| `completed`、`partial` | 完整完成，或结果包含失败、跳过、未应用项 |
| `rejected`、`failed`、`cancelled`、`expired` | 拒绝、失败、已取消或确认过期，返回可用的原因和结果计数 |

预览、确认及重复调用记录保存在当前 IPC 会话所属的桌面实例。连接丢失时撤销未提交的确认，已提交的任务在桌面继续。桌面重启后，从历史页查看记录并继续可续传任务。Harness 新会话需要重新预览并确认。

文件大小写冲突、源文件修改和应用失败沿用现有计划及事务语义。启用断点续传后，发送或同步中断可从桌面历史继续。继续完成后，同一会话可按原任务编号查询结果，包含接收端选定保存位置时跳过的项。已有备份、临时回滚文件及重试记录继续由引擎管理。

## 5. 工具契约

| 工具 | 参数要点 | 返回与许可 |
| --- | --- | --- |
| `gs_list_peers` | 连接过滤、游标 | 已配对设备的 ID、名称、在线状态及支持能力 |
| `gs_list_projects` | `peer_id` 可选 | 授权的本机与对端项目、已保存映射 |
| `gs_list_remote_files` | `peer_id`、`remote_project_id`、`path`、游标 | 当前页目录元数据，要求浏览授权 |
| `gs_host_metrics` | `peer_id` | 已授权设备的聚合指标 |
| `gs_sync_preview` | `peer_id`、`local_project_id`、`remote_project_id`、`direction`、`selections`、`exclusions`、`mirror` | 扫描任务编号。预览句柄、数量、字节数及示例在任务完成后可查 |
| `gs_sync_execute` | `preview_id`、`request_id` | 执行项目推送、拉取或镜像，触发发起端及对端确认 |
| `gs_send` | `peer_id`、`local_project_id`、`path`、`request_id` | 固定来源对应的发送任务，接收端选择保存位置 |
| `gs_job_status` | `job_id`、结果游标 | 所属会话任务的阶段、计数、进度和终态。扫描任务完成时同时返回预览 |
| `gs_job_cancel` | `job_id` | 只影响所属会话的任务，重复取消返回当前状态 |

查询、预览和状态工具标注 `readOnlyHint`。执行和发送按可能引发写入标注风险，运行时结果附具体覆盖、删除数量。任务取消按 `job_id` 幂等。工具 Schema 固定字段、输入长度、分页上限和枚举，项目 ID 取自工具查询结果。

选择整个项目时，省略 `selections` 或传入空数组等价于 `[""]`。`exclusions` 表示本次计划排除的相对路径，更具体的选择可重新包含被排除目录中的文件。两端项目规则和「AI 接入」的额外排除规则在扫描时生效。`direction` 为 `push` 或 `pull`，`mirror: true` 把镜像删除列入预览。独立发送由服务端根据源对象类型决定单文件或目录。目录与传输作业结果每页最多 100 项，路径及项目参数沿用引擎的限制。

扫描任务完成时的 `preview` 字段。

```json
{
  "preview_id": "e677307275094e9e897fd05a25a6aa49",
  "expires_at": "2026-12-10T09:40:00Z",
  "summary": {"new": 12, "overwrite": 3, "delete": 0, "mkdir": 2, "skipped": 1, "total_bytes": 482301},
  "sample_actions": [{"op": "copy", "status": "new", "path": "cmd/main.go", "size": 4096}]
}
```

```json
{
  "job_id": "ac2890505d1b4a8fa19b04525462ff58",
  "request_id": "7e95ed4dd50749fdb54d66c8cfd46aed",
  "state": "pending_local_confirmation",
  "phase": "agent-confirmation",
  "done": 0,
  "total": 0
}
```

业务错误使用 `code`、`message` 及必要的 `job_id`。MCP 将这些错误映射为工具错误结果。协议错误由 SDK 处理。

| 错误码 | 调用方处理 |
| --- | --- |
| `DESKTOP_NOT_RUNNING`、`DISABLED` | 打开桌面端或由用户在设置中开启接入 |
| `DESKTOP_RESTARTED`、`PREVIEW_EXPIRED` | 刷新设备及计划。已有任务从桌面历史查询 |
| `INVALID_ARGUMENT`、`QUERY_FAILED` | 检查工具参数、游标或指定设备的当前状态 |
| `PREVIEW_FAILED` | 在桌面活动记录查看项目扫描或差异生成失败的原因 |
| `SCOPE_DENIED`、`PATH_DENIED` | 由用户审核授权范围或选择允许的路径 |
| `UNSUPPORTED_CAPABILITY` | 更新对端，或在桌面中操作 |
| `PEER_OFFLINE`、`PEER_IDENTITY_CHANGED` | 离线时等待设备恢复。身份变化时交由桌面执行配对检查 |
| `BUSY` | 等待当前任务结束后从相同操作编号重试 |
| `REQUEST_CONFLICT` | 检查重复编号所对应的原请求 |
| `JOB_NOT_FOUND` | 核对会话和编号，或在桌面记录中查找 |
| `CONFIRMATION_EXPIRED`、`NO_CHANGES` | 重新生成预览，或核对选择范围 |
| `CANCEL_UNCONFIRMED` | 对端尚未确认取消，在桌面核对相同编号的任务 |
| `FINISH_UNCONFIRMED` | 拉取已在本机应用，对端回执尚未确认。作业结果含本机实际应用计数 |

## 6. Harness 配置与命令行

在「设置 → AI 接入」中启用并保存授权。连接已配对设备后可以勾选它共享的项目。设备授权允许查询设备信息及聚合指标，目录查询还需要项目授权。

在同一页的「MCP 客户端配置」选择客户端，然后复制配置。设置页使用当前进程的可执行文件和数据目录生成绝对路径，文件夹名称中的空格保留在参数值内。保持 GeneralStore 桌面端运行。

Codex 将配置段合并到 `config.toml`，再开启新会话。

```toml
[mcp_servers.generalstore]
command = "C:\\Users\\you\\AppData\\Local\\Programs\\GeneralStore\\GeneralStore.exe"
args = ["--mcp", "--data", "D:\\GeneralStore Data"]
```

Claude Code 将 `generalstore` 项合并到项目 `.mcp.json` 的 `mcpServers` 中，并在客户端批准该服务器。

```json
{
  "mcpServers": {
    "generalstore": {
      "type": "stdio",
      "command": "/Applications/GeneralStore.app/Contents/MacOS/GeneralStore",
      "args": ["--mcp"]
    }
  }
}
```

客户端与桌面端在同一账户下运行。可用 `codex mcp list` 查看 Codex 配置，或用 `claude mcp list` 查看 Claude Code 的连接状态。 [Codex MCP 文档](https://learn.chatgpt.com/docs/extend/mcp?surface=cli) · [Claude Code MCP 文档](https://code.claude.com/docs/en/mcp)

随附的 Skill 说明授权项目的查询、预览、两端确认和任务跟踪。 [GeneralStore Skill](../skills/generalstore/SKILL.md)

`ctl peers` 和 `ctl projects` 将查询结果作为 JSON 写入标准输出。子命令接受 `--cursor`，`projects` 另可指定 `--peer <设备 ID>` 查看授权的对端项目。未发布控制端点时，查询返回 `DESKTOP_NOT_RUNNING`，并提示运行桌面端及开启接入。

### 项目同步

1. 在发起端「AI 接入」勾选本机项目与对端共享项目，开启「允许 Harness 请求推送」，添加三者对应的推送授权并保存。
2. 用 `gs_sync_preview` 传入 `peer_id`、`local_project_id`、`remote_project_id` 和 `direction: "push"`。用返回的扫描 `job_id` 调用 `gs_job_status`，取得 `preview.preview_id`。
3. 在同一个 MCP 会话调用 `gs_sync_execute`，传入 `preview_id` 和本次操作的 `request_id`。若调用未收到结果，使用相同参数重试。
4. 发起端在 60 秒内查看差异并点「允许一次」。接收端在「接收」中查看标明 Harness 来源的申请并批准。此时开始实际推送。可用执行返回的 `job_id` 查询作业状态，取消也使用该编号。

拉取时选择拉取授权，并在预览指定 `direction: "pull"`。镜像需在选定方向的项目授权上勾选「允许镜像删除」，再用 `mirror: true` 生成预览。

### 独立发送与 CLI

勾选本机项目和目标设备，开启「允许 Harness 请求独立发送」，添加对应的发送授权。`gs_send` 传入设备 ID、授权的本机项目 ID、项目相对路径及本次的 `request_id`。发起端看过清单并批准后，接收端选择保存目录。文件保存为原文件名，目录整体放在所选保存目录下。

```text
GeneralStore ctl sync --peer <设备ID> --local <本机项目ID> --remote <对端项目ID> --direction pull --select src --exclude src/cache
GeneralStore ctl send --peer <设备ID> --local <本机项目ID> --path reports/summary.txt
```

`ctl sync` 在同一会话完成预览、提交和跟踪。指定 `--mirror` 生成镜像预览，`--select` 和 `--exclude` 可重复传入。`ctl send` 提交发送并跟踪。两个命令均把阶段变化和结果分页逐行输出为 JSON，按 Ctrl+C 可请求取消。`partial` 表示作业已结束且包含跳过或失败项，调用方可读取输出中的计数。CLI 断开后的已提交任务可在桌面处理。

## 7. 终端和后续扩展

终端阶段先通过 `gs_terminal_session` 交付受会话授权限制的状态与纯文本查看。对端用户在终端入口批准会话，许可与桌面用户已有的长期授权独立。工具读取当前会话获准查看的输出窗口或影子屏幕，返回前去除控制序列并限制输出量，沿用原终端会话的结束和撤销语义。操作者继续在 GeneralStore 终端中输入交互命令。

需要自动化远端构建或测试时，扩展 `gs_terminal_exec` 执行对端用户登记的项目任务。对端保存程序路径、固定参数、可传参数类型、工作目录范围和运行上限。请求携带任务 ID 及符合定义的参数，本端和对端的允许范围都必须满足。执行返回退出码、超时状态与有界输出。两端通过 `remote_exec` 协商该独立能力。

Windows 以 Job Object 管理任务及其子进程，macOS 以进程组管理。超时与取消共用清理路径，任务状态在实际回收后更新。输出可能含项目数据，授权界面说明数据会返回给当前 Harness。输出过滤处理已知格式及应用自己的敏感字段，项目权限和人工审批对任意文本仍然生效。

独立的工作区写工具在首发稳定后评估。启用它需要同时满足共享项目的 `FileWrite` 与 Agent 项目权限，并复用文件工作区的写入、版本校验与取消行为。

## 8. 发布与验收边界

`--mcp` 和 `ctl` 编入现有 GeneralStore 主程序，Windows 保持两个发布文件，macOS 保持三个发布文件。安装包的系统代码签名和应用内 Ed25519 更新校验各自验收。macOS 在更新后从 Finder 再启动并验证包签名。预览、会话和待确认请求随桌面实例退出。进程替换后，从现有历史记录查询已提交的任务。

实现后更新 [架构说明](ARCHITECTURE.md)、[协议说明](PROTOCOL.md)、[安全说明](../SECURITY.md) 和 [发布流程](RELEASE.md)，并将完成的阶段方案移入 `docs/archive/`。
