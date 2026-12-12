import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import type { AssistantCommand, AssistantView } from "@/api";
import AssistantPage from "./AssistantPage";

const mock = vi.hoisted(() => ({
  command: vi.fn<(command: AssistantCommand) => Promise<void>>(),
  state: vi.fn<() => Promise<AssistantView>>(),
  subscribe: vi.fn<(callback: () => void) => () => void>(),
}));
vi.mock("@/api", () => ({
  assistantCommand: mock.command,
  assistantState: mock.state,
  onAssistantChanged: mock.subscribe,
}));
vi.mock("@/app/state", () => ({
  useAppSelector: (selector: (state: { projects: unknown[] }) => unknown) => selector({ projects: [] }),
}));

describe("AssistantPage", () => {
  it("opens on the selected model and switches models within a conversation", async () => {
    const view: AssistantView = {
      signedIn: false, models: [], defaultModel: "", model: "", project: "",
      operation: "", status: "", error: "", messages: [], approval: null,
      runtime: { node: false, installed: false, version: "test" },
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
      action: "login", account: "fixture-account", password: "fixture-password", proxy: "", agree: true,
    });
    const models = await screen.findByRole("combobox", { name: "网页模型" });
    await user.selectOptions(models, "other");
    await user.click(screen.getByRole("button", { name: "新对话" }));
    expect(mock.command).toHaveBeenCalledWith({ action: "open", model: "other", project: "" });
    await user.selectOptions(screen.getByRole("combobox", { name: "思考强度" }), "high");
    fireEvent.drop(screen.getByRole("region", { name: "AI 工作台" }), {
      dataTransfer: { files: [new File(["sample"], "notes.txt", { type: "text/plain" })] },
    });
    expect(screen.getByRole("button", { name: "移除 notes.txt" })).toBeInTheDocument();
    await user.type(await screen.findByRole("textbox", { name: "消息" }), "你好");
    await user.click(screen.getByRole("button", { name: "发送" }));
    expect(await screen.findByText("流式回复")).toBeInTheDocument();
    expect(mock.command).toHaveBeenCalledWith({ action: "send", text: "你好", thinking: true, reasoningEffort: "high",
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
});
