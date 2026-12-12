# 智能助手（本地协同工作台）

杂货铺内置原生 Go 协同助手与项目工具引擎，无需安装 Node.js 或外部 CLI 运行时即可运行本地项目读写、任务拆解与设备同步工具。模型接入通过太极AI 网页桥接完成，使用网页登录态、网页会话与流式响应通道。

## 使用

1. 从侧栏打开「智能助手」，使用太极AI 网页账号登录。网页《用户协议》和《隐私政策》可在网页登录页查看。依赖本机 HTTP 代理的网络可在登录面板的「网络设置」填写代理地址。 [太极AI 网页登录](https://ai.zhuangxiuyunying.xyz/auth)
2. 在输入框底部选择模型与思考设置，在工作范围选择器选择纯对话或任意本机项目。本次运行中的会话支持切换恢复、重命名、归档或永久删除；对话空闲时切换模型并点击「切换当前模型」，即可保留上下文继续对话。
3. 在支持附件的模型下，可以通过回形针按钮、拖拽或粘贴上传最多 5 个、合计不超过 8 MiB 的文件（包含文档、PDF 与图片），直接随消息发给网页模型阅读。
4. 在项目模式下，内置工具引擎支持以下本地工具（严格受项目根路径与排除规则沙箱限制）以及桌面 MCP 工具：
   - 本地项目工具：`read`（支持文本行号读取，以及将二进制文档/PDF/图片或显式 `upload: true` 的项目文件直接转由网页模型附件接口上传解析）、`list_dir`、`glob`、`grep`、`write`（需单次授权确认）、`edit`（展示修改详情并需单次授权确认）、`todo_write`（实时任务清单）。
   - 设备与同步 MCP 工具（经本机 `agentapi` 直接调用）：`gs_list_peers`、`gs_list_projects`、`gs_list_remote_files`、`gs_host_metrics`、`gs_sync_preview`、`gs_sync_execute`、`gs_send`、`gs_job_status`、`gs_job_cancel`。
5. 新建和修改本地文件会先弹出操作确认卡片，展示目标文件与待写入内容并等待用户单次批准；设备同步与发送继续沿用桌面端配对与项目授权体系。

网页密码与登录令牌仅保留在内存或本次运行会话中；对话删除会同步移除内存及本地持久化的会话历史。

## 运行方式

- 网页对话直接使用网页会话并实时输出流式文本与思考过程。
- 项目模式由 `internal/localharness` 内置多轮代理循环驱动：每一步构造受限上下文与工具协议说明发往网页模型，检测到模型输出 `GENERALSTORE_TOOL_CALL` 载荷时，解析并在沙箱内执行对应本地工具或直接通过 `agentapi` 调用 `gs_*` 工具，将工具结果与待上传文件附件附带到下一轮模型请求中，同时在界面折叠展示每条工具执行记录。
- 独立终端调试可使用 [taiji-web-proxy](../rewrite/cmd/taiji-web-proxy) 将网页流转换为本机 Chat Completions 接口：

~~~powershell
. .\rewrite\toolchain.ps1
$taijiCredential = Get-Credential -Message '太极AI 网页账号'
Push-Location .\rewrite
try {
    @{
        account = $taijiCredential.UserName
        password = $taijiCredential.GetNetworkCredential().Password
    } | ConvertTo-Json -Compress | go run ./cmd/taiji-web-proxy -agree
} finally {
    Pop-Location
    Remove-Variable taijiCredential
}
~~~

## 开发验证

- 前端构建与单元测试：`npm --prefix rewrite/frontend run build`、`npm --prefix rewrite/frontend run test:unit`
- Go 测试：`go test ./internal/taijiweb ./internal/localharness ./internal/app ./cmd/taiji-web-proxy`
