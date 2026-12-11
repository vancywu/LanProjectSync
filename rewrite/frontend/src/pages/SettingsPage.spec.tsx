import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { runCommand } from "@/app/state";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import { getTerminalSettings, saveTerminalSettings } from "@/terminal/settings";

const { launch, copyTextMock } = vi.hoisted(() => ({
  launch: { command: "C:\\Program Files\\GeneralStore\\GeneralStore.exe", args: ["--mcp", "--data", "D:\\项目 数据\\GeneralStore"] },
  copyTextMock: vi.fn(async (_text: string) => true),
}));

vi.mock("@/lib/clipboard", () => ({ copyText: copyTextMock }));

vi.mock("@/app/state", () => ({
  runCommand: vi.fn(async () => true),
  useAppState: () => ({
    name: "本机",
    code: "1234567890123456",
    parallel: 8,
    backup_enabled: false,
    full_check: false,
    resume_enabled: true,
    port: 47831,
    version: "0.13.0",
    fingerprint: "fp-1",
    projects: [{ id: "local-1", name: "本机项目" }],
    connections: [{ id: "peer-1", name: "工作电脑", projects: [{ id: "remote-1", name: "共享资料" }] }],
    devices: [],
    sync_authorizations: [],
    terminal: { supported: true, requests: [], grants: [], sessions: [] },
    agent: { settings: { enabled: false }, running: false, error: "", launch },
    update: null,
    acl_repair: null,
  }),
}));

vi.mock("@/app/AppProvider", () => ({
  useShell: () => ({ mode: "light", toggleMode: vi.fn(), ask: vi.fn(), notify: vi.fn() }),
}));

import SettingsPage from "./SettingsPage";

it("copies both client configurations with the executable and active data directory", async () => {
  render(
    <FluentProvider theme={lightTheme}>
      <SettingsPage initialSection="agent" />
    </FluentProvider>,
  );

  const copy = screen.getByRole("button", { name: "复制配置" });
  const toml = (screen.getByRole("textbox", { name: "Codex 配置" }) as HTMLTextAreaElement).value;
  const [table, command, args] = toml.split("\n");
  expect(table).toBe("[mcp_servers.generalstore]");
  expect(JSON.parse(command.slice("command = ".length))).toBe(launch.command);
  expect(JSON.parse(args.slice("args = ".length))).toEqual(launch.args);
  fireEvent.click(copy);
  expect(copyTextMock).toHaveBeenLastCalledWith(toml);

  fireEvent.change(screen.getByRole("combobox", { name: "MCP 客户端" }), { target: { value: "claude" } });
  const json = (screen.getByRole("textbox", { name: "Claude Code 配置" }) as HTMLTextAreaElement).value;
  expect(JSON.parse(json)).toEqual({ mcpServers: { generalstore: { type: "stdio", ...launch } } });
  fireEvent.click(copy);
  expect(copyTextMock).toHaveBeenLastCalledWith(json);
});

it("saves only explicitly selected Harness grants", async () => {
  render(
    <FluentProvider theme={lightTheme}>
      <SettingsPage initialSection="agent" />
    </FluentProvider>,
  );

  const save = screen.getByRole("button", { name: "保存接入设置" });
  expect(save).toBeDisabled();
  expect(screen.queryByLabelText("共享资料")).not.toBeInTheDocument();
  fireEvent.click(screen.getByLabelText("允许本机 AI 接入"));
  fireEvent.click(screen.getByLabelText("本机项目"));
  fireEvent.click(screen.getByLabelText("工作电脑"));
  fireEvent.click(screen.getByLabelText("共享资料"));
  fireEvent.change(screen.getByLabelText("额外排除规则"), { target: { value: " .env\n\nsecrets/keys" } });
  fireEvent.click(screen.getByLabelText("允许 Harness 请求推送"));
  fireEvent.change(screen.getByLabelText("推送项目"), { target: { value: "local-1" } });
  fireEvent.change(screen.getByLabelText("目标设备"), { target: { value: "peer-1" } });
  fireEvent.change(screen.getByLabelText("目标项目"), { target: { value: "remote-1" } });
  fireEvent.click(screen.getByRole("button", { name: "添加推送授权" }));
  const operation = screen.getByRole("combobox", { name: "操作" });
  fireEvent.click(screen.getByLabelText("允许 Harness 请求拉取"));
  fireEvent.change(operation, { target: { value: "pull" } });
  fireEvent.change(screen.getByLabelText("来源设备"), { target: { value: "peer-1" } });
  fireEvent.change(screen.getByLabelText("来源项目"), { target: { value: "remote-1" } });
  fireEvent.click(screen.getByRole("button", { name: "添加拉取授权" }));
  fireEvent.click(screen.getByLabelText("允许镜像删除"));
  fireEvent.click(screen.getByLabelText("允许 Harness 请求独立发送"));
  fireEvent.change(operation, { target: { value: "send" } });
  fireEvent.change(screen.getByLabelText("目标设备"), { target: { value: "peer-1" } });
  fireEvent.click(screen.getByRole("button", { name: "添加独立发送授权" }));
  fireEvent.click(save);

  await waitFor(() => expect(save).toBeDisabled());
  expect(runCommand).toHaveBeenCalledWith({
    action: "agent-settings", agent: {
      enabled: true, local_projects: ["local-1"], peers: { "peer-1": ["remote-1"] }, excludes: [".env", "secrets/keys"],
      push_enabled: true, push_grants: [{ peer_id: "peer-1", local_project_id: "local-1", remote_project_id: "remote-1" }],
      pull_enabled: true, pull_grants: [{ peer_id: "peer-1", local_project_id: "local-1", remote_project_id: "remote-1", mirror: true }],
      send_enabled: true, send_grants: [{ peer_id: "peer-1", local_project_id: "local-1" }],
    },
  });
});

describe("SettingsPage terminal fontSize input", () => {
  beforeEach(() => {
    saveTerminalSettings({ fontSize: 16 });
  });

  it("allows clearing and typing freely before committing or clamping on blur", () => {
    render(
      <FluentProvider theme={lightTheme}>
        <SettingsPage />
      </FluentProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "终端" }));
    const input = screen.getByLabelText("字号") as HTMLInputElement;
    expect(input.value).toBe("16");

    fireEvent.change(input, { target: { value: "" } });
    expect(input.value).toBe("");

    fireEvent.change(input, { target: { value: "20" } });
    expect(getTerminalSettings().fontSize).toBe(20);

    fireEvent.change(input, { target: { value: "4" } });
    fireEvent.blur(input);
    expect(input.value).toBe("10");
    expect(getTerminalSettings().fontSize).toBe(10);
  });
});
