# AI 工作台

杂货铺用 DeepSeek Harness 运行本机助手，项目同步和发送继续由现有 MCP 工具与桌面审批处理。模型接入与助手运行时分开配置。太极AI 网页桥接使用网页登录态、网页会话和网页的对话流。

工作台的对话列和消息布局沿用 DeepSeek Harness Web 的 MIT 样式。 [上游对话组件](https://github.com/deepseek-ai/deepseek-harness/tree/741a7ae1a55f760398cf93ae3fd9dbd97cb07e90/packages/client/ui-chat/src/client/chat)

## 使用

1. 从侧栏打开「AI 工作台」，使用太极AI 网页账号登录。网页《用户协议》和《隐私政策》可在网页登录页查看。依赖本机 HTTP 代理的网络可在登录面板的「网络设置」填写代理地址。 [太极AI 网页登录](https://ai.zhuangxiuyunying.xyz/auth)
2. 在输入框底部选模型和思考设置，在侧栏选工作范围。发送第一条消息会创建会话。本次登录中的对话可从侧栏切回。对话空闲时，选好另一模型并点击「切换当前模型」，即可保留对话记录并用新模型继续。
3. 在支持附件的模型下，可以点击回形针、拖入文件，或粘贴剪贴板里的文件。每条消息最多 5 个文件、合计 8 MiB，模型目录决定可用的文件类型。附件随发送提交给太极AI。项目助手将附件传给当前轮的网页模型请求，跨轮继续引用时可重新添加附件。
4. 选择本机项目可运行项目助手。首次使用时在工作台安装 DeepSeek Harness，需要 Node.js 24.9 或更新版本。运行时落在杂货铺数据目录下，联网安装发生在点击安装时。
5. 项目助手可以读取当前项目中允许访问的文件。新建和修改文件会显示目标文件与操作内容，并等待单次确认。配对设备与同步工具沿用「设置 → AI 接入」的授权及同步原有审批流程。

网页密码和登录令牌只用于本次运行。网页登录失效时，重新登录后可开始新对话。对话内容及获准读取的文件内容可能发往太极AI 网页模型。DeepSeek Harness 在数据目录的 `local-harness/home` 保存本机会话记录。

## 运行方式

- 网页对话直接使用网页密码登录、建立会话，并显示网页的文本流。站点正常结束响应和用户停止生成均会结束本次桌面请求。
- 项目助手启动固定版本的 DeepSeek Harness，以 stdio JSON-RPC 驱动其会话。仅本机可访问的桥接端点把模型请求和工具结果送入网页对话。每次模型请求从新的网页会话获取回复。模型按文本约定返回工具名和 JSON 参数后，桥接检查该工具和参数，SDK 才执行工具。网页模型遵循该约定的能力会因所选模型而异。 [DeepSeek Harness SDK](https://github.com/deepseek-ai/deepseek-harness/tree/master/packages/sdk)
- 项目文件路径沿用项目的排除规则。设备工具通过本机 MCP 连接桌面端，并继续执行配对、项目授权和桌面审批。调整 AI 接入权限后，新开项目对话会重新加载工具配置。 [MCP 接入](HARNESS-INTEGRATION.md)

## 独立桥接工具

独立桥接可用于在终端验证网页登录和文本流。它将网页对话 SSE 转换为本机 Chat Completions。会话会显示在账号的网页历史中，使用网页端的计量规则。 [taiji-web-proxy](../rewrite/cmd/taiji-web-proxy)

在 Windows 的源码仓库根目录运行。凭据在提示框输入，经标准输入交给桥接进程。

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

先阅读网页《用户协议》和《隐私政策》，同意后通过 `-agree` 启动。将程序输出的 Base URL、临时令牌和模型 `taiji-web-text` 填入兼容 Chat Completions 的本地客户端。普通请求和流式请求使用同一个入口。默认选用网站模板返回的默认模型，`-web-model` 可指定网页模型 ID。依赖 Windows 系统代理的网络可通过 `HTTPS_PROXY` 向桥接进程传递代理地址。

## 开发验证

- `go test ./internal/taijiweb ./internal/localharness ./cmd/taiji-web-proxy` 覆盖网页登录协议、流转换、工作台的多轮会话、停止和登录失效。
- 指定 `GENERALSTORE_TEST_DSH_DATA` 为已安装运行时的测试数据目录，可使用 DeepSeek Harness 0.2.2-rc.5 验证读文件、批准写入和停止后继续对话。再指定 `GENERALSTORE_TEST_DESKTOP` 为构建出的桌面可执行文件，可验证 SDK 到桌面 MCP 的真实查询通道。
