import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";

const { mockUseAppState, openHostedViewMock } = vi.hoisted(() => ({
  mockUseAppState: vi.fn(),
  openHostedViewMock: vi.fn(async () => "term-1"),
}));

vi.mock("@/app/state", () => ({
  useAppState: mockUseAppState,
}));

vi.mock("@/terminal/store", () => ({
  openHostedView: openHostedViewMock,
}));

vi.mock("@/ui/AppDialog", () => ({
  default: ({ open, title, children, footer }: { open: boolean; title?: unknown; children?: unknown; footer?: unknown }) => (
    open ? <div role="dialog"><div>{title as never}</div><div>{children as never}</div><div>{footer as never}</div></div> : null
  ),
}));

import HostedTerminalsDialog from "./HostedTerminalsDialog";

describe("HostedTerminalsDialog", () => {
  it("opens hosted session view and invokes onView callback to switch route", () => {
    mockUseAppState.mockReturnValue({
      terminal: {
        supported: true,
        persistent: true,
        requests: [],
        grants: [],
        sessions: [
          {
            id: "sess-1",
            name: "测试终端",
            project: "proj",
            dir: "src",
            shell: "powershell",
            cols: 80,
            rows: 24,
            state: "running",
            persistent: true,
          },
        ],
      },
    });
    const onClose = vi.fn();
    const onView = vi.fn();

    render(
      <FluentProvider theme={lightTheme}>
        <HostedTerminalsDialog open={true} onClose={onClose} onView={onView} />
      </FluentProvider>,
    );

    expect(screen.getByText("独立后台托管 · 更新不中断")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "查看" }));
    expect(openHostedViewMock).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onView).toHaveBeenCalledTimes(1);
  });
});
