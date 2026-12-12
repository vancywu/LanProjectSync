import { describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import { EditorView } from "@codemirror/view";
import CodeEditor from "./CodeEditor";

describe("CodeEditor", () => {
  it("emits CRLF edits when the opened file uses CRLF", () => {
    const onChange = vi.fn();
    const { container } = render(<CodeEditor value={"first\r\nsecond\r\n"} onChange={onChange} />);
    const view = EditorView.findFromDOM(container.querySelector(".cm-editor") as HTMLElement)!;
    view.dispatch({ changes: { from: 0, to: 5, insert: "updated\nnew" } });
    expect(onChange).toHaveBeenLastCalledWith("updated\r\nnew\r\nsecond\r\n");
  });

  it("preserves live edits across dark/readOnly rebuilds", () => {
    const onChange = vi.fn();
    const { container, rerender } = render(
      <CodeEditor value="initial" dark={false} readOnly={false} onChange={onChange} />,
    );
    const cmDom = container.querySelector(".cm-editor");
    expect(cmDom).not.toBeNull();
    const view = EditorView.findFromDOM(cmDom as HTMLElement);
    expect(view).not.toBeNull();

    view!.dispatch({ changes: { from: 0, to: view!.state.doc.length, insert: "edited live" } });
    expect(onChange).toHaveBeenCalledWith("edited live");

    rerender(<CodeEditor value="edited live" dark={true} readOnly={false} onChange={onChange} />);
    const rebuiltDom = container.querySelector(".cm-editor");
    const rebuiltView = EditorView.findFromDOM(rebuiltDom as HTMLElement);
    expect(rebuiltView?.state.doc.toString()).toBe("edited live");
  });
});
