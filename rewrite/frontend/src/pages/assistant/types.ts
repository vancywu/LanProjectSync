import type { AssistantView } from "@/api";

export type EffortLevel = "none" | "minimal" | "low" | "medium" | "high" | "xhigh" | "max";

export type FontSizeOption = 13 | 14 | 15 | 16;
export type ColumnWidthMode = "standard" | "wide";
export type SendShortcutMode = "enter" | "ctrl-enter";
export type SessionGroupMode = "workspace" | "flat";
export type SessionFilterMode = "all" | "pinned" | "archived";

export interface AssistantPreferences {
  sidebarWidth: number;
  sidebarCollapsed: boolean;
  inspectorOpen: boolean;
  fontSize: FontSizeOption;
  columnWidth: ColumnWidthMode;
  sendShortcut: SendShortcutMode;
  autoExpandThinking: boolean;
  groupMode: SessionGroupMode;
  filterMode: SessionFilterMode;
}

export interface SessionMetadata {
  customTitle?: string;
  pinned?: boolean;
  archived?: boolean;
  updatedAt?: number;
  projectId?: string;
  model?: string;
}

export type SessionMetadataMap = Record<string, SessionMetadata>;

export interface ParsedAssistantText {
  hasThought: boolean;
  thoughtText: string;
  thoughtClosed: boolean;
  answerText: string;
}

export interface TurnSummary {
  turnIndex: number;
  userMessageIndex: number;
  assistantMessageIndex: number | null;
  promptPreview: string;
  responsePreview: string;
}

export interface SlashCommandItem {
  id: string;
  command: string;
  label: string;
  description: string;
  disabled?: boolean;
}

export const EFFORT_LABELS: Record<string, string> = {
  none: "关闭",
  minimal: "最低",
  low: "低",
  medium: "中",
  high: "高",
  xhigh: "很高",
  max: "最高",
};

export const DEFAULT_PREFERENCES: AssistantPreferences = {
  sidebarWidth: 260,
  sidebarCollapsed: false,
  inspectorOpen: false,
  fontSize: 14,
  columnWidth: "standard",
  sendShortcut: "enter",
  autoExpandThinking: false,
  groupMode: "workspace",
  filterMode: "all",
};

export const PREFERENCES_STORAGE_KEY = "gs.assistant.dsh.prefs.v1";
export const SESSION_META_STORAGE_KEY = "gs.assistant.dsh.sessions.v1";

export function loadPreferences(): AssistantPreferences {
  try {
    const raw = localStorage.getItem(PREFERENCES_STORAGE_KEY);
    if (!raw) return DEFAULT_PREFERENCES;
    const parsed = JSON.parse(raw) as Partial<AssistantPreferences>;
    return {
      sidebarWidth: typeof parsed.sidebarWidth === "number" ? Math.min(420, Math.max(200, parsed.sidebarWidth)) : 260,
      sidebarCollapsed: parsed.sidebarCollapsed === true,
      inspectorOpen: parsed.inspectorOpen === true,
      fontSize: parsed.fontSize === 13 || parsed.fontSize === 14 || parsed.fontSize === 15 || parsed.fontSize === 16 ? parsed.fontSize : 14,
      columnWidth: parsed.columnWidth === "wide" ? "wide" : "standard",
      sendShortcut: parsed.sendShortcut === "ctrl-enter" ? "ctrl-enter" : "enter",
      autoExpandThinking: parsed.autoExpandThinking === true,
      groupMode: parsed.groupMode === "flat" ? "flat" : "workspace",
      filterMode: parsed.filterMode === "pinned" || parsed.filterMode === "archived" ? parsed.filterMode : "all",
    };
  } catch {
    return DEFAULT_PREFERENCES;
  }
}

export function savePreferences(prefs: AssistantPreferences): void {
  try {
    localStorage.setItem(PREFERENCES_STORAGE_KEY, JSON.stringify(prefs));
  } catch {
    // Ignore storage quota errors in restricted environments.
  }
}

