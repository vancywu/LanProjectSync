# 软件更新：局域网优先、Gitee 权威回退与快速替换

## 调研结论

- **Syncthing** 的自定义升级服务器允许把升级元数据和安装包放到自建/局域网端点，客户端仍验证升级包；这与本项目的“局域网优先、Gitee 兜底”一致。参考：[Custom Upgrade Server](https://docs.syncthing.net/users/custom-upgrades.html)。
- 自更新应使用**独立 helper 进程**替换正在运行的 EXE，父进程退出后再 rename，失败时保留 `.previous` 回滚；这与当前实现方向一致。
- Windows 上 EXE 替换失败/卡住的常见原因是旧进程不退出、杀毒软件短暂占用、跨卷复制和 rename 共享冲突。处理策略是：有界等待旧进程、必要时终止、复制/rename 重试、同卷 move 代替复制、健康检查超时回滚。
- 局域网版本不能绕开签名：无论来源是 Gitee 还是 LAN，都用 embedded Ed25519 公钥验证 manifest，再按分块 SHA-256 校验 EXE。

## 来源选择

检查时同时获取：

1. Gitee `releases/latest` 的 manifest 和 asset URL；
2. 局域网已验证设备的 `GET /updates/manifest`。

选择规则：

- 序列号（`sequence`）是发布顺序的权威值；
- LAN 与 Gitee 序列号相同时，优先 LAN（便于本地分发，下载也从 peer 开始）；
- LAN 序列号高于 Gitee 时，选 LAN；
- Gitee 序列号更高时，选 Gitee（避免局域网旧分支覆盖正式修复）；
- 同一 digest 的 LAN 镜像会附加到候选，下载时先试局域网，失败再走 Gitee asset URL；
- Gitee manifest 始终单独保留，即使它比当前版本旧，也作为“权威回退”候选。

## Gitee 权威回退

设置页会显示“使用 Gitee 正式版”：

- 当前运行 LAN 新版本、Gitee 版本更旧时，仍允许选择 Gitee manifest；
- manifest 必须通过签名校验和有效期检查；
- 下载/分块校验/安装流程与普通更新相同；
- 安装后版本会回退到 Gitee 权威版本，界面会显示 downgrade 提示；
- 安装 helper 仍保留 `.previous`，新版本启动失败会回滚到回退前版本。

`UseGitee` 不依赖“sequence 必须更大”的正常更新条件，这是唯一允许降低 sequence 的显式路径。

## 局域网如何真正成为更新源

仅有“检查更新”时，peer 只分享自己发现的候选；一个手动安装的新版本主机可能没有候选，无法作为 LAN 源。现在：

- 发布目录中的 `update-manifest.json` 会在启动时读取，并校验版本/sequence 与当前 EXE 一致；
- 更新安装成功后，候选 manifest 会持久化到数据目录 `updates/share-manifest.json`；
- 如果当前版本恰好等于 Gitee 最新版本，也会把该 manifest 保存为自身共享清单；
- peer 的 `UpdateManifest` 优先返回已完整下载的候选；否则返回自身当前版本的签名 manifest；
- `ReadUpdateChunk` 可从**当前 EXE** 按块提供数据，接收端仍逐块校验。

因此：一台主机只要带有 release 侧车 manifest，或曾经通过本更新器升级过，就能在无 Gitee 的情况下向其他主机分发自己的完整版本。

**注意**：只分发单个 EXE、且没有 `update-manifest.json` 的手动构建无法被验证和分享；需要把发布目录中的 manifest 一起放置，或先通过一次正常更新/构建流程生成。

## 替换加速与防卡死

- 同卷时先把已下载 EXE **move** 到目标目录临时文件，避免再次复制 16+ MB；跨卷才复制。
- 所有关键文件操作（复制、删除旧备份、rename、回滚）带 12 次退避重试，覆盖杀毒软件/索引器的短暂 sharing violation。
- helper 等待旧进程最多 10 秒；超时后终止已经 idle 的旧进程，不再无限等待。
- 健康检查从 60 秒提升到 120 秒，轮询从 250ms 提升到 100ms；慢主机不会因 WebView/杀毒扫描稍慢就误回滚。
- helper 在替换前失败时会重新启动旧程序，避免用户只看到程序消失。
- `.previous`、rollback 和启动健康文件仍保留，安装失败可恢复。

## 验证

- `TestChooseCandidatePrefersLANOnlyWhenNotOlder`
- `TestChooseCandidateUsesLANForSameSequence`
- `TestUseGiteeAllowsAuthoritativeDowngrade`
- `TestLocalManifestServesCurrentExecutableChunks`
- `TestPartialCandidateIsNotAdvertised`
- `TestRetryFileOperationRetriesTransientFailure`
- `TestMoveOrCopyRetryUsesFastMove`
- 全量 `go test ./...`、`go vet ./...`、前端 `npm run build`

## 参考

- [Syncthing Custom Upgrade Server](https://docs.syncthing.net/users/custom-upgrades.html)
- [Windows MoveFileEx](https://learn.microsoft.com/windows/win32/api/winbase/nf-winbase-movefileexw)
- [Windows file renaming and sharing violations](https://learn.microsoft.com/windows/win32/fileio/file-management-functions)
