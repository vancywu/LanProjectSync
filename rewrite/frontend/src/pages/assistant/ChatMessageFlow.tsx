import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ReactNode, RefObject } from "react";
import Markdown from "react-markdown";
import type { AssistantView } from "@/api";
import { copyText } from "@/lib/clipboard";
import {
  BrainThinkIcon,
  CheckIcon,
  ChevronDownIcon,
  CopyIcon,
  FileDocIcon,
  RetryIcon,
  RunningWhaleTail,
} from "./icons";
import {
  buildTurnSummaries,
  parseThinkingContent,
  type TurnSummary,
} from "./types";

interface ChatMessageFlowProps {
  messages: AssistantView["messages"];
  isStreaming: boolean;
  isStopped: boolean;
  statusText: string;
  autoExpandThinking: boolean;
  findQuery: string;
  onError: (msg: string) => void;
  onQuoteToDraft: (text: string) => void;
  onEditResend: (text: string) => void;
  onRegenerate: (promptText: string) => void;
  canRegenerate: boolean;
}

function CodeBlock({
  className,
  children,
  onError,
}: {
  className?: string;
  children?: ReactNode;
  onError: (msg: string) => void;
}) {
  const [copied, setCopied] = useState(false);
  const raw = String(children ?? "").replace(/\n$/, "");
  const match = /language-([\w-]+)/.exec(className || "");
  const isBlock = Boolean(match) || raw.includes("\n");

  if (!isBlock) {
    return <code className={className}>{children}</code>;
  }

  const lang = match?.[1] || "text";
  function handleCopy() {
    void copyText(raw)
      .then(() => {
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1600);
      })
      .catch((err) => onError(err instanceof Error ? err.message : String(err)));
  }

  return (
    <div className="dsh-code-card">
      <div className="dsh-code-banner">
        <span className="dsh-code-lang">{lang}</span>
        <button type="button" className="dsh-code-copy" onClick={handleCopy} aria-label="复制代码">
          {copied ? <CheckIcon size={13} /> : <CopyIcon size={13} />}
          <span>{copied ? "已复制" : "复制"}</span>
        </button>
      </div>
      <pre className="dsh-code-pre dsh-scrollable">
        <code className={className}>{raw}</code>
      </pre>
    </div>
  );
}

const ReasoningSection = memo(function ReasoningSection({
  thoughtText,
  streaming,
  autoExpand,
}: {
  thoughtText: string;
  streaming: boolean;
  autoExpand: boolean;
}) {
  const [expanded, setExpanded] = useState(autoExpand);
  const singleLinePreview = useMemo(() => thoughtText.replace(/\s+/g, " ").trim(), [thoughtText]);

  return (
    <div className="dsh-reasoning-root" data-expanded={expanded ? "true" : undefined}>
      <button
        type="button"
        className="dsh-reasoning-header"
        aria-expanded={expanded}
        onClick={() => setExpanded((prev) => !prev)}
      >
        <span className="dsh-reasoning-leading">
          <span className="dsh-reasoning-idle">
            <BrainThinkIcon size={14} />
          </span>
          <span className="dsh-reasoning-chevron">
            <ChevronDownIcon size={12} />
          </span>
        </span>
        <span className="dsh-reasoning-title">
          {streaming ? "深度思考中…" : "思考过程"}
        </span>
        {!expanded && singleLinePreview && (
          <>
            <span className="dsh-reasoning-sep" aria-hidden="true" />
            <span className="dsh-reasoning-summary" data-streaming={streaming ? "true" : undefined}>
              {singleLinePreview}
            </span>
          </>
        )}
      </button>
      {expanded && (
        <div className="dsh-reasoning-body">
          {thoughtText || "…"}
        </div>
      )}
    </div>
  );
});

