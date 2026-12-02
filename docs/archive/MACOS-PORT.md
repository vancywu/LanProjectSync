# GeneralStore macOS 适配分析与实现方案

> 归档说明：macOS（`darwin/arm64`）全量功能适配与平台优化已于 v0.14.6（提交 `f211ab8`）完成，本文档作为历史移植方案归档。

以 GeneralStore **0.14.5**（提交 `19468a0`）为基线。macOS 适配是中高难度。保留现有 Go 同步引擎、Wails v2 和 React 界面，在同一仓库为系统调用补 Darwin 实现。首发面向 Apple Silicon，优先让 Mac 与现有 Windows 客户端稳定同步项目。

按一名熟悉 Go、React 和桌面应用构建的开发者全职投入估算，**内测版 3–5 周，日常使用版 6–10 周，接近现有 Windows 功能约 3–5 个月**。前两档的主要工作是保证文件写入和恢复在 APFS 上符合用户预期，再完成局域网发现、自动同步和分发。

## 当前代码的可移植性

Windows 上的 Darwin/arm64 交叉编译确认，`internal/app` 和 `internal/engine` 的共享源码直接引用 `golang.org/x/sys/windows`。Wails v2.15 已提供 Darwin 构建目标，可继续使用现有 Wails 绑定和 React 页面。传输规划、接收审批、分批传输、FastCDC 增量、断点续传、历史和事务恢复都已有 Go 实现，移植工作集中在它们依赖的本机操作。 [架构说明](../ARCHITECTURE.md) · [传输说明](../TRANSFER.md) · [Wails v2.15 构建目标](https://v2.wails.io/docs/v2.15.0/reference/cli/#platforms)

| 模块 | 当前实现与移植代价 |
| --- | --- |
| 桌面启动和用户数据 | `runtimeAssets` 从可执行文件附近或工作目录找 `frontend/dist`，默认数据也在可执行文件旁。Darwin 需要资源包路径、用户数据目录和启动错误反馈。 [桌面入口](../../rewrite/main.go) · [数据目录](../../rewrite/internal/app/data_migration.go) |
| 同步引擎 | 清单、审批和传输可以复用。底层的文件身份、变更时间、替换、链接判断、空间查询和权限处理与 Windows 绑定。要同时验证逐文件应用、整目录交换和恢复。 [平台实现](../../rewrite/internal/engine/platform_windows.go) · [逐文件提交](../../rewrite/internal/engine/filestore.go) · [整目录交换](../../rewrite/internal/engine/bulk_swap.go) |
| 局域网连接 | 手动连接和配对可沿用。自动发现直接在共享 Go 文件中设置 Windows UDP socket 选项。多链路的网卡无线类型和速率先验也来自 Windows API。 [发现实现](../../rewrite/internal/engine/discovery.go) · [链路调度](../SCHEDULING.md) |
| 文件工作区 | 后端枚举盘符、识别 reparse point、处理 Windows 跨卷错误并调用回收站。前端把本机路径折成反斜杠与小写。Mac 需要按本机路径和卷规则浏览、移动、改名和删除。 [文件操作](../../rewrite/internal/app/app_files.go) · [目录批量操作](../../rewrite/internal/app/app_files_batch.go) · [文件页面](../../rewrite/frontend/src/pages/FilesPage.tsx) |
| 自动同步 | 定时检查、任务调度、防抖和冲突处理已有共用逻辑。递归目录监听当前由 Windows 实现。 [自动同步](../AUTOMATION.md) · [监听入口](../../rewrite/internal/engine/watch_windows.go) |
| 可选功能和发布 | 远程终端依赖 ConPTY、DPAPI 和 Windows 托管进程，更新安装器以 EXE 为目标，Papilot 安装器固定使用 Windows x64 Node.js。仓库已有 `nonetbird` 精简构建，可用于先交付局域网版。 [终端平台入口](../../rewrite/internal/terminal/platform_other.go) · [更新安装器](../../rewrite/internal/updater/install_other.go) · [Papilot 安装](../../rewrite/internal/papilot/install.go) · [构建脚本](../../build.ps1) |

## 交付范围和工期

| 阶段 | 可交付结果 | 新增工作量 | 累计 |
| --- | --- | ---: | ---: |
| 首周验证 | Finder 能启动开发包，手填 IP 后可与 Windows 0.14.5 配对，在测试项目里完成两个方向的基础传输 | 3–5 人日 | 3–5 人日 |
| 内测版 | 手动发送和取回、项目与独立文件传输、审批与计划预览，覆盖或镜像删除后能按现有规则恢复。可把开发包交给团队测试 | 12–20 人日 | 15–25 人日，约 3–5 周 |
| 日常使用版 | 自动发现、定时和目录监听、文件工作区、断点续传与恢复验收。交付签名并公证的安装包 | 15–25 人日 | 30–50 人日，约 6–10 周 |
| 接近现有 Windows 功能 | 按需求补远程终端、NetBird、自动更新和内嵌 Papilot | 30–50 人日 | 60–100 人日，约 3–5 个月 |

内测阶段约 6–10 人日用于文件系统和恢复，3–5 人日用于同步主流程和界面，3–5 人日用于双机验证。日常版新增工作约 5–8 人日用于发现和自动同步，4–7 人日用于文件工作区，6–10 人日用于回归、打包和发布验收。估算以一台 Apple Silicon Mac 和一台 Windows 10/11 电脑可用为前提。内测包与正式分发均以同一个应用标识构建。

首周按启动、连接、写入的顺序定位问题。先在 Mac 上构建只含局域网同步功能的应用包，用 Finder 打开，核对资源和用户数据目录。接着用手填 IP 完成配对，分别向 Windows 发一个文件和从 Windows 取回一个文件。两条路径都确认审批结果和落盘内容后，再把测试扩展到覆盖已有文件和恢复。开发包、双方版本和测试结果足够记录这个节点。

## 实现方案

### 1. 启动、资源和数据

- 在现有入口内选择平台窗口配置。Darwin 用原生窗口标题栏和窗口按钮，React 保留工具栏和业务页面，并按平台隐藏 Windows 窗口按钮。沿用 Wails 的文件和文件夹选择器。
- Mac 构建把 `frontend/dist` 放入 `GeneralStore.app/Contents/Resources/frontend/dist`。以 `Contents/Resources` 作为生产资源根，保持 `NewApp` 现有的 `frontend/dist` 相对查找。版本和发布序号沿用 `rewrite/VERSION` 及现有链接参数。验收时从 Finder 打开移出源码目录的应用。
- Darwin 的 `DefaultDataDir` 使用 `os.UserConfigDir()` 下的 `GeneralStore`，即 `~/Library/Application Support/GeneralStore`。配置、设备证书、缓存、备份和日志由当前用户持有，`--data` 继续用作显式覆盖和隔离测试。把旧版目录候选规则限制在 Windows。
- 补 Darwin 启动错误反馈。已有其他平台的文件图标后备实现可以直接复用。同步首发按现有精简构建选择功能入口，功能暂未适配时应与应用当前能力一致。

仅替换 `DefaultDataDir` 会留下一个数据风险。`NewApp` 在缺少 `LOCALAPPDATA` 时回退到用户主目录，仍会把 `~/GeneralStore`、`~/LanProjectSync-Go` 和 `~/LanProjectSync` 列为旧数据候选。已有代码会据目录是否存在尝试移动或合并，成功后还会清理候选源目录。Darwin 首次启动从新目录初始化。 [启动和迁移调用](../../rewrite/internal/app/app.go) · [迁移条件](../../rewrite/internal/app/data_migration.go) · [Go 用户配置目录](https://pkg.go.dev/os#UserConfigDir) · [Apple 应用包结构](https://developer.apple.com/documentation/bundleresources/placing-content-in-a-bundle)

### 2. 保证文件系统行为

| 现有接口或路径 | Darwin 实现与取舍 |
| --- | --- |
| 文件身份和读时校验 | 复用 `FileInfo` 与已打开文件的 `Stat`。对象身份用设备号和 inode，读时校验和扫描缓存沿用包含变更时间的版本语义。事务日志使用对象身份，允许同一个文件在改名后仍被识别。普通符号链接沿用现有跳过规则。 |
| 文件替换和整目录交换 | 保持暂存区与最终目标在同一卷，沿用 `os.Root`、现有的 Darwin 可用 `renameRoot`、事务日志和回滚流程。共享调用点补 Darwin 的替换和空间查询，空间以目标卷的可用块计算。先通过逐文件行为，再验证现有整目录交换优化。 |
| 目标文件权限 | 当前协议清单记录类型、大小、内容摘要和修改时间，接收端通常以 `0600` 写暂存文件。Darwin 覆盖同一个既有普通文件时保留目标已有执行位，逐文件和整目录提交共用这个规则。历史备份在应用的私有备份目录保留执行位，恢复时从旧副本取回。对全新文件沿用当前内容同步语义。 |
| 本机路径与传输路径 | 本机路径按实际卷判断同一文件、父子目录和根路径。传输路径继续用 `/` 表示相对路径，沿用 Windows 保留名、大小写冲突和链接跳过规则。重点核对项目与数据目录重叠、扫描缓存和恢复记录里对绝对路径直接转小写的调用。 |

现有 `LocalRename` 用 `EqualFold` 判断目标已存在时能否改名。在大小写敏感 APFS 上，`Report.tex` 和 `report.tex` 可以是两个不同文件。直接移植会允许后一项被覆盖。改名时仅在两个名字解析到同一个文件时允许改大小写，可用 `os.SameFile` 判定。若目标是另一个文件，报冲突并保留原文件。 [文件改名](../../rewrite/internal/app/app_files.go) · [APFS 卷格式](https://support.apple.com/guide/disk-utility/file-system-formats-dsku19ed921c/mac)

按现有文件级失败语义报告拒绝访问、目标变化和未执行项。Mac 文件正在被某程序打开时，不能靠 Windows 的占用报错验证保护是否有效。用“接收端在计划生成后编辑目标”来验收应用前复核，用历史恢复检查旧内容和执行位。 [文件清单](../../rewrite/internal/engine/model.go) · [接收暂存](../../rewrite/internal/engine/network_transfer.go) · [根内改名](../../rewrite/internal/engine/root_rename_other.go) · [历史恢复](../../rewrite/internal/engine/restore.go)

### 3. 跑通连接和同步

1. 内测先沿用手填地址、配对和现有推送、拉取接口。用同一对机器分别验证 Mac 发起推送、Mac 发起取回、Windows 发起推送、Windows 发起取回。每条路径都从前端正常入口走一遍计划、审批和结果。
2. 自动发现在现有 `discoveryLoop` 中抽出平台 socket 设置，Darwin 使用 BSD socket 的广播选项，保留 UDP 47832、广播报文和应答流程。第一轮使用可用网卡地址和实际吞吐先完成单链路。双网卡根据现有规则验证绑定、无线识别和速率提示后，再列入支持范围。
3. 在 `Info.plist` 写入 `NSLocalNetworkUsageDescription`。用 Finder 打开的应用分别验证允许局域网访问和拒绝后的反馈。Go 后端直接发局域网请求，在实行局域网隐私规则的系统上，手动 IP 连接也受权限约束。Windows 侧沿用现有配对和防火墙配置。 [配对流程](../../rewrite/internal/app/app_peers.go) · [线协议](../PROTOCOL.md) · [发现实现](../../rewrite/internal/engine/discovery.go) · [Apple 局域网权限说明](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy?changes=__3)

### 4. 补齐自动同步和文件工作区

- 在 Darwin 实现 `WatchDirectoryWait`，采用 FSEvents 监听项目根。回调只通知现有 `autoChanged`，继续由现有调度生成计划、处理防抖和冲突。合并或丢失事件时重新扫描项目，根目录被迁走时报告目录不可用，由已有的监听重挂逻辑在恢复后接管。日常版验收应用运行期间的目录事件、定时任务及休眠后恢复。 [自动任务入口](../../rewrite/internal/app/app_auto.go) · [Apple FSEvents 指南](https://developer.apple.com/library/archive/documentation/Darwin/Conceptual/FSEvents_ProgGuide/UsingtheFSEventsFramework/UsingtheFSEventsFramework.html)
- 桌面文件工作区从用户主目录、已配置项目和用户选择的卷进入。本机父路径以列表返回的 `Path` 和 `Parent` 为准，前端按 POSIX 分段显示 Mac 面包屑。Darwin 跨卷移动识别 `EXDEV`，沿用复制成功后移除源文件的流程。本机复制及跨卷移动保留源文件执行位。本机删除调用系统废纸篓，远端删除仍按共享项目的写入授权处理。 [文件列表与操作](../../rewrite/internal/app/app_files.go) · [前端路径处理](../../rewrite/frontend/src/lib/explorer.ts) · [Apple 废纸篓 API](https://developer.apple.com/documentation/foundation/filemanager/trashitem%28at%3Aresultingitemurl%3A%29)
- 用正常的文件夹选择流程打开「文稿」和外接卷上的测试项目，验证受保护目录的授权提示。路径不可访问时，在相应的浏览或同步结果中显示原因。 [应用选择器](../../rewrite/internal/app/app_sync.go) · [Apple 文件访问权限说明](https://support.apple.com/en-mide/guide/security-pdf/secddd1d86a6/1/web/1)

### 5. 构建与发布

在 Mac 上以当前 `go.mod`、前端锁文件和 Wails v2.15 准备构建环境，使用 Xcode 工具链。新增与 `build.ps1` 对应的 `build-macos.sh`，读取 `rewrite/VERSION`，放入应用图标和 `Info.plist`，用 Wails 打包，再复制前端资源。`build/` 是生成目录，应用包模板放在可跟踪的源码路径，由脚本复制到 Wails 打包位置。内测构建调用的核心命令为 `wails build -platform darwin/arm64 -tags nonetbird`。Windows 继续由现有 CI 验证，Mac 构建任务覆盖 Go、前端和真正的 `.app`，发布验收还需要安装包的使用环境。 [开发环境](../DEVELOPMENT.md) · [Windows CI](../../.github/workflows/windows-ci.yml) · [Wails 安装要求](https://v2.wails.io/docs/v2.15.0/gettingstarted/installation/)

正式版采用项目发布页直接提供 `.dmg`。应用包组装完成后以 Developer ID Application 签名并启用 Hardened Runtime，制作并签名镜像，再提交 Apple 公证并附上票据。以从发行包拖入「应用程序」后的 Finder 冷启动、网络授权、首次同步和手动覆盖安装作为验收。覆盖安装后，同一设备身份、项目和历史应从 Application Support 继续读取。 [Apple 分发打包](https://developer.apple.com/documentation/xcode/packaging-mac-software-for-distribution?changes=__3) · [Apple 公证流程](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)

### 6. 后续平台功能

| 功能 | 实现和验收 | 估计新增 |
| --- | --- | ---: |
| 远程终端 | 先支持 Mac 作为客户端连接 Windows，沿用现有终端协议和 xterm 界面，客户端凭据使用 Keychain。再实现 Mac 侧 PTY、会话进程组和退出清理，按运行应用的登录用户提供被控会话。托管会话需要独立的 Darwin 会话宿主，按现有的保活和重连语义验收。 [终端应用入口](../../rewrite/internal/app/terminal.go) · [终端平台代码](../../rewrite/internal/terminal/platform_other.go) · [会话宿主接口](../../rewrite/internal/terminal/host_client_other.go) | 10–17 人日 |
| 自动更新 | 沿用现有签名清单与下载逻辑，增加 Darwin 安装制品和应用包替换。按平台、架构发布制品，复用当前健康确认语义。用签名的相邻两个版本验证退出、替换、重启与回滚。 [现有更新机制](../UPDATER.md) · [清单模型](../../rewrite/internal/updater/manifest.go) | 7–11 人日 |
| Papilot | 上游已有 macOS 运行方式。将内嵌安装器改为 Darwin arm64 Node 发行包、对应的 Node/npm 路径及进程组管理。复用回环服务、WebView 转发、SQLite 备份和版本切换。验收 Finder 启动时 Git/TeX 的发现、一次真实编译以及一次安装或升级后的数据恢复。 [现有集成](../PAPILOT-INTEGRATION.md) · [Papilot 上游](https://github.com/PapilotAI/papilot) | 8–13 人日 |
| NetBird | 稳定局域网版之后启用现有嵌入式 SDK，在 Darwin 实机验证持久身份、设备加入、实际跨网访问和重连，并保留本地直连的行为。 [嵌入式连接](../../rewrite/internal/netbird/manager.go) | 5–9 人日 |

## 验收方法

使用 Windows 0.14.5 发布包、Mac 构建包和两个隔离的项目目录。测试项目包含普通正文、中文名和带空格文件、隐藏文件、一个小型 Git 仓库、可执行脚本和一个能触发增量的大文件。按现有设置显式开启历史备份、断点续传等需要验证的功能，避免把设置默认值误读成平台差异。利用现有应用自检、前端测试及引擎测试补充双机结果。 [测试入口](../DEVELOPMENT.md) · [传输测试范围](../TRANSFER.md)

| 场景 | 通过条件 |
| --- | --- |
| 安装与目录 | 从 Finder 打开脱离源码目录的包，冷启动可见工作台。重启后配对和项目仍可用。使用隔离 Mac 测试账号时，在主目录准备普通 `LanProjectSync` 文件夹，首启后内容及位置原样保留。 |
| 双向同步与审批 | 两个系统各发起一次推送和取回，计划中的新增、覆盖、删除与实际文件一致。拒绝批准时目标目录保持原样。独立发送文件和文件夹时能选择接收位置。 |
| APFS 路径与权限 | 在普通 APFS 及大小写敏感卷上测试。并存的 `Report.tex` 和 `report.tex` 本机改名时能识别目标冲突，跨 Windows 同步时按协议明确标注跳过。覆盖和恢复已有 Mac 脚本后执行位仍在。 |
| 失败与恢复 | 接收端在传输后编辑待覆盖文件，该项按目标变化报告，其余项照常完成。大文件传输中断并重启后，已完成内容和续传入口符合当前语义。启用备份时，恢复后的内容匹配旧版本。 |
| 局域网与自动同步 | 双方可自动发现。Mac 拒绝局域网访问时可见原因，授权后可重新连接。深层文件反复保存、休眠后改动以及恢复网络，均能进入已有计划流程。应用退出后对应监听与任务随应用关闭。 |
| 工作区与发版 | 从本机主目录浏览到项目，跨卷移动后内容和执行位一致，成功后源文件才被移除。本机删除后可从废纸篓恢复。签名分发包经 Finder 安装、运行和覆盖安装均通过。 |

Windows 回归优先跑现有的推送拉取与历史恢复、目录交换和续传测试，例如 `TestQuickProjectPushPullMirrorAndRestore`、`TestBulkSwapHonorsMirrorDeletes`、`TestResumeGrantSurvivesReceiverRestart`。Mac 补充原有套件覆盖不到的重名、执行位、资源打包和首次启动用例。Finder 权限、跨卷移动及 Windows 旧版互通用双机结果判定。 [快速检查测试](../../rewrite/internal/engine/quick_check_test.go) · [事务测试](../../rewrite/internal/engine/transfer_test.go) · [续传测试](../../rewrite/internal/engine/transfer_resume_test.go)

## 发布边界

- 首发承诺的是 Apple Silicon 上的项目和文件同步。最低 macOS 版本由 Go 和 Wails 的运行要求及目标系统 WebKit 的实测共同确定。需要 Intel 版时，再纳入 `darwin/universal` 以及 Intel 实机发布验收。
- 当前协议保留普通文件内容及既有元数据语义。Windows 到 Mac 首次落地的可执行脚本需要在 Mac 设置执行权限。链接、完整 POSIX 权限、ACL 和扩展属性超出现有跨设备保留范围。Mac 与 Mac 如果需要传递新的权限字段，按现有能力协商规则单独处理。 [协议能力协商规则](../PROTOCOL.md#能力协商)
- 日常版按应用运行期间自动同步、人工更新应用估算。内嵌终端、异地组网、自动更新和写作面板按后续工作量计入。
- 当前证据覆盖源码和 Windows 上的 Darwin 交叉编译诊断。功能可用性和工期以首周 Mac 实机结果校准。首周最具决定性的结果是 Finder 启动后的双向传输，以及 Mac 端覆盖和恢复的正确性。

