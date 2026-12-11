# 软件更新：局域网优先、Gitee 权威回退与快速替换

## 调研结论

- **Syncthing** 的自定义升级服务器允许把升级元数据和安装包放到自建/局域网端点，客户端仍验证升级包；这与本项目的“局域网优先、Gitee 兜底”一致。参考：[Custom Upgrade Server](https://docs.syncthing.net/users/custom-upgrades.html)。
- 自更新由独立助手进程接管。Windows 运行 Inno Setup 安装器，macOS 交换签名应用包。
- Gitee 与局域网更新都使用内嵌 Ed25519 公钥验证清单，再按分块 SHA-256 校验更新包。

## 来源选择

检查时同时获取：

1. Gitee `releases/latest` 的 manifest 和 asset URL；
2. 局域网已验证设备的 `GET /updates/manifest`。

选择规则：

- 序列号（`sequence`）是发布顺序的权威值；
- 局域网候选按当前平台和架构筛选。其他平台的清单不影响本机检查状态。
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

- 启动时校验签名清单的版本、序号及对应更新包。Windows 可从程序目录或更新缓存读取，macOS 从应用数据目录和更新缓存读取。
- macOS 安装时使用数据目录中的 `updates/update-manifest.json`。新版启动确认后，更新助手将其保存为 `updates/share-manifest.json`。旧程序回滚时仍可使用此前的共享清单和缓存。
- peer 的 `UpdateManifest` 优先返回已完整下载的候选；否则返回自身当前版本的签名 manifest；
- `ReadUpdateChunk` 从与签名清单匹配的安装器按块提供数据，接收端逐块校验。

Windows 手工部署后，可将同批发布的 `GeneralStore-Setup.exe` 和 `update-manifest.json` 放在程序目录作为局域网更新源。通过更新器安装时，两端都以缓存中的对应更新包提供共享。

## 安装与回滚

- 安装前等待当前文件任务和项目传输结束。Windows 更新助手在接管前校验已下载的签名清单。清单无效或过期时，当前桌面保持运行并显示失败原因。接管后，助手等待旧进程退出，10 秒后可终止仍未退出的进程。
- Windows 助手先把程序、终端宿主和前端资源备份到安装目录下的 `data/update-rollback-*`，再静默运行安装包。macOS 助手在应用包同级保留原包，交换新旧应用包。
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
- `TestCheckIgnoresUpdateFromOtherPlatform`
- `TestLoadPendingInstallManifestKeepsPreviousShareUntilStartup`
- macOS 发行前完成包签名验证、应用内更新、Finder 再启动和失败回滚验收。

## 参考

- [Syncthing Custom Upgrade Server](https://docs.syncthing.net/users/custom-upgrades.html)
- [Windows MoveFileEx](https://learn.microsoft.com/windows/win32/api/winbase/nf-winbase-movefileexw)
- [Windows file renaming and sharing violations](https://learn.microsoft.com/windows/win32/fileio/file-management-functions)
