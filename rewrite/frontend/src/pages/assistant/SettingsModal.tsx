import { useEffect, useState } from "react";
import { CloseIcon } from "./icons";
import type {
  AssistantPreferences,
  ColumnWidthMode,
  FontSizeOption,
  SendShortcutMode,
} from "./types";

interface SettingsModalProps {
  open: boolean;
  prefs: AssistantPreferences;
  onUpdatePrefs: (patch: Partial<AssistantPreferences>) => void;
  onClose: () => void;
  deepSeekModel?: string;
  busy: boolean;
  error: string;
  onConfigureDeepSeek: (key: string) => Promise<boolean>;
}

export default function SettingsModal({ open, prefs, onUpdatePrefs, onClose, deepSeekModel, busy, error, onConfigureDeepSeek }: SettingsModalProps) {
  const [apiKey, setAPIKey] = useState("");
  useEffect(() => {
    if (!open) {
      setAPIKey("");
      return;
    }
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div className="dsh-modal-backdrop" onClick={onClose}>
      <div
        className="dsh-modal dsh-scrollable"
        role="dialog"
        aria-modal="true"
        aria-label="工作台偏好设置"
        onClick={(e) => e.stopPropagation()}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
          <h2 style={{ margin: 0, fontSize: "17px", fontWeight: 600 }}>智能助手偏好与快捷键</h2>
          <button type="button" className="dsh-icon-btn" aria-label="关闭设置" onClick={onClose}>
            <CloseIcon size={14} />
          </button>
        </div>

        <div className="dsh-field">
          <label htmlFor="dsh-deepseek-key">DeepSeek API Key</label>
          {error && <div className="dsh-error-banner" role="alert">{error}</div>}
          <div className="dsh-input-wrap">
            <input
              id="dsh-deepseek-key"
              type="password"
              autoComplete="off"
              placeholder={deepSeekModel ? "已配置，可输入新 Key 替换" : "输入 DeepSeek 官方 API Key"}
              value={apiKey}
              disabled={busy}
              onChange={(event) => setAPIKey(event.target.value)}
            />
          </div>
          <div style={{ display: "flex", gap: "8px" }}>
            <button type="button" className="dsh-btn primary" disabled={busy || !apiKey.trim()} onClick={async () => {
              if (await onConfigureDeepSeek(apiKey)) setAPIKey("");
            }}>启用 DeepSeek</button>
            {deepSeekModel && (
              <button type="button" className="dsh-btn" disabled={busy} onClick={() => void onConfigureDeepSeek("")}>移除 Key</button>
            )}
          </div>
          <small>{deepSeekModel ? `执行模型：${deepSeekModel}。 ` : ""}Key 加密保存在本机。登录网页后，DeepSeek 处理本机工具调用，工具结果会作为消息发给所选网页模型，由它分析附件并回答。</small>
        </div>

        <div className="dsh-field">
          <label>正文字号</label>
          <div style={{ display: "flex", gap: "8px", flexWrap: "wrap" }}>
            {([13, 14, 15, 16] as FontSizeOption[]).map((size) => (
              <button
                key={size}
                type="button"
                className={`dsh-btn${prefs.fontSize === size ? " primary" : ""}`}
                onClick={() => onUpdatePrefs({ fontSize: size })}
              >
                {size}px
              </button>
            ))}
          </div>
        </div>

        <div className="dsh-field">
          <label>对话栏宽度</label>
          <div style={{ display: "flex", gap: "8px" }}>
            {(
              [
                ["standard", "标准 (748px)"],
                ["wide", "宽屏 (940px)"],
              ] as [ColumnWidthMode, string][]
            ).map(([mode, label]) => (
              <button
                key={mode}
                type="button"
                className={`dsh-btn${prefs.columnWidth === mode ? " primary" : ""}`}
                onClick={() => onUpdatePrefs({ columnWidth: mode })}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        <div className="dsh-field">
          <label>发送快捷键</label>
          <div style={{ display: "flex", gap: "8px", flexWrap: "wrap" }}>
            {(
              [
                ["enter", "Enter 发送 / Shift+Enter 换行"],
                ["ctrl-enter", "Ctrl+Enter 发送 / Enter 换行"],
              ] as [SendShortcutMode, string][]
            ).map(([mode, label]) => (
              <button
                key={mode}
                type="button"
                className={`dsh-btn${prefs.sendShortcut === mode ? " primary" : ""}`}
                onClick={() => onUpdatePrefs({ sendShortcut: mode })}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        <div className="dsh-field">
          <label style={{ display: "flex", alignItems: "center", gap: "8px", cursor: "pointer" }}>
            <input
              type="checkbox"
              checked={prefs.autoExpandThinking}
              onChange={(e) => onUpdatePrefs({ autoExpandThinking: e.target.checked })}
            />
            <span>默认自动展开模型思考过程（&lt;think&gt;）</span>
          </label>
        </div>

        <div className="dsh-inspector-section">
          <div className="dsh-inspector-title">快捷键速查</div>
          <div className="dsh-inspector-card" style={{ gap: "4px" }}>
            <div className="dsh-foot-row"><span>新建对话</span><code>Alt + N</code></div>
            <div className="dsh-foot-row"><span>展开 / 收起会话栏</span><code>Ctrl + B</code></div>
            <div className="dsh-foot-row"><span>会话内搜索</span><code>Ctrl + F</code></div>
            <div className="dsh-foot-row"><span>重命名选中会话</span><code>F2</code></div>
            <div className="dsh-foot-row"><span>停止生成 / 关闭弹窗</span><code>Esc</code></div>
          </div>
        </div>
      </div>
    </div>
  );
}
