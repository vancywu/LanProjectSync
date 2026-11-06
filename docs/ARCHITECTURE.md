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
| 桌面客户端 | 无参数启动 | Wails + WebView2，加载嵌入的 React 界面 |
| 浏览器模式 | `--web` | 仍启动 Wails（隐藏窗口），自动打开环回控制服务 |
| 控制服务 | `--serve` | 只启动 `127.0.0.1` 上的本地 HTTP 控制服务 |
| 自检 | `--self-test <report>` | 隔离环境启动双端内核并执行完整传输 |
| 校园网认证 | `--network-check`、`--network-check-now`、`--network-portal` | 由计划任务或用户触发 |
| 更新替换助手 | `--apply-update-helper <args>` | 由更新流程调用，替换正在运行的 EXE |

桌面与浏览器模式共用 [internal/app/app.go](../rewrite/internal/app/app.go) 的状态和命令分发；浏览器模式通过 [internal/app/control.go](../rewrite/internal/app/control.go) 暴露只读状态、动作、文件列表和终端接口。`main` 包只留进程入口、版本注入和一层嵌入了 `*app.App` 的绑定外壳 [bind.go](../rewrite/bind.go)。

前端以 [App.tsx](../rewrite/frontend/src/App.tsx) 为外壳（顶部栏、左侧导航、单一状态栏），[app/state.ts](../rewrite/frontend/src/app/state.ts) 用单个模块仓库 + `useSyncExternalStore` 保存 UI 状态/逻辑，`pages/` 下的页面通过路由状态切换并共享同一份上下文；切换时保留终端会话。

## 分层

