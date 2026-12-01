// Package identity 管理瀏覽器帳號與登入憑據。所有工作階段以資料庫內的當前角色授權。
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

const CookieName = "semnexus_session"
const SessionSeconds = 8 * 60 * 60

var usernamePattern = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,63}$")

// Account 對管理端公開帳號狀態。OIDC 身分以 issuer 和 subject 唯一識別。
type Account struct {
	ID          string  `json:"id"`
	Username    *string `json:"username"`
	DisplayName string  `json:"display_name"`
	Issuer      *string `json:"issuer"`
	Subject     *string `json:"subject"`
	Role        string  `json:"role"`
	Enabled     bool    `json:"enabled"`
	Ready       bool    `json:"ready"`
}

const accountColumns = "a.id::text, a.username, a.display_name, a.issuer, a.subject, a.role, a.enabled, (a.password_hash IS NOT NULL OR a.issuer IS NOT NULL)"

// readAccount 統一讀取帳號投影，避免把密碼雜湊帶入 API。
func readAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.Username, &a.DisplayName, &a.Issuer, &a.Subject, &a.Role, &a.Enabled, &a.Ready)
	return a, err
}

// Principal 用本地帳號名或具命名空間的 OIDC 帳號 ID 留下穩定的審計身分。
func (a Account) Principal() domain.Principal {
	name := "sso:" + a.ID
	if a.Username != nil {
		name = *a.Username
	}
	return domain.Principal{Name: name, Role: a.Role}
}

// Token 以系統亂數產生 256 位元的 Cookie、邀請與登入挑戰。
func Token() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Digest 產生固定長度的索引；資料庫中持久化的摘要不能當作登入憑據使用。
func Digest(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// CSRF 從 HttpOnly Cookie 派生獨立用途的請求憑據，透過同源 session API 交給前端。
func CSRF(raw string) string { return hex.EncodeToString(Digest("semnexus-csrf:" + raw)) }

// SessionAccount 每次請求連同帳號狀態讀取角色，已到期、登出或停用時視為未登入。
func SessionAccount(ctx context.Context, pool *pgxpool.Pool, raw string) (Account, error) {
	if len(raw) != 43 {
		return Account{}, domain.Unauthorized("請登入管理端")
	}
	a, err := readAccount(pool.QueryRow(ctx, "SELECT "+accountColumns+` FROM console_sessions s
        JOIN console_accounts a ON a.id=s.account_id
        WHERE s.token_hash=$1 AND s.expires_at>now() AND a.enabled`, Digest(raw)))
	if store.IsNoRows(err) {
		return a, domain.Unauthorized("登入已失效，請重新登入")
	}
	return a, err
}

// StartSession 在驗證帳號的同一筆交易中輪替瀏覽器的舊工作階段，並回收過期記錄。
func StartSession(ctx context.Context, tx pgx.Tx, id, previous string) (string, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM console_sessions WHERE expires_at<=now() OR token_hash=$1", Digest(previous)); err != nil {
		return "", err
	}
	raw := Token()
	_, err := tx.Exec(ctx, `INSERT INTO console_sessions (token_hash, account_id, expires_at)
        VALUES ($1,$2,now()+$3*interval '1 second')`, Digest(raw), id, SessionSeconds)
	return raw, err
}

