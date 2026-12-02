# LanProjectSync (GeneralStore) 仓库规范

## 1. 发布交付物规范（强制）

正式发布目录位于仓库外的 `../releases/<version>/`，每次发布必须严格遵循双端精简产物清单：

- **macOS (`darwin/arm64`) — 仅保留与交付 3 个文件（不保留松散 `GeneralStore.app`）**：
  1. `GeneralStore-<version>-darwin-arm64.dmg`
  2. `GeneralStore-darwin-arm64.zip`
  3. `update-manifest-darwin-arm64.json`
- **Windows (`windows/amd64`) — 仅保留与交付 2 个文件（不保留 `GeneralStore.exe`、`GeneralStore-TermHost.exe`、`frontend/`、`GeneralStore-<version>-win64.zip`、`install.ps1`、`uninstall.ps1`、`app-version.txt`、`SHA256SUMS.txt`、`RELEASE-NOTES.md`）**：
  1. `GeneralStore-Setup.exe`
  2. `update-manifest.json`
- **Gitee Release 附件**：同一个 `v<version>` Release 下仅需上传以上 **5 个文件** 即可同时满足 Windows 和 macOS 的安装与自动更新需求。

## 2. 构建、发布与清理约定

- **版本单一来源**：版本号与严格递增的 `sequence` 统一维护在 `rewrite/VERSION`。
- **macOS 构建发布**：`./build-macos.sh` 默认自动生成 `build/appicon.png`，并将 `.dmg`、`.zip`（传入 `--private-key` 时同步生成并校验 `update-manifest-darwin-arm64.json`）直接输出至 `../releases/<version>/`，随后自动清理 `GeneralStore.app` 与 `rewrite/build/` 中间产物（仅在本地显式传入 `--keep-app` 调试时保留 `.app`）。
- **Windows 构建发布**：`.\scripts\release.ps1` 在临时暂存目录构建应用并打包安装器，最终仅向 `-Destination`（`..\releases\<version>`）输出 `GeneralStore-Setup.exe` 和 `update-manifest.json`，并在结束时自动清理临时目录。
- **中间产物清理**：使用 `.\scripts\clean.ps1 -Apply`（或手工清理）清除 `rewrite/build/`、`rewrite/frontend/dist/`、`rewrite/frontend/test-results/`、`rewrite/rsrc_windows_amd64.syso`、`release-*/`、临时验证输出与 `.DS_Store`，不得将它们提交进 Git 或残留在工作区根目录。
- **兼容性测试保留项**：根目录下的 `lansync/` 与 `requirements.txt` 为 `rewrite/internal/engine/interop_test.go` 互操作测试依赖，不得当作无用文件删除。

## 3. 安全边界与文档归档

- **私钥隔离**：Ed25519 更新签名私钥（如 `*.private.pem`）必须严格保存在仓库外，绝不读取打印私钥原文，绝不复制进仓库。
- **文档归档**：已完成的方案、移植、迁移记录统一移动并归档至 `docs/archive/`（例如 `docs/archive/MACOS-PORT.md`），避免与日常维护文档混放。
- **依赖与许可稳定性**：除非明确调整依赖，不得因打包工具链副作用改动 `rewrite/go.mod`、`rewrite/go.sum` 或 `LICENSE`。
