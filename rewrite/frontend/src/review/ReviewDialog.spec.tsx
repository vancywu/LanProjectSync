import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import type { Job, Preview } from "@/api";

const { previewChildrenMock, previewFilesMock, releasePreviewMock, runCommandMock, notifyMock } = vi.hoisted(() => ({
  previewChildrenMock: vi.fn(),
  previewFilesMock: vi.fn(),
  releasePreviewMock: vi.fn(async () => {}),
  runCommandMock: vi.fn(async () => true),
  notifyMock: vi.fn(),
}));

vi.mock("@/api", () => ({
  previewChildren: previewChildrenMock,
  previewFiles: previewFilesMock,
  releasePreview: releasePreviewMock,
}));

vi.mock("@/app/state", () => ({
  runCommand: runCommandMock,
}));

vi.mock("@/app/AppProvider", () => ({
  useShell: () => ({ mode: "light", toggleMode: vi.fn(), ask: vi.fn(), notify: notifyMock }),
}));

vi.mock("@/ui/AppDialog", () => ({
  default: ({ open, title, badge, children, footer }: { open: boolean; title?: unknown; badge?: unknown; children?: unknown; footer?: unknown }) => (
    open ? <div role="dialog"><div>{title as never}{badge as never}</div><div>{children as never}</div><div>{footer as never}</div></div> : null
  ),
}));

import ReviewDialog from "./ReviewDialog";

function makePreview(): Preview {
  return {
    id: "preview-1",
    name: "Demo",
    kind: "project",
    count: 1,
    summary: { copy: 1, mkdir: 0, delete: 0, bytes: 10 },
    counts: { new: 1, overwrite: 0, delete: 0 },
  };
}

function makeIncomingJob(state: string): Job {
  return {
    id: "job-1",
    name: "Demo",
    state,
    message: "",
    kind: "project",
    direction: "push",
    requester: "Peer",
    created: 0,
    summary: { copy: 1, mkdir: 0, delete: 0, bytes: 10 },
    progress: { phase: "transfer", done: 0, total: 10, path: "", speed: 0 },
  };
}

describe("ReviewDialog", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    previewChildrenMock.mockReset();
    previewFilesMock.mockReset();
    releasePreviewMock.mockClear();
    runCommandMock.mockReset();
    runCommandMock.mockResolvedValue(true);
    notifyMock.mockClear();
    previewChildrenMock.mockResolvedValue({
      rows: [{ path: "a.txt", op: "copy", status: "new", size: 10, kind: "file" }],
      total: 1,
      counts: { new: 1, overwrite: 0, delete: 0 },
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("confirms the fixed Harness preview using its local approval job", async () => {
    const preview = makePreview();
    render(
      <FluentProvider theme={lightTheme}>
        <ReviewDialog target={{ preview, incoming: false, agent: {
          preview, job_id: "local-confirmation", peer_name: "工作电脑", remote_name: "远程项目",
          scope: "整个项目", skipped: 2, expires_at: "2026-12-10T12:00:00Z", direction: "push", mirror: false,
        } }} onClose={vi.fn()} />
      </FluentProvider>,
    );
    await act(async () => { await Promise.resolve(); });
    expect(screen.getByText(/工作电脑 \/ 远程项目/)).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "选择 a.txt" })).not.toBeInTheDocument();
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: "允许一次并申请对端批准" })); });
    expect(runCommandMock).toHaveBeenCalledWith({ action: "agent-approve-transfer", id: "local-confirmation" });
  });

  it("requires accepting local deletions before requesting a mirror pull", async () => {
    const preview = makePreview();
    preview.summary.delete = 1;
    previewChildrenMock.mockResolvedValue({
      rows: [{ path: "old.txt", op: "delete", status: "delete", kind: "file" }],
      total: 1,
      counts: { new: 0, overwrite: 0, delete: 1 },
    });
    render(
      <FluentProvider theme={lightTheme}>
        <ReviewDialog target={{ preview, incoming: false, agent: {
          preview, job_id: "mirror-confirmation", peer_name: "来源电脑", remote_name: "来源项目",
          scope: "整个项目", skipped: 0, expires_at: "2026-12-10T12:00:00Z", direction: "pull", mirror: true,
        } }} onClose={vi.fn()} />
      </FluentProvider>,
    );
    await act(async () => { await Promise.resolve(); });
    expect(screen.getByText(/写入本机项目 Demo/)).toBeInTheDocument();
    const confirm = screen.getByRole("button", { name: "允许一次并申请对端批准" });
    expect(confirm).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "确认移除本机多余内容（1 项）" }));
    expect(confirm).toBeEnabled();
  });

  it("shows the sender's Harness origin and only offers one-time incoming approval", async () => {
    render(
      <FluentProvider theme={lightTheme}>
        <ReviewDialog target={{ preview: { ...makeIncomingJob("waiting"), initiator: "agent" }, incoming: true }} onClose={vi.fn()} />
      </FluentProvider>,
    );
    await act(async () => { await Promise.resolve(); });
    expect(screen.getByText("对端 Harness 请求")).toBeInTheDocument();
    expect(screen.queryByLabelText("以后自动批准此设备同步此项目")).not.toBeInTheDocument();
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: "批准并接收" })); });
    expect(runCommandMock).toHaveBeenCalledWith({ action: "approve", id: "job-1", authorize_sync: false });
  });

  it("clears loading and keeps submit enabled when search filter is cleared before debounce", async () => {
    render(
      <FluentProvider theme={lightTheme}>
        <ReviewDialog target={{ preview: makePreview(), incoming: false }} onClose={vi.fn()} />
      </FluentProvider>,
    );
    await act(async () => {
      await Promise.resolve();
    });
    const submitButton = screen.getByRole("button", { name: "申请对端批准" });
    expect(submitButton).not.toBeDisabled();

    const searchInput = screen.getByPlaceholderText("搜索目录 / 文件，支持 * 通配符");
    await act(async () => {
      fireEvent.change(searchInput, { target: { value: "a" } });
    });
    await act(async () => {
      fireEvent.change(searchInput, { target: { value: "" } });
    });
    expect(screen.getByRole("button", { name: "申请对端批准" })).not.toBeDisabled();
    expect(previewFilesMock).not.toHaveBeenCalled();
  });

  it("disables incoming approval when the job is no longer waiting", async () => {
    render(
      <FluentProvider theme={lightTheme}>
        <ReviewDialog target={{ preview: makeIncomingJob("transferring"), incoming: true }} onClose={vi.fn()} />
      </FluentProvider>,
    );
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByRole("button", { name: "批准并接收" })).toBeDisabled();
  });

  it("does not close or release preview if send command fails", async () => {
    runCommandMock.mockResolvedValueOnce(false);
    const onClose = vi.fn();
    render(
      <FluentProvider theme={lightTheme}>
        <ReviewDialog target={{ preview: makePreview(), incoming: false }} onClose={onClose} />
      </FluentProvider>,
    );
    await act(async () => {
      await Promise.resolve();
    });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "申请对端批准" }));
    });
    expect(runCommandMock).toHaveBeenCalledWith({ action: "send", id: "preview-1", authorize_sync: false });
    expect(onClose).not.toHaveBeenCalled();
    expect(releasePreviewMock).not.toHaveBeenCalled();
  });
});