const AssistantMessageItem = memo(function AssistantMessageItem({
  text,
  isLast,
  isStreaming,
  isStopped,
  statusText,
  autoExpandThinking,
  precedingPrompt,
  canRegenerate,
  onCopy,
  onQuote,
  onRegenerate,
  onError,
}: {
  text: string;
  isLast: boolean;
  isStreaming: boolean;
  isStopped: boolean;
  statusText: string;
  autoExpandThinking: boolean;
  precedingPrompt: string;
  canRegenerate: boolean;
  onCopy: (content: string) => void;
  onQuote: (content: string) => void;
  onRegenerate: (prompt: string) => void;
  onError: (msg: string) => void;
}) {
  const [copied, setCopied] = useState(false);
  const parsed = useMemo(() => parseThinkingContent(text), [text]);
  const copyPayload = parsed.answerText || text;

  function triggerCopy() {
    onCopy(copyPayload);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  }

  return (
    <article
      className={`dsh-assistant-row${isLast ? " is-latest" : ""}`}
      data-role="assistant"
    >
      <div className="dsh-assistant-body">
        {parsed.hasThought && (
          <ReasoningSection
            thoughtText={parsed.thoughtText}
            streaming={isLast && isStreaming && !parsed.thoughtClosed}
            autoExpand={autoExpandThinking}
          />
        )}
        <div className="dsh-markdown">
          <Markdown
            skipHtml
            components={{
              img: ({ alt }) => <span>{String(alt || "")}</span>,
              code: ({ className, children }) => (
                <CodeBlock className={className} onError={onError}>
                  {children}
                </CodeBlock>
              ),
              pre: ({ children }) => <>{children}</>,
              table: ({ children }) => (
                <div className="dsh-table-wrap dsh-scrollable">
                  <table>{children}</table>
                </div>
              ),
            }}
          >
            {parsed.answerText || (parsed.hasThought ? "" : isLast && isStreaming ? "" : "…")}
          </Markdown>
        </div>

        {isLast && isStreaming && (
          <div className="dsh-running-row">
            <RunningWhaleTail className="dsh-running-whale" />
            <span className="dsh-shimmer-text">{statusText || "正在生成…"}</span>
          </div>
        )}

        {isLast && !isStreaming && isStopped && (
          <span className="dsh-stopped-pill">已停止</span>
        )}
      </div>

      {(!isLast || !isStreaming) && text && (
        <div className="dsh-msg-actions">
          <button
            type="button"
            className="dsh-msg-action-btn"
            aria-label="复制"
            onClick={triggerCopy}
          >
            {copied ? <CheckIcon size={14} /> : <CopyIcon size={14} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
          {precedingPrompt && (
            <button
              type="button"
              className="dsh-msg-action-btn"
              disabled={!canRegenerate}
              onClick={() => onRegenerate(precedingPrompt)}
              title="重新生成"
            >
              <RetryIcon size={13} />
              <span>重试</span>
            </button>
          )}
          <button
            type="button"
            className="dsh-msg-action-btn"
            onClick={() => onQuote(copyPayload)}
            title="引用到输入框"
          >
            <span>引用</span>
          </button>
        </div>
      )}
    </article>
  );
});

const UserMessageItem = memo(function UserMessageItem({
  text,
  files,
  isLast,
  onCopy,
  onEditResend,
  onQuote,
  turnRef,
}: {
  text: string;
  files?: string[];
  isLast: boolean;
  onCopy: (content: string) => void;
  onEditResend: (content: string) => void;
  onQuote: (content: string) => void;
  turnRef?: (el: HTMLElement | null) => void;
}) {
  const [copied, setCopied] = useState(false);
  function triggerCopy() {
    onCopy(text);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1600);
  }

  return (
    <article
      ref={turnRef}
      className={`dsh-user-row${isLast ? " is-latest" : ""}`}
      data-role="user"
    >
      <div className="dsh-user-stack">
        {files && files.length > 0 && (
          <div className="dsh-msg-attachments">
            {files.map((name, idx) => (
              <span key={idx} className="dsh-msg-file-chip">
                <FileDocIcon size={16} />
                <span>{name}</span>
              </span>
            ))}
          </div>
        )}
        <div className="dsh-user-bubble">{text}</div>
      </div>
      {text && (
        <div className="dsh-msg-actions">
          <button type="button" className="dsh-msg-action-btn" aria-label="复制" onClick={triggerCopy}>
            {copied ? <CheckIcon size={14} /> : <CopyIcon size={14} />}
            <span>{copied ? "已复制" : "复制"}</span>
          </button>
          <button type="button" className="dsh-msg-action-btn" onClick={() => onEditResend(text)}>
            <span>编辑</span>
          </button>
          <button type="button" className="dsh-msg-action-btn" onClick={() => onQuote(text)}>
            <span>引用</span>
          </button>
        </div>
      )}
    </article>
  );
});

function TurnNavigatorRail({
  turns,
  activeTurn,
  onJumpToTurn,
}: {
  turns: TurnSummary[];
  activeTurn: number;
  onJumpToTurn: (turn: TurnSummary) => void;
}) {
  const [hovered, setHovered] = useState<TurnSummary | null>(null);
  if (turns.length < 2) return null;
  return (
    <nav className="dsh-turn-rail" aria-label="对话轮次导航">
      {turns.map((turn) => (
        <button
          key={turn.turnIndex}
          type="button"
          className="dsh-turn-mark"
          data-active={activeTurn === turn.turnIndex ? "true" : undefined}
          aria-label={`第 ${turn.turnIndex} 轮`}
          onMouseEnter={() => setHovered(turn)}
          onMouseLeave={() => setHovered(null)}
          onFocus={() => setHovered(turn)}
          onBlur={() => setHovered(null)}
          onClick={() => onJumpToTurn(turn)}
        >
          <span className="dsh-turn-tick" />
        </button>
      ))}
      {hovered && (
        <div className="dsh-turn-hovercard" role="tooltip">
          <div className="dsh-turn-hover-prompt">{hovered.promptPreview || `第 ${hovered.turnIndex} 轮`}</div>
          {hovered.responsePreview && <div className="dsh-turn-hover-reply">{hovered.responsePreview}</div>}
        </div>
      )}
    </nav>
  );
}

