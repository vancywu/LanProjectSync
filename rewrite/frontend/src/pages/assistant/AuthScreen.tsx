import { useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { HarnessLogo } from "./icons";

interface AuthScreenProps {
  account: string;
  password: string;
  proxy: string;
  busy: boolean;
  loggingIn: boolean;
  error: string;
  onAccountChange: (value: string) => void;
  onPasswordChange: (value: string) => void;
  onProxyChange: (value: string) => void;
  onSubmit: (event: FormEvent) => void;
  onCancelLogin: () => void;
  onOpenSettings: () => void;
  onReturnToWorkbench?: () => void;
  children?: ReactNode;
}

export default function AuthScreen({
  account,
  password,
  proxy,
  busy,
  loggingIn,
  error,
  onAccountChange,
  onPasswordChange,
  onProxyChange,
  onSubmit,
  onCancelLogin,
  onOpenSettings,
  onReturnToWorkbench,
  children,
}: AuthScreenProps) {
  const [showPassword, setShowPassword] = useState(false);

  return (
    <div className="dsh-root">
      <div className="dsh-auth-stage">
        <form className="dsh-auth-card" onSubmit={onSubmit} autoComplete="off">
          <div className="dsh-auth-brand">
            <HarnessLogo size={36} />
            <h1>智能助手</h1>
            <p>登录网页服务以使用对话和规划，或配置 DeepSeek 直接处理本机项目</p>
          </div>

          {error && (
            <div className="dsh-error-banner" style={{ margin: 0 }} role="alert">
              {error}
            </div>
          )}

          <div className="dsh-field">
            <label htmlFor="dsh-auth-account">网页账号</label>
            <div className="dsh-input-wrap">
              <input
                id="dsh-auth-account"
                value={account}
                disabled={busy}
                placeholder="输入网页账号"
                onChange={(e) => onAccountChange(e.target.value)}
                required
              />
            </div>
          </div>

          <div className="dsh-field">
            <label htmlFor="dsh-auth-password">网页密码</label>
            <div className="dsh-input-wrap">
              <input
                id="dsh-auth-password"
                type={showPassword ? "text" : "password"}
                value={password}
                disabled={busy}
                placeholder="输入网页密码"
                onChange={(e) => onPasswordChange(e.target.value)}
                required
              />
              <button
                type="button"
                className="dsh-msg-action-btn"
                onClick={() => setShowPassword((v) => !v)}
                aria-label={showPassword ? "隐藏密码" : "显示密码"}
              >
                {showPassword ? "隐藏" : "显示"}
              </button>
            </div>
          </div>

          <details style={{ fontSize: "12.5px", color: "var(--dsw-alias-label-secondary)" }}>
            <summary style={{ cursor: "pointer", userSelect: "none" }}>网络设置</summary>
            <div className="dsh-field" style={{ marginTop: "10px" }}>
              <label htmlFor="dsh-auth-proxy">HTTP 代理地址</label>
              <div className="dsh-input-wrap">
                <input
                  id="dsh-auth-proxy"
                  value={proxy}
                  disabled={busy}
                  placeholder="http://127.0.0.1:端口（可选，留空跟随应用网络）"
                  onChange={(e) => onProxyChange(e.target.value)}
                />
              </div>
            </div>
          </details>

          <div style={{ display: "flex", gap: "8px", marginTop: "4px" }}>
            <button
              type="submit"
              className="dsh-btn primary"
              style={{ flex: 1, height: "38px" }}
              disabled={busy || !account.trim() || !password}
            >
              {loggingIn ? "正在登录…" : "登录网页账号"}
            </button>
            {loggingIn && (
              <button type="button" className="dsh-btn" style={{ height: "38px" }} onClick={onCancelLogin}>
                取消
              </button>
            )}
          </div>
          <button type="button" className="dsh-btn" onClick={onOpenSettings} disabled={busy}>配置 DeepSeek API</button>
          {onReturnToWorkbench && (
            <button type="button" className="dsh-btn" onClick={onReturnToWorkbench} disabled={busy}>返回工作台</button>
          )}
        </form>
      </div>
      {children}
    </div>
  );
}
