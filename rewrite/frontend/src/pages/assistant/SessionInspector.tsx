import { useMemo } from "react";
import type { AssistantView } from "@/api";
import { CloseIcon, CopyIcon, DownloadIcon } from "./icons";
import { buildTurnSummaries, estimateTokens } from "./types";

interface SessionInspectorProps {
  view: AssistantView;
  activeProjectName: string;
  activeModelLabel: string;
  busy: boolean;
  onClose: () => void;
  onExportMarkdown: () => void;
  onCopyTranscript: () => void;
  onInstallRuntime: () => void;
  onCancelInstall: () => void;
}

const LOCAL_TOOLS = ["read", "write", "edit"];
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
  busy,
  onClose,
  onExportMarkdown,
  onCopyTranscript,
  onInstallRuntime,
  onCancelInstall,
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
                <span className="dsh-tag">任意文件</span>
              ) : caps?.imageInput ? (
                <span className="dsh-tag">图片输入</span>
              ) : null}
              {!caps && <span className="dsh-tag">文本对话</span>}
            </div>
          </div>
        </section>

        <section className="dsh-inspector-section">
          <div className="dsh-inspector-title">DeepSeek Harness 运行时</div>
          <div className="dsh-inspector-card">
            <div>
              <strong>SDK 版本：</strong>
              <span>{view.runtime.version || "未检测"}</span>
            </div>
            <div>
              <strong>Node.js 环境：</strong>
              <span style={{ color: view.runtime.node ? "var(--dsw-alias-state-success-primary)" : "var(--dsw-alias-state-warn-primary)" }}>
                {view.runtime.node ? "已就绪" : "缺失 (需 ≥ 24.9)"}
              </span>
            </div>
            <div>
              <strong>安装状态：</strong>
              <span>{view.runtime.installed ? "已安装" : "未安装"}</span>
            </div>
            {!view.runtime.installed && view.runtime.node && (
              view.operation === "install" ? (
                <button type="button" className="dsh-btn" onClick={onCancelInstall}>
                  取消安装
                </button>
              ) : (
                <button type="button" className="dsh-btn primary" disabled={busy} onClick={onInstallRuntime}>
                  安装运行时
                </button>
              )
            )}
          </div>
        </section>

        <section className="dsh-inspector-section">
          <div className="dsh-inspector-title">工具与安全边界</div>
          <div className="dsh-inspector-card">
            {isProjectMode ? (
              <>
                <div style={{ color: "var(--dsw-alias-label-secondary)" }}>
                  文件读写受项目排除规则限制，修改操作需单次桌面确认；网页反代模型下部分工具依赖模型遵循文本协议。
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
