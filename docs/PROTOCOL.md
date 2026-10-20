# 协议说明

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
| `POST` | `/snapshot/<project>` | 为 pull 创建源 VSS 快照，返回快照 ID；需管理员 |
| `DELETE` | `/snapshot/<id>` | 删除源快照 |
| `POST` | `/jobs` | 创建同步/发送申请；`snapshot_id` 指定 pull 源快照；支持 gzip 和紧凑格式 |
| `GET` | `/jobs/<id>` | 查询作业状态、摘要、进度、授权状态 |
| `POST` | `/jobs/<id>/cancel` | 取消作业或拒绝申请 |
| `POST` | `/jobs/<id>/pause` | 暂停传输；需要 `X-Grant` |
| `POST` | `/jobs/<id>/resume` | 继续传输；需要 `X-Grant` |
| `POST` | `/jobs/<id>/fail` | 对端上报失败；需要 `X-Grant` |
| `PUT` | `/jobs/<id>/file?path=...` | 上传整个文件；文本可带 `Content-Encoding: gzip` |
| `GET` | `/jobs/<id>/file?path=...` | 下载整个文件 |
| `PUT` | `/jobs/<id>/file?path=...&offset=&total=&range=1` | 上传分块 |
| `GET` | `/jobs/<id>/file?path=...&offset=&total=&range=1` | 下载分块 |
| `PUT` | `/jobs/<id>/batch` | 批量上传小文件；新客户端发送未压缩包，服务端仍兼容 gzip |
| `POST` | `/jobs/<id>/resume-request` | 旧 grant 将 interrupted 任务转为 resume-waiting，等待接收端批准 |
| `POST` | `/jobs/<id>/resume-info` | 新 grant 获取已完成文件列表 |
| `POST` | `/jobs/<id>/discard` | 放弃 interrupted 任务并清理暂存区 |
| `POST` | `/jobs/<id>/batch-download` | 按名称列表流式下载小文件批次包；响应体为批次格式，带 `X-Proof` trailer，兼容旧版 gzip 响应 |
| `GET` | `/jobs/<id>/delta-signature?path=...` | 获取旧版本 FastCDC 分块签名（push） |
| `PUT` | `/jobs/<id>/delta?path=...` | 应用发送端生成的增量补丁（push） |
| `GET` | `/jobs/<id>/offset?path=...` | 查询断点续传偏移 |
| `GET` | `/jobs/<id>/chunks?path=...` | 查询分块完成状态 |
| `POST` | `/jobs/<id>/commit` | 接收端应用暂存区（push） |
| `POST` | `/jobs/<id>/finish` | 对端确认接收完成（pull） |
| `POST` | `/terminal` | 远程终端请求（创建/输入/调整/轮询/关闭） |
| `GET` | `/updates/manifest` | 获取本机可分享的签名更新清单 |
| `GET` | `/updates/chunk?manifest=<digest>&index=<n>` | 获取更新分块 |

所有路由都先经过请求签名校验；传输、暂停、提交、完成等作业级操作另外校验 `X-Grant`，状态查询由请求签名保护；终端路由还会校验终端授权。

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
| `fast_send` | 独立文件/文件夹快速发送 |
| `batch_files` | 小文件批量接口 |
| `batch_v2` | 新版批量协议（1024 文件、单文件 1 MiB、单包 2 MiB） |
| `snapshot_vss` | 对端支持 VSS 源快照（管理员运行） |
| `batch_download` | pull 方向的小文件批次包下载 |
| `phase_progress` | 分阶段进度 |
| `resume_large` | 大文件断点续传 |
| `multipath` | 多网卡传输 |
| `parallel_chunks` | 大文件分块并行 |
| `quick_sync` | 元数据快速检查 |
| `batch_v2` | 新版批量协议 |
| `auto_approval` | 项目级自动批准 token |
| `skip_links` | 支持计划中的 `skipped` 路径与链接跳过语义 |
| `skip_invalid_names` | `skipped` 可携带 Windows 无法表示的非法名称/大小写冲突，旧端会收到升级提示 |
| `delta_cdc` | 大文件推送支持 FastCDC 分块增量补丁 |
| `text_gzip` | 单个大文本文件支持 gzip；批次默认不压缩 |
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
| 小文件包 | 最多 2 MiB、1024 个文件、单文件 1 MiB；名称表最大 1 MiB；最多 32 个包并行 |
| 更新资产 | 最大 512 MiB |

服务端对路径使用 `os.Root` 语义，拒绝 `..`、绝对路径、链接/junction 和 Windows 保留名；接收端只应用已批准的计划，并在应用前重新校验目标。

## 安全注意事项

- 配对码是唯一预共享秘密；泄露等同于获得协议层身份。不要在日志、截图或公开仓库中暴露。
- 首次连接是 TOFU，首次连接前无法完全排除中间人；配对码签名提供了应用层认证，但仍建议在可信局域网内完成首次配对。
- 终端授权是独立能力，不能仅凭配对码执行命令；终端服务端保存授权哈希，客户端凭据用 DPAPI 保护。
- 更新清单使用 Ed25519 签名；客户端只接受内嵌公钥验证通过的清单。详见 [RELEASE.md](RELEASE.md)。
