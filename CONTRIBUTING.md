# 贡献指南

感谢参与邻同步（LanProjectSync）。这个项目是 Windows 单文件应用，改动需要同时考虑协议兼容性、数据安全和可回滚性。

## 开始之前

1. 阅读 [架构说明](docs/ARCHITECTURE.md) 和 [协议说明](docs/PROTOCOL.md)。
2. 确认改动不改变既有默认配置；如果必须改变，请在提交说明和文档中明确写出迁移方式。
3. 不要在 Issue、日志、截图或提交中包含真实配对码、校园网密码、终端凭据、更新私钥或用户项目路径。

## 环境

- Windows 10/11 x64
- Go 1.27.3+
- Node.js 22+
- WebView2 Runtime
- Windows PowerShell 5.1 或 PowerShell 7
- 可选：Python 3.11+（旧协议互通测试）

```powershell
.\rewrite\toolchain.ps1
cd rewrite\frontend
npm ci
```

## 提交前验证

统一入口：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1
```

它会检查 `gofmt`、`go mod verify`、`go vet`、`go test ./...`、`vue-tsc --noEmit` 和空白错误。

需要真实 WebView2/联网的测试：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify.ps1 -Integration
```

或者：

```powershell
$env:LPS_INTEGRATION = '1'
cd rewrite
go test ./internal/campus
```

Python 旧协议互通测试：

```powershell
python -m pip install -r requirements.txt
$env:LPS_TEST_PYTHON = 'python'
cd rewrite
go test ./internal/engine -run TestPythonProtocolInteroperability
```

## 代码风格

- Go 使用 `gofmt`；提交前不要手工调整缩进。
- 面向用户的错误信息使用中文；注释解释原因和边界，不要复述代码。
- 前端使用 2 空格缩进和 TypeScript；`vue-tsc --noEmit` 必须通过。
- 新增协议字段必须是向后兼容的：只新增能力键或可选 JSON 字段，不复用已有语义。
- 涉及路径、取消、并发、事务的改动必须补测试；优先使用表驱动和 `t.TempDir()`。
- 不要在默认测试套件中引入交互式桌面、外网或固定端口依赖。

## 提交信息

使用清晰的动词开头，建议遵循：

```text
feat: ...
fix: ...
perf: ...
refactor: ...
test: ...
docs: ...
chore: ...
release: ...
```

必要时在正文中说明：

- 用户可见行为是否变化；
- 是否涉及协议/数据格式迁移；
- 如何回滚；
- 已运行的验证命令。

## Pull Request 检查清单

- [ ] `scripts/verify.ps1` 通过
- [ ] 新增/修改逻辑有测试或说明为何不需要
- [ ] 没有改变未声明的默认配置
- [ ] 协议变更已更新 [PROTOCOL.md](docs/PROTOCOL.md)
- [ ] 架构/数据目录变更已更新 [ARCHITECTURE.md](docs/ARCHITECTURE.md)
- [ ] 没有提交 EXE、`frontend/dist`、`node_modules`、私钥或凭据
- [ ] 用户可见文案为中文且与行为一致

## 文档

- [开发与测试](docs/DEVELOPMENT.md)
- [发布流程](docs/RELEASE.md)
- [安全说明](SECURITY.md)

文档中的命令应可直接复制执行；如果命令依赖特定目录，请明确写出工作目录。
