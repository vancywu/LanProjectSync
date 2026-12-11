# 安装、升级与卸载

## Windows 10/11 x64

从发布页下载并运行 **GeneralStore-Setup.exe**。安装器按当前用户安装，默认目录为 `%LOCALAPPDATA%\Programs\GeneralStore`。首次运行按系统提示允许本地网络访问，界面使用 WebView2 Runtime。

通过 Windows「设置 → 应用」卸载。卸载后，运行数据保存在安装目录下的 `data` 中。使用 `--data` 指定的位置由用户自行管理。

## Apple Silicon macOS

从发布页下载 **GeneralStore-版本号-darwin-arm64.dmg**，打开镜像并将 GeneralStore 拖入「应用程序」。从 Finder 启动，按系统提示允许访问本地网络。应用包声明的最低系统版本为 macOS 13。

从「应用程序」将 GeneralStore 移入废纸篓即可卸载。运行数据保存在 `~/Library/Application Support/GeneralStore`，也可以用 `--data` 指定独立位置。

## 升级

设置页可检查并安装适用于本机的平台更新。Windows 也可以关闭 GeneralStore，再运行新版安装器。macOS 可关闭 GeneralStore 后，从新版 DMG 替换「应用程序」中的应用包。

两端使用签名清单校验各自的更新包。正式发布物名称和离线验证命令见 [发布流程](RELEASE.md)。仍在使用 Ayakaleaf 的设备先完成 [旧版写作环境退役](PAPILOT-INTEGRATION.md#从-ayakaleaf-升级)。

项目文件保存在用户选定的目录。应用数据包含配对信息、缓存、备份和日志，清理这些数据前可从历史页处理需要保留的备份。
