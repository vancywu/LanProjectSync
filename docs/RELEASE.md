# 发布流程

本文描述从源码到 `release-<version>` 目录的完整流程。发布物由两个文件组成：`LanProjectSync.exe` 和 `update-manifest.json`。两者应一起分发；局域网更新源会读取 EXE 旁的签名清单，若只复制 EXE，该设备仍可通过一次 Gitee/局域网更新获得并持久化清单。

## 版本与序号

版本号只有一个来源：[rewrite/VERSION](../rewrite/VERSION)。

```ini
version = 0.10.6
sequence = 24
frontend_version = 0.10.6
frontend_sequence = 24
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
.\build.ps1 `
  -Version 0.2.7 `
  -ReleaseSequence 15 `
  -UpdatePublicKeyPath C:\keys\update-signing.public.pem `
  -Destination ..\release-0.2.7
```

发布目录通常放在仓库的上一级目录，与源码仓库分开；下面的签名/校验命令都按这个布局给出路径。

`build.ps1` 会：

1. 构建 Vue 前端和 Go 内核；
2. 把版本、序号和 base64 公钥写入 `-ldflags`；
3. 运行 `go test ./...`、`go vet ./...` 和 EXE 自检（可用 `-SkipChecks` 跳过）；
4. 把 `LanProjectSync.exe` 复制到 `-Destination`（默认上一级目录）。

### 不带更新能力的本地构建

```powershell
.\build.ps1 -Destination .\release-local
```

未传 `-UpdatePublicKeyPath` 时，EXE 内没有验签公钥，自动更新会显示为不可用；不要用这种构建作为正式发布物。

### 一键构建、签名、验签、打包

```powershell
.\scripts\release.ps1 `
  -Version 0.3.5 `
  -Sequence 6 `
  -Destination ..\release-0.3.5 `
  -PublicKeyPath C:\keys\update-signing.public.pem `
  -PrivateKeyPath C:\keys\update-signing.private.pem `
  -Notes "本次更新说明"
```

脚本会调用 `build.ps1`，生成并校验 `update-manifest.json`，打包 zip，最后输出 zip/exe/manifest 的 SHA-256。已构建过 EXE 时可用 `-SkipBuild`，但仍会重新签名和验签。

## 3. 生成签名清单

在 `rewrite` 目录执行：

```powershell
cd rewrite

go run ./cmd/release `
  -asset ..\..\release-0.2.7\LanProjectSync.exe `
  -version 0.2.7 `
  -sequence 15 `
  -notes "本次更新说明" `
  -private C:\keys\update-signing.private.pem `
  -out ..\..\release-0.2.7\update-manifest.json
```

输出包含：

```json
{
  "payload": {
    "product": "lan-project-sync",
    "channel": "stable",
    "version": "0.2.7",
    "sequence": 15,
    "platform": "windows",
    "arch": "amd64",
    "asset": "LanProjectSync.exe",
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

go run ./cmd/release-verifier `
  -exe ..\..\release-0.2.7\LanProjectSync.exe `
  -manifest ..\..\release-0.2.7\update-manifest.json `
  -public-key C:\keys\update-signing.public.pem `
  -version 0.2.7 `
  -sequence 15
```

成功输出：

```text
Verified version=0.2.7 sequence=15 size=16351744 chunks=16 sha256=...
```

校验内容：

1. 清单 Ed25519 签名与有效期；
2. EXE 的 SHA-256、分块哈希、大小与清单一致；
3. EXE 的 `-ldflags` 中包含清单版本、序号和同一把公钥；
4. 可选地匹配 `-version` / `-sequence` 期望值。

任一项不一致都会以非零退出码结束。

## 5. 冒烟测试

在至少一台干净的 Windows 设备上：

1. 运行发布 EXE，确认版本与序号（设置页或 `go version -m`）。
2. 执行一次“检查并同步”，包括覆盖、删除、取消、恢复中的至少两条路径。
3. 如需完整内核自检：

```powershell
.\LanProjectSync.exe --self-test .\self-test.json
Get-Content .\self-test.json
```

自检会使用独立临时目录，不修改真实项目数据。

## 6. 打包与分发

`scripts/release.ps1` 会把发布目录填成下面这样（`SHA256SUMS.txt` 覆盖全部产物，
LF 行尾，`sha256sum -c` 与 `certutil` 都能直接校验）：

```text
release-<version>/
├── LanProjectSync.exe
├── update-manifest.json
├── LanProjectSync-frontend.zip
├── frontend-manifest.json
├── RELEASE-NOTES.md
├── install.ps1
├── uninstall.ps1
├── SHA256SUMS.txt
└── LanProjectSync-<version>-win64.zip
```

脚本最后一步会把 `CHANGELOG.md` 的"未发布"小节归档成本次的版本号，并重新留一个空的
未发布节；如果 CHANGELOG 里已有同名小节，只警告不改动。重建历史版本时用
`-SkipChangelog` 跳过这一步。

可分发的渠道：

- 局域网更新：客户端从附近设备或配置的发布源获取清单和分块。
- 手动分发：同时提供 EXE 和签名清单；仅提供 EXE 会失去更新校验能力。
- 更新服务器：上传两个文件，保持文件名不变。

不要重命名 `LanProjectSync.exe`，清单中的 `asset` 字段固定为该名称。

## 7. 发布检查清单

- [ ] `scripts/verify.ps1` 通过
- [ ] `rewrite/VERSION` 的 version 与 sequence 已按发布规则递增
- [ ] `SHA256SUMS.txt` 覆盖发布目录里的全部产物
- [ ] `go test ./...` 通过（集成测试按需）
- [ ] 使用正式公钥构建
- [ ] `cmd/release` 生成清单
- [ ] `cmd/release-verifier` 校验通过
- [ ] 在干净设备完成冒烟测试
- [ ] `release-<version>/` 只包含 EXE、两套清单、前端包、说明、安装脚本、校验和与发布 zip
- [ ] 私钥未进入仓库或发布物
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
.\\build.ps1 -Version 0.9.0 -ReleaseSequence 13 `r
  -UpdatePublicKeyPath C:\keys\update-signing.public.pem `r
  -Destination ..\release-0.9.0 `r
  -CodeSignThumbprint <CERT_SHA1_THUMBPRINT>
```r

构建脚本会：

1. 用 signtool 对 EXE 做 SHA-256 Authenticode 签名；
2. 使用 RFC3161 时间戳；
3. 运行 signtool verify /pa；
4. 通过后才复制到发布目录。

不传证书指纹时保持未签名构建，仅用于内部测试。
