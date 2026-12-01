package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/identity"
)

type browserKey struct{}

// cookieValue 只讀指定的 Cookie，缺少時回傳空字串供認證層一致處理。
func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// cookie 設定只屬於這個主機的 HttpOnly Cookie，Lax 允許 OIDC 的頂層 GET 回呼。
func (s *Server) cookie(w http.ResponseWriter, name, value, path string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: path, MaxAge: seconds, HttpOnly: true,
		Secure: s.oidc.Config.SecureCookie(), SameSite: http.SameSiteLaxMode})
}

// browserAccount 讀取現行角色，並在有副作用的瀏覽器請求上檢查同源頁面取得的 CSRF 憑據。
func (s *Server) browserAccount(r *http.Request) (identity.Account, error) {
	raw := cookieValue(r, identity.CookieName)
	a, err := identity.SessionAccount(r.Context(), s.pool, raw)
	if err != nil {
		return a, err
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions &&
		subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(identity.CSRF(raw))) != 1 {
		return a, domain.Forbidden("登入驗證已更新，請重新整理頁面")
	}
	return a, nil
}

// authRoutes 提供公開登入及帳號管理入口。寫入要求自訂標頭，瀏覽器跨來源表單無法送出。
func (s *Server) authRoutes(r chi.Router) {
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if r.Method != "GET" && r.Method != "HEAD" {
				if r.Header.Get("X-SemNexus-Client") != "console" {
					writeError(w, r, domain.Forbidden("需要管理端請求標頭"))
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, 8192)
			}
			next.ServeHTTP(w, r)
		})
	})
	r.Get("/session", s.session)
	r.Post("/login", s.login)
	r.Post("/activate", s.activate)
	r.Post("/logout", s.logout)
	r.Post("/oidc/start", s.oidcStart)
	r.Get("/oidc/callback", s.oidcCallback)
	r.Route("/accounts", func(r chi.Router) {
		r.Use(s.accountAdmin)
		r.Get("/", s.accounts)
		r.Post("/", s.inviteAccount)
		r.Patch("/{id}", s.editAccount)
		r.Post("/{id}/invitation", s.renewInvitation)
	})
}

// accountAdmin 僅授權已登入的管理員管理個人帳號，使用服務憑據的呼叫方不會取得這項能力。
func (s *Server) accountAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, err := s.browserAccount(r)
		if err == nil {
			err = a.Principal().Require("admin")
		}
		if err != nil {
			writeError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), browserKey{}, a)))
	})
}

// sessionView 只在工作階段有效時提供 CSRF 憑據；匿名頁面仍可查詢本站是否啟用 SSO。
func (s *Server) sessionView(w http.ResponseWriter, a *identity.Account, raw string) {
	csrf := ""
	if a != nil {
		csrf = identity.CSRF(raw)
	}
	writeJSON(w, 200, map[string]any{"user": a, "csrf_token": csrf, "sso_enabled": s.oidc.Config.Issuer != ""})
}

// session 還原瀏覽器登入狀態，區分尚未登入與後端查詢失敗。
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	a, err := s.browserAccount(r)
	var de *domain.Error
	if errors.As(err, &de) && de.Status == http.StatusUnauthorized {
		s.sessionView(w, nil, "")
		return
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.sessionView(w, &a, cookieValue(r, identity.CookieName))
}

// signIn 把驗證、舊憑據撤銷與新工作階段放在同一筆交易，提交成功才寫 Cookie。
// 密碼驗證可返回 nil 帳號以提交失敗計數，但不會建立工作階段。
func (s *Server) signIn(w http.ResponseWriter, r *http.Request, identify func(pgx.Tx) (*identity.Account, error)) (*identity.Account, string, error) {
	var account *identity.Account
	raw, err := tx(s, r, func(t pgx.Tx) (string, error) {
		var err error
		account, err = identify(t)
		if err != nil || account == nil {
			return "", err
		}
		return identity.StartSession(r.Context(), t, account.ID, cookieValue(r, identity.CookieName))
	})
	if err != nil {
		return nil, "", err
	}
	if account == nil {
		return nil, "", domain.Unauthorized("帳號或密碼錯誤，或帳號暫時無法登入")
	}
	s.cookie(w, identity.CookieName, raw, "/", identity.SessionSeconds)
	return account, raw, nil
}

