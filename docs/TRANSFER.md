# 传输性能与增量策略

本文记录本轮传输性能改造的调研依据、实现边界和验证方法。协议字段与兼容规则见 [PROTOCOL.md](PROTOCOL.md)。

## 调研结论

### 增量传输

- **rsync** 的弱滚动校验 + 强摘要实现了“接收端给旧文件块签名、发送端只发差异”的经典模型；它适合任意偏移的编辑，但发送端需要滚动搜索，成本更高。参考：[The rsync algorithm](https://rsync.samba.org/tech_report/)。
- **FastCDC** 用 Gear 滚动哈希在内容定义的位置切块，插入/删除只影响编辑点附近，避免固定块边界整体平移。参考：[FastCDC, USENIX ATC 2016](https://www.usenix.org/system/files/conference/atc16/atc16-paper-xia.pdf)。
- **Syncthing BEP** 用文件块摘要和块复用降低重复传输；其协议也强调能力协商和旧端回退。参考：[Block Exchange Protocol v1](https://docs.syncthing.net/specs/bep-v1.html)。
- **zsync** 通过块校验和与 HTTP Range 让客户端只取变化部分，验证了“块签名 + 只传差异”的实用性。参考：[zsync(1)](https://manpages.debian.org/testing/zsync/zsync.1.en.html)。

本实现选择 **FastCDC 风格分块**，而不是滚动 rsync：分块边界由内容决定，能在文本插入/删除后快速重新对齐，且发送端/接收端算法相同、无需保存滚动窗口索引。块大小采用 16 KiB 最小、约 64 KiB 平均（Gear mask 16 位）、256 KiB 最大。

### 压缩

- Zstandard 在压缩比和速度上通常优于 gzip，RFC 8878 是标准格式；参考：[RFC 8878](https://www.rfc-editor.org/rfc/rfc8878)。
- 本轮为了不引入额外 Go 依赖，压缩基线使用标准库 **gzip/DEFLATE**；压缩只在单个大文本文件和文本增量补丁上启用，并且“压缩后不更小”时回退原始传输。后续可通过新能力键切换 zstd，不影响现有协议。

### 多路径调度

- MPTCP 提供多条子流，调度器需要在吞吐、RTT、在途字节和故障之间权衡；参考：[RFC 8684](https://www.rfc-editor.org/rfc/rfc8684)。
- MPQUIC 的调度研究常用“最早完成优先（ECF）”思想：估计每条路径完成当前待发数据的时间，而不是简单轮询；参考：[A Stream-Aware Multipath QUIC Scheduler](https://dl.acm.org/doi/abs/10.1145/3284850.3284855)。
- 本实现将调度分数设为：

  ```text
  (inFlightBytes + 本次字节数) / EWMA 吞吐 + EWMA RTT
  ```

  单位统一为秒。RTT 来自认证探测和轻量控制请求，吞吐来自每条路径字节计数器的窗口采样（实现见下文“多路径调度（ECF v2）”）。
- 首次采样前使用 Windows `GetIfEntry2` 的链路速率作为先验，并取两端速率的较小值作为该路径的瓶颈估计。这样“本地有线 100M + 本地无线 1G、对端只有无线”会优先走无线，而不是因为控制连接碰巧在有线上就一直跑 100M。
- **无线优先权重**：无线偏好跟随多网卡一侧：本机 pull 时看本地出口，远端 push 时看接收端公布的接口；单网卡一侧的无线不会把另一侧所有路径都标记为无线。仅在尚未测得吞吐时把 ECF 分数乘以 `0.5` 做一次探索采样；一旦有实测吞吐，无线和有线完全按 ECF 竞争，不再保留静态无线加成。无线接口候选仍优先探测。
- 不同本地网卡可以同时连接同一个远端无线接口；远端无线是共享瓶颈，但两条本地链路可并行供给。只去重完全相同的本地/远端四元组。
- VPN、WSL、Hyper-V、Docker、Tailscale 等虚拟接口不进入候选，避免其虚高链路速率污染调度；真实测量值始终覆盖速率先验。
- 未采样路径有少量探索奖励，避免 RTT 略好的已测量路径把新发现的高吞吐路径永久饿死。

### 前端剩余时间

传输进度已经携带累计速度和字节总数，前端按 `(total - done) / speed` 估算剩余时间，在传输阶段显示“剩余 x”。应用/校验阶段的 total 是文件动作数，不显示字节 ETA，避免误导。

### 应用与校验

- **已校验阶段文件不重复哈希**：接收端在写入暂存文件后记录 size、mtime 和文件身份；apply 直接信任该记录。只有缺少记录的旧作业才回退完整 SHA-256。
- **去掉重复目标全量检查**：原来的 apply 前 `VerifyTarget` 会再次走完整个目标清单，随后 apply 每个动作又检查一次；现在只保留动作写入 journal 前的即时检查。
- **quick 路径父目录缓存**：同一目录下数千文件只做一次父链链接检查；full 检查仍对动作文件计算 SHA-256。
- **整目录交换**：当计划只覆盖一个顶层目录、目标实际内容与目标清单一致且没有跳过/排除项时，目标旧子树先 rename 到回滚区，暂存子树再 rename 到目标。目标不存在时是一次提升；部分更新时未变化的目标文件会硬链接进暂存树（失败则复制），镜像删除通过不放回暂存树实现。
- 交换前复核目标身份和每个 copy 动作的旧文件哈希；交换也会按目标条目复制 ACL。特殊文件、目录删除、跳过/排除项或目标已变化时回退逐文件 apply，保留未选中内容和原子回滚。

## 本实现

### push 增量

1. 发送端只对满足条件的单个文件尝试增量：双方声明 `delta_cdc`，文件 >= 8 MiB，计划中存在旧目标 `Before`。
2. 发送端请求 `GET /jobs/<id>/delta-signature?path=...`；接收端按 FastCDC 读取旧文件，返回块长度和 SHA-256 列表，以及旧文件身份。
3. 发送端读取源文件，用同一分块算法匹配旧块；命中块写“复制旧文件 offset/length”，未命中块写原始数据。补丁包含旧文件身份、源大小和源 SHA-256 尾部。
4. 文本文件补丁先 gzip；接收端解压后按旧文件块拼装到暂存区，校验最终 SHA-256，再进入原有 commit/journal/备份流程。
5. 任何一步失败（旧文件变化、对端不支持、补丁无收益、网络错误）都回退到原有整文件/并行分块路径；最多尝试一次增量，避免反复失败。

**边界**：pull 不要求接收端有旧文件；没有 `Before` 或旧文件小于 8 MiB 时直接整文件下载/批次包。push 与 pull 的补丁都只覆盖单个文件，不改变批次包协议。

### pull 增量（`delta_pull`）

1. 接收端对满足条件的本地旧文件计算 FastCDC 签名，POST `POST /jobs/<id>/delta-pull?path=...`；请求带 `X-Grant` 和签名体 `X-Digest`。
2. 发送端校验签名与计划 `Before` 的 size/mtime/身份，按签名在源文件上生成补丁，流式返回 `X-LPS-Delta: 1`、补丁长度和 `X-Proof`；文本补丁可 gzip。
3. 接收端边读边计 wire 字节，按旧文件拼装到暂存区，校验最终 SHA-256、旧文件稳定性和响应 proof，再 rename 到暂存路径。
4. 任一步失败（能力不匹配、旧文件变化、补丁无收益、校验失败或网络错误）都立即回退整文件下载，最多尝试一次。

### 文本压缩

- 小文件批次：`batch_gzip` 能力存在、整包均为文本扩展名、包体至少 256 KiB，且 gzip 后至少节省 10% 时，才压缩整个批次体；混合文本/二进制保持原样。
- 单个大文本（>= 1 MiB）：先压缩到临时文件；只有压缩后更小才发送 gzip，否则回退原始文件。
- 增量补丁：文本文件名使用 gzip；二进制补丁保持原始字节。
- 所有压缩传输仍使用原文件 SHA-256 做最终校验；压缩不是信任边界。


### 多路径调度（ECF v2）

- **计量口径**：每条路径的 `http.RoundTripper` 被计数包装（`multipath_meter.go`），按 500 ms 窗口统计实际读写字节与首字节时间。窗口内“等首字节”占比过半的下载窗口不计入速率，避免把对端写盘/哈希当成链路慢；上传窗口不做该过滤（响应本来就要等对端提交完成）。
- **速率与时效**：窗口速率按 EWMA 0.8/0.2 平滑；样本超过 10 s 后每 10 s 衰减 ×0.8、下限 0.5，长期没有新样本的路径不会一直保留旧的高速率。
- **评分**：仍是最早完成时间 `(在途字节 + 本次字节) / 有效速率 + RTT`；未测量路径用链路速率先验，并对同一远端接口上的 N 条路径按 `1/N` 分摊远端瓶颈，不再各自假设满速。
- **死区**：现任路径仍有在途数据、且最优候选评分没有低于现任的 90% 时继续用现任，避免两条相近链路逐块抖动。
- **有界探索**：未测量路径只在“本路径没有探索租约且全局没有其它探索”时获得一次 0.85 系数（无线再 ×0.5），租约随请求释放归还；探索不再是无界静态加成。
- **失效归因**：只有链路类错误（网络错误、超时、EOF）立即冷却路径（5→10→30 s）；对端作业状态冲突记为“对端拒绝”，不惩罚链路。若相近时间内其它路径成功完成工作，则把先前失败升级为“比较证据”，重复出现时延长冷却。
- **跨任务质量**：路径质量按 `对端ID|本地地址|远端地址` 存在内存缓存（TTL 10 分钟、上限 256 条）；新任务发现同一路径时用旧样本预热，但仍按样本年龄衰减。Windows 重连导致接口索引变化不影响键，因为键使用地址。
- **接口绑定**：每条路径的拨号 socket 额外设置 `IP_UNICAST_IF` / `IPV6_UNICAST_IF`（IPv4 按网络字节序），与 `LocalAddr` 形成双保险；设置失败只记录，不阻断拨号。
- **遥测**：`Progress.scheduling` 携带 `state`、`decisions` 计数和每条路径的速率/RTT/在途/份额/状态；单路径传输不产生该字段。界面任务进度面板据此显示每条链路的速率与占比。
- 参数集中在 `multipath_acquire.go` 顶部常量；排查用环境变量：`LPS_MULTIPATH_SCHEDULER=ecf1`（退回 v1 评分）、`LPS_MULTIPATH_QUALITY=off`（关闭跨任务预热）、`LPS_MULTIPATH_BIND=off`（关闭接口绑定），都不改变协议。

### 实验一致性快照与续传

- 两个开关（设置 → 同步与传输）：“一致性快照”默认开启，关闭后本机不再调用 VSS（push 直接普通扫描，pull 也不再请求对端快照）；“断点续传”默认关闭，关闭后取消/失败的任务直接进入终态，不再保留续传记录、暂存和快照，启动时也会清理旧记录。
- 管理员运行时，push 在扫描前对源卷创建 Windows VSS 快照；pull 由对端创建源快照。扫描、读取和传输都基于该只读快照，实验继续写原卷不会造成“文件已变化”失败。
- UNC 共享和映射网络驱动器不能做 VSS：本机 push 返回 `ErrVSSNetworkPath`，对端 pull 通过 `X-LPS-Snapshot-Unsupported: network` 识别；两端都记录 `snapshot.fallback` 警告并继续普通扫描，界面明确提示未使用快照。旧版对端的“不支持网络路径”文本也会被识别为可回退。
- 快照记录持久化在 `pending-snapshots.json`（本机）或 `source-snapshots.json`（对端），用户可在同步页/历史页删除；快照属于续传会话时禁止单独删除。
- 批次/大文件传输失败但计划来自快照时，任务进入 `interrupted`，保留计划、暂存区、已完成文件、分块标记和 grant；每个任务写入 `data/interrupted/<任务摘要>.json`，重启后恢复；旧版 `data/interrupted-jobs.json` 会在启动时迁移。批准/请求接口在单任务落盘失败时返回错误并回滚，不再静默成功。
- 发送端记录写入 `data/transfer-resumes.json`，并记录最后活动时间。历史页“继续传输”会重新获取对端已完成清单，只补缺失文件；大文件继续使用原分块标记。“删除”会放弃任务、清理暂存区并删除快照。启动对账会移除本地项目/源快照已失效或超过 7 天未活动的记录，并级联清理本地暂存、快照和已连接对端快照；接收端续传任务连续 7 天无活动也会自动结束并清理。
- pull 续传保留本地 `.lps-transfer-<id>`，重新哈希已完整文件，只下载缺失项，但 apply 使用完整计划；成功后清理暂存区并删除对端源快照。
- 续传不会自动复用旧授权：发送端先用旧 grant 发起续传请求，接收端在“接收”页确认后生成新 grant，发送端再拉取已完成清单并继续。

### 小文件批次包

- push 与 pull 都会把可打包的 copy 动作优先装入“批次包”：新客户端使用 `batch_v3` 的紧凑预算（单包最多 3 MiB 文件数据、8192 个文件、单文件最多 4 MiB，名称表最多 1 MiB，包体约 4 MiB）；服务端仍接受旧 v3 客户端的 8 MiB 净数据/9 MiB 包体，避免混版升级时拒绝旧包。旧端自动退到 `batch_v2`（2 MiB / 1024 / 1 MiB）或 v1（256 文件 / 256 KiB），超出后切分多个包。请求缺省 `v` 时按 v2 处理，以兼容不发送版本参数的旧客户端。组包按大小做 LPT 均衡，并把单文件包退回普通逐文件路径。
- 发送端先把一批小文件包放入传输队列，再用独立通道启动大文件；存在大文件时预留 1/4–1/2 worker（至少 1 个），避免大量小文件把大文件尾部饿死。
- 批次默认不压缩；`batch_gzip` 协商成功且整包为文本扩展名、包体至少 256 KiB、压缩后至少节省 10% 时，才压缩整个包。文本和二进制混合包不启用批次压缩。
- push 包格式是 `4 字节名称表长度 + JSON 名称表 + 各文件原始字节`；pull 使用相同逻辑格式，v3 协商 `batch_length` 后在有界响应缓冲中发送，最多同时缓冲 8 路，超出后退回流式 trailer；v2/旧 v3 始终流式。每包仍逐文件校验大小和 SHA-256。
- 包不落盘：push 发送端复用有界内存缓冲，接收端逐文件流式写入暂存区；pull 的 v3 在 `batch_length` 协商下先在内存完成有界包体和 gzip，再带 `Content-Length` 发送，v2/旧 v3 仍边读边流式响应。因此不会出现“打包生成大归档后磁盘不足”的中间文件。
- push 与 pull 的 v3 包体缓冲池都是 32 个槽位（v3 每槽约 4 MiB，v2 为 32×3 MiB），实际包并发不再被隐藏的 12/16 槽位压低；32 worker、有足够包且无单文件时包并发达 32，有单文件时典型为包 24 + 单文件 8。大文件走独立通道并预留 1/4–1/2 worker。pull 的 v3 在 `batch_length` 协商下使用独立的 8 槽响应缓冲池，带准确的 `Content-Length` 和 `X-Proof` 头；槽位耗尽或 v2/旧 v3 端仍使用流式响应与 trailer。暂存阶段不再逐文件 fsync，最终 apply/commit 才建立持久化边界。
- 组包时名称表预算按实际 JSON 转义后的编码长度计算，不再用 `len(path)+4` 低估引号、反斜杠或控制字符。
- 包失败时删除本包已写但未确认的暂存文件；客户端随后把该包拆成逐文件重试，并使用有界并行 worker（每个失败包最多 8 路）继续，且不重发整包（单个文件仍最多重试 3 次）。

### 文件工作区目录批次

- 文件工作区的单文件上传/下载仍走 `/fs/upload`、`/fs/download`；目录批量走 `PUT /fs/batch-upload`、`POST /fs/batch-download`，由 `files_batch` 能力协商。
- 包格式是 `4 字节清单长度 + JSON 清单 + 各文件原始字节`；清单同时包含目录项、文件大小和 SHA-256，因此不依赖项目同步计划。
- 单包最多 7 MiB、3000 个条目、单文件 4 MiB；更大文件回退原有 `UploadFS`/`DownloadFS` 单文件路径。
- 服务端先验证整包摘要和每个文件摘要，再逐文件通过 `FileStore` 原子提交；下载端先收完整包并验证 `X-Proof`，再写入本地，避免未验证内容落盘。
- 文本目录包同样可按 `batch_gzip` 规则压缩；gzip 只改变传输编码，`X-Proof` 仍覆盖未压缩包体。

### 超大文件压力测试

`TestHugeFileTransferStress` 默认跳过，使用真实服务、审批、并行分块、commit 和 SHA-256 验证：

```powershell
cd rewrite
$env:LPS_STRESS = '1'
$env:LPS_STRESS_MB = '1024'
go test ./internal/engine -run TestHugeFileTransferStress -v -timeout 30m
```

本机 256 MiB 验证结果约 118 MiB/s（含扫描、审批、传输、提交和校验），64 MiB 约 45 MiB/s。实际速度受磁盘、网卡、杀毒软件和并发设置影响。

## 验证

- `TestDeltaPatchRoundTripWithInsertion`：插入文本导致后续内容平移，补丁仍可重建源文件。
- `TestDeltaTransferEndToEnd`：真实作业审批/传输/提交，并断言 `Job.Delta` 为真。
- `TestSingleTextCompressionEndToEnd`：单文件文本压缩后内容一致。
- `TestBatchTextPackedEndToEnd`：文本小文件走批次包且内容一致。
- `TestBatchDownloadEndToEnd`：pull 方向的文本/二进制小文件批次包，包含响应证明、逐文件校验和 apply。
- `TestPackBatchActionsRespectsBounds`：单包字节数、文件数、名称表上限和自动分批。
- `TestPackBatchActionsUsesEncodedHeaderBudget` / `TestBatchNameBytesMatchesEncodedJSON` / `TestPackBatchActionsIsolatesOnlyEscapedNameThatDoesNotFit`：名称表预算按实际 JSON 转义长度计算，超限的转义名称单独走单文件，不再连累同包正常文件。
- `TestRunFallbackActionsUsesBoundedConcurrency`：包失败后的逐文件重试确实并行且有界。
- `TestBatchDownloadFallsBackWhenResponseBuffersExhausted`：长度响应缓冲池耗尽时回退流式 trailer，pull 内容仍完整。
- `TestPausedResumeIsRetryableAndInspectable`：暂停中的续传请求和已完成清单不再被当作失效记录。
- `TestQuickProjectPushPullMirrorAndRestore`：quick 模式下 pull 批次包下载后仍能通过应用前的 SHA-256 校验。
- `TestTransferPathSchedulerUsesLatencyForShortJobs`：短任务在低 RTT 路径上的最早完成选择。
- `TestHugeFileTransferStress`：可选超大文件端到端压测。
- `go test ./...`、`go vet ./...`、`gofmt` 全量通过。