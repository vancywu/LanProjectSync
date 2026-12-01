# GeneralStore 中的 Papilot

GeneralStore 提供本机 LaTeX 写作入口，并管理 Papilot 的安装、启动、停止、更新、重装和卸载。Papilot 界面显示在 GeneralStore 的“论文写作”页面中。

Papilot 作为 GeneralStore 管理的 Windows 本机进程运行。它默认监听 `127.0.0.1:17274`，该端口被占用时会使用另一个回环端口。Wails 通过自身的资源入口加载写作面板，并转发 Papilot 的接口请求。

## 从 Ayakaleaf 升级

如果旧版已配置 Ayakaleaf，在安装新版前用原 GeneralStore 和原数据目录打开“论文写作”。

1. 将需要继续编辑的论文导出为 LaTeX 工程目录或 ZIP，打开一份导出结果确认源文件齐全。
2. 在旧版面板选择“完全卸载”。它会先归档项目数据，再注销 GeneralStore 专属的 WSL 环境并清理管理目录。归档位于旧数据根下的 `Ayakaleaf-Projects-Preserved`。
3. 安装新版，在 Papilot 中打开导出的工程目录，或导入 ZIP。账号、历史和旧服务的数据随归档留存。

安装包与安装脚本会在覆盖程序前检查旧环境。直接运行解压版时，GeneralStore 也会在迁移数据目录前提示先完成退役。

## 文件与数据

所有 Papilot 文件放在 GeneralStore 用户数据目录的 `integrations/papilot` 下：

| 路径 | 内容 |
| --- | --- |
| `versions/<版本>` | Papilot npm 包 |
| `node/22.22.0` | 受管 Node.js 和 npm |
| `data` | Papilot 设置、任务、文献库及导入内容 |
| `cache` | 下载缓存 |
| `logs/papilot.log` | Papilot 服务输出 |
| `state.json` | 当前和上一个 Papilot 版本 |

在 Papilot 中打开本机目录会就地编辑工程。由 ZIP、同步链接或上传创建的工程保存在此集成的 `data/papers`。GeneralStore 的“恢复初始状态”会保留 Papilot 和已归档的旧项目。Papilot 面板的卸载选项可以同时清除其中的导入工程与设置。

## 生命周期

| 操作 | 行为 |
| --- | --- |
| 安装 | 安装 Node.js 22.22.0 和 Papilot 0.15.0，启动服务并确认页面可嵌入。 |
| 启动 | 启动已安装版本；健康检查和页面嵌入检查通过后打开 Papilot。 |
| 停止 | 等待 Papilot 报告任务空闲后，发送正常退出消息并关闭服务进程。 |
| 检查更新 | 查询 npm 当前稳定版，并显示可用版本。 |
| 更新 | 将新版本安装到独立目录，等待任务、待处理回复和编译结束，备份 Papilot SQLite 后切换版本。启用失败时回滚。数据库恢复失败时，原备份路径会显示在错误中。 |
| 重装 | 重新安装已记录的版本并启动，保留 Papilot 数据。 |
| 卸载 | 移除 Papilot、Node.js、缓存、日志和版本状态；可选同时删除 Papilot 数据。 |

更新由用户在 GeneralStore 页面触发，使用 npm 稳定版。通过启动与嵌入检查的版本会记录在 `state.json`，GeneralStore 统一管理 Papilot 更新。

关闭 GeneralStore 时，如果 Papilot 正在处理写作任务或管理操作，GeneralStore 会提示退出影响。安装 GeneralStore 更新和恢复初始状态前，先处理完 Papilot 的活动任务。

## Windows 工具链

当前集成支持 Windows x64。论文编译使用系统中的 Windows Git 和 TeX 发行版；AI 编辑使用用户在 Papilot 中配置的 Agent 或服务商账号。GeneralStore 展示配置提示，不安装这些外部工具，也不读取或保存服务商凭据。

论文保存在本机不代表 AI 编辑内容只在本机处理。稿件如何发送取决于 Papilot 中配置的 Agent 或服务商。

## 上游资料

- [Papilot Windows 安装和工具链说明](https://github.com/PapilotAI/papilot/blob/v0.15.0/docs/windows.md)
- [Papilot 用户指南：服务端安装、数据目录和更新管理](https://github.com/PapilotAI/papilot/blob/v0.15.0/docs/guide/reference.md)
- [Papilot v0.15.0 发布说明](https://github.com/PapilotAI/papilot/releases/tag/v0.15.0)
- [Papilot 本地请求 Host/Origin 校验](https://github.com/PapilotAI/papilot/blob/v0.15.0/src/server/security.ts)
- [Papilot 服务端监听与正常退出](https://github.com/PapilotAI/papilot/blob/v0.15.0/src/server/start.ts)
- [Papilot 许可证（MIT）](https://github.com/PapilotAI/papilot/blob/v0.15.0/LICENSE)
