import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";

const { actionMock } = vi.hoisted(() => ({
  actionMock: vi.fn(async () => ({})),
}));

vi.mock("@/api", () => ({
  action: actionMock,
}));

vi.mock("@/app/AppProvider", () => ({
  useShell: () => ({ mode: "light", toggleMode: vi.fn(), ask: vi.fn(), notify: vi.fn() }),
}));

vi.mock("@/ui/AppDialog", () => ({
  default: ({ open, title, badge, children, footer }: { open: boolean; title?: unknown; badge?: unknown; children?: unknown; footer?: unknown }) => (
    open ? <div role="dialog"><div>{title as never}{badge as never}</div><div>{children as never}</div><div>{footer as never}</div></div> : null
  ),
}));

import ProjectDialog from "./ProjectDialog";

describe("ProjectDialog", () => {
  it("preserves multiline draft text while editing and parses rules on save", () => {
    const onClose = vi.fn();
    render(
      <FluentProvider theme={lightTheme}>
        <ProjectDialog
          project={{ id: "proj-1", name: "论文", path: "D:\\paper", excludes: ["*.log"], file_write: false }}
          onClose={onClose}
        />
      </FluentProvider>,
    );

    const textarea = document.querySelector("textarea") as HTMLTextAreaElement;
    expect(textarea).not.toBeNull();

    fireEvent.change(textarea, { target: { value: "*.log\ndist/\n  \n" } });
    expect(textarea.value).toBe("*.log\ndist/\n  \n");

    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(actionMock).toHaveBeenCalledWith({
      action: "project-settings",
      id: "proj-1",
      name: "论文",
      file_write: false,
      rules: ["*.log", "dist/"],
    });
  });
});
