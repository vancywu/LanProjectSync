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

  单位统一为秒。RTT 来自认证探测和轻量控制请求，吞吐来自完成流的 EWMA 采样。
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
- **新子树整目录提升**：当一个计划的全部动作都位于某个目标端不存在的顶层目录，且项目目标端还有其他文件时，也可整目录 rename，而不是逐文件移动。
- 已存在目录的部分更新仍需逐文件 rename/Chtimes；这是保留未选中内容、排除规则和原子回滚的必要成本。整目录替换（shadow tree + 目录交换）是下一阶段可选项，不应以牺牲未选中内容为代价默认开启。

## 本实现

### push 增量

1. 发送端只对满足条件的单个文件尝试增量：双方声明 `delta_cdc`，文件 >= 8 MiB，计划中存在旧目标 `Before`。
2. 发送端请求 `GET /jobs/<id>/delta-signature?path=...`；接收端按 FastCDC 读取旧文件，返回块长度和 SHA-256 列表，以及旧文件身份。
3. 发送端读取源文件，用同一分块算法匹配旧块；命中块写“复制旧文件 offset/length”，未命中块写原始数据。补丁包含旧文件身份、源大小和源 SHA-256 尾部。
4. 文本文件补丁先 gzip；接收端解压后按旧文件块拼装到暂存区，校验最终 SHA-256，再进入原有 commit/journal/备份流程。
5. 任何一步失败（旧文件变化、对端不支持、补丁无收益、网络错误）都回退到原有整文件/并行分块路径；最多尝试一次增量，避免反复失败。

**边界**：增量目前只支持 push（接收端已有旧文件）。pull 的大文件仍走整文件下载，小文件走 `batch_download` 批次包；把签名反向上传、远端生成补丁作为下一阶段工作。

### 文本压缩

- 小文件批次：全部为文本扩展名时，压缩整个批次体；服务端在内存中解压后继续原有批次解析和逐文件校验。
- 单个大文本（>= 1 MiB）：先压缩到临时文件；只有压缩后更小才发送 gzip，否则回退原始文件。
- 增量补丁：文本文件名使用 gzip；二进制补丁保持原始字节。
- 所有压缩传输仍使用原文件 SHA-256 做最终校验；压缩不是信任边界。


### 实验一致性快照与续传

- 管理员运行时，push 在扫描前对源卷创建 Windows VSS 快照；pull 由对端创建源快照。扫描、读取和传输都基于该只读快照，实验继续写原卷不会造成“文件已变化”失败。
- 快照记录持久化在 `pending-snapshots.json`（本机）或 `source-snapshots.json`（对端），用户可在同步页/历史页删除；快照属于续传会话时禁止单独删除。
- 批次/大文件传输失败但计划来自快照时，任务进入 `interrupted`，保留计划、暂存区、已完成文件、分块标记和 grant；记录写入 `data/interrupted-jobs.json`，重启后恢复。
- 发送端记录写入 `data/transfer-resumes.json`。历史页“继续传输”会重新获取对端已完成清单，只补缺失文件；大文件继续使用原分块标记。“删除”会放弃任务、清理暂存区并删除快照。
- pull 续传保留本地 `.lps-transfer-<id>`，重新哈希已完整文件，只下载缺失项，但 apply 使用完整计划；成功后清理暂存区并删除对端源快照。
- 续传不会自动复用旧授权：发送端先用旧 grant 发起续传请求，接收端在“接收”页确认后生成新 grant，发送端再拉取已完成清单并继续。

### 小文件批次包

- push 与 pull 都会把可打包的 copy 动作优先装入“批次包”：单包最多 2 MiB、1024 个文件、单文件最多 1 MiB（`batch_v2`），超出后自动切分多个包。
- 发送端先把所有小文件包排入传输队列，再发送大文件；因此大文件不会阻塞小文件批次的启动。并发包数量最多 32，单包 2 MiB，避免同时构造过多包造成内存峰值。
- 批次默认不压缩，文本和二进制混合组包；单文件文本仍只在 gzip 后更小时才压缩。这样 LAN 上不会再为小文件批次支付两端压缩/解压成本。
- push 包格式是 `4 字节名称表长度 + JSON 名称表 + 各文件原始字节`；pull 使用相同格式的流式响应。每包仍逐文件校验大小和 SHA-256。
- 包不落盘：发送端复用有界内存缓冲，接收端直接流式写入暂存区/逐文件落盘；服务端 pull 包也是边读源文件边写 HTTP 响应。因此不会出现“打包生成大归档后磁盘不足”的中间文件。
- 接收端最多 32 个批次并行，每包写一个文件，避免数百个 fsync 同时争抢；包完成后包体立即释放，项目文件由既有 commit/cleanup 流程清理。失败时客户端会删除本包已写但未成功的暂存文件。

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
- `TestQuickProjectPushPullMirrorAndRestore`：quick 模式下 pull 批次包下载后仍能通过应用前的 SHA-256 校验。
- `TestTransferPathSchedulerUsesLatencyForShortJobs`：短任务在低 RTT 路径上的最早完成选择。
- `TestHugeFileTransferStress`：可选超大文件端到端压测。
- `go test ./...`、`go vet ./...`、`gofmt` 全量通过。
