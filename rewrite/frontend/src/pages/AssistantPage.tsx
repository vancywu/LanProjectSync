import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { assistantCommand, assistantState, onAssistantChanged } from "@/api";
import type { AssistantCommand, AssistantFile, AssistantView } from "@/api";
import { useAppSelector } from "@/app/state";
import { copyText } from "@/lib/clipboard";
import { Spinner } from "@/ui/fluent";
import AssistantSidebar from "./assistant/AssistantSidebar";
import AuthScreen from "./assistant/AuthScreen";
import ChatMessageFlow from "./assistant/ChatMessageFlow";
import ComposerBar, { WorkspaceChipRow } from "./assistant/ComposerBar";
import SessionInspector from "./assistant/SessionInspector";
import SettingsModal from "./assistant/SettingsModal";
import {
  CloseIcon,
  DownloadIcon,
  DropFileIllustration,
  HarnessLogo,
  NewChatIcon,
  PanelLeftIcon,
  PanelRightIcon,
  SearchIcon,
} from "./assistant/icons";
import {
  buildMarkdownTranscript,
  errorText,
  loadPreferences,
  loadSessionMetadata,
  savePreferences,
  saveSessionMetadata,
  type AssistantPreferences,
  type SessionMetadata,
  type SessionMetadataMap,
} from "./assistant/types";
import "./assistant/dsh.css";

function encodeFile(file: File): Promise<AssistantFile> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve({ name: file.name, data: String(reader.result) });
    reader.onerror = () => reject(new Error(`无法读取附件 ${file.name}`));
    reader.readAsDataURL(file);
  });
}

const HERO_WEB_SUGGESTIONS = [
  "总结这段技术文档的核心要点",
  "帮我设计一个清晰的代码重构方案",
  "分析这个报错的原因并给出修复步骤",
];

const HERO_PROJECT_SUGGESTIONS = [
  "梳理当前项目的目录结构与核心入口",
  "检查当前模块中潜在的边界条件问题",
  "总结最近一次改动并给出验证清单",
];

