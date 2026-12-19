import { useEffect, useMemo, useRef, useState } from "react";
import type { FormEvent, RefObject } from "react";
import type { AssistantCapabilities, AssistantView } from "@/api";
import {
  BrainThinkIcon,
  ChevronDownIcon,
  CloseIcon,
  FileDocIcon,
  FolderClosedIcon,
  FolderOpenIcon,
  PlusIcon,
  SendArrowIcon,
  StopSquareIcon,
} from "./icons";
import {
  EFFORT_LABELS,
  estimateTokens,
  fileExtension,
  formatApprovalDetail,
  formatFileSize,
  type SendShortcutMode,
  type SlashCommandItem,
} from "./types";

interface ProjectItem {
  id: string;
  name: string;
}

interface ComposerBarProps {
  variant: "hero" | "docked";
  view: AssistantView;
  projects: readonly ProjectItem[];
  selectedModel: string;
  activeProjectId: string;
  analysisOnly: boolean;
  onSetAnalysisOnly: (value: boolean) => void;
  canSwitchModel: boolean;
  busy: boolean;
  pending: boolean;
  encoding: boolean;
  capabilities?: AssistantCapabilities;
  efforts: string[];
  activeEffort: string;
  thinking: boolean;
  acceptsFiles: boolean;
  draft: string;
  files: File[];
  sendShortcut: SendShortcutMode;
  statusText: string;
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  onDraftChange: (value: string) => void;
  onAddFiles: (incoming: FileList | readonly File[]) => void;
  onRemoveFile: (index: number) => void;
  onSelectModel: (modelId: string) => void;
  onSwitchModel: () => void;
  onSelectEffort: (effort: string) => void;
  onToggleThinking: (next: boolean) => void;
  onSelectProject: (projectId: string) => void;
  onSend: (event?: FormEvent) => void;
  onContinueProject: () => void;
  onStop: () => void;
  onApprove: (approvalId: string, allow: boolean) => void;
  onNewConversation: () => void;
  onExportMarkdown: () => void;
}

