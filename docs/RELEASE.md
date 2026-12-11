# 发布流程

正式发布目录位于源码仓库外的 `releases/<version>/`。按项目发布交付物规范，每个正式版本仅保留与上传以下 5 个跨平台核心产物（不保留松散 `.app`、松散 `.exe`、前端资源散件或便携 ZIP）：

- **Windows (`windows/amd64`)（2 个文件）**：`GeneralStore-Setup.exe`、`update-manifest.json`
- **macOS (`darwin/arm64`)（3 个文件）**：`GeneralStore-<version>-darwin-arm64.dmg`、`GeneralStore-darwin-arm64.zip`、`update-manifest-darwin-arm64.json`

## 版本与序号

版本号只有一个来源：[rewrite/VERSION](../rewrite/VERSION)。

```ini
version = 0.14.5
sequence = 61
```

| 位置 | 作用 |
|---|---|
| `rewrite/VERSION` | 版本与序号的唯一来源；发布只改这里 |
| `rewrite/app_version.go` | `//go:embed VERSION`，启动时解析并注入；解析失败直接拒绝启动 |
| `build.ps1` | `-Version` / `-ReleaseSequence` 不传时从 VERSION 读默认值 |
| `scripts/release.ps1` | 同上，并用 `Assert-VersionAtLeast` 拦住回退版本 |
| `scripts/version.ps1` | 两个脚本共用的读取函数（`Read-VersionFile`） |

`main.go` 里的 `appVersion` / `releaseSequence` 故意保留空字符串：只有被 `-ldflags` 注入或从 VERSION 读到值才算有效，二者都没有时 `requireVersion()` 会让进程在绑定窗口之前就退出——这样“忘了改版本”的构建不可能被误发出去。

规则：

- 版本号使用 `MAJOR.MINOR.PATCH`，可带 `-`/`+` 后缀。
- 发布序号必须**严格递增**；客户端按序号判断更新，序号相同或更小的清单不会被视为新版本。
- 已发布的版本和序号不可复用；即使重新构建同一版本，也应递增序号。
- 清单默认有效期为签发后 1 年（由 `cmd/release` 设置）。

## 1. 准备

```powershell
# 仓库根目录
.\rewrite\toolchain.ps1
```

确认：

- 工作区干净，目标改动已提交或至少已完成评审。
- `scripts/verify.ps1` 通过。
- 更新签名私钥可用，且**不在仓库目录内**。
- 更新公钥与私钥匹配。

## 2. 构建

### 启用自动更新的正式构建

```powershell
. .\scripts\version.ps1
$release = Read-VersionFile -RepoRoot (Get-Location).Path
.\build.ps1 `
  -UpdatePublicKeyPath C:\keys\update-signing.public.pem `
  -Destination "..\releases\$($release.Version)"
```

发布目录通常放在仓库的上一级目录，与源码仓库分开；下面的签名/校验命令都按这个布局给出路径。

`build.ps1` 会：

1. 构建 React 前端和 Go 内核；
2. 把版本、序号和 base64 公钥写入 `-ldflags`；
3. 运行 `go test ./...`、`go vet ./...` 和 EXE 自检（可用 `-SkipChecks` 跳过）；
4. 把 `GeneralStore.exe`、`GeneralStore-TermHost.exe` 和 `frontend/dist` 复制到 `-Destination`（默认上一级目录）。

### 不带更新能力的本地构建

```powershell
.\build.ps1 -Destination .\release-local
```

未传 `-UpdatePublicKeyPath` 时，EXE 内没有验签公钥，自动更新会显示为不可用；不要用这种构建作为正式发布物。

### Windows：一键构建、打包、签名与验签

```powershell
. .\scripts\version.ps1
$release = Read-VersionFile -RepoRoot (Get-Location).Path
.\scripts\release.ps1 `
  -Destination "..\releases\$($release.Version)" `
  -PublicKeyPath C:\keys\update-signing.public.pem `
  -PrivateKeyPath C:\keys\update-signing.private.pem `
  -CodeSignThumbprint "正式签名证书指纹" `
  -Notes "本次更新说明"
