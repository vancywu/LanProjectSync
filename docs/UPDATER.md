# 软件更新：局域网优先、Gitee 权威回退与快速替换

## 调研结论

- **Syncthing** 的自定义升级服务器允许把升级元数据和安装包放到自建/局域网端点，客户端仍验证升级包；这与本项目的“局域网优先、Gitee 兜底”一致。参考：[Custom Upgrade Server](https://docs.syncthing.net/users/custom-upgrades.html)。
- 自更新由独立助手进程接管。旧程序退出后，助手备份当前安装文件并运行 Inno Setup。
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
- 安装助手临时保留现有程序和前端资源。新版本启动失败时恢复原安装。

`UseGitee` 不依赖“sequence 必须更大”的正常更新条件，这是唯一允许降低 sequence 的显式路径。

## 局域网如何真正成为更新源

- 启动时读取程序同级的 `update-manifest.json` 或数据目录中的共享清单，校验当前版本、序号及对应安装器；
- 自动更新成功后，把清单保存到程序同级，并保留下载缓存中已验签的安装器。重启时从两者恢复局域网共享；
- peer 的 `UpdateManifest` 优先返回已完整下载的候选；否则返回自身当前版本的签名 manifest；
- `ReadUpdateChunk` 从与签名清单匹配的安装器按块提供数据，接收端逐块校验。

手工部署后要作为局域网更新源，可将同一批发布生成的 `GeneralStore-Setup.exe` 和 `update-manifest.json` 一起放在程序目录。通过更新器安装时，下载缓存中的对应安装器也可用于共享。

## 安装与回滚

- 安装前等待当前文件任务和项目传输结束。更新助手等待旧进程退出，10 秒后可终止仍未退出的进程。
- 助手先把程序、终端宿主和前端资源备份到安装目录下的 `data/update-rollback-*`，再静默运行安装包。
- 新版前端需在 45 秒内写入启动确认。安装或启动确认失败时，助手恢复旧安装文件并重新启动。
- 启动确认后移除临时回滚目录，保留当前版本的安装包供局域网共享。

## 验证

- `TestChooseCandidatePrefersLANOnlyWhenNotOlder`
- `TestChooseCandidateUsesLANForSameSequence`
- `TestUseGiteeAllowsAuthoritativeDowngrade`
- `TestLocalManifestServesCurrentExecutableChunks`
- `TestPartialCandidateIsNotAdvertised`
- `TestRetryFileOperationRetriesTransientFailure`
- `TestInstalledUpdateKeepsItsLANInstaller`
- 全量 `go test ./...`、`go vet ./...`、前端 `npm run build`

## 参考

- [Syncthing Custom Upgrade Server](https://docs.syncthing.net/users/custom-upgrades.html)
- [Windows MoveFileEx](https://learn.microsoft.com/windows/win32/api/winbase/nf-winbase-movefileexw)
- [Windows file renaming and sharing violations](https://learn.microsoft.com/windows/win32/fileio/file-management-functions)