export function WorkspaceChipRow({
  projects,
  activeProjectId,
  opensUp = false,
  webAvailable = true,
  busy,
  onSelectProject,
}: {
  projects: readonly ProjectItem[];
  activeProjectId: string;
  opensUp?: boolean;
  webAvailable?: boolean;
  busy: boolean;
  onSelectProject: (id: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    function handleOutside(e: MouseEvent) {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    }
    document.addEventListener("mousedown", handleOutside);
    return () => document.removeEventListener("mousedown", handleOutside);
  }, [open]);

  const currentProject = projects.find((p) => p.id === activeProjectId);
  const label = currentProject ? `项目助手 · ${currentProject.name}` : activeProjectId ? "当前项目已移除" : webAvailable ? "网页对话" : "选择本机项目";

  return (
    <div className="dsh-hero-workspace-row" ref={wrapRef}>
      <button
        type="button"
        className="dsh-workspace-chip"
        aria-label="选择工作范围"
        aria-haspopup="menu"
        aria-expanded={open}
        disabled={busy}
        title="切换工作范围会开启新对话"
        onClick={() => setOpen((prev) => !prev)}
      >
        {currentProject ? <FolderOpenIcon size={16} /> : <FolderClosedIcon size={16} />}
        <span className="dsh-workspace-chip-label">{label}</span>
        <ChevronDownIcon size={12} />
      </button>

      {open && (
        <div className="dsh-menu-surface" style={{
          ...(opensUp ? { bottom: "calc(100% + 4px)" } : { top: "32px" }),
          left: "14px", minWidth: "240px",
        }} role="menu">
          <div className="dsh-menu-group-label">工作范围</div>
          {webAvailable && <button
            type="button"
            className="dsh-menu-option"
            role="menuitemradio"
            aria-checked={!activeProjectId}
            onClick={() => {
              onSelectProject("");
              setOpen(false);
            }}
          >
            <div>
              <span>网页对话</span>
              <span className="dsh-menu-option-desc">直接使用网页会话</span>
            </div>
          </button>}
          {projects.length > 0 && <div className="dsh-menu-group-label">本机项目助手</div>}
          {projects.map((p) => (
            <button
              key={p.id}
              type="button"
              className="dsh-menu-option"
              role="menuitemradio"
              aria-checked={activeProjectId === p.id}
              onClick={() => {
                onSelectProject(p.id);
                setOpen(false);
              }}
            >
              <div>
                <span>{p.name}</span>
                <span className="dsh-menu-option-desc">读写授权项目文件 · MCP 协同</span>
              </div>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export default function ComposerBar({
  variant,
  view,
  projects,
  selectedModel,
  activeProjectId,
  analysisOnly,
  onSetAnalysisOnly,
  canSwitchModel,
  busy,
  pending,
  encoding,
  capabilities,
  efforts,
  activeEffort,
  thinking,
  acceptsFiles,
  draft,
  files,
  sendShortcut,
  statusText,
  textareaRef,
  onDraftChange,
  onAddFiles,
  onRemoveFile,
  onSelectModel,
  onSwitchModel,
  onSelectEffort,
  onToggleThinking,
  onSelectProject,
  onSend,
  onContinueProject,
  onStop,
  onApprove,
  onNewConversation,
  onExportMarkdown,
}: ComposerBarProps) {
  const fileInputRef = useRef<HTMLInputElement>(null);
  const plusMenuRef = useRef<HTMLDivElement>(null);
  const [plusMenuOpen, setPlusMenuOpen] = useState(false);

  const modelList = view.models || [];
  const activeModelObj = modelList.find((m) => m.value === selectedModel);
  const slashMode = draft.startsWith("/") && !draft.includes("\n") && draft.length < 24;

  const slashCommands = useMemo<SlashCommandItem[]>(() => {
    const list: SlashCommandItem[] = [
      { id: "attach", command: "/attach", label: "添加附件", description: acceptsFiles ? "选择本地文件或图片" : "当前模型不支持附件", disabled: !acceptsFiles },
      { id: "new", command: "/new", label: "新对话", description: "开启一个新的空白会话" },
      { id: "think", command: "/think", label: "切换思考模式", description: capabilities?.thinking ? (thinking ? "当前：开启" : "当前：关闭") : "调整推理设置", disabled: !capabilities?.thinking && efforts.length === 0 },
      { id: "export", command: "/export", label: "导出 Markdown", description: "将当前对话导出为 .md 文件", disabled: view.messages.length === 0 },
    ];
    if (!slashMode) return list;
    const q = draft.slice(1).toLowerCase();
    return list.filter((item) => item.command.slice(1).includes(q) || item.label.includes(q));
  }, [acceptsFiles, capabilities?.thinking, thinking, efforts.length, view.messages.length, slashMode, draft]);

  useEffect(() => {
    if (!plusMenuOpen) return;
    function onOutside(e: MouseEvent) {
      if (plusMenuRef.current && !plusMenuRef.current.contains(e.target as Node)) {
        setPlusMenuOpen(false);
      }
    }
    document.addEventListener("mousedown", onOutside);
    return () => document.removeEventListener("mousedown", onOutside);
  }, [plusMenuOpen]);

  // Auto-resize textarea cleanly with draft content.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 240)}px`;
  }, [draft, variant, textareaRef]);

  function executeCommand(id: string) {
    setPlusMenuOpen(false);
    if (slashMode) onDraftChange("");
    if (id === "attach") {
      fileInputRef.current?.click();
    } else if (id === "new") {
      onNewConversation();
    } else if (id === "think") {
      onToggleThinking(!thinking);
    } else if (id === "export") {
      onExportMarkdown();
    }
  }

  const canSend = !busy && !canSwitchModel && !!selectedModel && (!!draft.trim() || files.length > 0);
  const progress = view.projectProgress;
  const canContinueProject = activeProjectId && (progress || view.todos?.some((item) => item.status !== "completed"));
  const approxTokens = useMemo(() => estimateTokens(view.messages), [view.messages]);

  return (
    <div className="dsh-composer-seat" style={variant === "hero" ? { padding: 0, background: "none" } : undefined}>
      {/* Session Todo List */}
      {view.todos && view.todos.length > 0 && (
        <div className="dsh-todo-bar" aria-label="任务清单">
          {view.todos.map((item) => (
            <span key={item.id} className="dsh-todo-item" data-status={item.status}>
              <span>{item.status === "completed" ? "✓" : item.status === "in_progress" ? "●" : "○"}</span>
              <span>{item.content}</span>
            </span>
          ))}
        </div>
      )}
      {canContinueProject && !busy && (
        <div className="dsh-todo-bar dsh-project-progress" role="region" aria-label="项目进度">
          {progress?.detail && progress.detail !== view.error && <span>{progress.detail}</span>}
          <button
            type="button"
            className="dsh-btn"
            disabled={canSwitchModel || !selectedModel}
            onClick={onContinueProject}
          >
            {progress?.analysisOnly ? "继续只读任务" : "继续任务"}
          </button>
        </div>
      )}

      {/* Tool Approval Card (ApprovalPanel) */}
      {view.approval && (
        <div className="dsh-approval-card" role="region" aria-label="确认工具操作">
          <div className="dsh-approval-strip">
            <span>需要确认本机操作 · {view.approval.tool}</span>
            <span>单次授权</span>
          </div>
          <div className="dsh-approval-body">
            <div className="dsh-approval-target">{view.approval.target}</div>
            {view.approval.detail && (
              <pre className="dsh-approval-detail dsh-scrollable">{formatApprovalDetail(view.approval.detail)}</pre>
            )}
          </div>
          <div className="dsh-approval-actions">
            <button
              type="button"
              className="dsh-btn reject"
              disabled={pending}
              onClick={() => view.approval && onApprove(view.approval.id, false)}
            >
              拒绝
            </button>
            <button
              type="button"
              className="dsh-btn primary"
              disabled={pending}
              onClick={() => view.approval && onApprove(view.approval.id, true)}
            >
              允许一次
            </button>
          </div>
        </div>
      )}

      {/* Composer Input Card */}
      <form className="dsh-composer-card" onSubmit={(e) => onSend(e)}>
        {/* Slash Command / + Menu Popover */}
        {(plusMenuOpen || slashMode) && slashCommands.length > 0 && (
          <div
            ref={plusMenuRef}
            className="dsh-menu-surface"
            style={{ bottom: "calc(100% + 8px)", left: "10px", minWidth: "240px" }}
          >
            <div className="dsh-menu-group-label">{slashMode ? "快捷斜杠命令" : "插入或操作"}</div>
            {slashCommands.map((cmd) => (
              <button
                key={cmd.id}
                type="button"
                className="dsh-menu-option"
                disabled={cmd.disabled}
                onClick={() => executeCommand(cmd.id)}
              >
                <div>
                  <span>{cmd.label}</span>
                  <span className="dsh-menu-option-desc">{cmd.description}</span>
                </div>
                <span style={{ fontFamily: "var(--dsh-font-code)", fontSize: "11px", color: "var(--dsw-alias-label-tertiary)" }}>
                  {cmd.command}
                </span>
              </button>
            ))}
          </div>
        )}

        {/* Attachment Rail */}
        {files.length > 0 && (
          <div className="dsh-attachment-rail dsh-scrollable">
            {files.map((file, idx) => (
              <div key={`${file.name}-${idx}`} className="dsh-file-card">
                <FileDocIcon size={24} />
                <div className="dsh-file-card-body">
                  <span className="dsh-file-card-name" title={file.name}>{file.name}</span>
                  <span className="dsh-file-card-meta">
                    {fileExtension(file.name)} · {formatFileSize(file.size)}
                  </span>
                </div>
                <button
                  type="button"
                  className="dsh-file-remove"
                  aria-label={`移除 ${file.name}`}
                  disabled={busy}
                  onClick={() => onRemoveFile(idx)}
                >
                  <CloseIcon size={10} />
                </button>
              </div>
            ))}
          </div>
        )}

        {/* Draft Textarea */}
        <div className="dsh-draft-scroll dsh-scrollable">
          <textarea
            ref={textareaRef}
            className={`dsh-draft-textarea${variant === "hero" ? " hero" : ""}`}
            aria-label="消息"
            rows={variant === "hero" ? 2 : 1}
            value={draft}
            disabled={busy}
            placeholder={
              variant === "hero"
                ? "输入你的问题或任务… (支持拖拽文件，输入 / 查看快捷命令)"
                : "继续对话… (Enter 发送，Shift+Enter 换行，输入 / 查看命令)"
            }
            onChange={(e) => onDraftChange(e.currentTarget.value)}
            onPaste={(e) => {
              if (e.clipboardData.files.length) onAddFiles(e.clipboardData.files);
            }}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (sendShortcut === "ctrl-enter") {
                if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
                  e.preventDefault();
                  onSend();
                }
              } else if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                onSend();
              }
            }}
          />
        </div>

        {/* Bottom Toolbar */}
        <div className="dsh-composer-row">
          <div className="dsh-composer-tools">
            <input
              ref={fileInputRef}
              hidden
              type="file"
              multiple
              accept={capabilities?.anyFile ? undefined : "image/*"}
              onChange={(e) => {
                if (e.currentTarget.files) onAddFiles(e.currentTarget.files);
                e.currentTarget.value = "";
              }}
            />
            <button
              type="button"
              className="dsh-add-btn"
              aria-label="添加附件"
              title={acceptsFiles ? "添加附件（或点击 + 打开快捷命令）" : "打开快捷命令（当前模型不支持附件）"}
              disabled={busy}
              onClick={() => {
                if (acceptsFiles) fileInputRef.current?.click();
                else setPlusMenuOpen((v) => !v);
              }}
              onContextMenu={(e) => {
                e.preventDefault();
                setPlusMenuOpen((v) => !v);
              }}
            >
              <PlusIcon size={15} />
            </button>

            {efforts.length > 0 ? (
              <select
                className="dsh-select"
                aria-label="思考强度"
                value={activeEffort}
                disabled={busy}
                onChange={(e) => onSelectEffort(e.currentTarget.value)}
              >
                {efforts.map((value) => (
                  <option key={value} value={value}>
                    思考：{EFFORT_LABELS[value] || value}
                  </option>
                ))}
              </select>
            ) : capabilities?.thinking ? (
              <button
                type="button"
                className="dsh-mode-chip"
                data-active={thinking ? "true" : undefined}
                aria-pressed={thinking}
                disabled={busy}
                onClick={() => onToggleThinking(!thinking)}
              >
                <BrainThinkIcon size={14} />
                <span>深度思考</span>
              </button>
            ) : null}

            {variant === "docked" && (
              <WorkspaceChipRow
                projects={projects}
                activeProjectId={activeProjectId}
                opensUp
                webAvailable={view.signedIn}
                busy={busy}
                onSelectProject={onSelectProject}
              />
            )}
            {activeProjectId && view.deepSeekModel && (
              <select
                className="dsh-select"
                aria-label="项目执行方式"
                title="自动分析只读取项目文件。逐项确认可审批写入和运行命令。"
                value={analysisOnly ? "analysis" : "approval"}
                disabled={busy}
                onChange={(event) => onSetAnalysisOnly(event.currentTarget.value === "analysis")}
              >
                <option value="approval">逐项确认</option>
                <option value="analysis">自动分析（只读）</option>
              </select>
            )}
          </div>

          <div className="dsh-composer-trailing">
            <select
              className="dsh-select"
              aria-label="网页模型"
              value={selectedModel}
              disabled={busy}
              title={activeModelObj?.label || selectedModel}
              onChange={(e) => onSelectModel(e.currentTarget.value)}
            >
              {!modelList.some((item) => item.value === selectedModel) && selectedModel ? (
                <option value={selectedModel}>{selectedModel}</option>
              ) : null}
              {modelList.map((item) => (
                <option key={item.value} value={item.value}>
                  {item.label || item.value}
                </option>
              ))}
            </select>

            {canSwitchModel && (
              <button type="button" className="dsh-switch-model-btn" disabled={busy} onClick={onSwitchModel}>
                切换当前模型
              </button>
            )}

            {view.operation === "send" ? (
              <button
                type="button"
                className="dsh-primary-send"
                aria-label="停止"
                title="停止生成 (Esc)"
                onClick={onStop}
              >
                <StopSquareIcon size={15} />
              </button>
            ) : (
              <button
                type="submit"
                className="dsh-primary-send"
                aria-label="发送"
                title={sendShortcut === "ctrl-enter" ? "发送 (Ctrl+Enter)" : "发送 (Enter)"}
                disabled={!canSend || encoding}
              >
                <SendArrowIcon size={15} />
              </button>
            )}
          </div>
        </div>
      </form>

      {/* Dock Telemetry / Status Strip */}
      <div className="dsh-composer-dock">
        {statusText ? (
          <span className="dsh-dock-pill" role="status">
            {statusText}
          </span>
        ) : variant === "docked" ? (
          <>
            <span className="dsh-dock-pill">
              上下文约 {approxTokens.toLocaleString()} tokens
            </span>
            <span className="dsh-dock-pill">
              · {view.messages.length} 条消息
            </span>
            {activeModelObj?.attr?.capabilities?.anyFile ? (
              <span className="dsh-dock-pill">· 支持文档与图片附件</span>
            ) : activeModelObj?.attr?.capabilities?.imageInput ? (
              <span className="dsh-dock-pill">· 支持图片附件</span>
            ) : null}
          </>
        ) : (
          <span className="dsh-dock-pill">
            {activeProjectId
              ? analysisOnly && view.deepSeekModel ? "只读分析可浏览项目并更新任务清单" : "项目会话使用本地文件工具和 MCP 协同"
              : "网页对话直接连接网页模型"}
          </span>
        )}
      </div>
    </div>
  );
}