// InviteLocal 保留不區分大小寫的本地帳號並在同一筆交易中簽發設定密碼連結。
func InviteLocal(ctx context.Context, tx pgx.Tx, username, role string) (string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return "", domain.Invalid("帳號限 1 至 64 個英文字母、數字、點、底線或連字號，開頭須為英數字")
	}
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO console_accounts(username, display_name, role) VALUES($1,$1,$2)
        ON CONFLICT(username) DO NOTHING RETURNING id::text`, username, role).Scan(&id)
	if store.IsNoRows(err) {
		return "", domain.Conflict("此帳號已存在")
	}
	if err != nil {
		return "", err
	}
	return Invite(ctx, tx, id)
}

// Invite 在帳號鎖下輪替單次憑據；使用者兌換連結前，原密碼繼續有效。
func Invite(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	var eligible bool
	err := tx.QueryRow(ctx, "SELECT enabled AND username IS NOT NULL FROM console_accounts WHERE id=$1 FOR UPDATE", id).Scan(&eligible)
	if store.IsNoRows(err) {
		return "", domain.NotFound("找不到帳號")
	}
	if err != nil {
		return "", err
	}
	if !eligible {
		return "", domain.Conflict("只有啟用中的本地帳號可以設定密碼")
	}
	raw := Token()
	_, err = tx.Exec(ctx, `INSERT INTO console_invitations(token_hash,account_id,expires_at) VALUES($1,$2,now()+interval '24 hours')
        ON CONFLICT(account_id) DO UPDATE SET token_hash=excluded.token_hash,expires_at=excluded.expires_at`, Digest(raw), id)
	return raw, err
}

// lockManagement 將帳號管理操作排序，密碼登入與一般業務請求可繼續處理。
func lockManagement(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('semnexus/console/accounts',0))")
	return err
}

// AuthorizeChange 在管理交易取得鎖後複核現行工作階段，避免已降權的管理員並行簽發邀請。
func AuthorizeChange(ctx context.Context, tx pgx.Tx, raw string) error {
	if err := lockManagement(ctx, tx); err != nil {
		return err
	}
	var allowed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM console_sessions s JOIN console_accounts a ON a.id=s.account_id
        WHERE s.token_hash=$1 AND s.expires_at>now() AND a.enabled AND a.role='admin')`, Digest(raw)).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return domain.Forbidden("需要管理員權限")
	}
	return nil
}

// Bootstrap 僅允許資料庫操作員建立首名管理員或重發尚未兌換的首張邀請，並行執行也會序列化。
func Bootstrap(ctx context.Context, tx pgx.Tx) (string, error) {
	if err := lockManagement(ctx, tx); err != nil {
		return "", err
	}
	var established bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM console_accounts WHERE role='admin' AND enabled AND (password_hash IS NOT NULL OR issuer IS NOT NULL))").Scan(&established); err != nil {
		return "", err
	}
	if established {
		return "", domain.Conflict("已有管理員，請在管理端的帳號管理簽發連結")
	}
	var id string
	err := tx.QueryRow(ctx, "SELECT id::text FROM console_accounts WHERE username='admin' AND role='admin' AND enabled AND password_hash IS NULL FOR UPDATE").Scan(&id)
	if store.IsNoRows(err) {
		return InviteLocal(ctx, tx, "admin", "admin")
	}
	if err != nil {
		return "", err
	}
	return Invite(ctx, tx, id)
}

// RecoverAdmin 讓資料庫操作員協助已啟用的初始管理員重設密碼，維持帳號現有的角色與啟用狀態。
func RecoverAdmin(ctx context.Context, tx pgx.Tx) (string, error) {
	var id string
	err := tx.QueryRow(ctx, "SELECT id::text FROM console_accounts WHERE username='admin' AND role='admin' AND enabled AND password_hash IS NOT NULL FOR UPDATE").Scan(&id)
	if store.IsNoRows(err) {
		return "", domain.Conflict("找不到已啟用的本地管理員 admin")
	}
	if err != nil {
		return "", err
	}
	return Invite(ctx, tx, id)
}