export default function AssistantPage({
  confirmationJobId,
  onReviewTransfer,
}: { confirmationJobId?: string; onReviewTransfer?: () => void } = {}) {
  const projects = useAppSelector((state) => state.projects);
  const [view, setView] = useState<AssistantView>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  // Login form state
  const [account, setAccount] = useState("");
  const [password, setPassword] = useState("");
  const [proxy, setProxy] = useState("");

  // Conversation & composer state
  const [model, setModel] = useState("");
  const [draftProject, setProject] = useState("");
  const [draft, setDraft] = useState("");
  const [effort, setEffort] = useState("");
  const [thinking, setThinking] = useState(true);
  const [analysisOnly, setAnalysisOnly] = useState(false);
  const [files, setFiles] = useState<File[]>([]);
  const [dragging, setDragging] = useState(false);
  const [encoding, setEncoding] = useState(false);

  // Workbench UI preferences & local session metadata
  const [prefs, setPrefs] = useState<AssistantPreferences>(loadPreferences);
  const [sessionMeta, setSessionMeta] = useState<SessionMetadataMap>(loadSessionMetadata);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [webLoginOpen, setWebLoginOpen] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState("");
  const [animatingSidebar, setAnimatingSidebar] = useState(false);

  const sequence = useRef(0);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const findInputRef = useRef<HTMLInputElement>(null);

  const updatePrefs = useCallback((patch: Partial<AssistantPreferences>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      savePreferences(next);
      return next;
    });
  }, []);

  const updateSessionMeta = useCallback((id: string, patch: Partial<SessionMetadata>) => {
    setSessionMeta((prev) => {
      const next = { ...prev, [id]: { ...prev[id], ...patch } };
      saveSessionMetadata(next);
      return next;
    });
  }, []);

  const reload = useCallback(async () => {
    const call = ++sequence.current;
    try {
      const state = await assistantState();
      if (call === sequence.current) {
        setView(state);
        if (!state.error && state.operation === "send") {
          setError("");
        }
      }
    } catch (e) {
      if (call === sequence.current) setError(errorText(e));
    }
  }, []);

  useEffect(() => {
    const unsubscribe = onAssistantChanged(() => void reload());
    void reload();
    return () => {
      unsubscribe();
      sequence.current++;
    };
  }, [reload]);

  useEffect(() => {
    if (view?.signedIn) setWebLoginOpen(false);
  }, [view?.signedIn]);

  // Keep local project selection synced when resuming or opening a session.
  useEffect(() => {
    if (!view?.conversationId) return;
    const matched = view.projectId;
    if (view.messages.length > 0 || view.model) {
      setSessionMeta((prev) => {
        const existing = prev[view.conversationId!];
        if (existing?.projectId === matched && existing?.model === view.model) return prev;
        const next = {
          ...prev,
          [view.conversationId!]: {
            ...existing,
            projectId: matched,
            model: view.model || existing?.model,
            updatedAt: Date.now(),
          },
        };
        saveSessionMetadata(next);
        return next;
      });
    }
  }, [view?.conversationId, view?.projectId, view?.model, view?.messages.length]);

  const command = useCallback(async (input: AssistantCommand) => {
    setPending(true);
    setError("");
    try {
      await assistantCommand(input);
      await reload();
      return true;
    } catch (e) {
      setError(errorText(e));
      return false;
    } finally {
      setPending(false);
    }
  }, [reload]);

  function signIn(event: FormEvent) {
    event.preventDefault();
    void command({ action: "login", account, password, proxy });
    setPassword("");
  }

  const changeConversation = useCallback(
    async (action: Extract<AssistantCommand, { action: "open" | "resume" }>, preserveDraft = false) => {
      if (!(await command(action))) return;
      if (!preserveDraft) {
        setDraft("");
        setFiles([]);
        setEffort("");
        setThinking(true);
      }
      setFindOpen(false);
      setFindQuery("");
      if (action.action === "resume") setModel("");
      window.setTimeout(() => textareaRef.current?.focus(), 40);
    },
    [command],
  );

  const busy = pending || encoding || !!view?.operation;
  const project = view?.model ? view.projectId : draftProject;
  const workbenchReady = view?.signedIn || !!view?.deepSeekModel || !!view?.conversations?.length;
  const directModel = view?.signedIn ? undefined : view?.deepSeekModel;
  const modelList = directModel && project ? [{ value: directModel, label: directModel, attr: undefined }] : view?.models || [];
  const selectedModel = view?.signedIn
    ? (modelList.some((item) => item.value === model) ? model : view.model || view.defaultModel)
    : (project ? directModel || "" : "");
  const canSwitch = !!view?.signedIn && !!view.model && !!selectedModel && view.model !== selectedModel;
  const capabilities = modelList.find((item) => item.value === selectedModel)?.attr?.capabilities;
  const efforts = capabilities?.reasoningEfforts || [];
  const activeEffort =
    efforts.includes(effort)
      ? effort
      : efforts.find((value) => value === capabilities?.defaultReasoningEffort) || efforts[0] || "";
  const acceptsFiles = Boolean(capabilities?.anyFile || capabilities?.imageInput);

  function addFiles(incoming: FileList | readonly File[]) {
    if (busy || !incoming.length) return;
    const next = [...files, ...Array.from(incoming)];
    if (!acceptsFiles || next.some((file) => !capabilities?.anyFile && !file.type.startsWith("image/"))) {
      setError(acceptsFiles ? "当前模型仅支持图片附件" : "当前模型不支持附件");
      return;
    }
    if (
      next.length > 5 ||
      next.reduce((size, file) => size + file.size, 0) > 8 * 1024 * 1024 ||
      next.some((file) => !file.size)
    ) {
      setError("每条消息可添加最多 5 个非空文件，合计不超过 8 MiB");
      return;
    }
    setError("");
    setFiles(next);
  }

  async function sendText(overrideText?: string, event?: FormEvent, continuing = false) {
    event?.preventDefault();
    const body = overrideText !== undefined ? overrideText : draft;
    const filesToSend = continuing || overrideText !== undefined ? [] : files;
    if (busy || canSwitch || !selectedModel || (!continuing && !body.trim() && !filesToSend.length)) return;
    setEncoding(true);
    try {
      const attachments = await Promise.all(filesToSend.map(encodeFile));
      if (!view?.model && !(await command({ action: "open", model: selectedModel, project }))) return;
      const options = {
        ...(project && view?.deepSeekModel && analysisOnly ? { analysisOnly: true } : {}),
        ...(activeEffort
          ? { reasoningEffort: activeEffort, thinking: activeEffort !== "none" }
          : capabilities?.thinking
            ? { thinking }
            : {}),
      };
      if (await command(continuing
        ? { action: "continue-project", ...options }
        : { action: "send", text: body, ...options, ...(attachments.length ? { files: attachments } : {}) })) {
        if (!continuing && overrideText === undefined) {
          setDraft("");
          setFiles([]);
        }
      }
    } catch (e) {
      setError(errorText(e));
    } finally {
      setEncoding(false);
    }
  }

  function handleSelectProject(nextProjectId: string) {
    if (busy || nextProjectId === project) return;
    if (view?.model) {
      void changeConversation({ action: "open", model: selectedModel, project: nextProjectId }, true);
      return;
    }
    setProject(nextProjectId);
  }

  async function handleDeleteConversation(id: string) {
    if (!(await command({ action: "delete", conversationId: id }))) return;
    setSessionMeta((prev) => {
      if (!(id in prev)) return prev;
      const next = { ...prev };
      delete next[id];
      saveSessionMetadata(next);
      return next;
    });
    if (id === view?.conversationId) {
      setDraft("");
      setFiles([]);
      setFindOpen(false);
      setFindQuery("");
    }
  }

  function toggleSidebar() {
    setAnimatingSidebar(true);
    updatePrefs({ sidebarCollapsed: !prefs.sidebarCollapsed });
    window.setTimeout(() => setAnimatingSidebar(false), 300);
  }

  const activeConv = view?.conversations?.find((c) => c.id === view.conversationId);
  const currentTitle = (view?.conversationId && sessionMeta[view.conversationId]?.customTitle) || activeConv?.title || "新对话";
  const currentProjectName = view?.model ? view.project : projects.find((p) => p.id === project)?.name || "";
  const selectedModelLabel = modelList.find((m) => m.value === (view?.model || selectedModel))?.label || view?.model || selectedModel;
  const activeModelLabel = project && view?.signedIn && view.deepSeekModel
    ? `${selectedModelLabel} 规划 · ${view.deepSeekModel} 执行`
    : selectedModelLabel;

  function exportMarkdown() {
    if (!view || view.messages.length === 0) return;
    const md = buildMarkdownTranscript(currentTitle, activeModelLabel, currentProjectName, view.messages);
    const blob = new Blob([md], { type: "text/markdown;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${(currentTitle || "conversation").replace(/[\\/:*?"<>|]/g, "_")}.md`;
    link.click();
    URL.revokeObjectURL(url);
  }

  function copyTranscript() {
    if (!view || view.messages.length === 0) return;
    const md = buildMarkdownTranscript(currentTitle, activeModelLabel, currentProjectName, view.messages);
    void copyText(md).catch((e) => setError(errorText(e)));
  }

  // Global workbench shortcuts
  useEffect(() => {
    if (!workbenchReady || (!view?.signedIn && webLoginOpen)) return;
    function onKeyDown(e: KeyboardEvent) {
      if (e.altKey && !e.ctrlKey && !e.metaKey && e.key.toLowerCase() === "n") {
        e.preventDefault();
        if (!busy && selectedModel) {
          void changeConversation({ action: "open", model: selectedModel, project });
        }
      } else if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === "b") {
        e.preventDefault();
        setAnimatingSidebar(true);
        updatePrefs({ sidebarCollapsed: !prefs.sidebarCollapsed });
        window.setTimeout(() => setAnimatingSidebar(false), 300);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f" && (view?.messages.length ?? 0) > 0) {
        e.preventDefault();
        setFindOpen(true);
        window.setTimeout(() => findInputRef.current?.focus(), 30);
      } else if (e.key === "Escape") {
        if (findOpen) {
          setFindOpen(false);
          setFindQuery("");
        } else if (view?.operation === "send") {
          void command({ action: "stop" });
        }
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [
    view?.signedIn,
    workbenchReady,
    webLoginOpen,
    view?.messages.length,
    view?.operation,
    busy,
    selectedModel,
    project,
    prefs.sidebarCollapsed,
    findOpen,
    changeConversation,
    command,
    updatePrefs,
  ]);

  const operations: Record<string, string> = { send: "正在生成…", model: "正在切换模型…", mcp: "正在检查桌面 MCP…" };
  const statusText = view?.approval
    ? "等待操作确认"
    : view?.status || (view?.operation && operations[view.operation]) || "";

  if (!view) {
    return (
      <div className="dsh-root" style={{ display: "grid", placeItems: "center" }}>
        {error ? (
          <div className="dsh-error-banner" role="alert">{error}</div>
        ) : (
          <Spinner label="正在打开智能助手…" />
        )}
      </div>
    );
  }

  const settings = (
    <SettingsModal
      open={settingsOpen}
      prefs={prefs}
      onUpdatePrefs={updatePrefs}
      onClose={() => setSettingsOpen(false)}
      deepSeekModel={view.deepSeekModel}
      busy={busy}
      error={error}
      onConfigureDeepSeek={async (apiKey) => {
        const saved = await command({ action: "configure-deepseek", apiKey });
        if (saved && apiKey && !view.signedIn) {
          setSettingsOpen(false);
          setWebLoginOpen(false);
        }
        return saved;
      }}
    />
  );

  if (!workbenchReady || (!view.signedIn && webLoginOpen)) {
    return (
      <AuthScreen
        account={account}
        password={password}
        proxy={proxy}
        busy={busy}
        loggingIn={view.operation === "login"}
        error={error || view.error || view.storageError || ""}
        onAccountChange={setAccount}
        onPasswordChange={setPassword}
        onProxyChange={setProxy}
        onSubmit={signIn}
        onCancelLogin={() => void command({ action: "stop" })}
        onOpenSettings={() => setSettingsOpen(true)}
        onReturnToWorkbench={workbenchReady ? () => setWebLoginOpen(false) : undefined}
      >
        {settings}
      </AuthScreen>
    );
  }

  const isHero = view.messages.length === 0;
  const sidebarTrack = prefs.sidebarCollapsed ? "56px" : `${prefs.sidebarWidth}px`;
  const suggestions = project ? HERO_PROJECT_SUGGESTIONS : HERO_WEB_SUGGESTIONS;

  return (
    <section
      className="dsh-root"
      aria-label="智能助手"
      data-font-size={String(prefs.fontSize)}
      data-column-width={prefs.columnWidth}
      onDragOver={(event) => {
        if (event.dataTransfer.types.includes("Files")) {
          event.preventDefault();
          setDragging(true);
        }
      }}
      onDragLeave={(event) => {
        if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) {
          setDragging(false);
        }
      }}
      onDrop={(event) => {
        event.preventDefault();
        setDragging(false);
        addFiles(event.dataTransfer.files);
      }}
    >
      <div
        className="dsh-frame"
        data-animating={animatingSidebar ? "true" : undefined}
        style={{ gridTemplateColumns: `${sidebarTrack} minmax(0, 1fr)` }}
      >
        <AssistantSidebar
          view={view}
          projects={projects}
          selectedModel={selectedModel}
          activeProjectId={project}
          busy={busy}
          prefs={prefs}
          sessionMeta={sessionMeta}
          onToggleCollapse={toggleSidebar}
          onResizeWidth={(w) => updatePrefs({ sidebarWidth: w })}
          onNewConversation={(targetProjectId) => {
            const nextProj = targetProjectId !== undefined ? targetProjectId : project;
            if (targetProjectId !== undefined) setProject(targetProjectId);
            const nextModel = selectedModel || (nextProj ? directModel : "");
            if (nextModel) void changeConversation({ action: "open", model: nextModel, project: nextProj });
          }}
          onResumeConversation={(id) => void changeConversation({ action: "resume", conversationId: id })}
          onDeleteConversation={(id) => void handleDeleteConversation(id)}
          onUpdatePrefs={updatePrefs}
          onUpdateSessionMeta={updateSessionMeta}
          onOpenSettings={() => setSettingsOpen(true)}
          onLogout={() => void command({ action: "logout" })}
          onWebLogin={() => setWebLoginOpen(true)}
        />

        <div className="dsh-center-col">
          <div className="dsh-main-panel">
            {/* Persistent Conversation Header */}
            <header className="dsh-header" data-blank={isHero ? "true" : undefined}>
              <div className="dsh-header-leading">
                {prefs.sidebarCollapsed && (
                  <>
                    <button
                      type="button"
                      className="dsh-icon-btn"
                      aria-label="展开会话栏"
                      onClick={toggleSidebar}
                    >
                      <PanelLeftIcon size={16} />
                    </button>
                    <button
                      type="button"
                      className="dsh-icon-btn"
                      aria-label="新对话"
                      disabled={busy || !selectedModel}
                      onClick={() => void changeConversation({ action: "open", model: selectedModel, project })}
                    >
                      <NewChatIcon size={15} />
                    </button>
                  </>
                )}

                {!isHero && (
                  <div className="dsh-crumbs">
                    <span className="dsh-crumb-workspace">
                      <strong>{currentProjectName || "网页对话"}</strong>
                    </span>
                    <span className="dsh-crumb-sep">/</span>
                    <span className="dsh-crumb-title" title={currentTitle}>
                      {currentTitle}
                    </span>
                    {view.model && (
                      <span className="dsh-model-pill">当前模型 · {activeModelLabel}</span>
                    )}
                  </div>
                )}
              </div>

              <div className="dsh-header-utilities">
                {!isHero && (
                  <>
                    <button
                      type="button"
                      className="dsh-icon-btn"
                      aria-label="会话内查找"
                      title="会话内查找 (Ctrl+F)"
                      onClick={() => {
                        setFindOpen((prev) => !prev);
                        window.setTimeout(() => findInputRef.current?.focus(), 30);
                      }}
                    >
                      <SearchIcon size={15} />
                    </button>
                    <button
                      type="button"
                      className="dsh-icon-btn"
                      aria-label="导出 Markdown"
                      title="导出 Markdown"
                      onClick={exportMarkdown}
                    >
                      <DownloadIcon size={15} />
                    </button>
                  </>
                )}
                <button
                  type="button"
                  className="dsh-icon-btn"
                  aria-label="切换会话详情"
                  title="会话详情与工具检查器"
                  aria-pressed={prefs.inspectorOpen}
                  onClick={() => updatePrefs({ inspectorOpen: !prefs.inspectorOpen })}
                >
                  <PanelRightIcon size={16} />
                </button>
              </div>
            </header>

            {findOpen && !isHero && (
              <div className="dsh-find-bar">
                <SearchIcon size={14} />
                <input
                  ref={findInputRef}
                  value={findQuery}
                  placeholder="在当前对话中查找关键字…"
                  aria-label="会话内查找输入"
                  onChange={(e) => setFindQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") {
                      setFindOpen(false);
                      setFindQuery("");
                    }
                  }}
                />
                <button
                  type="button"
                  className="dsh-icon-btn"
                  aria-label="关闭查找"
                  onClick={() => {
                    setFindOpen(false);
                    setFindQuery("");
                  }}
                >
                  <CloseIcon size={12} />
                </button>
              </div>
            )}

            {(error || view.error) && (
              <div className="dsh-error-banner" role="alert">
                {error || view.error}
              </div>
            )}
            {view.storageError && <div className="dsh-error-banner" role="alert">{view.storageError}</div>}

            <div className="dsh-stage" data-hero={isHero ? "true" : undefined}>
              {isHero ? (
                <div className="dsh-hero-stack">
                  <div className="dsh-hero-headline">
                    <span className="dsh-brand-hitbox">
                      <HarnessLogo size={26} />
                    </span>
                    <span>开始对话</span>
                    <span className="dsh-hero-badge">本地协同</span>
                  </div>

                  <WorkspaceChipRow
                    projects={projects}
                    activeProjectId={project}
                    busy={busy}
                    webAvailable={view.signedIn}
                    onSelectProject={handleSelectProject}
                  />
                </div>
              ) : (
                <ChatMessageFlow
                  messages={view.messages}
                  isStreaming={view.operation === "send"}
                  isStopped={view.status === "已停止"}
                  statusText={statusText}
                  autoExpandThinking={prefs.autoExpandThinking}
                  findQuery={findQuery}
                  onError={setError}
                  onQuoteToDraft={(quoted) => {
                    const snippet = quoted
                      .split("\n")
                      .slice(0, 6)
                      .map((line) => `> ${line}`)
                      .join("\n");
                    setDraft((prev) => (prev ? `${prev}\n\n${snippet}\n\n` : `${snippet}\n\n`));
                    textareaRef.current?.focus();
                  }}
                  onEditResend={(text) => {
                    setDraft(text);
                    textareaRef.current?.focus();
                  }}
                  onRegenerate={(promptText) => void sendText(promptText)}
                  canRegenerate={!project && !busy && !canSwitch && !!selectedModel}
                />
              )}

              <ComposerBar
                variant={isHero ? "hero" : "docked"}
                view={directModel ? { ...view, models: modelList } : view}
                projects={projects}
                selectedModel={selectedModel}
                activeProjectId={project}
                analysisOnly={analysisOnly}
                onSetAnalysisOnly={setAnalysisOnly}
                canSwitchModel={canSwitch}
                busy={busy}
                pending={pending}
                encoding={encoding}
                capabilities={capabilities}
                efforts={efforts}
                activeEffort={activeEffort}
                thinking={thinking}
                acceptsFiles={acceptsFiles}
                draft={draft}
                files={files}
                sendShortcut={prefs.sendShortcut}
                statusText={statusText}
                textareaRef={textareaRef}
                onDraftChange={setDraft}
                onAddFiles={addFiles}
                onRemoveFile={(index) => setFiles(files.filter((_, i) => i !== index))}
                onSelectModel={(value) => {
                  setModel(value);
                  setEffort("");
                  setThinking(true);
                }}
                onSwitchModel={() => void command({ action: "switch-model", model: selectedModel })}
                onSelectEffort={setEffort}
                onToggleThinking={setThinking}
                onSelectProject={handleSelectProject}
                onSend={(e) => void sendText(undefined, e)}
                onContinueProject={() => void sendText(undefined, undefined, true)}
                onStop={() => void command({ action: "stop" })}
                onApprove={(id, allow) => void command({ action: "approve", approvalId: id, allow })}
                onNewConversation={() => void changeConversation({ action: "open", model: selectedModel, project })}
                onExportMarkdown={exportMarkdown}
              />

              {isHero && (
                <div className="dsh-hero-suggestions">
                  {suggestions.map((text) => (
                    <button
                      key={text}
                      type="button"
                      className="dsh-suggestion-pill"
                      disabled={busy}
                      onClick={() => {
                        setDraft(text);
                        textareaRef.current?.focus();
                      }}
                    >
                      {text}
                    </button>
                  ))}
                </div>
              )}
            </div>
          </div>

          {prefs.inspectorOpen && (
            <SessionInspector
              view={view}
              activeProjectName={currentProjectName}
              activeModelLabel={activeModelLabel}
              onClose={() => updatePrefs({ inspectorOpen: false })}
              onExportMarkdown={exportMarkdown}
              onCopyTranscript={copyTranscript}
              busy={busy}
              confirmationJobId={confirmationJobId}
              onReviewTransfer={onReviewTransfer}
              onCheckMCP={(jobId) => void command(jobId ? { action: "check-mcp", jobId } : { action: "check-mcp" })}
              onCancelMCPJob={(jobId) => void command({ action: "cancel-mcp-job", jobId })}
            />
          )}
        </div>
      </div>

      {dragging && (
        <div className="dsh-drop-overlay" role="status">
          <DropFileIllustration />
          <div className="dsh-drop-title">松开以添加附件</div>
          <div className="dsh-drop-desc">
            {acceptsFiles ? "支持拖拽或粘贴，最多 5 个文件，合计不超过 8 MiB" : "当前所选模型暂不支持附件"}
          </div>
        </div>
      )}

      {settings}
    </section>
  );
}
