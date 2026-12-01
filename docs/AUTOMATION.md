# 自动同步、冲突与文件系统边界

本文记录定时同步、目录监听、双向冲突、长路径/ACL 和排除规则编辑器的调研与实现边界。普通手动发送/取回流程不变。

## 调研结论

- **Syncthing** 把“定时重新扫描”和“文件系统监听”分开：监听负责低延迟，定时扫描作为漏事件/网络盘/休眠恢复的兜底；冲突采用保留副本而不是静默覆盖。参考：[How Synchronization Works](https://deepwiki.com/syncthing/docs/2.1-how-synchronization-works#1)、[File conflicts](https://help.seafile.com/syncing_client/file_conflicts/)。
- **Seafile** 的冲突策略同样是生成冲突副本/冲突记录，让用户事后选择；这比简单 last-write-wins 更适合工程目录。参考：[Seafile file conflicts](https://help.seafile.com/syncing_client/file_conflicts/)。
- **Windows 文件监听** 使用 `FindFirstChangeNotificationW`/`FindNextChangeNotification`（目录级、递归）比手写 `ReadDirectoryChangesW` 缓冲解析更简单可靠；本项目在通知后统一走防抖 + 正常扫描/计划流程。
- **Windows ACL** 使用 `GetNamedSecurityInfo` / `SetNamedSecurityInfo` 复制目标已有文件的 DACL；长路径在 Win32 调用前使用 `\\?\` 前缀。
- 交互上采用 Syncthing/Seafile 的“默认简单、危险操作可回退”原则：自动同步只保存当前项目+设备+方向；冲突默认保留副本；高级排除规则折叠隐藏。

## 定时同步与目录监听

自动配置按本机项目保存，最多包含：

- 是否启用
- 定时：关闭 / 每 15 分钟 / 每小时 / 每天固定时间
- 是否监听目录变化
- 方向：发送 / 取回 / 双向
- 是否在覆盖前保留冲突副本

保存后：

- 定时器每 20 秒检查到期配置，并重新挂载已停止的目录监听；
- 目录监听使用 Windows 原生通知，事件后防抖 2 秒。关闭监听同时撤销待触发的目录事件；
- 正在传输时不并发启动第二次自动同步，事件会在空闲后重试；
- 同步期间及结束后 25 秒内的目录事件会合并为一次延后重试，避免漏掉同步中或短时间窗口内的新改动；取回产生的事件可能带来一次无变更检查；
- 首次运行仍走正常审批。接收端勾选“始终允许”并保存后，发送端复用的自动审批 token 才能让后续运行真正无人值守。
- 自动同步在软件运行期间生效；关闭软件后不会由 Windows 计划任务唤醒来同步，这是本轮的有意边界。

没有暴露 cron、脚本、监听后端等复杂选项。即使不启用定时/监听，也可以保存方向后点“立即运行一次”，把双向同步当作手动按钮使用。

## 双向与冲突

当前双向策略是**远端优先 + 本地冲突副本**：

1. 先取回。启用冲突副本时，覆盖偏离基线的本机文件前，将旧版本复制到项目内 `.lps-conflicts/<run>/<path>`。
2. 取回的计划项全部完成后，发送本机独有的文件。取回存在未完成项时，本轮同步结束。
3. 冲突记录保存在 GeneralStore 数据目录的 `conflicts.json`。
4. 历史页可恢复某个本地冲突版本；恢复会覆盖当前文件，且可能被下一次自动同步再次覆盖，界面会提示。

成功完成一轮取回或双向同步后，复用同步清单生成基线。基线按本机项目、设备和对端项目对应，首次配对或改绑后会对被覆盖的本机文件保留副本。`.lps-conflicts` 不参与项目同步。镜像删除在手动同步时勾选。

## 文件占用与失败重试

应用阶段遇到目标文件被 Office、编译器、杀毒软件或其他进程占用时，会进行 4 次有界退避重试。仍被占用/无权限的文件不会让整次同步失败：

- 其他文件继续应用；
- 失败文件留在项目暂存区，重试记录保存在 GeneralStore 数据目录的 `retries/`；
- 历史页显示失败路径、错误和尝试次数；
- 关闭占用程序后可选择“重试失败文件”。重试使用已下载的暂存副本，保留原事务的备份。应用前又被编辑的目标会单独标为已跳过；
- 也可“放弃”该批次，只删除暂存副本，不改动已经应用的文件。

如果源暂存文件缺失、目标在应用前已被第三方修改，或重试计划不完整，系统仍会按事务回滚并报告错误，不会静默覆盖。

## 长路径与 ACL

- 项目相对路径限制保持 32760 UTF-16 单元、最多 512 层；Go 文件 API 在 Windows 上使用长路径支持。
- 目录监听、ACL、冲突副本使用 `\\?\` 长路径前缀。
- 覆盖已有文件时只保留目标旧文件的 DACL，不再复制 owner/group；新建/替换文件通过当前用户的 linked token 创建，所有者是登录用户。失败是 best-effort，不阻断文件同步。
- 新建文件使用暂存目录继承的 ACL；这不是完整的源端权限同步，受 Windows 继承规则限制。

## 排除规则编辑器

项目设置中提供：

- 临时文件
- 日志
- 构建与依赖目录
- 系统杂项
- Python 缓存

勾选即添加/移除规则；额外规则可用输入框添加成标签；原始逐行规则折叠在“高级”中。后端仍使用原有 `MergeRules`，不改变排除匹配语义。

## 参考

- [Syncthing: How Synchronization Works](https://deepwiki.com/syncthing/docs/2.1-how-synchronization-works#1)
- [Seafile: File conflicts](https://help.seafile.com/syncing_client/file_conflicts/)
- [Windows FindFirstChangeNotificationW](https://learn.microsoft.com/windows/win32/api/fileapi/nf-fileapi-findfirstchangenotificationw)
- [Windows GetNamedSecurityInfoW](https://learn.microsoft.com/windows/win32/api/securityinfo/nf-securityinfo-getnamedsecurityinfow)
- [Windows maximum path length](https://learn.microsoft.com/windows/win32/fileio/maximum-file-path-limitation)

## 验证
- `TestAutoNextRunPresets`：定时/每日到期计算
- `TestConflictCopyAndRestore`：冲突副本保存与恢复
- `TestPartialApplyRetriesLockedTargetAfterRelease`：真实 Windows 文件锁下，其他文件继续应用、锁定文件保留，解锁后只重试该文件
- `TestRetryPlanNarrowsFailedCopy` / `TestRetryPlanNarrowsFailedDelete`：失败文件重试计划只包含失败动作
- `TestCleanupStaleStagesKeepsRetryStage`：重启清理不会删除待重试暂存区
- `TestWatchDirectoryWaitReportsChange`：Windows 目录通知实际触发
- `TestCopyWindowsACLPreservesDACL`：DACL 复制
- `TestLongPathPrefixAndDeepTree`：超过 260 字符的深路径
- `go test ./...`、`go vet ./...`、`npm run build` 通过