```

`-CodeSignThumbprint` 选择已确认的 Windows 代码签名证书。脚本先签署并核对主程序和终端助手，再打包、签署与核对 `GeneralStore-Setup.exe`。安装器签名完成后生成并验签 Ed25519 更新清单，验收通过后将两个文件复制到发布目录。已有安装器可用 `-SkipBuild` 重签更新清单，此时脚本核对已有安装器的 Authenticode 身份。

Windows 首发还需从安装后的 `GeneralStore.exe` 验证桌面和 `--mcp` 两个入口。复制「设置 → AI 接入」中的客户端配置，使用带空格的安装路径及自定义数据目录完成启动与更新重连验收。macOS 从 Finder 首次打开及更新后再次打开应用，同时核对应用签名与更新清单。 [Harness 验收计划](HARNESS-IMPLEMENTATION-PLAN.md)

### macOS (`darwin/arm64`)：构建、打包、签名与验签

```bash
./build-macos.sh \
  --update-public-key /path/to/update-signing.public.pem \
  --private-key /path/to/update-signing.private.pem \
  --notes "本次更新说明"
```

脚本从 `rewrite/VERSION` 读取版本与序号，使用 `sips` 从 `app.ico` 自动生成临时 `build/appicon.png`，构建包含 `GeneralStore-TermHost` 与 NetBird 的应用并运行 `--self-test` 和单元测试，直接输出以下产物至 `../releases/<version>/`（可通过 `--destination` 覆盖）：

- `GeneralStore-<version>-darwin-arm64.dmg`（用户手动安装镜像）
- `GeneralStore-darwin-arm64.zip`（应用内自动更新包）
- `update-manifest-darwin-arm64.json`（传入 `--private-key` 时自动签发并使用 `cmd/release-verifier` 验签）

打包完成后会自动清理松散 `GeneralStore.app` 及 `rewrite/build/`、`rewrite/frontend/dist/` 等中间产物（仅在本地调试需保留 `.app` 时显式传入 `--keep-app`）。对外分发时可再传入 `--sign-identity "Developer ID Application: <名称>" --notarize --notary-profile "<profile>"`。

## 3. 生成签名清单

在 `rewrite` 目录执行：

```powershell
cd rewrite

# Windows (windows/amd64)
go run ./cmd/release `
  -platform windows -arch amd64 `
  -asset ..\..\releases\0.14.6\GeneralStore-Setup.exe `
  -version 0.14.6 -sequence 62 `
  -notes "本次更新说明" `
  -private C:\keys\update-signing.private.pem `
  -out ..\..\releases\0.14.6\update-manifest.json

# macOS (darwin/arm64，在 Windows 或 macOS 上均可跨平台签发)
go run ./cmd/release `
  -platform darwin -arch arm64 `
  -asset ..\..\releases\0.14.6\GeneralStore-darwin-arm64.zip `
  -version 0.14.6 -sequence 62 `
  -notes "本次更新说明" `
  -private C:\keys\update-signing.private.pem `
  -out ..\..\releases\0.14.6\update-manifest-darwin-arm64.json
```

输出包含：

```json
{
  "payload": {
    "product": "lan-project-sync",
    "channel": "stable",
    "version": "0.14.5",
    "sequence": 61,
    "platform": "windows",
    "arch": "amd64",
    "asset": "GeneralStore-Setup.exe",
    "size": 16351744,
    "sha256": "...",
    "chunk_size": 1048576,
    "chunks": ["..."],
    "issued_at": 0,
    "expires_at": 0,
    "notes": "..."
  },
  "signature": "base64(ed25519(payload))"
}
```

`cmd/release` 会拒绝指向仓库内部的私钥路径。私钥不要复制进工作区，也不要上传到任何服务器。

## 4. 离线校验

使用仓库内的校验工具：

```powershell
cd rewrite

# 校验 Windows 安装器与清单（可选通过 -app-exe 同时校验内嵌公钥）
go run ./cmd/release-verifier `
  -exe ..\..\releases\0.14.6\GeneralStore-Setup.exe `
  -manifest ..\..\releases\0.14.6\update-manifest.json `
  -public-key C:\keys\update-signing.public.pem `
  -version 0.14.6 -sequence 62

# 在 macOS 上校验 Darwin 更新包与清单
go run ./cmd/release-verifier \
  -exe ../../releases/0.14.6/GeneralStore-darwin-arm64.zip \
  -manifest ../../releases/0.14.6/update-manifest-darwin-arm64.json \
  -public-key /path/to/update-signing.public.pem \
  -version 0.14.6 -sequence 62