// Activate 驗證邀請後設定新密碼、撤銷全部舊工作階段並消耗憑據，任一步失敗皆可回滾。
func Activate(ctx context.Context, tx pgx.Tx, raw, password string) (Account, error) {
	if utf8.RuneCountInString(password) < 12 || len(password) > 72 {
		return Account{}, domain.Invalid("密碼至少 12 個字元，UTF-8 編碼上限 72 位元組")
	}
	invalid := domain.Invalid("設定連結已失效，請向管理員索取新連結")
	if len(raw) != 43 {
		return Account{}, invalid
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT a.id::text FROM console_accounts a JOIN console_invitations i ON i.account_id=a.id
        WHERE i.token_hash=$1 AND i.expires_at>now() AND a.enabled FOR UPDATE OF a`, Digest(raw)).Scan(&id)
	if store.IsNoRows(err) {
		return Account{}, invalid
	}
	if err != nil {
		return Account{}, err
	}
	tag, err := tx.Exec(ctx, "DELETE FROM console_invitations WHERE account_id=$1 AND token_hash=$2 AND expires_at>now()", id, Digest(raw))
	if err != nil {
		return Account{}, err
	}
	if tag.RowsAffected() != 1 {
		return Account{}, invalid
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return Account{}, err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM console_sessions WHERE account_id=$1", id); err != nil {
		return Account{}, err
	}
	return readAccount(tx.QueryRow(ctx, "UPDATE console_accounts a SET password_hash=$2, failures=0, locked_until=NULL WHERE id=$1 RETURNING "+accountColumns, id, string(hashed)))
}

// dummyHash 與實際密碼使用同一成本，未知、未啟用與無密碼的帳號都會執行一次比較。
var dummyHash = func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte(Token()), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return hash
}()

// CheckPassword 在帳號鎖內檢查密碼；失敗回傳空帳號讓呼叫端提交失敗計數，五次後冷卻十五分鐘。
func CheckPassword(ctx context.Context, tx pgx.Tx, username, password string) (*Account, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	var id string
	var hash *string
	var locked bool
	err := tx.QueryRow(ctx, `SELECT id::text, password_hash, COALESCE(locked_until>now(),false)
        FROM console_accounts WHERE username=$1 AND enabled FOR UPDATE`, username).Scan(&id, &hash, &locked)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if hash == nil || locked || len(password) > 72 {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte("unavailable"))
		return nil, nil
	}
	if bcrypt.CompareHashAndPassword([]byte(*hash), []byte(password)) != nil {
		_, err = tx.Exec(ctx, `UPDATE console_accounts SET
            locked_until=CASE WHEN failures>=4 THEN now()+interval '15 minutes' ELSE NULL END,
            failures=CASE WHEN failures>=4 THEN 0 ELSE failures+1 END WHERE id=$1`, id)
		return nil, err
	}
	a, err := readAccount(tx.QueryRow(ctx, "UPDATE console_accounts a SET failures=0,locked_until=NULL WHERE id=$1 RETURNING "+accountColumns, id))
	return &a, err
}

// Accounts 以可辨識的顯示名排序，傳回所有本地與同盟帳號供管理員核對及調整。
func Accounts(ctx context.Context, pool *pgxpool.Pool) ([]Account, error) {
	rows, err := pool.Query(ctx, "SELECT "+accountColumns+" FROM console_accounts a ORDER BY a.display_name, a.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Account{}
	for rows.Next() {
		a, err := readAccount(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// UpdateAccount 禁止管理員變更自己的權限，停用目標帳號時一併撤銷工作階段與邀請。
func UpdateAccount(ctx context.Context, tx pgx.Tx, actor, id string, role *string, enabled *bool) (Account, error) {
	if actor == id {
		return Account{}, domain.Conflict("請由另一名管理員調整你的帳號")
	}
	a, err := readAccount(tx.QueryRow(ctx, "UPDATE console_accounts a SET role=coalesce($2,role),enabled=coalesce($3,enabled) WHERE id=$1 RETURNING "+accountColumns, id, role, enabled))
	if store.IsNoRows(err) {
		return a, domain.NotFound("找不到帳號")
	}
	if err != nil {
		return a, err
	}
	if !a.Enabled {
		if _, err = tx.Exec(ctx, "DELETE FROM console_sessions WHERE account_id=$1", id); err != nil {
			return a, err
		}
		_, err = tx.Exec(ctx, "DELETE FROM console_invitations WHERE account_id=$1", id)
	}
	return a, err
}