// login 檢查本地帳號及密碼，以統一錯誤回應所有登入失敗。
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	name, password := b.str("username", true, false, 1, 64), b.str("password", true, false, 1, 128)
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	a, raw, err := s.signIn(w, r, func(t pgx.Tx) (*identity.Account, error) {
		return identity.CheckPassword(r.Context(), t, *name, *password)
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.sessionView(w, a, raw)
}

// activate 兌換本地設定連結並直接登入，使受邀者不必再次輸入剛設定的密碼。
func (s *Server) activate(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	token, password := b.str("token", true, false, 1, 128), b.str("password", true, false, 1, 128)
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	a, raw, err := s.signIn(w, r, func(t pgx.Tx) (*identity.Account, error) {
		a, err := identity.Activate(r.Context(), t, *token, *password)
		return &a, err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.sessionView(w, a, raw)
}

// logout 驗證請求後立即撤銷伺服器工作階段，再清除瀏覽器 Cookie。
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, err := s.browserAccount(r); err != nil {
		writeError(w, r, err)
		return
	}
	_, err := s.pool.Exec(r.Context(), "DELETE FROM console_sessions WHERE token_hash=$1", identity.Digest(cookieValue(r, identity.CookieName)))
	if err == nil {
		s.cookie(w, identity.CookieName, "", "/", -1)
	}
	respondNoContent(w, r, err)
}

// accounts 回傳本地及 OIDC 帳號與目前狀態，供管理員核對身分。
func (s *Server) accounts(w http.ResponseWriter, r *http.Request) {
	rows, err := identity.Accounts(r.Context(), s.pool)
	respond(w, r, 200, rows, err)
}

// adminTx 在同一筆交易複核管理員與執行變更，並行降權後等待中的操作會失去授權。
func adminTx[T any](s *Server, r *http.Request, fn func(pgx.Tx) (T, error)) (T, error) {
	return tx(s, r, func(t pgx.Tx) (T, error) {
		if err := identity.AuthorizeChange(r.Context(), t, cookieValue(r, identity.CookieName)); err != nil {
			var zero T
			return zero, err
		}
		return fn(t)
	})
}

var accountRoles = []string{"reader", "writer", "reviewer", "admin"}

// inviteAccount 保留本地帳號名稱與初始角色，向管理員顯示一次設定密碼網址。
func (s *Server) inviteAccount(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	name, role := b.str("username", true, false, 1, 64), b.enum("role", true, accountRoles)
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	raw, err := adminTx(s, r, func(t pgx.Tx) (string, error) { return identity.InviteLocal(r.Context(), t, *name, *role) })
	respond(w, r, 201, map[string]string{"url": s.oidc.Config.Origin + "/activate#" + raw}, err)
}

// accountID 校驗路徑中的 UUID，使格式錯誤回傳可讀的請求錯誤。
func accountID(r *http.Request) (string, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return "", domain.Invalid("帳號 ID 格式錯誤")
	}
	return id.String(), nil
}

// renewInvitation 為本地帳號輪替啟用或重設密碼連結，只將新連結回傳給此次操作。
func (s *Server) renewInvitation(w http.ResponseWriter, r *http.Request) {
	id, err := accountID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	raw, err := adminTx(s, r, func(t pgx.Tx) (string, error) { return identity.Invite(r.Context(), t, id) })
	respond(w, r, 200, map[string]string{"url": s.oidc.Config.Origin + "/activate#" + raw}, err)
}

// editAccount 僅容許管理員修改指定角色與啟用狀態，並將操作者身分帶入交易中複核。
func (s *Server) editAccount(w http.ResponseWriter, r *http.Request) {
	id, err := accountID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	b, err := readBody(r, false)
	if err != nil {
		writeError(w, r, err)
		return
	}
	role, enabled := b.enum("role", false, accountRoles), b.boolean("enabled", false)
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	actor := r.Context().Value(browserKey{}).(identity.Account)
	a, err := adminTx(s, r, func(t pgx.Tx) (identity.Account, error) {
		return identity.UpdateAccount(r.Context(), t, actor.ID, id, role, enabled)
	})
	respond(w, r, 200, a, err)
}

// oidcStart 建立瀏覽器綁定的單次授權請求；回傳提供者網址，由管理端發起頂層導覽。
func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(r, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	path := b.str("return_path", false, false, 0, 512)
	if err = b.err(); err != nil {
		writeError(w, r, err)
		return
	}
	_, oauth, err := s.oidc.Client(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	var browser string
	authURL, err := tx(s, r, func(t pgx.Tx) (string, error) {
		var u string
		var err error
		u, browser, err = identity.BeginFlow(r.Context(), t, oauth, deref(path))
		return u, err
	})
	if err == nil {
		s.cookie(w, identity.FlowCookie, browser, identity.CallbackPath, 600)
	}
	respond(w, r, 200, map[string]string{"url": authURL}, err)
}

// oidcCallback 消耗 state、交換並驗證授權碼，再簽發工作階段；回呼內容不進日誌或返回網址。
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fail := func() { http.Redirect(w, r, s.oidc.Config.Origin+"/login?sso=failed", http.StatusSeeOther) }
	f, err := tx(s, r, func(t pgx.Tx) (identity.Flow, error) {
		return identity.ConsumeFlow(r.Context(), t, q.Get("state"), cookieValue(r, identity.FlowCookie))
	})
	if err != nil {
		fail()
		return
	}
	s.cookie(w, identity.FlowCookie, "", identity.CallbackPath, -1)
	if q.Get("error") != "" || q.Get("code") == "" {
		fail()
		return
	}
	sub, err := s.oidc.Exchange(r.Context(), q.Get("code"), f)
	if err != nil {
		fail()
		return
	}
	_, _, err = s.signIn(w, r, func(t pgx.Tx) (*identity.Account, error) {
		a, err := identity.FederatedAccount(r.Context(), t, sub)
		return &a, err
	})
	if err != nil {
		fail()
		return
	}
	http.Redirect(w, r, s.oidc.Config.Origin+f.ReturnPath, http.StatusSeeOther)
}
