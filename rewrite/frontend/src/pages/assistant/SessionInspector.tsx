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
}

const LOCAL_TOOLS = ["read", "list_dir", "glob", "grep", "write", "edit", "todo_write"];
const MCP_TOOLS = [
  "gs_list_peers",
  "gs_list_projects",
  "gs_list_remote_files",
  "gs_host_metrics",
  "gs_sync_preview",
  "gs_sync_execute",
  "gs_send",
  "gs_job_status",
  "gs_job_cancel",
];

export default function SessionInspector({
  view,
  activeProjectName,
  activeModelLabel,
  onClose,
  onExportMarkdown,
  onCopyTranscript,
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

  const isProjectMode = Boolean(activeProjectName);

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
          <div className="dsh-inspector-title">本地协同引擎</div>
          <div className="dsh-inspector-card">
            <div>
              <strong>运行方式：</strong>
              <span style={{ color: "var(--dsw-alias-state-success-primary)" }}>内置本地工具与 MCP 引擎</span>
            </div>
            <div style={{ color: "var(--dsw-alias-label-secondary)" }}>
              无需安装外部 Node.js 或第三方命令行运行时即可直接操作授权项目。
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
                    ? "文件读写受项目排除规则限制，修改操作需单次桌面确认；当前模型支持任意文件上传，首轮会自动上传项目核心文件并支持 read 上传完整文档供模型直接解析。"
                    : "文件读写受项目排除规则限制，修改操作需单次桌面确认；当前模型在本地通过 read/list_dir/glob/grep 读取项目代码，仅图片附件或切换至支持全格式文件上传的模型时经中转站文件通道解析。"}
                </div>
                <div className="dsh-tag-list">
                  {LOCAL_TOOLS.map((t) => (
                    <span key={t} className="dsh-tag">{t}</span>
                  ))}
                  {MCP_TOOLS.map((t) => (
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
