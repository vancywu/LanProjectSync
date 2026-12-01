# 安装与卸载

GeneralStore 提供 Windows 安装器 `GeneralStore-Setup.exe` 和便携 ZIP。便携版由主程序、终端宿主和同级 `frontend/dist` 组成。

## 安装

双击发布目录的 `GeneralStore-Setup.exe` 安装。也可以从解压后的 ZIP 运行安装脚本：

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

默认安装到当前用户目录，不需要管理员权限。同步使用读时校验，不复制源目录，也不请求 UAC。

## 卸载

使用安装器时，通过 Windows 设置卸载。使用脚本安装时，也可以手动执行：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File "$env:LOCALAPPDATA\Programs\GeneralStore\uninstall.ps1"
```

卸载会删除：

- 安装目录中的 EXE/清单/卸载脚本；
- 开始菜单和桌面快捷方式；
- 当前用户卸载注册表项。

运行数据保留在安装目录旁的 `data` 子目录：

```text
%LOCALAPPDATA%\Programs\GeneralStore\data
```

项目文件、备份、活动记录和凭据都需要用户自行决定是否清理。

## 便携模式

解压完整 ZIP 后运行 `GeneralStore.exe`。数据默认写到可执行文件同级的 `data`，也可以用 `--data` 指定独立目录。使用默认位置时，首次启动会迁移旧版 LocalAppData 数据。

## 升级

关闭正在运行的 GeneralStore，再运行新版安装器，或用新版完整 ZIP 更新便携目录。仍在用 Ayakaleaf 的机器应先完成 [旧版写作环境退役](PAPILOT-INTEGRATION.md#从-ayakaleaf-升级)。自动更新使用签名清单校验安装器。

## 系统要求

- Windows 10/11 x64；
- WebView2 Runtime；
- 默认端口 TCP 47831。