```text
React 19 + Fluent UI 2 (App.tsx / shell / pages)
        │ Wails bindings                 │ 浏览器: fetch + SSE
        ▼                                ▼
App 编排层 internal/app (app.go, app_state.go, app_peers.go, app_sync.go, app_actions.go, control.go, terminal.go)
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
| `main` | 进程入口、Wails 生命周期、CLI 模式与绑定外壳 | [main.go](../rewrite/main.go)、[bind.go](../rewrite/bind.go)、[app_version.go](../rewrite/app_version.go) |
| `internal/app` | 应用编排：状态、命令分发、连接与同步、控制服务、自检 | [app.go](../rewrite/internal/app/app.go)、[app_state.go](../rewrite/internal/app/app_state.go)、[app_peers.go](../rewrite/internal/app/app_peers.go)、[app_sync.go](../rewrite/internal/app/app_sync.go)、[app_actions.go](../rewrite/internal/app/app_actions.go)、[control.go](../rewrite/internal/app/control.go)、[selftest.go](../rewrite/internal/app/selftest.go) |
| `internal/assistant` | 内置智能助手：工作区、网页版/API 双通道、模型接入、工具注册表、审批策略、上下文压缩、会话持久化 | [manager.go](../rewrite/internal/assistant/manager.go)、[workspace.go](../rewrite/internal/assistant/workspace.go)、[workspace_store.go](../rewrite/internal/assistant/workspace_store.go)、[web_bridge.go](../rewrite/internal/assistant/web_bridge.go)、[web_cdp.go](../rewrite/internal/assistant/web_cdp.go)、[web_provider.go](../rewrite/internal/assistant/web_provider.go)、[tools.go](../rewrite/internal/assistant/tools.go)、[policy.go](../rewrite/internal/assistant/policy.go)、[context.go](../rewrite/internal/assistant/context.go)、[store.go](../rewrite/internal/assistant/store.go) |
| `internal/engine` | 协议、扫描、计划、传输、事务、恢复 | [network.go](../rewrite/internal/engine/network.go)、[network_routes.go](../rewrite/internal/engine/network_routes.go)、[client.go](../rewrite/internal/engine/client.go)、[scan.go](../rewrite/internal/engine/scan.go)、[plan.go](../rewrite/internal/engine/plan.go)、[apply.go](../rewrite/internal/engine/apply.go)、[restore.go](../rewrite/internal/engine/restore.go) |
| `internal/campus` | 校园网门户脚本（vendored CampusConnect 2.1.9）、WLAN 断连重连、有线链路检测、DPAPI、计划任务 | [campus.go](../rewrite/internal/campus/campus.go) |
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
6. 发送端逐文件/分块上传；大文件 push 在双方声明 `delta_cdc` 时，先获取目标旧版本的 FastCDC 签名，只发送变化块补丁；pull 在双方声明 `delta_pull` 时由接收端上传旧文件签名、发送端回传补丁。目标变化、补丁无收益或对端不支持时回退整文件/并行分块。
7. 接收端 `POST /jobs/<id>/commit` 触发暂存区应用；发送端轮询作业状态，直到完成或失败。
8. 应用完成后清理暂存区；失败时使用 journal 回滚。

### 应用与校验优化

- 每个文件在接收时已经校验 SHA-256 并记录 stage 身份；apply 不再重读、重算所有 stage 文件。只有缺少身份记录的旧作业才回退严格校验。
- 目标端不再在 apply 前做一次完整重扫或 quick 路径全量预检；每个动作在写入 journal 意图前即时校验。quick 模式只取元数据，并缓存父目录检查；full 模式仍对动作文件计算 SHA-256。
- 应用阶段复用父目录 stat、已创建目录和 rollback 目录状态，避免同一目录下数千文件重复系统调用；备份阶段不再二次重算整棵备份树。
- 当本次计划只覆盖一个顶层目录且没有跳过/排除内容时，整个子树用目录交换：先把目标旧子树 rename 到回滚区，再把暂存子树 rename 到目标。目标原本不存在时仍是一次提升；目标已存在时，未变化的目标文件会硬链接进暂存树（失败则复制），镜像删除通过“不放入暂存树”完成。任一条目无法安全建模（跳过/排除内容、特殊文件、目录删除等）就回退逐文件 apply。
- 目录交换前会逐一复核目标身份和 copy 动作的旧文件哈希；交换同样保留目标旧文件的 owner/group/DACL，并复制目标目录的 DACL 到暂存目录。重试/回滚 journal 记录 `bulk_swap` 和旧树身份，崩溃在两次 rename 之间也能把旧树放回。跨多个顶层目录时仍逐文件 rename。
- 覆盖已有文件时，把目标旧文件的 owner/group/DACL 复制到暂存文件后再 rename；长路径通过 `\\?\` 前缀交给 Win32 ACL/监听 API。ACL 复制失败不阻断传输。
- 应用阶段对占用/权限错误做 4 次有界重试；仍失败的文件不阻断其他文件应用，暂存副本和 `retry.json` 保留在数据目录，历史页可关闭占用程序后仅重试失败文件。重试不会重传已成功的文件。

### 实验快照与续传

- push 在扫描前把源目录复制到暂存目录，pull 由对端通过 `POST /snapshot/<project>` 创建同样的复制；清单、文件和批次都从暂存副本读取，不依赖 Windows VSS 或管理员权限。每个文件在复制前后检查大小、修改时间和文件身份；整个目录不是原子时间点视图。复制失败会中止操作，不会退回实时扫描。
- 快照记录持久化到 `pending-snapshots.json` / `source-snapshots.json`，支持管理员删除。
- 快照传输失败进入 `interrupted`：保留计划、暂存区、已完成文件和分块标记；每个任务单独写入 `data/interrupted/<任务摘要>.json`，不再因一个任务的状态变化重写全部计划。旧版 `interrupted-jobs.json` 在启动时读取并迁移，迁移成功后才删除。发送端续传会话写入 `transfer-resumes.json`，历史页可继续或删除；重启后服务端重建 interrupted 任务。
- 续传请求是幂等的：`resume-waiting`、已批准、已开始传输、已暂停四个阶段重复请求都不会被误报“已失效”；接收端批准时会保留上一份 grant，并把新旧两份 grant 一起持久化，发送端在批准响应丢失、闪退或接收端重启后仍能用旧记录重试并读取新 grant。暂停不是终态：发送端保留本地记录并明确提示“对端已暂停，请在接收端恢复后重试”，不会把它当成已删除会话清理。单任务落盘失败时批准/请求接口返回错误并回滚状态，不再假装成功；发送端记录启动时对账本地项目/快照，失效记录连同本地暂存、本地快照和已连接对端快照一起清理。resumable 任务有状态心跳，普通任务 10 分钟空闲回收，续传任务连续 7 天无活动则自动结束并清理，避免对端消失后永久占用计划、暂存区和快照。
- push 续传由接收端重新批准后只补缺失文件，服务端用完整计划 apply；pull 续传在本地重哈希暂存区，只下载缺失文件，但使用独立 apply plan 应用完整内容。

### 增量与压缩

- 小文件优先打成有界批次包：`batch_v3` 新客户端按 3 MiB 文件数据、8192 个文件、单文件 4 MiB 组包（名称表最多 1 MiB，包体约 4 MiB）；服务端接收兼容旧 v3 的 8/9 MiB 上限；旧端继续使用 `batch_v2`（2 MiB / 1024 / 1 MiB）或 v1（256 文件 / 256 KiB）。
- 组包使用 LPT（大文件优先放到最空包）而不是按路径顺序填满；包大小、文件数和 JSON 名称表都被约束，避免尾包很小或单个包成为长尾。名称表预算按实际 JSON 转义后的编码长度计算，引号、反斜杠和控制字符不会被低估。
- push 与 pull 都支持批次包；包和单文件走两条独立通道。大文件通道至少保留四分之一 worker（最多一半），包通道不会在所有包发完前独占全部 worker。v3/v2 包体缓冲池都是 32 个槽位，因此 32 worker、有足够包且无单文件时包并发就是 32；存在单文件时典型为包 24 + 单文件 8，不再被隐藏的 12/16 槽位压低。
- 一个包失败后客户端不再重发整包：立即把该包拆成逐文件请求，以有界并行 worker（每个失败包最多 8 路，全局预算不超过正常 worker 数）重试；已成功的文件不会因为一个坏条目被反复重传。
- 包不生成磁盘归档：push 发送端复用内存缓冲，接收端逐文件流式解包写暂存区；v3 pull 服务端在 `batch_length` 协商下使用独立的 8 槽响应缓冲池完成包体、gzip 和校验和计算，再带准确 `Content-Length` 与 `X-Proof` 响应头发送，避免 chunked 无长度；槽位耗尽时回退到流式 trailer，v2 和旧 v3 仍使用流式响应和 `X-Proof` trailer。
- 一个包仍逐文件校验大小和 SHA-256；暂存区不逐文件 fsync（暂存可丢弃，最终 apply/commit 才是持久化边界）；失败包会删除已写但未确认的暂存文件。
- `batch_v3` 与 `batch_gzip` 都通过能力键协商；只有整包都是文本扩展名且压缩后至少节省 10% 才启用 gzip，混合树保持原样。

- 增量传输双方向可用：push 由发送端取目标旧文件签名；pull 由接收端把本地旧文件签名 `POST /jobs/<id>/delta-pull`，发送端流式回传补丁。两侧都要求文件 >= 8 MiB、双方能力键匹配；任何校验失败立即回退整文件下载，不保留半成品。
- FastCDC 使用 16 KiB 最小、约 64 KiB 平均、256 KiB 最大分块；插入/删除只会影响编辑点附近的分块，避免固定块边界整体移位。
- 单个大于等于 1 MiB 的文本文件先压缩到临时文件，只有压缩后更小才发送 gzip；接收端边解压边写暂存区，最终仍按原 SHA-256 校验。
- 增量补丁使用 gzip 传输；接收端重新按旧文件块拼装到暂存区，校验最终 SHA-256 后再进入统一 commit/journal 流程。

### 项目拉取（pull）

接收端发起 `POST /jobs` 请求，方向为 `pull`。对端批准后，本机按计划从对端下载到暂存区，再在本机应用。发送端的 `POST /jobs/<id>/finish` 用于告知对端已完成接收。

### 独立文件/文件夹

`Request.Kind` 支持 `single-file`、`single-directory`。接收端批准时选择保存目录；文件夹可走批量/快速路径。该项目同步复用同一套暂存、校验和应用逻辑，但没有项目映射。

### 统一文件写入

文件工作区的在线编辑、上传、下载、本地/跨项目复制，以及独立文件/文件夹发送落地，不再各自实现“临时文件 + rename”。它们统一走 `internal/engine/filestore.go` 的 `FileStore`：

- 在目标同目录创建 `.lps-stage-<id>`，边写边算 SHA-256，不额外整文件读取；
- 按场景校验新内容摘要、旧内容 `ReplaceHash`（编辑器乐观锁）或下载响应的 `X-Proof`；
- 替换前把目标旧文件的 owner/group/DACL 复制到暂存文件，随后在同一卷内 rename；
- 旧文件临时移到 `.lps-old-<id>`，rename 失败立即恢复；成功后删除；
- 项目同步的 apply 也调用同一个 `commitStaged` 交换函数，因此两条路径的 ACL、回滚和错误语义一致；
- `.lps-stage-*`、`.lps-old-*`、`.lps-edit-*`、`.lps-upload-*`、`.lps-download-*`、`.lps-partial-*` 在文件工作区/`FileStore` 中仍是受保护的内部名称；项目扫描只把应用自己的精确事务/回滚目录视为内部，普通 `.lps-*` 用户文件会进入项目清单。

独立上传/下载仍使用 `/fs/upload`、`/fs/download` 的流式 HTTP，不引入项目作业审批；统一的是落盘事务和校验边界，而不是把文件工作区改成项目同步作业。文件工作区的**目录**上传/下载另有 `files_batch` 优化：每包 7 MiB、最多 3000 个条目、单文件 4 MiB，清单自描述目录/文件；服务器逐文件走同一个 `FileStore` 原子提交，整包仍带摘要和 `X-Proof`。

### 自动同步与目录监听

- 每个本机项目可保存一份 `AutoSync` 配置：定时频率、目录监听、方向、是否保留冲突副本，以及上次运行结果。
- 后台调度每 20 秒检查到期配置；目录监听使用 Windows `FindFirstChangeNotification` 递归通知，收到后防抖 2 秒再走正常扫描/计划流程。
- 自动任务复用 `prepare`/`submit`，不新增第二套传输实现；项目忙或正在传输时不会并发启动。
- 自动同步结束后的 25 秒抑制窗口会忽略自身写入产生的事件，防止取回后反复触发。
- 双向模式先 pull 再 push；pull 覆盖本机前把旧版本复制到项目内 `.lps-conflicts/<run>/`，并写入 `conflicts.json`，历史页可恢复。`.lps-conflicts` 被扫描器视为内部目录。
- 无基线版本时无法精确判断“仅一端修改”，因此双向默认对所有被覆盖的本地文件保留副本，宁可多留副本也不静默丢失。

### 链接与保留名称

扫描器不会跟随符号链接、目录联接（junction）或 Windows 无法落盘的保留名称。这些路径不会进入清单，而是记录到 `Plan.Skipped`：

- 链接本身不会传输；链接指向的内容也不会被复制，避免循环、越出项目根目录或复制 pnpm/构建工具的全局存储。
- 计划构建会删除落在 `Plan.Skipped` 下的 `copy`、`mkdir` 和镜像 `delete` 动作，防止覆盖目标端链接或误删链接目录中的内容。
- 发送端把 `Plan.Skipped` 随计划传给接收端；新发送端只向声明 `skip_links` 能力的对端发送含跳过项的计划，旧版对端会收到升级提示，避免其重建计划时重新引入危险动作。
- 扫描缓存/快速扫描使用同一规则；恢复事务重建计划时也保留跳过集合。
- 扫描只强制排除应用自己的项目级 `.lps-transfer-*`、`.lps-rollback-*` 和 `.lps-conflicts` 目录；普通临时文件、隐藏文件、`.git` 内容和用户自建的 `.lps-*` 名称都进入清单。
- 扫描读取文件后会复查大小、mtime 和文件身份；Git/IDE 正在改写 `.git/index` 等文件时会在有界次数内重试，避免一次瞬时变化让整个项目扫描失败。永久占用或不可读会明确报错，而不是静默少文件。
- 前端在预览中区分“新增 / 覆盖 / 删除”，并支持搜索、状态/类型过滤、目录跳转、首页/末页和选择撤销；跳过数量与示例路径仍会显示在状态栏和日志中。需要完整同步链接目录时，应先将其改为普通目录或显式排除该目录，再执行同步。
- 备用数据流（ADS）、硬链接关系和符号链接不是当前协议的清单类型：主数据流会同步，ADS 内容、硬链接拓扑和链接对象本身不会保留。ACL 只在目标已有对象时 best-effort 复制 owner/group/DACL；无法读取或写入 ACL 不阻断数据同步。这几项属于有意的安全边界，不应被描述成完整元数据保真。

## 事务与恢复

应用阶段在项目根目录创建 `.lps-transfer-<job>` 暂存目录，并在数据目录写入 `backups/<job>/`：

- `plan.json`：已批准的差异计划。
- `journal.json`：根目录、状态、摘要、已应用数量、批量目录标识、是否整目录交换及旧/新树身份。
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
- 回滚目录名属于引擎保留名，扫描只跳过精确的 `.lps-rollback-<job>`（以及 `.lps-transfer-<job>`、`.lps-conflicts`），不会误跳过普通 `.lps-*` 用户文件。

## 并发与资源边界

| 资源 | 当前限制 |
|---|---|
| 传输端口 | TCP `47831`（可由设置修改） |
| 发现端口 | UDP `47832` |
| 入站连接 | 最多 256 个并发连接 |
| 作业槽 | 同时 1 个活动作业（`JobSlots`） |
| 批量上传槽 | 32 个（`BatchSlots`） |
| 数据请求槽 | 32 个（`DataSlots`） |
| 文件清单 | 单端最多 2,000,000 项；计划最多 3,000,000 项；选择最多 100,000 项 |
| JSON 请求体 | 最大 1 GiB |
| 非重放窗口 | 130 秒；最多缓存 250,000 个 nonce |
| 认证失败 | 每分钟 8 次后封禁 1 分钟 |
| 并行分块 | 8 MiB/块；worker 数受并发设置和缓冲区预算约束 |
| 传输并行数 | 1–32，默认 32；v2/v3 小文件包缓冲池均为 32 槽（v3 约 4 MiB/槽）；pull 的 v3 长度响应使用独立 8 槽池，耗尽后流式回退；32 worker、有足够包且无单文件时包并发达 32，有单文件时典型为包 24 + 单文件 8 |
| 终端 | 最多 8 个会话；每会话输出缓冲 2 MiB |
| 更新 | 资产最大 512 MiB；清单最大 256 KiB；分块 1 MiB |

传输路径（`TransferPaths`）同时维护连接槽和数据缓冲区预算；控制请求不等待大文件缓冲区。多网卡路径按探测结果、接口链路速率先验、实测吞吐和 RTT 估算最早完成时间（ECF，实现在 `multipath_acquire.go`）。吞吐来自每条路径 `http.RoundTripper` 的字节计数器（`multipath_meter.go`，500 ms 窗口、剔除等对端的下载窗口），样本超过 10 s 后按 ×0.8/10 s 衰减；“同远端接口的 N 条路径”按 1/N 分摊瓶颈。评分带 10% 死区，未测量路径只拿一次有界探索租约（无线在租约内再 ×0.5）；链路错误按 5/10/30 s 冷却，对端错误不计入链路。路径质量按地址键缓存 10 分钟（`multipath_quality.go`），新任务可预热；拨号 socket 额外设置 `IP_UNICAST_IF`（失败仅记录）。遥测经 `Progress.scheduling` 暴露给任务面板。VPN/虚拟/WSL 等合成接口不参与候选，避免其虚高链路速率误导调度。瞬时 range 冲突不会直接禁用健康网卡。设计依据与回滚开关见 [SCHEDULING.md](SCHEDULING.md)。

## 软件更新

更新源是“局域网优先、Gitee 兜底”：

- Gitee release manifest 与已验证局域设备的 `updates/manifest` 并行获取；
- 相同 sequence 优先 LAN；LAN sequence 更高时选 LAN；Gitee sequence 更高时选 Gitee；
- 同一 digest 的 LAN peer 会附加到候选，下载先走 LAN，再回落到 Gitee asset URL；
- Gitee manifest 即使低于当前 sequence 也单独保留，设置页允许显式回退到 Gitee 权威版本；
- 当前版本对应的签名 manifest 可从发布目录 `update-manifest.json` 或数据目录 `updates/share-manifest.json` 读取，因此较新的 LAN 主机可以直接作为更新源；
- 未完整下载的候选 manifest 不会对 LAN 公布，避免 peer 只拿到清单却取不到分块。

安装 helper 有界等待旧进程（10 秒），超时终止已 idle 的旧进程；复制/rename/回滚带退避重试，同卷更新文件先 move 再校验；新版本健康检查 120 秒，失败回滚并重启旧版本。详细设计见 [UPDATER.md](UPDATER.md)。

## 数据目录

默认 `%LOCALAPPDATA%\GeneralStore`（显式 `--data` 使用独立目录，不执行默认迁移；首次启动会兼容迁移 `LanProjectSync-Go` 和 `LanProjectSync`）：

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
| `updates/` | 更新偏好、下载分块、就绪的 EXE、`share-manifest.json` |
| `retries/` | 未应用文件批次的重试计划与失败列表；暂存文件仍在项目 `.lps-transfer-<job>/` |

项目文件本身不在数据目录中；数据目录与项目目录的重叠会被拒绝。

## 扩展点

- **协议能力**：在 `/info` 的 `Capabilities` 中新增布尔能力，旧端会忽略未知键。见 [PROTOCOL.md](PROTOCOL.md)。
- **新路由**：在 [network_routes.go](../rewrite/internal/engine/network_routes.go) 的 `handle` 中增加鉴权后的路由；客户端在 [client.go](../rewrite/internal/engine/client.go) 中封装调用。
- **终端**：`terminal.Manager` 通过 `SetTerminal` 注入到 engine；`remote_terminal` 能力按平台是否支持动态给出。
- **更新**：`engine.UpdateProvider` 只暴露清单和分块读取；实际下载/安装由 `updater.Manager` 负责。
- **界面**：页面在 [App.tsx](../rewrite/frontend/src/App.tsx) 中按路由状态切换；终端工作区与网络设置页为独立页面。

## 非目标

当前实现不提供云同步、跨平台客户端、断点续传之外的增量内容算法（如 rsync delta）、文件锁语义或 ACL 继承。这些属于独立设计议题，不应在未更新协议文档的情况下隐式加入。
