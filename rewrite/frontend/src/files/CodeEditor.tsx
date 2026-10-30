import { useEffect, useRef } from "react";
import { EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { basicSetup } from "codemirror";
import { oneDark } from "@codemirror/theme-one-dark";

interface Props {
  value: string;
  readOnly?: boolean;
  dark?: boolean;
  onChange: (value: string) => void;
  onSave?: () => void;
}

/** Thin CodeMirror 6 wrapper: the document is owned by React, the view is imperative. */
export default function CodeEditor({ value, readOnly = false, dark = false, onChange, onSave }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const change = useRef(onChange);
  change.current = onChange;
  const save = useRef(onSave);
  save.current = onSave;
  const initial = useRef(value);

  useEffect(() => {
    if (!host.current) return;
    const state = EditorState.create({
      doc: initial.current,
      extensions: [
        basicSetup,
        dark ? oneDark : [],
        EditorState.readOnly.of(readOnly),
        EditorView.theme({ "&": { height: "100%", fontSize: "13px" }, ".cm-scroller": { fontFamily: "var(--fontFamilyMonospace, Consolas, monospace)" } }),
        EditorView.updateListener.of((update) => { if (update.docChanged) change.current(update.state.doc.toString()); }),
        EditorView.domEventHandlers({ keydown: (event) => { if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") { event.preventDefault(); save.current?.(); return true; } return false; } }),
      ],
    });
    const instance = new EditorView({ state, parent: host.current });
    view.current = instance;
    return () => { instance.destroy(); view.current = null; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dark, readOnly]);

  useEffect(() => {
    const instance = view.current;
    if (!instance || instance.state.doc.toString() === value) return;
    instance.dispatch({ changes: { from: 0, to: instance.state.doc.length, insert: value } });
  }, [value]);

  return <div ref={host} style={{ height: "100%", minHeight: 0, border: "1px solid var(--colorNeutralStroke2)", borderRadius: 6, overflow: "hidden" }} />;
}
