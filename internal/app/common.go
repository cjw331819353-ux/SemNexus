// Package app 實現平台用例（業務域、主題域、術語、別名、建議、反饋），
// 業務規則與 Python 核心（service/semnexus/app）逐條對齊，由黑盒契約測試保證一致。
package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/engine"
)

// Service 匯集用例需要的依賴。
type Service struct {
	Engine   *engine.Client
	Config   config.Config
	profiles inferProfileCache
}

// audit 寫審計日誌；payload 為 nil 時存 NULL。
func audit(ctx context.Context, tx pgx.Tx, actor domain.Principal, action, entity string, entityID *int64, payload any) error {
	var raw []byte
	if payload != nil {
		var err error
		if raw, err = json.Marshal(payload); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO audit_log (actor, action, entity, entity_id, payload) VALUES ($1, $2, $3, $4, $5)`,
		actor.Name, action, entity, entityID, raw)
	return err
}

// enqueueTerm 寫入 outbox，由索引 worker 刷新該術語的檢索文檔與詞典版本。
func enqueueTerm(ctx context.Context, tx pgx.Tx, termID int64) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO outbox (entity, entity_id, event) VALUES ('term', $1, 'reindex')`, termID)
	return err
}

// likeEscape 轉義 LIKE 通配符，用於按路徑前綴匹配子樹。
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ptr 返回值的指針，便於構造可空字段。
func ptr[T any](v T) *T { return &v }
