# 邻同步（LanProjectSync）

当前版本使用 Go + Wails + TypeScript/Vue，源码位于 `rewrite`，Windows 客户端内置网页版，不再依赖 Python 运行时

邻同步是一款面向 Windows 的局域网项目文件同步工具，适合在两台设备之间交替使用同一个项目时，同步 Git 未跟踪的测试结果、资源文件和其他项目内容。文件直接在设备之间传输，不经过云端

## 功能

- 自动发现附近设备，也可以手动连接
- 发送本机项目，或从另一台设备取回项目
- 同步整个项目，也可以选择单个或多个文件、文件夹
- 覆盖和删除默认由接收端查看清单并批准；可对指定项目保存自动批准
- 可选镜像模式，删除目标端中所选范围内多出的内容，删除项仍需接收端批准
- 可选在覆盖前保留历史备份（默认关闭），可在历史页恢复或清理
- 符号链接和目录联接不会被跟随或传输；扫描会自动跳过并在日志中提示
- 使用 TLS 加密连接，传输后校验文件内容
- 独立发送文件或整个文件夹，接收端选择保存位置，两端无需添加项目
- 双方实时显示扫描、审批、备份、传输和应用进度；传输阶段显示速度与预计剩余时间
- 小文件按有界批次包传输：单包最多 2 MiB、1024 个文件，超出自动分批；优先于单个大文件发送，push/pull 两个方向都支持
- 小文件批次优先使用打包传输，默认 32 路并发；批次不再二次 gzip，减少两端 CPU 与解压等待
- 实验一致性快照：管理员权限下用 Windows VSS 读取时间点副本，实验运行中也可同步
- 快照/普通传输中断后可选择继续，完成清单和暂存区跨程序重启保留
- 多网卡并行传输与断点续传；按链路速率先验、实测吞吐和 RTT 选择路径，无线偏好跟随多网卡一侧（pull 看本地，push 看接收端），只在未测量时获得一次探索权重，测得吞吐后按实测竞争；单网卡无线作为共享瓶颈处理；传输并行数最高 32
- 自动同步：可定时（15 分钟/每小时/每天）或监听项目目录变化；首次批准后可无人值守
- 双向同步默认“保留双方”：覆盖本机前保存冲突副本，历史页可恢复
- 长路径（超过 260 字符）和覆盖文件的 Windows DACL 权限尽量保留
- 项目排除规则提供常用预设和标签编辑，高级逐行规则折叠隐藏
- 接收端优先复用已校验的暂存文件，去除重复的目标全量预检；新子树可整体原子提升，减少大量小文件的应用开销
- 符号链接、Windows 保留名、尾随点/空格、非法字符和大小写冲突会跳过并在完成信息中标注，不再让整个项目同步失败
- 大文件推送支持 FastCDC 内容定义分块增量，只传变化块；目标不匹配或对端不支持时自动回退整文件
- 单个大文本文件自动 gzip；小文件批次默认不压缩，避免 LAN 上压缩/解压反而变慢
- 可选超大文件压力测试（默认跳过）：`cd rewrite; $env:LPS_STRESS='1'; $env:LPS_STRESS_MB='1024'; go test ./internal/engine -run TestHugeFileTransferStress -v -timeout 30m`
- 远程终端：对端授权后，可以其 Windows 用户身份执行命令
- 校园网自动认证：配置后每天 06:05 检查并登录校园门户
- 浏览器版：从设置中打开，与桌面版共用同一套发送与同步能力
- 局域网自动更新：优先从附近设备获取签名版本，Gitee 作为兜底；也可显式回退到 Gitee 权威版本
- 更新替换带重试、超时和回滚，减少部分主机卡住/替换过慢
- 目标文件被其他程序占用时不再中止整次同步：已就绪文件继续应用，失败文件保留暂存副本，可在历史页关闭占用程序后重试
- 持久化扫描缓存、传输记录、设备收藏，以及一键恢复初始状态
- 历史页可清空已结束的传输记录，不影响备份、日志和活动任务

技术细节：[架构](docs/ARCHITECTURE.md) · [协议](docs/PROTOCOL.md) · [传输性能与增量策略](docs/TRANSFER.md) · [自动同步与冲突](docs/AUTOMATION.md) · [软件更新](docs/UPDATER.md)

## 使用

1. 先按下方说明构建 `LanProjectSync.exe`，再在两台 Windows 设备上运行，并允许软件通过 Windows 防火墙的专用网络
2. 在两台设备上分别添加要同步的项目文件夹；两端的文件夹路径可以不同
3. 在同步页选择本机项目，再选择附近设备；设备未出现时可手动连接
4. 选择“发送到另一台”或“从另一台取回”，并按需选择整个项目或指定文件、文件夹
5. 点击“检查并同步”，核对变更清单；另一台设备批准后开始传输
6. 在“终端”页申请远程终端访问；在“网络”页配置校园网自动认证

镜像模式会删除目标端中所选范围内多出的内容。删除项会列入清单，并且仍需接收端批准

设置、设备和同步历史保存在 `%LOCALAPPDATA%\LanProjectSync-Go`，首次启动会导入 Python 版设置，并保留旧版备份供恢复。清理备份或重置软件数据不会删除已经同步的项目文件

备份默认关闭。需要在覆盖前保留旧版本时，在设置中开启“保留历史备份”；开启后每次事务的旧文件会保留，可在历史页恢复或清理

## 从源码构建

需要 Windows 10/11、WebView2、Go 1.27.3 或更高版本、Node.js 22 或更高版本，以及 PowerShell

构建并验证单文件 EXE：

```powershell
.\build.ps1
```

脚本会构建 Vue 界面和 Go 内核，运行功能检查及 EXE 自检，然后更新上级目录中的 `LanProjectSync.exe`

正式发布构建需要带更新验签公钥：

```powershell
.\build.ps1 -Version 0.9.0 -ReleaseSequence 13 -UpdatePublicKeyPath C:\keys\update-signing.public.pem -Destination ..\release-0.9.0
```

完整流程见 [发布流程](docs/RELEASE.md)。

开发运行：

```powershell
.\rewrite\toolchain.ps1
cd rewrite
wails dev
```

测试与统一检查：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

如果使用 PowerShell 7，可以将 `powershell` 换成 `pwsh`。若提示脚本未签名，先执行 `Set-ExecutionPolicy -Scope Process Bypass`。

从设置中打开网页版即可使用同一套发送与同步功能。两台设备需要使用相同配对码；覆盖、移除和终端访问仍需对端批准或授权

EXE、生成文件和开发依赖均不会提交到 Git 仓库。Python 代码仅保留旧协议互通测试所需的内核，不参与新版运行

## 文档

- [文件面板需求与设计](docs/FILES-PANEL-PRD.md)
- [安装与卸载](docs/INSTALL.md)
- [支持手册与故障树](docs/SUPPORT.md)
- [杀毒软件误报与开发约定](docs/ANTIVIRUS.md)
- [项目状态与收尾说明](docs/STATUS.md)
- [项目接管与维护计划](docs/PROJECT-PLAN.md)
- [管理员权限与 VSS 提权设计](docs/ELEVATION.md)
- [架构说明](docs/ARCHITECTURE.md)
- [协议说明](docs/PROTOCOL.md)
- [开发与测试](docs/DEVELOPMENT.md)
- [发布流程](docs/RELEASE.md)
- [贡献指南](CONTRIBUTING.md)
- [安全说明](SECURITY.md)

## 许可证

MIT，见 [LICENSE](LICENSE)。
