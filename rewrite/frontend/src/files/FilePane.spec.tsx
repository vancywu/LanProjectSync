import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { FluentProvider } from "@/ui/fluent";
import { lightTheme } from "@/theme";
import FilePane from "./FilePane";
import type { FileListing } from "@/api";

vi.mock("@/api", () => ({
  shellFileIcon: vi.fn(async () => ""),
}));

function renderPane(side: "local" | "remote", listing: FileListing | null, onUp = vi.fn()) {
  return render(
    <FluentProvider theme={lightTheme}>
      <FilePane
        side={side}
        label={side === "local" ? "本机" : "对端"}
        listing={listing}
        entries={listing?.entries || []}
        selection={[]}
        loading={false}
        error=""
        search=""
        crumbs={[]}
        canWrite={true}
        canBack={false}
        canForward={false}
        onCrumb={vi.fn()}
        onBack={vi.fn()}
        onForward={vi.fn()}
        onUp={onUp}
        onRefresh={vi.fn()}
        onNewFolder={vi.fn()}
        onSelect={vi.fn()}
        onSelectPaths={vi.fn()}
        onOpen={vi.fn()}
        onContextMenu={vi.fn()}
        onDragStart={vi.fn()}
        onDrop={vi.fn()}
        onFolderHover={vi.fn()}
        dropTarget=""
        emptyHint="empty"
      />
    </FluentProvider>,
  );
}

describe("FilePane up button", () => {
  it("enables Up inside a first-level remote folder whose parent is empty string", () => {
    const onUp = vi.fn();
    renderPane("remote", { path: "docs", parent: "", entries: [], truncated: false, read_only: false }, onUp);
    const up = screen.getByRole("button", { name: "上一级" });
    expect(up).not.toBeDisabled();
    fireEvent.click(up);
    expect(onUp).toHaveBeenCalledTimes(1);
  });

  it("disables Up at the remote shared root", () => {
    renderPane("remote", { path: "", parent: "", entries: [], truncated: false, read_only: false });
    expect(screen.getByRole("button", { name: "上一级" })).toBeDisabled();
  });

  it("disables Up at a local drive root", () => {
    renderPane("local", { path: "C:\\", parent: "", entries: [], truncated: false, read_only: false });
    expect(screen.getByRole("button", { name: "上一级" })).toBeDisabled();
  });
});
