# 邻同步（LanProjectSync）

邻同步是一款面向 Windows 的局域网项目文件同步工具，适合在两台设备之间交替使用同一个项目时，同步 Git 未跟踪的测试结果、资源文件和其他项目内容。文件直接在设备之间传输，不经过云端

## 功能

- 自动发现附近设备，也可以手动连接
- 发送本机项目，或从另一台设备取回项目
- 同步整个项目，也可以选择单个或多个文件、文件夹
- 每次覆盖操作都需要接收端查看清单并批准
- 可选镜像模式，用接收端审批后删除目标端多出的内容
- 传输前备份目标端将被覆盖的文件，可在历史页恢复或清理备份
- 使用 TLS 加密连接，传输后校验文件内容
- 可在设置中调整小文件的并发传输数

## 使用

1. 先按下方说明构建 `LanProjectSync.exe`，再在两台 Windows 设备上运行，并允许软件通过 Windows 防火墙的专用网络
2. 在两台设备上分别添加要同步的项目文件夹；两端的文件夹路径可以不同
3. 在同步页选择本机项目，再选择附近设备；设备未出现时可刷新或手动连接
4. 选择“发送到另一台”或“从另一台取回”，并按需选择整个项目或指定文件、文件夹
5. 点击“检查并同步”，核对变更清单；另一台设备批准后开始传输

镜像模式会删除目标端中所选范围内多出的内容。删除项会列入清单，并且仍需接收端批准

软件设置、设备和同步历史保存在 `%LOCALAPPDATA%\LanProjectSync`。清理备份或重置软件数据不会删除已经同步的项目文件

## 从源码构建

需要 Windows、Python 3.10 或更高版本，以及 PowerShell

```powershell
python -m venv .venv
.\.venv\Scripts\Activate.ps1
python -m pip install -r requirements.txt
```

运行源码：

```powershell
python main.py
```

构建单文件 EXE 到当前目录：

```powershell
PowerShell -ExecutionPolicy Bypass -File .\build.ps1 -Destination .
```

执行测试：

```powershell
python -m unittest discover -s tests -v
python main.py --self-test .\selftest.json
```
