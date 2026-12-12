import { useMemo } from "react";
import type { AssistantView } from "@/api";
import { CloseIcon, CopyIcon, DownloadIcon } from "./icons";
import { buildTurnSummaries, estimateTokens } from "./types";

interface SessionInspectorProps {
  view: AssistantView;
  activeProjectName: string;
  activeModelLabel: string;
  onClose: () => void;
  onExportMarkdown: () => void;
  onCopyTranscript: () => void;
  busy: boolean;
  confirmationJobId?: string;
  onReviewTransfer?: () => void;
  onCheckMCP: (jobId?: string) => void;
  onCancelMCPJob: (jobId: string) => void;
}

const LOCAL_TOOLS = ["read", "list_dir", "glob", "grep", "write", "edit", "todo_write"];
const MCP_JOB_TITLES: Record<string, string> = {
  gs_sync_preview: "同步预览",
  gs_sync_execute: "同步传输",
  gs_send: "发送文件",
};
const CANCELLABLE_MCP_JOB_STATES = new Set(["preparing", "pending_local_confirmation", "waiting_peer_approval", "transferring", "paused", "applying"]);

export default function SessionInspector({
  view,
  activeProjectName,
  activeModelLabel,
  onClose,
  onExportMarkdown,
  onCopyTranscript,
  busy,
  confirmationJobId,
  onReviewTransfer,
  onCheckMCP,
  onCancelMCPJob,
}: SessionInspectorProps) {
  const modelObj = (view.models || []).find((m) => m.value === (view.model || view.defaultModel));
  const caps = modelObj?.attr?.capabilities;
  const turns = useMemo(() => buildTurnSummaries(view.messages), [view.messages]);
  const tokens = useMemo(() => estimateTokens(view.messages), [view.messages]);
  const attachmentNames = useMemo(() => {
    const names: string[] = [];
    for (const msg of view.messages) {
      if (msg.files?.length) {
        names.push(...msg.files);
      }
    }
    return names;
  }, [view.messages]);

  const isProjectMode = Boolean(view.projectId);

  return (
    <aside className="dsh-inspector" aria-label="会话检查器">
      <div className="dsh-inspector-head">
        <span>会话详情</span>
        <button type="button" className="dsh-icon-btn" aria-label="关闭会话详情" onClick={onClose}>
          <CloseIcon size={13} />
        </button>
      </div>

      <div className="dsh-inspector-body dsh-scrollable">
        <section className="dsh-inspector-section">
          <div className="dsh-inspector-title">工作环境与模型</div>
          <div className="dsh-inspector-card">
            <div>
              <strong>工作范围：</strong>
              <span>{isProjectMode ? `项目助手 · ${activeProjectName}` : "网页对话"}</span>
            </div>
            <div>
              <strong>当前模型：</strong>
              <span>{activeModelLabel || "未选择"}</span>
            </div>
            <div className="dsh-tag-list">
              {caps?.thinking && <span className="dsh-tag">思考模式</span>}
              {caps?.reasoningEfforts?.length ? (
                <span className="dsh-tag">推理强度 ({caps.reasoningEfforts.length})</span>
              ) : null}
              {caps?.anyFile ? (
                <span className="dsh-tag">任意文件上传</span>
              ) : caps?.imageInput ? (
                <span className="dsh-tag">图片上传</span>
              ) : null}
              {!caps && <span className="dsh-tag">文本对话</span>}
            </div>
          </div>
        </section>

        <section className="dsh-inspector-section">
          <div className="dsh-inspector-title">工具与安全边界</div>
          <div className="dsh-inspector-card">
            {isProjectMode ? (
              <>
                <div style={{ color: "var(--dsw-alias-label-secondary)" }}>
                  {caps?.anyFile
                    ? "助手按任务需要读取文件。源码按行返回，图片和文档可作为附件发给网页模型。修改文件需单次确认。"
                    : "助手按任务需要读取文本文件，支持的图片可发给网页模型。修改文件需单次确认。"}
                </div>
                <div className="dsh-tag-list">
                  {LOCAL_TOOLS.map((t) => (
                    <span key={t} className="dsh-tag">{t}</span>
                  ))}
                </div>
              </>
            ) : (
              <div style={{ color: "var(--dsw-alias-label-secondary)" }}>
                当前处于「网页对话」模式，仅进行纯文本与附件对话，不会访问本机项目文件或设备工具。
              </div>
            )}
          </div>
        </section>

        {isProjectMode && (
          <section className="dsh-inspector-section" aria-label="设备协同 MCP">
            <div className="dsh-inspector-title">设备协同 MCP</div>
            <div className="dsh-inspector-card">
              <div>{view.mcp?.detail || "可检查桌面连接和当前项目的 MCP 工具。"}</div>
              {!!view.mcp?.tools?.length && (
                <div className="dsh-tag-list">
                  {view.mcp.tools.map((name) => <span key={name} className="dsh-tag">{name}</span>)}
                </div>
              )}
              <button type="button" className="dsh-btn" disabled={busy} onClick={() => onCheckMCP()}>
                检查 MCP
              </button>
            </div>
            {view.mcp?.jobs?.map((job) => (
              <div key={job.id} className="dsh-inspector-card">
                <div><strong>{MCP_JOB_TITLES[job.tool] || "协同作业"}</strong></div>
                <div>{job.summary}</div>
                {job.previewId && job.expiresAt && (
                  <div>有效期至 {new Date(job.expiresAt).toLocaleTimeString()}</div>
                )}
                <div className="dsh-tag-list">
                  {job.id === confirmationJobId && onReviewTransfer && (
                    <button type="button" className="dsh-btn" onClick={onReviewTransfer}>查看并审批</button>
                  )}
                  <button type="button" className="dsh-btn" disabled={busy} onClick={() => onCheckMCP(job.id)}>
                    刷新作业状态
                  </button>
                  {(job.previewId || CANCELLABLE_MCP_JOB_STATES.has(job.state)) && (
                    <button type="button" className="dsh-btn" disabled={busy} onClick={() => onCancelMCPJob(job.id)}>
                      {job.previewId ? "丢弃预览" : "取消作业"}
                    </button>
                  )}
                </div>
              </div>
            ))}
          </section>
        )}

        <section className="dsh-inspector-section">
          <div className="dsh-inspector-title">会话统计与导出</div>
          <div className="dsh-inspector-card">
            <div>轮次：{turns.length} 轮 · 消息：{view.messages.length} 条</div>
            <div>估算上下文：约 {tokens.toLocaleString()} tokens</div>
            {attachmentNames.length > 0 && (
              <div className="dsh-tag-list" style={{ marginTop: "4px" }}>
                {attachmentNames.map((name, i) => (
                  <span key={`${name}-${i}`} className="dsh-tag">{name}</span>
                ))}
              </div>
            )}
            <div style={{ display: "flex", gap: "8px", marginTop: "6px" }}>
              <button
                type="button"
                className="dsh-btn"
                style={{ flex: 1 }}
                disabled={view.messages.length === 0}
                onClick={onCopyTranscript}
              >
                <CopyIcon size={13} />
                <span>复制全文</span>
              </button>
              <button
                type="button"
                className="dsh-btn"
                style={{ flex: 1 }}
                disabled={view.messages.length === 0}
                onClick={onExportMarkdown}
              >
                <DownloadIcon size={13} />
                <span>导出 MD</span>
              </button>
            </div>
          </div>
        </section>
      </div>
    </aside>
  );
}
