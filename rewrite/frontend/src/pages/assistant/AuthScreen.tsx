import { useState } from "react";
import type { FormEvent } from "react";
import { FishLogo } from "./icons";

interface AuthScreenProps {
  account: string;
  password: string;
  proxy: string;
  agree: boolean;
  busy: boolean;
  loggingIn: boolean;
  error: string;
  onAccountChange: (value: string) => void;
  onPasswordChange: (value: string) => void;
  onProxyChange: (value: string) => void;
  onAgreeChange: (value: boolean) => void;
  onSubmit: (event: FormEvent) => void;
  onCancelLogin: () => void;
}

export default function AuthScreen({
  account,
  password,
  proxy,
  agree,
  busy,
  loggingIn,
  error,
  onAccountChange,
  onPasswordChange,
  onProxyChange,
  onAgreeChange,
  onSubmit,
  onCancelLogin,
}: AuthScreenProps) {
  const [showPassword, setShowPassword] = useState(false);

  return (
    <div className="dsh-root">
      <div className="dsh-auth-stage">
        <form className="dsh-auth-card" onSubmit={onSubmit} autoComplete="off">
          <div className="dsh-auth-brand">
            <FishLogo size={36} />
            <h1>智能助手 · DeepSeek Harness</h1>
            <p>登录太极AI 网页账号以开启对话与本地项目协同</p>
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
                placeholder="输入太极AI 网页账号"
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
                placeholder="输入密码（仅用于本次桌面会话）"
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

          <label style={{ display: "flex", alignItems: "flex-start", gap: "8px", fontSize: "12.5px", color: "var(--dsw-alias-label-secondary)", cursor: "pointer" }}>
            <input
              type="checkbox"
              checked={agree}
              disabled={busy}
              style={{ marginTop: "2px" }}
              onChange={(e) => onAgreeChange(e.target.checked)}
            />
            <span>我已阅读并同意太极AI 网页的用户协议和隐私政策</span>
          </label>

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
              disabled={busy || !account.trim() || !password || !agree}
            >
              {loggingIn ? "正在登录…" : "登录网页账号"}
            </button>
            {loggingIn && (
              <button type="button" className="dsh-btn" style={{ height: "38px" }} onClick={onCancelLogin}>
                取消
              </button>
            )}
          </div>
        </form>
      </div>
    </div>
  );
}
