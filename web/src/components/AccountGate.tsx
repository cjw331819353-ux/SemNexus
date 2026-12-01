import { LoginOutlined } from "@ant-design/icons";
import { Alert, App, Button, Divider, Form, Input, Spin } from "antd";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link, Navigate, useLocation, useNavigate } from "react-router-dom";
import type { Account, Session } from "../api/account";
import { api, ApiError, setCSRF } from "../api/client";

/** 讀取登入錯誤的詳細訊息，網路中斷或非標準錯誤亦可顯示。 */
function reason(error: unknown): string {
  return error instanceof Error ? error.message : "無法連線到登入服務";
}

/** 登入與啟用共用的畫面。啟用憑據從網址片段取出後只保留在本頁記憶體。 */
function SignIn({ sso, activation, accept }: {
  sso: boolean; activation: boolean; accept: (session: Session) => void;
}) {
  const loc = useLocation();
  const navigate = useNavigate();
  const [token, setToken] = useState(() => activation ? loc.hash.slice(1) : "");
  const [busy, setBusy] = useState<"local" | "sso" | null>(null);
  const [error, setError] = useState(
    activation && !token ? "設定連結缺少憑據，請重新開啟管理員提供的完整連結。" :
    new URLSearchParams(loc.search).get("sso") === "failed" ? "單一登入未完成，請重試或聯絡管理員。" : "",
  );

  useEffect(() => {
    if (activation && loc.hash) {
      setToken(loc.hash.slice(1));
      setError("");
      navigate(loc.pathname + loc.search, { replace: true });
    }
  }, [activation, loc.hash, loc.pathname, loc.search, navigate]);

  /** 送出本地密碼或兌換邀請，成功後由外層切換到原先請求的頁面。 */
  async function submit(values: { username?: string; password: string }) {
    setBusy("local");
    setError("");
    try {
      const session = activation
        ? await api.post<Session>("/auth/activate", { token, password: values.password })
        : await api.post<Session>("/auth/login", { username: values.username, password: values.password });
      accept(session);
    } catch (e) { setError(reason(e)); }
    finally { setBusy(null); }
  }

  /** 向同源伺服器取得單次授權網址，讓提供者導回使用者原本開啟的管理頁。 */
  async function federated() {
    setBusy("sso");
    setError("");
    try {
      const { url } = await api.post<{ url: string }>("/auth/oidc/start", {
        return_path: loc.pathname === "/login" ? "/" : loc.pathname,
      });
      window.location.assign(url);
    } catch (e) {
      setError(reason(e));
      setBusy(null);
    }
  }

  return (
    <main className="login-page">
      <section className="login-card" aria-labelledby="login-title">
        <div className="brand"><span className="brand-mark" aria-hidden="true" />SemNexus</div>
        <h1 id="login-title">{activation ? "設定帳號密碼" : "登入管理端"}</h1>
        {activation && <p className="login-note">設定完成後會直接登入。密碼至少需要 12 個字元。</p>}
        {error && <Alert type="error" showIcon message={error} />}
        <Form layout="vertical" requiredMark={false} onFinish={submit} disabled={busy !== null}>
          {!activation && (
            <Form.Item name="username" label="帳號" rules={[{ required: true, message: "請輸入帳號" }]}>
              <Input autoComplete="username" autoFocus autoCapitalize="none" maxLength={64} />
            </Form.Item>
          )}
          <Form.Item name="password" label={activation ? "新密碼" : "密碼"}
            rules={[{ required: true, message: "請輸入密碼" }, ...(activation ? [{ min: 12, message: "密碼至少需要 12 個字元" }] : [])]}>
            <Input.Password autoFocus={activation} autoComplete={activation ? "new-password" : "current-password"} />
          </Form.Item>
          {activation && <Form.Item name="confirmation" label="確認新密碼" dependencies={["password"]}
            rules={[{ required: true, message: "請再次輸入新密碼" }, ({ getFieldValue }) => ({
              validator: async (_, value) => {
                if (value && value !== getFieldValue("password")) throw new Error("兩次輸入的密碼不同");
              },
            })]}>
            <Input.Password autoComplete="new-password" />
          </Form.Item>}
          <Button block type="primary" htmlType="submit" loading={busy === "local"} disabled={busy === "sso" || (activation && !token)}>
            {activation ? "設定密碼並登入" : "登入"}
          </Button>
        </Form>
        {!activation && sso && <><Divider plain>或</Divider>
          <Button block icon={<LoginOutlined />} loading={busy === "sso"} disabled={busy === "local"} onClick={federated}>
            使用公司帳號登入（SSO）
          </Button></>}
        {activation ? <Link to="/login" replace>返回登入</Link> :
          <p className="login-note">首次登入或忘記密碼時，請向管理員索取設定連結。</p>}
      </section>
    </main>
  );
}

