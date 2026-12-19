import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AssistantCommand, AssistantView } from "@/api";
import AssistantPage from "./AssistantPage";
import { parseThinkingContent } from "./assistant/types";

const mock = vi.hoisted(() => ({
  command: vi.fn<(command: AssistantCommand) => Promise<void>>(),
  state: vi.fn<() => Promise<AssistantView>>(),
  subscribe: vi.fn<(callback: () => void) => () => void>(),
  projects: [] as { id: string; name: string }[],
}));

vi.mock("@/api", () => ({
  assistantCommand: mock.command,
  assistantState: mock.state,
  onAssistantChanged: mock.subscribe,
}));

vi.mock("@/app/state", () => ({
  useAppSelector: (selector: (state: { projects: { id: string; name: string }[] }) => unknown) =>
    selector({ projects: mock.projects }),
}));

beforeEach(() => {
  localStorage.clear();
  mock.projects = [];
  mock.command.mockReset();
  mock.state.mockReset();
  mock.subscribe.mockReset();
});

describe("AssistantPage", () => {
  it("opens saved messages while the web account is signed out", async () => {
    mock.state.mockResolvedValue({
      conversationId: "saved",
      conversations: [{ id: "saved", title: "保存的对话" }],
      signedIn: false, models: [], defaultModel: "", model: "web-model", project: "", projectId: "",
      operation: "", status: "", error: "", approval: null,
      messages: [{ role: "assistant", text: "重启后仍可查看这条消息" }],
      runtime: { node: false, installed: false, version: "builtin" },
    });
    mock.subscribe.mockReturnValue(() => {});
    const user = userEvent.setup();
    render(<AssistantPage />);
    expect(await screen.findByText("重启后仍可查看这条消息")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "登录网页账号" }));
    await user.click(screen.getByRole("button", { name: "返回工作台" }));
    expect(screen.getByText("重启后仍可查看这条消息")).toBeInTheDocument();
  });

  it("configures DeepSeek and sends a project turn without a web login", async () => {
    mock.projects = [{ id: "p1", name: "TestProject" }];
    const view: AssistantView = {
      signedIn: false, models: [], defaultModel: "", model: "", project: "", projectId: "",
      operation: "", status: "", error: "", messages: [], approval: null,
      runtime: { node: false, installed: false, version: "builtin" },
    };
    mock.state.mockImplementation(async () => ({ ...view }));
    mock.subscribe.mockReturnValue(() => {});
    mock.command.mockImplementation(async (command) => {
      if (command.action === "configure-deepseek") {
        view.deepSeekModel = "deepseek-flash";
      } else if (command.action === "open") {
        view.model = command.model;
        view.projectId = command.project;
        view.project = "TestProject";
      }
    });
    const user = userEvent.setup();
    render(<AssistantPage />);
    await user.click(await screen.findByRole("button", { name: "配置 DeepSeek API" }));
    await user.type(screen.getByLabelText("DeepSeek API Key"), "fixture-key");
    await user.click(screen.getByRole("button", { name: "启用 DeepSeek" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "configure-deepseek", apiKey: "fixture-key" });
    await user.click(await screen.findByRole("button", { name: "选择工作范围" }));
    await user.click(screen.getByRole("menuitemradio", { name: /TestProject/ }));
    await user.selectOptions(screen.getByRole("combobox", { name: "项目执行方式" }), "analysis");
    await user.type(screen.getByRole("textbox", { name: "消息" }), "读取测试文件");
    await user.click(screen.getByRole("button", { name: "发送" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "open", model: "deepseek-flash", project: "p1" });
    await waitFor(() => expect(mock.command).toHaveBeenCalledWith({ action: "send", text: "读取测试文件", analysisOnly: true }));
    expect(JSON.stringify(localStorage)).not.toContain("fixture-key");
  });

  it("opens on the selected model and switches models within a conversation", async () => {
    const view: AssistantView = {
      signedIn: false,
      models: [],
      defaultModel: "",
      model: "",
      project: "",
      projectId: "",
      operation: "",
      status: "",
      error: "",
      messages: [],
      approval: null,
      runtime: { node: false, installed: false, version: "0.2.2-rc.5" },
    };
    mock.state.mockImplementation(async () => ({ ...view }));
    mock.subscribe.mockReturnValue(() => {});
    mock.command.mockImplementation(async (command) => {
      if (command.action === "login") {
        view.signedIn = true;
        view.models = [
          { value: "web-model", label: "测试模型 A" },
          { value: "other", label: "测试模型 B", attr: { capabilities: { anyFile: true, reasoningEfforts: ["low", "high"] } } },
        ];
        view.defaultModel = "web-model";
      } else if (command.action === "open") {
        view.model = command.model;
        view.messages = [];
      } else if (command.action === "send") {
        view.operation = "send";
        view.messages = [
          { role: "user", text: command.text, files: command.files?.map((file) => file.name) },
          { role: "assistant", text: "流式回复" },
        ];
      } else if (command.action === "stop") {
        view.operation = "";
        view.status = "已停止";
      } else if (command.action === "switch-model") {
        view.model = command.model;
        view.status = "";
      }
    });

    const user = userEvent.setup();
    render(<AssistantPage />);
    await user.type(await screen.findByLabelText(/网页账号/), "fixture-account");
    await user.type(screen.getByLabelText(/网页密码/), "fixture-password");
    expect(screen.queryByRole("checkbox")).toBeNull();
    await user.click(screen.getByRole("button", { name: "登录网页账号" }));
    expect(mock.command).toHaveBeenCalledWith({
      action: "login",
      account: "fixture-account",
      password: "fixture-password",
      proxy: "",
    });

    const models = await screen.findByRole("combobox", { name: "网页模型" });
    await user.selectOptions(models, "other");
    await user.click(screen.getByRole("button", { name: "新对话" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "open", model: "other", project: "" });
    await user.selectOptions(screen.getByRole("combobox", { name: "思考强度" }), "high");

    fireEvent.drop(screen.getByRole("region", { name: "智能助手" }), {
      dataTransfer: { types: ["Files"], files: [new File(["sample"], "notes.txt", { type: "text/plain" })] },
    });
    expect(screen.getByRole("button", { name: "移除 notes.txt" })).toBeInTheDocument();

    await user.type(await screen.findByRole("textbox", { name: "消息" }), "你好");
    await user.click(screen.getByRole("button", { name: "发送" }));
    expect(await screen.findByText("流式回复")).toBeInTheDocument();
    expect(mock.command).toHaveBeenCalledWith({
      action: "send",
      text: "你好",
      thinking: true,
      reasoningEffort: "high",
      files: [{ name: "notes.txt", data: "data:text/plain;base64,c2FtcGxl" }],
    });

    await user.click(screen.getByRole("button", { name: "停止" }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("已停止"));
    expect(mock.command).toHaveBeenCalledWith({ action: "stop" });
    expect(screen.queryByRole("button", { name: "重新发送" })).not.toBeInTheDocument();

    await user.selectOptions(models, "web-model");
    expect(screen.getByText("当前模型 · 测试模型 B")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "切换当前模型" }));
    expect(mock.command).toHaveBeenLastCalledWith({ action: "switch-model", model: "web-model" });
    expect(await screen.findByText("当前模型 · 测试模型 A")).toBeInTheDocument();
    expect(screen.getByText("流式回复")).toBeInTheDocument();
  });

  it("renders Markdown tables, code blocks, thinking, tool traces, and project controls", async () => {
    mock.projects = [{ id: "p1", name: "MyRepo" }];
    const view: AssistantView = {
      signedIn: true,
      conversationId: "conv-1",
      conversations: [{ id: "conv-1", title: "测试会话" }],
      models: [{ value: "r1", label: "推理模型 R1", attr: { capabilities: { thinking: true } } }],
      defaultModel: "r1",
      model: "r1",
      project: "MyRepo",
      projectId: "p1",
      operation: "send",
      status: "",
      error: "",
      messages: [
        { role: "user", text: "请修改 README" },
        {
          role: "assistant",
          text: "<think>先分析仓库结构</think>\n\n| 文件 | 行数 |\n| --- | ---: |\n| README \\| 概览 | 10 |\n\n```ts\nconst ok = true;\n```",
          tools: [
            {
              id: "t1",
              name: "read",
              target: "README.md",
              status: "done",
              summary: "读取 1-10 行",
              input: '{"file_path":"README.md"}',
              output: "1 | # MyRepo",
            },
          ],
        },
      ],
      todos: [{ id: "todo-1", content: "更新文档", status: "in_progress" }],
      approval: { id: "app-1", tool: "write", target: "README.md", detail: '{"file_path":"README.md"}' },
      mcp: { status: "unavailable", detail: "桌面 MCP 暂不可用" },
      runtime: { node: false, installed: false, version: "builtin" },
    };
    mock.state.mockImplementation(async () => ({ ...view }));
    mock.subscribe.mockReturnValue(() => {});
    mock.command.mockImplementation(async (command) => {
      if (command.action === "approve") {
        view.approval = null;
        view.operation = "";
      }
      if (command.action === "check-mcp" && !command.jobId) {
        view.mcp = {
          status: "ready",
          tools: ["gs_sync_preview"],
          jobs: [{ id: "scan-1", tool: "gs_sync_preview", state: "completed", summary: "预览就绪 · 新建 1", previewId: "preview-1" }],
        };
      }
    });

    const user = userEvent.setup();
    render(<AssistantPage />);

    // Reasoning block starts collapsed with preview and expands on click
    const thoughtBtn = await screen.findByRole("button", { name: /思考过程/ });
    expect(thoughtBtn).toHaveAttribute("aria-expanded", "false");
    await user.click(thoughtBtn);
    expect(thoughtBtn).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("先分析仓库结构")).toBeInTheDocument();

    // Tool execution trace disclosure starts collapsed and expands on click
    const toolTraceBtn = screen.getByRole("button", { name: /读取文件.*README\.md/ });
    expect(toolTraceBtn).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("· README.md")).toBeInTheDocument();
    await user.click(toolTraceBtn);
    expect(toolTraceBtn).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText(/1 \| # MyRepo/)).toBeInTheDocument();

    // Todo bar renders active todo items
    expect(screen.getByLabelText("任务清单")).toHaveTextContent("更新文档");

    // Verify no DeepSeek / DSH commercial branding leaks in rendered DOM
    expect(document.body.textContent).not.toMatch(/deepseek|\bDSH\b/i);

    // Code block banner renders language and copy button
    expect(screen.getByText("ts")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制代码" })).toBeInTheDocument();
    expect(screen.getByRole("table")).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "文件" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "README | 概览" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: /^10$/ })).toHaveStyle({ textAlign: "right" });

    // Approval card allows once
    expect(screen.getByRole("region", { name: "确认工具操作" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "允许一次" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "approve", approvalId: "app-1", allow: true });

    // Session delete via sidebar row menu dispatches delete command
    await user.click(screen.getAllByRole("button", { name: "更多操作" })[0]);
    await user.click(screen.getByRole("button", { name: "删除对话" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "delete", conversationId: "conv-1" });

    // Sidebar collapse & expand
    await user.click(screen.getByRole("button", { name: "收起会话栏" }));
    expect(screen.getAllByRole("button", { name: "展开会话栏" }).length).toBeGreaterThan(0);

    // Session inspector opens and displays project tools
    await user.click(screen.getByRole("button", { name: "切换会话详情" }));
    expect(screen.getByRole("complementary", { name: "会话检查器" })).toBeInTheDocument();
    expect(screen.getByText("桌面 MCP 暂不可用")).toBeInTheDocument();
    expect(screen.queryByText("gs_sync_preview")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "检查 MCP" }));
    expect(await screen.findByText("gs_sync_preview")).toBeInTheDocument();
    expect(screen.getByText("预览就绪 · 新建 1")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "刷新作业状态" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "check-mcp", jobId: "scan-1" });
    await user.click(screen.getByRole("button", { name: "丢弃预览" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "cancel-mcp-job", jobId: "scan-1" });
  });

  it("opens the selected local project from an existing web conversation before sending a draft", async () => {
    mock.projects = [{ id: "p1", name: "LocalRepo" }, { id: "p2", name: "LocalRepo" }];
    const view: AssistantView = {
      signedIn: true,
      conversationId: "conv-hero",
      conversations: [],
      models: [{ value: "web-model", label: "通用模型" }],
      defaultModel: "web-model",
      model: "web-model",
      project: "",
      projectId: "",
      operation: "",
      status: "",
      error: "",
      messages: [{ role: "user", text: "旧网页消息" }, { role: "assistant", text: "旧网页回复" }],
      approval: null,
      runtime: { node: false, installed: false, version: "builtin" },
    };
    mock.state.mockImplementation(async () => ({ ...view }));
    mock.subscribe.mockReturnValue(() => {});
    mock.command.mockImplementation(async (command) => {
      if (command.action === "open") {
        view.projectId = command.project;
        view.project = "LocalRepo";
        view.conversationId = "conv-project";
        view.messages = [];
      }
    });

    const user = userEvent.setup();
    render(<AssistantPage />);

    const draft = await screen.findByRole("textbox", { name: "消息" });
    await user.type(draft, "读取 README");
    const workspaceBtn = screen.getByRole("button", { name: "选择工作范围" });
    await user.click(workspaceBtn);
    await user.click(screen.getAllByRole("menuitemradio", { name: /LocalRepo/ })[1]);
    expect(mock.command).toHaveBeenNthCalledWith(1, { action: "open", model: "web-model", project: "p2" });
    await waitFor(() => expect(screen.queryByText("旧网页回复")).not.toBeInTheDocument());
    expect(screen.getByRole("textbox", { name: "消息" })).toHaveValue("读取 README");
    await user.click(screen.getByRole("button", { name: "发送" }));
    expect(mock.command).toHaveBeenNthCalledWith(2, { action: "send", text: "读取 README" });
    expect(screen.queryByRole("button", { name: /安装/ })).not.toBeInTheDocument();
  });

  it("filters zero-width prefixes, partial tags, multiple thoughts, and draft tags without leaking into answer text", () => {
    const partial = parseThinkingContent(" \u200b<th");
    expect(partial.hasThought).toBe(true);
    expect(partial.thoughtClosed).toBe(false);
    expect(partial.answerText).toBe("");

    const unclosed = parseThinkingContent(" \u200b<think> **正在核对图中奶龙**</th");
    expect(unclosed.hasThought).toBe(true);
    expect(unclosed.thoughtClosed).toBe(false);
    expect(unclosed.thoughtText).toBe("**正在核对图中奶龙**");
    expect(unclosed.answerText).toBe("");

    const multi = parseThinkingContent(
      " \ufeff\u200b<thought>草稿一</thought>\n<web-search status=\"done\">{}</web-search>\n<think>草稿二</think>\n看得到！这是奶龙。\n```xml\n<think>代码示例保留</think>\n```",
    );
    expect(multi.hasThought).toBe(true);
    expect(multi.thoughtClosed).toBe(true);
    expect(multi.thoughtText).toBe("草稿一\n\n草稿二");
    expect(multi.answerText).toContain("看得到！这是奶龙。");
    expect(multi.answerText).toContain("<think>代码示例保留</think>");
    expect(multi.answerText).not.toContain("草稿一");
    expect(multi.answerText).not.toContain("<web-search");
  });

  it("replaces exposed tool markup from saved sessions and preserves fenced examples", () => {
    const markup = "<｜｜DSML｜｜ calls><｜｜DSML｜｜ invoke name=\"run_command\"></｜｜DSML｜｜ calls>";
    const restored = parseThinkingContent("上次的有效正文。\n" + markup).answerText;
    expect(restored).toContain("上次的有效正文");
    expect(restored).toContain("工具指令未执行");
    expect(restored).not.toContain("DSML");
    const fenced = ["```xml", markup, "```"].join("\n");
    expect(parseThinkingContent(fenced).answerText).toBe(fenced);
  });
});
