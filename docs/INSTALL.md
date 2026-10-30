# 安装与卸载

GeneralStore 当前是单文件 Windows 程序，仍提供轻量安装/卸载脚本，用于开始菜单快捷方式和卸载入口。

## 安装

从发布目录或解压后的 zip 目录执行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 `
  -SourceDir . `
  -InstallDir "$env:LOCALAPPDATA\Programs\GeneralStore"
```

可选：

```powershell
-DesktopShortcut   # 同时创建桌面快捷方式
-NoShortcuts       # 不创建快捷方式（测试/便携）
-NoRegistry        # 不写卸载注册表（测试/便携）
```

默认安装到当前用户目录，不需要管理员权限。运行时仍会在需要 VSS 快照时请求 UAC。

## 卸载

开始菜单/Windows 设置中的卸载会调用安装目录中的 `uninstall.ps1`，也可以手动执行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File "$env:LOCALAPPDATA\Programs\GeneralStore\uninstall.ps1"
```

卸载会删除：

- 安装目录中的 EXE/清单/卸载脚本；
- 开始菜单和桌面快捷方式；
- 当前用户卸载注册表项。

**不会删除**：

```text
%LOCALAPPDATA%\GeneralStore
```

项目文件、备份、活动记录和凭据都需要用户自行决定是否清理。

## 便携模式

不运行安装脚本，直接运行 `GeneralStore.exe` 即可。数据目录默认为 `%LOCALAPPDATA%\GeneralStore`，也可用 `--data` 指定独立目录；显式指定 `--data` 时不会扫描默认数据位置。首次启动会将缺失数据从 `%LOCALAPPDATA%\LanProjectSync-Go` 或 `%LOCALAPPDATA%\LanProjectSync` 迁入，并在确认设置、设备证书和网络定时任务就绪后清理旧目录。

## 升级

1. 关闭正在运行的 GeneralStore；
2. 替换安装目录中的 `GeneralStore.exe` 和 `update-manifest.json`；
3. 重新启动。

自动更新会走签名清单校验；不要手工替换单独 EXE 后继续使用旧清单。

## 系统要求

- Windows 10/11 x64；
- WebView2 Runtime；
- 一致性快照需要管理员权限和本地 NTFS/ReFS 卷；
- 默认端口 TCP 47831。
