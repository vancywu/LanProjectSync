import { useEffect, useRef } from "react";
import { EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { basicSetup } from "codemirror";
import { oneDark } from "@codemirror/theme-one-dark";
import { tokens } from "@/ui/fluent";

interface Props {
  value: string;
  readOnly?: boolean;
  dark?: boolean;
  onChange: (value: string) => void;
  onSave?: () => void;
}

/** Thin CodeMirror 6 wrapper: preserves live document text across theme/readOnly rebuilds. */
export default function CodeEditor({ value, readOnly = false, dark = false, onChange, onSave }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const change = useRef(onChange);
  change.current = onChange;
  const save = useRef(onSave);
  save.current = onSave;
  const latestDoc = useRef(value);
  const lineBreak = useRef(value.includes("\r\n") ? "\r\n" : "\n");

  useEffect(() => {
    if (!host.current) return;
    const state = EditorState.create({
      doc: latestDoc.current,
      extensions: [
        basicSetup,
        dark ? oneDark : [],
        EditorState.readOnly.of(readOnly),
        EditorView.theme({
          "&": { height: "100%", fontSize: "15px", lineHeight: "1.6" },
          ".cm-scroller": { fontFamily: "var(--fontFamilyMonospace, 'Cascadia Mono', Consolas, 'Microsoft YaHei UI', monospace)" },
        }),
        EditorView.updateListener.of((update) => {
          if (!update.docChanged) return;
          const nextText = update.state.doc.sliceString(0, update.state.doc.length, lineBreak.current);
          latestDoc.current = nextText;
          change.current(nextText);
        }),
        EditorView.domEventHandlers({
          keydown: (event) => {
            if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
              event.preventDefault();
              save.current?.();
              return true;
            }
            return false;
          },
        }),
      ],
    });
    const instance = new EditorView({ state, parent: host.current });
    view.current = instance;
    return () => {
      latestDoc.current = instance.state.doc.sliceString(0, instance.state.doc.length, lineBreak.current);
      instance.destroy();
      view.current = null;
    };
  }, [dark, readOnly]);

  useEffect(() => {
    latestDoc.current = value;
    const instance = view.current;
    if (!instance || instance.state.doc.sliceString(0, instance.state.doc.length, lineBreak.current) === value) return;
    instance.dispatch({ changes: { from: 0, to: instance.state.doc.length, insert: value } });
  }, [value]);

  return (
    <div
      ref={host}
      style={{
        height: "100%",
        minHeight: 0,
        border: "1px solid " + tokens.colorNeutralStroke2,
        borderRadius: "10px",
        overflow: "hidden",
      }}
    />
  );
}