/** 還原伺服器工作階段後才掛載業務頁面；登入、登出或換帳號時清除舊畫面及跨分頁快取。 */
export function AccountGate({ children }: {
  children: (account: Account, logout: () => Promise<void>) => ReactNode;
}) {
  const loc = useLocation();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const [session, setSession] = useState<Session | null>(null);
  const [error, setError] = useState("");
  const sequence = useRef(0);
  const channel = useRef<BroadcastChannel | null>(null);

  /** 同步記憶體中的 CSRF 憑據和 React 狀態，畫面上不保存 Cookie 或密碼。 */
  const apply = useCallback((value: Session) => {
    ++sequence.current;
    setCSRF(value.csrf_token);
    setError("");
    setSession(value);
  }, []);

  /** 避免較慢的舊查詢覆蓋已完成的登入，並讓服務中斷時能原頁重試。 */
  const refresh = useCallback(async () => {
    const id = ++sequence.current;
    try {
      const current = await api.get<Session>("/auth/session");
      if (sequence.current === id) apply(current);
    } catch (e) { if (sequence.current === id) setError(reason(e)); }
  }, [apply]);

  useEffect(() => {
    try { localStorage.removeItem("semnexus.apiKey"); } catch { /* 限制儲存的瀏覽器仍可使用 Cookie。 */ }
    void refresh();
    if ("BroadcastChannel" in window) {
      channel.current = new BroadcastChannel("semnexus-account");
      channel.current.onmessage = refresh;
    }
    window.addEventListener("focus", refresh);
    window.addEventListener("semnexus:expired", refresh);
    return () => {
      ++sequence.current;
      channel.current?.close();
      window.removeEventListener("focus", refresh);
      window.removeEventListener("semnexus:expired", refresh);
    };
  }, [refresh]);

  /** 通知其他分頁重新讀取工作階段，啟用完成後移除設定密碼頁的歷史記錄。 */
  function accept(current: Session) {
    apply(current);
    channel.current?.postMessage("changed");
    if (loc.pathname === "/activate" || loc.pathname === "/login") navigate("/", { replace: true });
  }

  /** 等伺服器撤銷 Cookie 後才卸載已登入頁面，網路錯誤保留重試機會。 */
  async function logout() {
    try {
      await api.post("/auth/logout");
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 401)) { message.error(reason(e)); return; }
    }
    if (session) apply({ ...session, user: null, csrf_token: "" });
    channel.current?.postMessage("changed");
  }

  if (error) return <main className="login-page"><Alert type="error" showIcon message={error}
    action={<Button onClick={refresh}>重新連線</Button>} /></main>;
  if (!session) return <main className="login-page"><Spin size="large" aria-label="正在讀取登入狀態" /></main>;
  const activation = loc.pathname === "/activate";
  if (activation || !session.user) return <SignIn key={activation ? "activate" : "login"}
    activation={activation} sso={session.sso_enabled} accept={accept} />;
  if (loc.pathname === "/login") return <Navigate to="/" replace />;
  return children(session.user, logout);
}
