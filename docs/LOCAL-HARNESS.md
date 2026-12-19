# 智能助手（本地协同工作台）

杂货铺内置原生 Go 协同助手与项目工具引擎，无需安装 Node.js 或外部 CLI 运行时即可运行本地项目读写、任务拆解与设备同步工具。模型接入通过网页桥接完成，使用网页登录态、网页会话与流式响应通道。

## 使用

1. 从侧栏打开「智能助手」，使用网页账号登录。需要 HTTP 代理时，在登录面板的「网络设置」填写代理地址。
2. 在输入框底部选择模型与思考设置。切换工作范围会开启所选项目或网页对话，原对话可从侧栏恢复。对话空闲时切换模型并点击「切换当前模型」，即可保留上下文继续对话。
3. 在支持附件的模型下，可以通过回形针按钮、拖拽或粘贴上传最多 5 个、合计不超过 8 MiB 的文件（包含文档、PDF 与图片），直接随消息发给网页模型阅读。
4. 在项目模式下，内置工具引擎支持以下本地工具（严格受项目根路径与排除规则沙箱限制）以及桌面 MCP 工具：
   - 本地项目工具包括 `read`、`list_dir`、`glob`、`grep`、`write`、`edit` 和 `todo_write`。文本文件按行分段读取。需要图片、PDF 或其他文档时，`read` 可在模型支持的情况下按需发送附件。文本文件也可显式指定 `upload: true`。项目上下文通过工具按需取得。
   - 设备与同步 MCP 工具包括 `gs_list_peers`、`gs_list_projects`、`gs_list_remote_files`、`gs_host_metrics`、`gs_sync_preview`、`gs_sync_execute`、`gs_send`、`gs_job_status` 和 `gs_job_cancel`。
5. 协同前在「设置 → AI 接入」启用接入，授权本机项目、设备及所需的推送、拉取或发送权限。在项目会话的「会话详情 → 设备协同 MCP」点「检查 MCP」，可以在本机验证桌面服务并查看此会话可用的工具。
6. 在项目会话中可先发「列出可协同的设备和项目」，再要求预览向指定设备和项目推送的变更。就绪的预览显示新增、覆盖和删除的统计及示例。准备实际同步时，可在同一会话发「执行刚才的预览」，然后核对本机审批卡并由对端批准。在会话详情可刷新作业、丢弃预览或取消正在运行的协同作业。这些操作在本机执行。
7. 从「偏好与快捷键」配置 DeepSeek API Key。网页登录后，网页模型负责规划、附件分析和最终答复。需要访问本机项目时，DeepSeek 请求本地工具，桌面端将相关工具结果作为消息送回同一个网页会话。网页模型能直接回答的任务无需调用 DeepSeek。
8. 新建或修改文件、运行本机命令时使用单次确认卡。设备同步与发送沿用桌面配对、项目授权及双端审批。
9. 只需梳理项目时，在项目输入栏选择「自动分析（只读）」。该模式使用目录、读取和搜索工具。需要改文件、运行命令或协同设备时，选择「逐项确认」。
10. 可直接在输入框添加图片，由支持图片的网页模型查看。要分析项目内的图片，可以在消息中给出路径，DeepSeek 定位文件后由桌面端作为附件发给网页模型。
11. 多阶段开发或实验先明确目标、输入、验证条件和预期产物。任务暂时结束后，点击输入框上方的「继续任务」接着处理；续接沿用之前选择的只读模式。会话保存任务清单和已返回的工具结果，重新打开后可继续核对剩余步骤。
12. DeepSeek 执行命令默认限时 90 秒。测试、构建或实验可按需申请最长 30 分钟，审批卡显示实际时限。长日志保留开头和末尾，便于核查配置、退出错误和最终实验读数。

登录令牌和 DeepSeek API Key 加密保存在本机。网页密码仅用于发起登录请求。工作台重启后恢复上次的会话、消息、任务清单和工具记录。令牌失效后重新登录同一账号，可继续服务端仍保留的网页会话。

桌面端保留最近一份同步预览，有效期为 10 分钟。发起新预览或改动 AI 接入权限后，需要使用新预览发起同步。

## 运行方式

