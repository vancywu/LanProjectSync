# 协议说明

## Harness 本机控制

`--mcp` 使用标准输入输出与客户端交换 JSON-RPC。MCP 代理和 `ctl` 通过 Windows 本机命名管道或 macOS Unix socket 连接桌面端。`agent-control.json` 记录 IPC 协议版本、桌面实例和端点地址。IPC 使用 4 字节大端长度前缀和 JSON 消息，请求上限为 256 KiB，响应上限为 1 MiB。预览、作业查询和请求去重绑定当前 IPC 会话。两端实际传输沿用下文的 TLS 作业协议。 [工具契约与确认流程](HARNESS-INTEGRATION.md#5-工具契约)

本文描述设备之间实际使用的局域网协议。协议面向两台已使用相同配对码的 Windows 设备，不面向公网，也不替代应用层审批。

## 传输与身份

- **传输**：TLS 1.2+ 上的 HTTP/1.1；默认端口 TCP `47831`。
- **证书**：每台设备首次启动时生成 RSA-2048 自签名证书（`device.crt` / `device.key`），有效期 10 年。
- **信任模型**：首次成功响应后，客户端按证书 SHA-256 指纹做 TOFU 固定；后续证书变化会拒绝连接。
- **配对码**：16–128 个字符的预共享密钥，默认随机 32 个十六进制字符。
  - HMAC 密钥：`SHA-256("LanProjectSync-v1:" + code)`。
  - 发现广播、请求签名和响应证明都使用同一密钥。
- **结论**：不知道配对码的设备无法伪造请求或响应；知道配对码的设备被视为受信设备，但仍受覆盖/删除/终端授权约束。

## 设备发现

UDP 端口 `47832`，IPv4 广播加已保存地址。报文为：

```json
{"data":{"id":"...","name":"...","port":47831,"time":123.456,"reply":true},"mac":"<hex>"}
```

- `mac = HMAC-SHA256(key, canonical(data))`，`data` 使用无 HTML 转义的紧凑 JSON。
- 时间戳允许 ±20 秒；每个来源地址 250 毫秒内只接受一次；最多维护 512 个设备/来源。
- 未通过 MAC 的广播仍可显示为“未验证设备”，但不能覆盖已验证设备的身份。
- `/info` 会返回本机可用 IPv4 网卡列表，供对端做多路径探测；该列表只是候选地址，实际使用前仍需通过认证探测。

## 请求签名

每个请求必须带：

| 头部 | 说明 |
|---|---|
| `X-Time` | 当前 Unix 时间（秒，浮点字符串），服务端允许 ±120 秒 |
| `X-Nonce` | 32 个十六进制字符的随机数，服务端做重放缓存 |
| `X-Digest` | 请求体的 SHA-256 十六进制摘要；空体使用空串摘要 |
| `X-Auth` | 请求 HMAC |
| `X-Grant` | 作业级能力令牌；仅部分路由需要 |
| `Content-Encoding` | 请求仅 `/jobs` 支持 `gzip`；`batch-download` 响应可返回 gzip |
| `X-Large-Manifests` | 客户端声明支持大清单/紧凑作业 |

签名文本：

```text
method + "|" + requestURI + "|" + timestamp + "|" + nonce + "|" + digest + "|" + grant + "|" + encoding
```

`requestURI` 包含路径和查询串，例如 `/jobs/abc/file?path=a.txt`。服务端用 `r.URL.RequestURI()` 重建，因此查询参数顺序也必须一致。

响应必须带 `X-Proof`：

```text
HMAC-SHA256(key, nonce + "|" + status + "|" + SHA-256(responseBody) + "|" + peerCertFingerprint)
```

流式响应使用流内容的 SHA-256。客户端在验证 `X-Proof` 后才会更新证书固定；未签名响应不会被当作可信结果。

## 路由

| 方法 | 路径 | 作用 |
|---|---|---|
| `GET` | `/info` | 设备信息、项目列表、并发数、能力、网卡 |
| `GET` | `/progress` | 读取共享进度；`?task=<id>` 指定作业 |
| `POST` | `/progress` | 上报进度（需要已认证连接） |
| `GET` | `/manifest/<project>` | 扫描对端项目并返回清单；`?excludes=<json>&quick=1` |
| `POST` | `/jobs` | 创建同步/发送申请；支持 gzip 和紧凑格式 |
| `GET` | `/jobs/<id>` | 查询作业状态、摘要、进度和授权。Harness 作业的 `in_flight` 表示引擎仍在处理该任务 |
| `POST` | `/jobs/<id>/cancel` | 取消作业或拒绝申请。`found` 表示接收端当时存在该作业，清理进度可从作业状态查询 |
| `POST` | `/jobs/<id>/pause` | 暂停传输；需要 `X-Grant` |
| `POST` | `/jobs/<id>/resume` | 继续传输；需要 `X-Grant` |
| `POST` | `/jobs/<id>/fail` | 对端上报失败；需要 `X-Grant` |
| `PUT` | `/jobs/<id>/file?path=...` | 上传整个文件；文本可带 `Content-Encoding: gzip` |
| `GET` | `/jobs/<id>/file?path=...` | 下载整个文件 |
| `PUT` | `/jobs/<id>/file?path=...&offset=&total=&range=1` | 上传分块 |
| `GET` | `/jobs/<id>/file?path=...&offset=&total=&range=1` | 下载分块 |
| `PUT` | `/jobs/<id>/batch` | 批量上传小文件；`?v=3` 协商 v3；缺省按 v2 处理以兼容旧客户端，服务端兼容 gzip |
| `POST` | `/jobs/<id>/resume-request` | 旧/新 grant 将 interrupted 转为 resume-waiting；resume-waiting/approved/transferring/paused 阶段重复请求幂等，paused 不会被视为已失效 |
| `POST` | `/jobs/<id>/resume-info` | 新 grant 获取已完成文件列表 |
| `POST` | `/jobs/<id>/discard` | 放弃 interrupted 任务并清理暂存区 |
| `POST` | `/jobs/<id>/batch-download` | 按名称列表下载小文件批次包；`?v=3` 协商 v3；同时带 `length=1` 才返回准确 `Content-Length` 和 `X-Proof` 头；可 gzip；缺省/v2 及旧 v3 仍走流式响应和 trailer 以兼容旧客户端 |

| `GET` | `/fs/download?project=...&path=...` | 文件工作区下载。剪切请求携带 `move=1`，响应返回 `X-LPS-File-Revision` |
| `POST` | `/fs/op` | 文件工作区操作。剪切使用 `op=delete-file` 和下载响应的 `revision` 条件式删除 |
| `PUT` | `/fs/batch-upload` | 文件工作区目录批量上传；`files_batch` 能力，包内清单含目录/大小/SHA-256 |
| `POST` | `/fs/batch-download` | 文件工作区目录批量下载；请求为路径清单，响应带 `X-Proof` trailer |
| `GET` | `/jobs/<id>/delta-signature?path=...` | 获取旧版本 FastCDC 分块签名（push） |
| `PUT` | `/jobs/<id>/delta?path=...` | 应用发送端生成的增量补丁（push） |
| `POST` | `/jobs/<id>/delta-pull?path=...` | 接收端上传旧文件签名，发送端流式返回补丁（pull，`delta_pull`）；请求 `X-Grant`/`X-Digest`，响应 `X-LPS-Delta: 1`、补丁长度和 `X-Proof` |
| `GET` | `/jobs/<id>/offset?path=...` | 查询断点续传偏移 |
| `GET` | `/jobs/<id>/chunks?path=...` | 查询分块完成状态 |
| `POST` | `/jobs/<id>/commit` | 接收端应用暂存区（push）；可选正文 `{"skip":[...]}` 指定传输未到达的 copy 路径，接收端会过滤这些动作并返回非成功结果 |
| `POST` | `/jobs/<id>/finish` | 对端确认接收完成（pull） |
| `POST` | `/terminal` | 远程终端请求（创建/输入/调整/轮询/关闭） |
| `GET` | `/updates/manifest` | 获取本机可分享的签名更新清单 |
| `GET` | `/updates/chunk?manifest=<digest>&index=<n>` | 获取更新分块 |

- v3 包在发送前完成有界内存组装，因此响应头在文件读取完成后才提交；源文件缺失/变化会返回普通 HTTP 错误，而不是已提交 200 后截断。只有客户端显式协商 `batch_length`（请求带 `length=1`）时才会走这条路径；响应缓冲最多同时复用 8 个 4 MiB 槽位，槽位耗尽后即使请求了 `length=1` 也会退回流式响应和 trailer，旧 v3 客户端同样如此，客户端两种响应都兼容。
- 包按 LPT 均衡大小，名称表按实际 JSON 转义后的编码长度计入预算；客户端收到包错误后立即用有界并行 worker 拆成逐文件重试，不重发整包。协商 `batch_length` 的 v3 pull，其 `Content-Length` 是压缩后线上字节数；`X-Proof` 仍对解压后的逻辑包计算。

所有路由都先经过请求签名校验；传输、暂停、提交、完成等作业级操作另外校验 `X-Grant`，状态查询由请求签名保护；终端路由还会校验终端授权。

### 文件工作区剪切与重试

跨端目录传输沿用文件批次的名称规则，整棵目录按不区分大小写的相对路径识别冲突。远端单文件剪切需要项目的 `FileWrite` 授权和 `files_checked_delete` 能力。客户端校验并提交本地副本后，服务端比较请求中的版本标记和当前路径的文件版本，文件变化时保留源路径。

单文件上传结果的可选 `modified` 表示目标文件的修改时间。批量上传的 `modified` 数组按成功文件的提交顺序返回，同序列的 `files` 只统计普通文件。重试只复用源与目标元数据一致的成功项。兼容对端只能提供完成数量时，重试按普通文件冲突处理这些目标。

### pull 增量

`POST /jobs/<id>/delta-pull?path=...` 只在双方声明 `delta_pull` 且计划存在 `Before` 时使用。接收端将 `deltaSignature` JSON 作为请求体，`X-Digest` 覆盖原始 JSON，`X-Grant` 必须是该 pull 作业的 grant；发送端校验签名的大小/mtime/身份与批准计划一致后，返回：

- `X-LPS-Delta: 1`、`X-LPS-Source-SHA`（可选）、准确补丁长度；
- 文本补丁可用 `Content-Encoding: gzip`，`X-Proof` 对**线上补丁字节**计算；
- 补丁格式与 push 增量相同，以旧文件块复制和原文块拼装，尾部带源大小/SHA 校验。

接收端必须校验旧文件在生成签名和拼装期间未变化、最终 SHA 与审批一致；任一失败都回退整文件下载。补丁不落盘归档，响应流结束即完成。

## 作业状态

```text
waiting ──批准──> checking ──> approved ──> transferring ──> applying ──> complete
   │                  │             │              │
   ├──拒绝──────────> rejected       ├──暂停──────> paused ──继续──> transferring
   └──取消──────────> cancelled      └──失败──────> failed
```

- `waiting`：等待接收端批准。
- `checking`：接收端重新校验目标、准备暂存区/备份。
- `approved`：已批准，等待或允许传输。
- `transferring`：数据正在传输。
- `applying`：接收端正在应用变更。
- `paused`：用户暂停；`paused_by` 标识发起方。
- `complete` / `failed` / `rejected` / `cancelled`：终态。
- `expired`：保留的终态值，用于兼容旧记录。

## 跳过路径

`Plan` 增加可选字段：

```json
{"skipped": ["others/revision_20261015/core_robustness_csv/node_modules"]}
```

- 扫描器遇到符号链接、目录联接、Windows 保留名、尾随点/空格、非法字符、过长名称或大小写冲突时，不跟随、不写入清单，而是把该路径加入 `skipped`。大小写冲突保留排序后的第一项，并在完成信息中提示未完全一致。
- 两端清单里的路径仅大小写不同，计划将两种名称及其子树排除。选择性同步也会检查所选文件的父目录和对端同名路径。
- `.git`、普通隐藏文件、临时文件和用户自建的 `.lps-*` 名称不是跳过对象；扫描只排除应用自己的精确事务目录（`.lps-transfer-<32hex>`、`.lps-rollback-<32hex>`）和 `.lps-conflicts`。扫描期间文件被 Git/IDE 改写时，发送端会在有界次数内重试稳定读取，而不是静默少传。
- 该路径下的 `copy`、`mkdir` 和镜像 `delete` 动作会被发送端剔除；`skipped` 随计划发送，接收端在紧凑计划重建、独立目录重建和恢复时沿用。
- 接收端不得在 `skipped` 路径下创建、覆盖或删除内容；新发送端只向声明 `skip_links` 的对端发送含跳过项的计划；含非法 Windows 名称时还要求 `skip_invalid_names`，否则提示升级，避免静默不同步。
- 链接本身没有单独的传输类型：当前协议不传输链接，也不保证目标端链接与源端一致。需要同步链接内容时，应先展开为普通目录或排除该路径。
- `skipped` 中的路径必须是相对路径；空路径、重复路径或包含 `..` 的路径会被拒绝。跳过项允许 Windows 保留名和无法落盘的非法名称（它们只用于过滤和告警，不会写到目标端），但仍拒绝目录穿越、绝对路径、反斜杠歧义和空路径段。

## 能力协商

`GET /info` 的 `capabilities` 是布尔表。当前实现发布：

| 能力 | 含义 |
|---|---|
| `compact_jobs` | 支持大清单的紧凑作业请求 |
| `idempotent_jobs` | 作业创建可安全重试 |
| `agent_sync_origin` | 普通和紧凑作业请求支持 `initiator: "agent"`，接收端显示 Harness 来源并要求人工批准 |
| `agent_transfer` | 支持 Harness 项目拉取、镜像和独立发送。独立发送由接收端选定保存位置 |
| `fast_send` | 独立文件/文件夹快速发送 |
| `batch_files` | 小文件批量接口 |
| `batch_v2` | 新版批量协议（1024 文件、单文件 1 MiB、单包 2 MiB） |
| `batch_v3` | 更大批量协议（新客户端按 8192 文件、单文件 4 MiB、3 MiB 文件数据/约 4 MiB 包体组包；服务端兼容旧 v3 的 8 MiB 净数据/9 MiB 包体；需同时支持 `batch_v2`） |
| `batch_length` | v3 pull 包支持 `length=1`，返回准确 `Content-Length` 和 `X-Proof` 头；旧 v3 端不带此参数时保持流式 trailer |
| `batch_gzip` | 纯文本批次可协商 gzip；混合包不压缩 |
| `batch_download` | pull 方向的小文件批次包下载 |
| `files_batch` | 文件工作区目录批量上传/下载（7 MiB、3000 项、单文件 4 MiB） |
| `files_checked_delete` | 远端单文件剪切支持按下载时的文件版本删除源文件 |
| `phase_progress` | 分阶段进度 |
| `resume_large` | 大文件断点续传 |
| `multipath` | 多网卡传输 |
| `parallel_chunks` | 大文件分块并行 |
| `quick_sync` | 元数据快速检查 |
| `auto_approval` | 项目级自动批准 token |
| `skip_links` | 支持计划中的 `skipped` 路径与链接跳过语义 |
| `skip_invalid_names` | `skipped` 可携带 Windows 无法表示的非法名称/大小写冲突，旧端会收到升级提示 |
| `delta_cdc` | 大文件推送支持 FastCDC 分块增量补丁 |
| `delta_pull` | 大文件拉取支持接收端上传旧文件签名、发送端返回 FastCDC 补丁 |
| `text_gzip` | 单个大文本文件支持 gzip；批次压缩由 `batch_gzip` 单独协商 |
| `remote_terminal` | 远程终端可用 |

兼容规则：只能新增能力键；已有能力的行为变化必须通过新键区分；旧端必须忽略未知键。没有显式协议版本号，能力表就是版本协商机制。

## 限制与防护

| 项 | 值 |
|---|---|
| 认证时间窗 | ±120 秒 |
| nonce 去重窗口 | 130 秒 |
| nonce 缓存 | 最多 250,000 |
| 认证失败封禁 | 每分钟 8 次，封禁 1 分钟 |
| 并发连接 | 256 |
| 请求体 | 最大 1 GiB |
| 终端请求体 | 最大 32 KiB |
| 清单条目 | 单端 2,000,000；计划 3,000,000 |
| 小文件包 v3 | 新客户端最多 3 MiB 文件数据、8192 个文件、单文件 4 MiB；名称表最大 1 MiB；包体约 4 MiB；服务端接收兼容旧 v3 的 8/9 MiB 上限；push/接收缓冲 32 包；新客户端协商 `batch_length` 后 pull 响应带 Content-Length，响应缓冲最多 8 路，耗尽时退回流式 trailer |
| 小文件包 v2/v1 | v2：2 MiB / 1024 / 1 MiB；v1：256 文件 / 256 KiB；v2 和旧 v3 继续使用流式 trailer |
| 文件工作区批次 | 最多 7 MiB、3000 个条目、单文件 4 MiB |
| 更新资产 | 最大 512 MiB |

服务端对路径使用 `os.Root` 语义，拒绝 `..`、绝对路径、链接/junction 和 Windows 保留名；接收端只应用已批准的计划，并在应用前重新校验目标。

## 安全注意事项

- 配对码是唯一预共享秘密；泄露等同于获得协议层身份。不要在日志、截图或公开仓库中暴露。
- 首次连接是 TOFU，首次连接前无法完全排除中间人；配对码签名提供了应用层认证，但仍建议在可信局域网内完成首次配对。
- 终端授权是独立能力，不能仅凭配对码执行命令；终端服务端保存授权哈希，客户端凭据用 DPAPI 保护。
- 更新清单使用 Ed25519 签名；客户端只接受内嵌公钥验证通过的清单。详见 [RELEASE.md](RELEASE.md)。