export default function ChatMessageFlow({
  messages,
  isStreaming,
  isStopped,
  statusText,
  autoExpandThinking,
  findQuery,
  onError,
  onQuoteToDraft,
  onEditResend,
  onRegenerate,
  canRegenerate,
}: ChatMessageFlowProps) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const followTailRef = useRef(true);
  const [showToBottom, setShowToBottom] = useState(false);
  const [activeTurn, setActiveTurn] = useState(1);
  const turnElements = useRef<Map<number, HTMLElement>>(new Map());

  const turns = useMemo(() => buildTurnSummaries(messages), [messages]);

  useEffect(() => {
    const node = scrollRef.current;
    if (node && followTailRef.current) {
      node.scrollTop = node.scrollHeight;
    }
  }, [messages, isStreaming]);

  const handleCopy = useCallback(
    (content: string) => {
      void copyText(content).catch((err) => onError(err instanceof Error ? err.message : String(err)));
    },
    [onError],
  );

  function handleScroll(node: HTMLDivElement) {
    const distance = node.scrollHeight - node.clientHeight - node.scrollTop;
    const atTail = distance < 80;
    followTailRef.current = atTail;
    setShowToBottom(!atTail);

    // Track active turn closest to viewport top.
    const viewTop = node.getBoundingClientRect().top + 80;
    let current = 1;
    for (const turn of turns) {
      const el = turnElements.current.get(turn.userMessageIndex);
      if (el && el.getBoundingClientRect().top <= viewTop) {
        current = turn.turnIndex;
      }
    }
    setActiveTurn(current);
  }

  function scrollToBottom(refNode: RefObject<HTMLDivElement | null>) {
    const node = refNode.current;
    if (!node) return;
    followTailRef.current = true;
    setShowToBottom(false);
    node.scrollTo({ top: node.scrollHeight, behavior: "smooth" });
  }

  function jumpToTurn(turn: TurnSummary) {
    const el = turnElements.current.get(turn.userMessageIndex);
    if (el) {
      followTailRef.current = false;
      setShowToBottom(true);
      el.scrollIntoView({ behavior: "smooth", block: "start" });
      setActiveTurn(turn.turnIndex);
    }
  }

  const q = findQuery.trim().toLowerCase();
  const visibleMessages = useMemo(() => {
    if (!q) return messages.map((msg, idx) => ({ msg, idx }));
    return messages
      .map((msg, idx) => ({ msg, idx }))
      .filter(({ msg }) => msg.text.toLowerCase().includes(q));
  }, [messages, q]);

  return (
    <div className="dsh-chat-frame">
      <TurnNavigatorRail turns={turns} activeTurn={activeTurn} onJumpToTurn={jumpToTurn} />
      <div
        ref={scrollRef}
        className="dsh-chat-scroll dsh-scrollable"
        aria-label="对话记录"
        onScroll={(e) => handleScroll(e.currentTarget)}
      >
        <div className="dsh-chat-column">
          {q && visibleMessages.length === 0 && (
            <div className="dsh-sidebar-empty">当前会话中没有找到包含 “{findQuery}” 的消息</div>
          )}
          {visibleMessages.map(({ msg, idx }) => {
            const isLast = idx === messages.length - 1;
            if (msg.role === "user") {
              return (
                <UserMessageItem
                  key={idx}
                  text={msg.text}
                  files={msg.files}
                  isLast={isLast || idx === messages.length - 2}
                  onCopy={handleCopy}
                  onEditResend={onEditResend}
                  onQuote={onQuoteToDraft}
                  turnRef={(el) => {
                    if (el) turnElements.current.set(idx, el);
                    else turnElements.current.delete(idx);
                  }}
                />
              );
            }
            const preceding = idx > 0 && messages[idx - 1].role === "user" ? messages[idx - 1].text : "";
            return (
              <AssistantMessageItem
                key={idx}
                text={msg.text}
                isLast={isLast}
                isStreaming={isStreaming}
                isStopped={isStopped}
                statusText={statusText}
                autoExpandThinking={autoExpandThinking}
                precedingPrompt={preceding}
                canRegenerate={canRegenerate}
                onCopy={handleCopy}
                onQuote={onQuoteToDraft}
                onRegenerate={onRegenerate}
                onError={onError}
              />
            );
          })}
        </div>
      </div>
      {showToBottom && (
        <button
          type="button"
          className="dsh-to-bottom"
          aria-label="回到底部"
          title="回到底部"
          onClick={() => scrollToBottom(scrollRef)}
        >
          <ChevronDownIcon size={16} />
        </button>
      )}
    </div>
  );
}
