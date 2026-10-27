import { computed, ref } from "vue";

export type EditorSide = "local" | "remote";

export interface EditorFile {
  side: EditorSide;
  path: string;
  name: string;
  content: string;
  original: string;
  hash: string;
  saving: boolean;
}

export interface FileText {
  content: string;
  hash: string;
}

/**
 * 编辑器需要的外部能力。
 *
 * 这些操作在页面里是 api 调用加一行刷新，抽成参数之后，保存/放弃/重读
 * 这套状态机就能脱离页面单独测试——读了再写、写失败要留在编辑态、
 * 保存成功后 hash 必须换成新的，这些都不该靠点界面来验证。
 */
export interface EditorIO {
  read(side: EditorSide, path: string): Promise<FileText>;
  write(side: EditorSide, path: string, content: string, hash: string): Promise<void>;
  writable(side: EditorSide): boolean;
  refresh(side: EditorSide): Promise<void>;
  notify(message: string): void;
  confirm(message: string): boolean;
}

export function useFileEditor(io: EditorIO) {
  const editor = ref<EditorFile | null>(null);
  const dirty = computed(() => !!editor.value && editor.value.content !== editor.value.original);

  async function open(side: EditorSide, entry: { path: string; name: string }) {
    try {
      const file = await io.read(side, entry.path);
      editor.value = {
        side,
        path: entry.path,
        name: entry.name,
        content: file.content,
        original: file.content,
        hash: file.hash,
        saving: false,
      };
    } catch (e) {
      io.notify(String(e));
    }
  }

  function close() {
    if (!editor.value) return;
    if (dirty.value && !io.confirm("放弃未保存的修改？")) return;
    editor.value = null;
  }

  async function save() {
    const current = editor.value;
    if (!current || current.saving) return;
    if (!io.writable(current.side)) {
      io.notify("该共享目录不可写，不能保存");
      return;
    }
    if (current.content === current.original) return;
    current.saving = true;
    try {
      await io.write(current.side, current.path, current.content, current.hash);
      // 写回后重新读一次：对端可能改写了换行或尾随空格，用返回的 hash 续写才安全。
      const file = await io.read(current.side, current.path);
      current.content = file.content;
      current.original = file.content;
      current.hash = file.hash;
      current.saving = false;
      await io.refresh(current.side);
    } catch (e) {
      current.saving = false;
      io.notify(String(e));
    }
  }

  return { editor, dirty, open, close, save };
}
