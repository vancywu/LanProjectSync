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
