package domain

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// ---------------- 角色與權限 ----------------

// roleLevel 角色等級：數值越大權限越高，高等級自動擁有低等級的權限。
var roleLevel = map[string]int{"reader": 0, "writer": 1, "reviewer": 2, "admin": 3}

// Principal 是已認證的調用方。
type Principal struct {
	Name string // 用於審計與 created_by / updated_by
	Role string // reader | writer | reviewer | admin
}

type principalContextKey struct{}

// WithPrincipal 將已認證的身分附於請求，使下游消費投影可套用相同的欄位權限。
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

// RequestPrincipal 從本次請求讀取角色。缺少身分時不開放受限制的物理資訊。
func RequestPrincipal(ctx context.Context) Principal {
	p, _ := ctx.Value(principalContextKey{}).(Principal)
	return p
}

// Has 判斷調用方是否擁有指定角色（或更高）的權限。
func (p Principal) Has(role string) bool {
	lv, ok := roleLevel[p.Role]
	return ok && lv >= roleLevel[role]
}

// Require 不滿足權限時返回 403，信息與 Python 版保持一致。
func (p Principal) Require(role string) error {
	if !p.Has(role) {
		return Forbidden("需要 %s 權限（當前 %s）", role, p.Role)
	}
	return nil
}

// ---------------- 術語生命週期 ----------------

// transition 描述一個生命週期動作：允許的源狀態、目標狀態、所需最低角色。
type transition struct {
	sources []string
	target  string
	role    string
}

// transitions draft → in_review → published → deprecated
var transitions = map[string]transition{
	"submit":    {sources: []string{"draft"}, target: "in_review", role: "writer"},
	"reject":    {sources: []string{"in_review"}, target: "draft", role: "reviewer"},
	"approve":   {sources: []string{"in_review"}, target: "published", role: "reviewer"},
	"deprecate": {sources: []string{"published"}, target: "deprecated", role: "reviewer"},
}

// IsLifecycleAction 判斷是否為合法的生命週期動作名。
func IsLifecycleAction(action string) bool {
	_, ok := transitions[action]
	return ok
}

// RequiredRole 返回執行某個生命週期動作所需的最低角色。
func RequiredRole(action string) string { return transitions[action].role }

// NextStatus 計算執行動作後的狀態；源狀態不允許時返回 409。
func NextStatus(current, action string) (string, error) {
	t, ok := transitions[action]
	if !ok {
		return "", Conflict("未知操作：%s", action)
	}
	if !slices.Contains(t.sources, current) {
		src := slices.Clone(t.sources)
		slices.Sort(src)
		return "", Conflict("狀態 %s 不能執行 %s（允許的源狀態：%s）", current, action, strings.Join(src, ", "))
	}
	return t.target, nil
}

// ---------------- 取值約束（與 Python schemas 保持一致） ----------------

var (
	// CodePattern 業務域 / 主題域 / 數據源編碼。
	CodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	// TermCodePattern 術語編碼，允許點號分段。
	TermCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,127}$`)
)

// 枚舉取值。
var (
	TermTypes  = []string{"metric", "dimension", "attribute", "dim_value", "entity", "rule", "time_expr", "concept", "hierarchy", "model"}
	TermStatus = []string{"draft", "in_review", "published", "deprecated"}
	// Visibilities：public 是使用者會說出口的詞彙；internal 是計算管線（鍵、關聯鍵、度量欄位等）。
	Visibilities = []string{"public", "internal"}
	AliasTypes   = []string{"slang", "abbr", "colloquial", "english", "typo", "legacy", "synonym"}
	ActiveState  = []string{"active", "inactive"}
)

// 數據綁定層的枚舉（與 Python schemas 一致）。
var (
	SourceKinds    = []string{"sql", "openapi"}
	DatasetKinds   = []string{"table", "view", "api", "query"}
	FieldLocations = []string{"column", "query", "path", "header", "cookie", "body", "response"}
	BindingRoles   = []string{"metric", "dimension", "filter", "key"}
	ValueOperators = []string{"eq", "in", "between", "like", "ne", "not_in"}
)