- 网页对话直接使用网页会话并实时输出流式文本与思考过程。
- 混合模式在同一次网页请求中决定路线并生成答复或计划。普通答复直接展示。只读时，DeepSeek 可以浏览目录、读取文件、搜索代码、准备图片附件和更新会话清单。修改文件、运行命令和使用设备协同才加载对应的执行工具。用户选择的只读模式始终优先。流程参考 [OpenAI Agents SDK 的主助手与执行助手](https://github.com/openai/openai-agents-python/blob/main/docs/multi_agent.md)和 [LangGraph 的条件路由](https://docs.langchain.com/oss/python/langgraph/workflows-agents#routing)。
- 混合模式每轮最多发一次网页规划和一次网页答复请求。网页规划不可用时，无附件的任务仍可使用本机工具，工作台直接展示执行记录。网页最终答复失败时也会保留本机工具记录。仅使用网页服务的项目会话通过 `GENERALSTORE_TOOL_CALL` 请求工具。每条任务最多执行 12 项工具，独立操作每批最多 3 项。
- 本机文件修改在批准后提交。确认期间已变化的文件会提示重新读取。工具轨迹会保留已经完成的写入，即使模型的后续请求失败。
- 项目会话按工具批次保存结果，写入、已执行命令和任务清单更新即时保存。续接时保留最近一次明确提出的任务，并结合会话起始目标、未完成清单、最近工具证据和近期对话。本机命令和协同操作沿用单次审批。上次运行状态无法确认时，工具记录标为中断，先核实项目和产物后再续接。
- 工作台通过官方 MCP Go SDK 的进程内传输连接 GeneralStore MCP 服务，与外部客户端的 `--mcp` 共用工具注册、输入校验和桌面接入权限。每条项目会话持有自己的连接，切回会话时仍能使用其预览和作业编号。设备协同权限以桌面设置为准。 [MCP 工具协议](https://modelcontextprotocol.io/specification/2025-11-25/server/tools) · [Go SDK 传输实现](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.1/mcp/transport.go)
- 项目任务开始时发现并筛选本轮可用的 MCP 工具，再把参数定义交给模型。同步和发送使用当前项目，由本机生成请求编号。短时间内完成的同步预览直接返回结果，正在准备或等待审批的作业交给桌面继续处理。 [DeepSeek Harness MCP 设计](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/subsystems/mcp.md) · [OpenCode 的 MCP 上下文管理](https://opencode.ai/docs/mcp-servers/#context)
- 独立终端调试可使用 [web-chat-proxy](../rewrite/cmd/web-chat-proxy) 将网页流转换为本机 Chat Completions 接口：

~~~powershell
. .\rewrite\toolchain.ps1
$webCredential = Get-Credential -Message '网页账号'
Push-Location .\rewrite
try {
    @{
        account = $webCredential.UserName
        password = $webCredential.GetNetworkCredential().Password
    } | ConvertTo-Json -Compress | go run ./cmd/web-chat-proxy -agree
} finally {
    Pop-Location
    Remove-Variable webCredential
}
~~~

## 请求节奏

每个网页登录客户端同一时间执行一个生成请求。下一次生成在上一请求结束后等待 1.2 至 2 秒，等待可以停止。遇到 HTTP 429 或 503 时使用服务端声明的 `Retry-After`。缺少该响应头时使用逐步延长并带抖动的冷却。冷却期间在本机显示剩余时间，生成请求发生网络错误后可由用户决定何时继续。 [NGINX 请求限流](https://nginx.org/en/docs/http/ngx_http_limit_req_module.html) · [go-retryablehttp 退避实现](https://github.com/hashicorp/go-retryablehttp/blob/main/client.go) · [HTTP 重试语义](https://www.rfc-editor.org/rfc/rfc9110.html#section-9.2.2)

网页对话能生成回复表示网页登录与流式通道可用。项目模式还要验证模型能按协议发出工具调用、本机能执行或审批，以及工具结果能返回模型。工作台显示这些阶段及本机工具记录。

## 开发验证

- 前端构建与单元测试：`npm --prefix rewrite/frontend run build`、`npm --prefix rewrite/frontend run test:unit`
- Go 测试运行 `go test ./internal/webchat ./internal/localharness ./internal/app ./internal/mcpserver ./cmd/web-chat-proxy`。
- `TestProjectTurnOverWebReadsEditsAndWrites` 通过实际网页客户端和模拟上游，覆盖项目会话内的格式纠正、读取结果回传与经审批的编辑、创建文件。
- `TestBuiltinProjectCallsGeneralStoreMCP` 验证参数校验、预览跨会话保留和本机刷新。`TestHarnessMCPDesktopLifecycle` 通过进程内和 stdio 两种 MCP 传输，验证回环桌面设备之间的同步预览、双端审批、实际文件传输和桌面接入重启。