export function loadSessionMetadata(): SessionMetadataMap {
  try {
    const raw = localStorage.getItem(SESSION_META_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as SessionMetadataMap;
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

export function saveSessionMetadata(meta: SessionMetadataMap): void {
  try {
    localStorage.setItem(SESSION_META_STORAGE_KEY, JSON.stringify(meta));
  } catch {
    // Ignore storage quota errors.
  }
}

const THINK_TAG_NAMES = ["think", "thinking", "thought", "reasoning", "analysis", "scratchpad", "draft"] as const;
const INTERNAL_PREFIX_TAGS = [...THINK_TAG_NAMES, "web-search"];

function isPartialInternalTagPrefix(s: string): boolean {
  if (!s.startsWith("<") || s.includes(">")) return false;
  const body = s.slice(1).toLowerCase();
  if (!body) return true;
  if (body.startsWith("/")) {
    const closeName = body.slice(1);
    return INTERNAL_PREFIX_TAGS.some((tag) => tag.startsWith(closeName));
  }
  const tagPart = body.split(/[\s>/]/, 1)[0];
  return INTERNAL_PREFIX_TAGS.some((tag) => tag.startsWith(tagPart) || tagPart.startsWith(tag));
}

function stripTrailingPartialTag(s: string): string {
  const lastLt = s.lastIndexOf("<");
  if (lastLt < 0) return s;
  const tail = s.slice(lastLt);
  if (tail.includes(">")) return s;
  return isPartialInternalTagPrefix(tail) ? s.slice(0, lastLt) : s;
}

export function parseThinkingContent(text: string): ParsedAssistantText {
  const invisible = /^[\s\u200b-\u200d\u2060\ufeff]+/;
  const strippedInvisible = text.replace(/[\u200b-\u200d\u2060\ufeff]/g, "");

  const tagUnion = THINK_TAG_NAMES.join("|");
  const toolMarkup = "<[｜|]{1,2}DSML[｜|]{1,2}\\s*(?:tool_calls|calls)\\b[\\s\\S]*?(?:</[｜|]{1,2}DSML[｜|]{1,2}\\s*(?:tool_calls|calls)>|$)";
  const tagRegex = new RegExp(
    toolMarkup + "|" +
    "(```[\\s\\S]*?```|~~~[\\s\\S]*?~~~)|<web-search\\b[^>]*>[\\s\\S]*?<\\/web-search>|<(" +
      tagUnion +
      ")\\b[^>]*>([\\s\\S]*?)<\\/\\2>",
    "gi",
  );

  const thoughts: string[] = [];
  let answer = strippedInvisible.replace(tagRegex, (full, fence: string | undefined, _tagName: string | undefined, inner: string | undefined) => {
    if (fence) return fence;
    if (full.startsWith("<｜") || full.startsWith("<|")) {
      return "\n\n本段工具指令未执行，已完成的操作可在工具记录中查看。\n\n";
    }
    if (typeof inner === "string") {
      const cleanedThought = inner.trim();
      if (cleanedThought) thoughts.push(cleanedThought);
    }
    return "";
  });

  // Handle an unclosed trailing opening thinking/web-search tag outside code fences.
  let thoughtClosed = true;
  const fenceCount = (answer.match(/^(?:```|~~~)/gm) || []).length;
  const inOpenFence = fenceCount % 2 === 1;
  if (!inOpenFence) {
    let lastFenceEnd = 0;
    const closedFenceRe = /```[\s\S]*?```|~~~[\s\S]*?~~~/g;
    let fm: RegExpExecArray | null;
    while ((fm = closedFenceRe.exec(answer)) !== null) {
      lastFenceEnd = fm.index + fm[0].length;
    }
    const tail = answer.slice(lastFenceEnd);
    const prefix = answer.slice(0, lastFenceEnd);
    const openThinkMatch = new RegExp("<(" + tagUnion + ")\\b[^>]*>([\\s\\S]*)$", "i").exec(tail);
    if (openThinkMatch && openThinkMatch.index !== undefined) {
      const rawThought = stripTrailingPartialTag(openThinkMatch[2]).trimStart();
      if (rawThought) thoughts.push(rawThought);
      answer = prefix + tail.slice(0, openThinkMatch.index);
      thoughtClosed = false;
    } else {
      const openWebSearch = /<web-search\b[^>]*>[\s\S]*$/i.exec(tail);
      if (openWebSearch && openWebSearch.index !== undefined) {
        answer = prefix + tail.slice(0, openWebSearch.index);
      } else {
        const trimmedAnswer = tail.replace(invisible, "");
        if (!prefix && isPartialInternalTagPrefix(trimmedAnswer)) {
          answer = "";
          thoughtClosed = false;
        } else {
          answer = prefix + stripTrailingPartialTag(tail);
        }
      }
    }
  }

  const thoughtText = thoughts.join("\n\n").trim();
  const answerText = answer.replace(invisible, "");
  return {
    hasThought: thoughts.length > 0 || !thoughtClosed,
    thoughtText,
    thoughtClosed,
    answerText,
  };
}

export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

export function fileExtension(name: string): string {
  const idx = name.lastIndexOf(".");
  if (idx <= 0 || idx === name.length - 1) return "FILE";
  return name.slice(idx + 1).toUpperCase().slice(0, 6);
}

export function estimateTokens(messages: AssistantView["messages"]): number {
  let chars = 0;
  for (const m of messages) {
    chars += m.text.length;
  }
  // Approximate mixed CJK/Latin token density (~1.8 chars per token).
  return Math.ceil(chars / 1.8);
}

export function buildTurnSummaries(messages: AssistantView["messages"]): TurnSummary[] {
  const turns: TurnSummary[] = [];
  for (let i = 0; i < messages.length; i++) {
    if (messages[i].role !== "user") continue;
    const next = messages[i + 1];
    const hasReply = next && next.role === "assistant";
    const parsed = hasReply ? parseThinkingContent(next.text) : null;
    const responseRaw = parsed ? (parsed.answerText || parsed.thoughtText) : "";
    turns.push({
      turnIndex: turns.length + 1,
      userMessageIndex: i,
      assistantMessageIndex: hasReply ? i + 1 : null,
      promptPreview: messages[i].text.replace(/\s+/g, " ").trim().slice(0, 120),
      responsePreview: responseRaw.replace(/\s+/g, " ").trim().slice(0, 140),
    });
  }
  return turns;
}

export function formatClockTime(ts?: number): string {
  if (!ts) return "";
  try {
    return new Date(ts).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
  } catch {
    return "";
  }
}

export function buildMarkdownTranscript(
  title: string,
  modelLabel: string,
  projectLabel: string,
  messages: AssistantView["messages"],
): string {
  const lines: string[] = [
    `# ${title || "智能助手对话"}`,
    "",
    `- 工作区：${projectLabel || "网页对话"}`,
    `- 模型：${modelLabel || "默认"}`,
    `- 导出时间：${new Date().toLocaleString("zh-CN")}`,
    "",
    "---",
    "",
  ];
  for (const msg of messages) {
    if (msg.role === "user") {
      lines.push("## 用户", "");
      if (msg.files?.length) {
        lines.push(`> 附件：${msg.files.join(", ")}`, "");
      }
      lines.push(msg.text, "");
    } else {
      const parsed = parseThinkingContent(msg.text);
      lines.push("## 助手", "");
      if (parsed.hasThought && parsed.thoughtText) {
        lines.push("<details>", "<summary>思考过程</summary>", "", parsed.thoughtText, "", "</details>", "");
      }
      if (parsed.answerText) {
        lines.push(parsed.answerText, "");
      }
    }
  }
  return lines.join("\n");
}

export function formatApprovalDetail(detail: string): string {
  const trimmed = detail.trim();
  if (!trimmed) return "";
  try {
    const parsed = JSON.parse(trimmed);
    return JSON.stringify(parsed, null, 2);
  } catch {
    return detail;
  }
}

export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
