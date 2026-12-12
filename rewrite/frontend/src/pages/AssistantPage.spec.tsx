import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AssistantCommand, AssistantView } from "@/api";
import AssistantPage from "./AssistantPage";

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
  it("opens on the selected model and switches models within a conversation", async () => {
    const view: AssistantView = {
      signedIn: false,
      models: [],
      defaultModel: "",
      model: "",
      project: "",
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
          { role: "user", text: command.text },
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
    expect(screen.getByRole("button", { name: "登录网页账号" })).toBeDisabled();
    await user.click(screen.getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "登录网页账号" }));
    expect(mock.command).toHaveBeenCalledWith({
      action: "login",
      account: "fixture-account",
      password: "fixture-password",
      proxy: "",
      agree: true,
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

    await user.selectOptions(models, "web-model");
    expect(screen.getByText("当前模型 · 测试模型 B")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "切换当前模型" }));
    expect(mock.command).toHaveBeenLastCalledWith({ action: "switch-model", model: "web-model" });
    expect(await screen.findByText("当前模型 · 测试模型 A")).toBeInTheDocument();
    expect(screen.getByText("流式回复")).toBeInTheDocument();
  });

  it("renders DSH thinking disclosure, code blocks, approval card, sidebar collapse, and inspector", async () => {
    mock.projects = [{ id: "p1", name: "MyRepo" }];
    const view: AssistantView = {
      signedIn: true,
      conversationId: "conv-1",
      conversations: [{ id: "conv-1", title: "测试会话" }],
      models: [{ value: "ds-r1", label: "DeepSeek-R1", attr: { capabilities: { thinking: true } } }],
      defaultModel: "ds-r1",
      model: "ds-r1",
      project: "MyRepo",
      operation: "send",
      status: "",
      error: "",
      messages: [
        { role: "user", text: "请修改 README" },
        { role: "assistant", text: "<think>先分析仓库结构</think>\n\n```ts\nconst ok = true;\n```" },
      ],
      approval: { id: "app-1", tool: "write", target: "README.md", detail: '{"file_path":"README.md"}' },
      runtime: { node: true, installed: true, version: "0.2.2-rc.5" },
    };
    mock.state.mockImplementation(async () => ({ ...view }));
    mock.subscribe.mockReturnValue(() => {});
    mock.command.mockImplementation(async (command) => {
      if (command.action === "approve") {
        view.approval = null;
        view.operation = "";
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

    // Code block banner renders language and copy button
    expect(screen.getByText("ts")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制代码" })).toBeInTheDocument();

    // Approval card allows once
    expect(screen.getByRole("region", { name: "确认工具操作" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "允许一次" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "approve", approvalId: "app-1", allow: true });

    // Sidebar collapse & expand
    await user.click(screen.getByRole("button", { name: "收起会话栏" }));
    expect(screen.getAllByRole("button", { name: "展开会话栏" }).length).toBeGreaterThan(0);

    // Session inspector opens and displays project tools
    await user.click(screen.getByRole("button", { name: "切换会话详情" }));
    expect(screen.getByRole("complementary", { name: "会话检查器" })).toBeInTheDocument();
    expect(screen.getByText("gs_sync_preview")).toBeInTheDocument();
  });
});