```

成功输出：

```text
Verified version=0.14.5 sequence=61 size=... chunks=... sha256=...
```

校验内容：

1. 清单 Ed25519 签名与有效期；
2. 安装器的 SHA-256、分块哈希、大小与清单一致；
3. 应用 EXE 的 `-ldflags` 中包含清单版本、序号和同一把公钥；
4. 可选地匹配 `-version` / `-sequence` 期望值。

任一项不一致都会以非零退出码结束。

## 5. 冒烟测试

在至少一台干净的 Windows 设备上：

1. 运行发布 EXE，确认版本与序号（设置页或 `go version -m`）。
2. 执行一次“检查并同步”，包括覆盖、删除、取消、恢复中的至少两条路径。
3. 如需完整内核自检：

```powershell
.\GeneralStore.exe --self-test .\self-test.json
Get-Content .\self-test.json
```

自检会使用独立临时目录，不修改真实项目数据。

## 6. 归档布局与分发

`scripts/release.ps1` 与 `build-macos.sh` 共同将正式发布目录 `releases/<version>/` 维持为最精简的 5 文件结构（不再留存松散 `GeneralStore.app`、松散 EXE、前端散件、`win64.zip`、`SHA256SUMS.txt` 等冗余文件）：

```text
releases/<version>/
├── GeneralStore-Setup.exe
├── update-manifest.json
├── GeneralStore-<version>-darwin-arm64.dmg
├── GeneralStore-darwin-arm64.zip
└── update-manifest-darwin-arm64.json
```

`scripts/release.ps1` 最后一步会把 `CHANGELOG.md` 的"未发布"小节归档成本次的版本号，并重新留一个空的未发布节；如果 CHANGELOG 里已有同名小节，只警告不改动。重建历史版本时用 `-SkipChangelog` 跳过这一步。

可分发的渠道：

- **Gitee Release（双端统一更新源）**：在同一个 `v<version>` Release 下上传上述 **5 个文件**。Windows 端读取 `update-manifest.json` 与 `GeneralStore-Setup.exe`；macOS 端读取 `update-manifest-darwin-arm64.json` 与 `GeneralStore-darwin-arm64.zip`（新用户手动下载 `.dmg`）。
- **局域网更新**：同平台设备从附近已更新设备的本地缓存获取清单和分块（Windows↔Windows / macOS↔macOS）。
- **手动安装**：Windows 分发 `GeneralStore-Setup.exe`，macOS 分发 `GeneralStore-<version>-darwin-arm64.dmg`。

## 7. 发布检查清单

- [ ] `scripts/verify.ps1` / `build-macos.sh` 内建测试与自检全部通过
- [ ] `rewrite/VERSION` 的 version 与 sequence 已按发布规则递增
- [ ] 双端均使用同一套正式更新公钥构建
- [ ] `cmd/release` 与 `cmd/release-verifier` 生成并校验通过双端清单
- [ ] 在干净设备完成冒烟测试
- [ ] `releases/<version>/` 仅包含规范的 5 个双端交付文件（无松散 `.app` / `.exe` / 中间产物残留）
- [ ] 私钥未进入仓库或发布物
- [ ] 阶段性测试/构建中间产物已用 `clean.ps1 -Apply` 或 `build-macos.sh` 默认清理回收
- [ ] `CHANGELOG.md` 的未发布小节已归档（`release.ps1` 自动完成）
- [ ] 提交版本变更并记录发布

## 8. 更新与回滚注意事项

- 客户端只接受**更高序号**的清单；发布后不要回退序号。
- 清单过期后客户端会拒绝更新；需要重新签发。
- 安装由独立助手进程完成，替换前会校验清单与 EXE；失败时保留旧文件。
- 更新不改变项目数据目录中的设置、历史和备份。
- 如果只更新 EXE 而不更新清单，客户端不会视为新版本。

## 9. 密钥管理

首次生成密钥：

```powershell
cd rewrite
go run ./cmd/release `
  -generate-key `
  -private C:\keys\update-signing.private.pem `
  -public C:\keys\update-signing.public.pem
```

- 私钥必须离线备份，权限限制为当前用户。
- 公钥通过 `-UpdatePublicKeyPath` 嵌入 EXE。
- 轮换公钥意味着旧客户端无法验证新清单；需要保留旧公钥或走一次带旧签名的过渡发布。
- 不要把私钥、口令或证书提交到 Git；`.gitignore` 已排除常见私钥文件名，但不能替代人工检查。

## Authenticode 代码签名

如果已有代码签名证书，可在构建/发布时传入证书指纹：

```powershell
.\build.ps1 -Version 0.14.5 -ReleaseSequence 61 `
  -UpdatePublicKeyPath C:\keys\update-signing.public.pem `
  -Destination ..\releases\0.14.5 `
  -CodeSignThumbprint <CERT_SHA1_THUMBPRINT>
```

构建脚本会：

1. 用 signtool 对 EXE 做 SHA-256 Authenticode 签名；
2. 使用 RFC3161 时间戳；
3. 运行 signtool verify /pa；
4. 通过后才复制到发布目录。

Authenticode 用于 Windows 程序签名。更新校验使用发布脚本对安装器生成的 Ed25519 清单签名。
