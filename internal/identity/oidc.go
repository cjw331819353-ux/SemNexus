package identity

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

const CallbackPath = "/api/v1/auth/oidc/callback"
const FlowCookie = "semnexus_oidc"

var consolePath = regexp.MustCompile("^/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]*$")

// OIDC 延遲探索提供者並重用金鑰快取，提供者暫時離線時本地登入仍可用。
type OIDC struct {
	Config   config.Console
	mu       sync.Mutex
	provider *oidc.Provider
	client   *http.Client
}

// NewOIDC 設定外部請求逾時；啟動核心時不需要連到身分提供者。
func NewOIDC(c config.Console) *OIDC {
	return &OIDC{Config: c, client: &http.Client{Timeout: 10 * time.Second}}
}

// Client 探索已設定的 issuer，成功後共用其公開金鑰及授權端點；失敗允許下次登入重試。
func (o *OIDC) Client(ctx context.Context) (*oidc.Provider, oauth2.Config, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var oauth oauth2.Config
	if o.Config.Issuer == "" {
		return nil, oauth, domain.Unavailable("尚未設定單一登入")
	}
	if o.provider == nil {
		p, err := oidc.NewProvider(oidc.ClientContext(ctx, o.client), o.Config.Issuer)
		if err != nil {
			return nil, oauth, domain.Unavailable("暫時無法連線到單一登入服務")
		}
		o.provider = p
	}
	oauth = oauth2.Config{ClientID: o.Config.ClientID, ClientSecret: o.Config.ClientSecret, Endpoint: o.provider.Endpoint(),
		RedirectURL: o.Config.Origin + CallbackPath, Scopes: []string{oidc.ScopeOpenID, "profile"}}
	if oauth.ClientSecret == "" {
		oauth.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	return o.provider, oauth, nil
}

// Flow 在十分鐘內把單次 state、瀏覽器 Cookie、nonce、PKCE 與返回頁面綁在一起。
type Flow struct{ Nonce, Verifier, ReturnPath string }

// BeginFlow 只接受管理端內的路徑並保存驗證材料；交給瀏覽器的前端 URL 只包含 PKCE 挑戰。
func BeginFlow(ctx context.Context, tx pgx.Tx, oauth oauth2.Config, path string) (authURL, browser string, err error) {
	if len(path) > 512 || !consolePath.MatchString(path) {
		path = "/"
	}
	if _, err = tx.Exec(ctx, "DELETE FROM console_oidc_flows WHERE expires_at<=now()"); err != nil {
		return
	}
	state, browser, nonce, verifier := Token(), Token(), Token(), oauth2.GenerateVerifier()
	_, err = tx.Exec(ctx, `INSERT INTO console_oidc_flows(state_hash,browser_hash,nonce,verifier,return_path,expires_at)
        VALUES($1,$2,$3,$4,$5,now()+interval '10 minutes')`, Digest(state), Digest(browser), nonce, verifier, path)
	return oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), browser, err
}

// ConsumeFlow 先原子消耗瀏覽器專屬 state，防止逾期、重播或不同瀏覽器的回呼兌換授權碼。
func ConsumeFlow(ctx context.Context, tx pgx.Tx, state, browser string) (Flow, error) {
	var f Flow
	if len(state) != 43 || len(browser) != 43 {
		return f, domain.Unauthorized("單一登入請求已失效")
	}
	err := tx.QueryRow(ctx, `DELETE FROM console_oidc_flows WHERE state_hash=$1 AND browser_hash=$2 AND expires_at>now()
        RETURNING nonce,verifier,return_path`, Digest(state), Digest(browser)).Scan(&f.Nonce, &f.Verifier, &f.ReturnPath)
	if store.IsNoRows(err) {
		return f, domain.Unauthorized("單一登入請求已失效")
	}
	return f, err
}

// Subject 是通過 ID Token 簽章、issuer、audience、時效與 nonce 檢查的身分。
type Subject struct{ Issuer, ID, Name string }

// Exchange 用 PKCE 交換授權碼並驗證 ID Token；所有 OAuth 憑據只存在於本次伺服器請求。
func (o *OIDC) Exchange(ctx context.Context, code string, f Flow) (Subject, error) {
	var sub Subject
	p, oauth, err := o.Client(ctx)
	if err != nil {
		return sub, err
	}
	invalid := domain.Unauthorized("單一登入驗證失敗")
	ctx = oidc.ClientContext(ctx, o.client)
	token, err := oauth.Exchange(ctx, code, oauth2.VerifierOption(f.Verifier))
	if err != nil {
		return sub, invalid
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := p.Verifier(&oidc.Config{ClientID: oauth.ClientID}).Verify(ctx, raw)
	if err != nil || id.Issuer != o.Config.Issuer || id.Subject == "" || id.Nonce != f.Nonce {
		return sub, invalid
	}
	var claims struct {
		Name            string `json:"name"`
		Preferred       string `json:"preferred_username"`
		AuthorizedParty string `json:"azp"`
	}
	if err := id.Claims(&claims); err != nil || ((claims.AuthorizedParty != "" || len(id.Audience) > 1) && claims.AuthorizedParty != oauth.ClientID) {
		return sub, invalid
	}
	name := strings.TrimSpace(claims.Name)
	if name == "" {
		name = strings.TrimSpace(claims.Preferred)
	}
	if name == "" {
		name = id.Subject
	}
	if len(id.Subject) > 255 || strings.ContainsRune(id.Subject, 0) || strings.ContainsRune(name, 0) {
		return sub, invalid
	}
	display := []rune(name)
	return Subject{id.Issuer, id.Subject, string(display[:min(len(display), 128)])}, nil
}

// FederatedAccount 以 issuer 與 sub 唯一建立 reader；後續登入只更新顯示名，保留管理員指定的權限。
func FederatedAccount(ctx context.Context, tx pgx.Tx, sub Subject) (Account, error) {
	a, err := readAccount(tx.QueryRow(ctx, `INSERT INTO console_accounts AS a(issuer,subject,display_name,role)
        VALUES($1,$2,$3,'reader') ON CONFLICT(issuer,subject) DO UPDATE SET display_name=excluded.display_name
        WHERE a.enabled RETURNING `+accountColumns, sub.Issuer, sub.ID, sub.Name))
	if store.IsNoRows(err) {
		return a, domain.Forbidden("此帳號已停用")
	}
	return a, err
}
