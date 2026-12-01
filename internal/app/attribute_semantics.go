package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
	"slices"
	"time"
	_ "time/tzdata" // 精簡容器也能驗證 IANA 時區。
)

// EntityKey 保留備用鍵的名稱及組合欄位順序。
type EntityKey[T any] struct {
	Name  string `json:"key_name"`
	Attrs []T    `json:"attrs"`
}

// EntitySemantics 共用資料庫的屬性識別碼與發布時展開的術語引用形狀。
type EntitySemantics[T any] struct {
	EntityKind    *string        `json:"entity_kind,omitempty"`
	Abstract      bool           `json:"abstract,omitempty"`
	TemporalMode  *string        `json:"temporal_mode,omitempty"`
	EventTime     *T             `json:"event_time_attr,omitempty"`
	SnapshotTime  *T             `json:"snapshot_time_attr,omitempty"`
	ValidFrom     *T             `json:"valid_from_attr,omitempty"`
	ValidTo       *T             `json:"valid_to_attr,omitempty"`
	Display       *T             `json:"display_attr,omitempty"`
	Timezone      *string        `json:"timezone,omitempty"`
	AlternateKeys []EntityKey[T] `json:"alternate_keys,omitempty"`
}

// AttributeSemantics 描述值域、可見性及可用操作。capabilities 的 null 表示沿用舊能力，空清單表示全停用。
type AttributeSemantics struct {
	Nullable      *bool               `json:"nullable,omitempty"`
	MultiValued   bool                `json:"multi_valued,omitempty"`
	Sensitivity   *string             `json:"sensitivity,omitempty"`
	SemanticRole  *string             `json:"semantic_role,omitempty"`
	Capabilities  []string            `json:"capabilities"`
	Precision     *int                `json:"precision,omitempty"`
	Scale         *int                `json:"scale,omitempty"`
	DisplayFormat *string             `json:"display_format,omitempty"`
	ValueDomain   *domain.ValueDomain `json:"value_domain,omitempty"`
	Expression    *string             `json:"expression,omitempty"`
}

// loadEntityKeys 依備用鍵名稱排序，確保未變更的實體有穩定的版本摘要。
func loadEntityKeys(ctx context.Context, tx pgx.Tx, id int64) ([]EntityKey[int64], error) {
	rows, err := tx.Query(ctx, "SELECT key_name,attr_ids FROM entity_key WHERE entity_term_id=$1 ORDER BY key_name", id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EntityKey[int64]])
}

// attrIDs 收集實體時間、展示及備用鍵引用，一次載入它們的術語資料。
func (d *entityDef) attrIDs() []int64 {
	out := idsOf(d.EventTime, d.SnapshotTime, d.ValidFrom, d.ValidTo, d.Display)
	for _, key := range d.AlternateKeys {
		out = append(out, key.Attrs...)
	}
	return out
}

// expandEntity 將實體的物理識別碼轉換成可直接回寫的術語引用，保持組合鍵順序。
func expandEntity(d *entityDef, m map[int64]*metaTerm) EntitySemantics[TermRefOut] {
	out := EntitySemantics[TermRefOut]{EntityKind: d.EntityKind, Abstract: d.Abstract, TemporalMode: d.TemporalMode, Timezone: d.Timezone,
		EventTime: refOf(m, d.EventTime), SnapshotTime: refOf(m, d.SnapshotTime), ValidFrom: refOf(m, d.ValidFrom), ValidTo: refOf(m, d.ValidTo), Display: refOf(m, d.Display)}
	for _, key := range d.AlternateKeys {
		k := EntityKey[TermRefOut]{Name: key.Name}
		for _, r := range refsOf(m, key.Attrs...) {
			k.Attrs = append(k.Attrs, *r)
		}
		out.AlternateKeys = append(out.AlternateKeys, k)
	}
	return out
}

// readEntitySemantics 解析時間與身分角色引用，將未完成草稿的跨欄位要求交給提交校驗。
func readEntitySemantics(sr *specReader) (EntitySemantics[int64], error) {
	e := EntitySemantics[int64]{EntityKind: sr.str("entity_kind", domain.EntityKinds, 16), TemporalMode: sr.str("temporal_mode", domain.TemporalModes, 16), Timezone: sr.str("timezone", nil, 64)}
	if b := sr.boolean("abstract"); b != nil {
		e.Abstract = *b
	}
	if e.Timezone != nil {
		if _, err := time.LoadLocation(*e.Timezone); err != nil {
			sr.r.fail(sr.key("timezone"), "無效的時區")
		}
	}
	for _, role := range []struct {
		name string
		dest **int64
	}{{"event_time_attr", &e.EventTime}, {"snapshot_time_attr", &e.SnapshotTime}, {"valid_from_attr", &e.ValidFrom}, {"valid_to_attr", &e.ValidTo}, {"display_attr", &e.Display}} {
		ref, err := sr.ref(role.name, domain.AttributeTypes...)
		if err != nil {
			return e, err
		}
		*role.dest = termID(ref)
	}
	seen := map[string]bool{}
	for i, v := range sr.list("alternate_keys") {
		path := fmt.Sprintf("%s[%d]", sr.key("alternate_keys"), i)
		obj, ok := v.(map[string]any)
		if !ok {
			sr.r.fail(path, "必須是對象")
			continue
		}
		r := newSpecReader(obj, path, sr.r)
		name := r.str("key_name", nil, 64)
		refs, err := r.refList("attrs", domain.AttributeTypes...)
		if err != nil {
			return e, err
		}
		r.finish()
		if name == nil || *name == "" || seen[*name] || len(refs) == 0 || len(refs) != len(r.list("attrs")) {
			sr.r.fail(path, "需要唯一鍵名及不重複的屬性")
			continue
		}
		seen[*name] = true
		k := EntityKey[int64]{Name: *name}
		for _, a := range refs {
			k.Attrs = append(k.Attrs, a.ID)
		}
		e.AlternateKeys = append(e.AlternateKeys, k)
	}
	return e, nil
}

// whole 讀取 SQL INT 可表達的非負整數，避免浮點截斷或溢出。
func (sr *specReader) whole(key string) *int {
	v, ok := sr.get(key)
	if !ok {
		return nil
	}
	n, ok := v.(float64)
	if !ok || n < 0 || n > 2147483647 || n != float64(int(n)) {
		sr.r.fail(sr.key(key), "必須是非負整數")
		return nil
	}
	return ptr(int(n))
}

// readAttributeSemantics 儲存欄位能力與值域結構，提交時再以所屬實體和實際枚舉值核對。
func readAttributeSemantics(sr *specReader) AttributeSemantics {
	a := AttributeSemantics{Nullable: sr.boolean("nullable"), Sensitivity: sr.str("sensitivity", domain.Sensitivities, 16), SemanticRole: sr.str("semantic_role", nil, 32), DisplayFormat: sr.str("display_format", nil, 64), Expression: sr.str("expression", nil, 2000), Precision: sr.whole("precision"), Scale: sr.whole("scale")}
	if b := sr.boolean("multi_valued"); b != nil {
		a.MultiValued = *b
	}
	if _, ok := sr.get("capabilities"); ok {
		a.Capabilities = append([]string{}, sr.strList("capabilities", domain.Capabilities)...)
	}
	if a.Scale != nil && a.Precision != nil && *a.Scale > *a.Precision {
		sr.r.fail(sr.key("scale"), "不可超過 precision")
	}
	if raw, ok := sr.get("value_domain"); ok {
		obj, ok := raw.(map[string]any)
		if !ok {
			sr.r.fail(sr.key("value_domain"), "必須是對象")
			return a
		}
		r := newSpecReader(obj, sr.key("value_domain"), sr.r)
		kind := r.str("kind", domain.ValueDomainKinds, 16)
		if kind == nil {
			r.r.fail(r.key("kind"), "必填")
		}
		for _, key := range []string{"min", "max", "unknown_value"} {
			r.get(key)
		}
		r.str("pattern", nil, 0)
		r.finish()
		raw, err := json.Marshal(obj)
		if err != nil || json.Unmarshal(raw, &a.ValueDomain) != nil {
			sr.r.fail(r.path, "值域格式錯誤")
		}
	}
	return a
}

// saveDerivedRefs 從衍生屬性表達式解析引用並重建依賴，禁止自引用與間接循環。
func saveDerivedRefs(ctx context.Context, tx pgx.Tx, t *TermOut, sr *specReader, kind string, expr *string) error {
	if expr == nil {
		return nil
	}
	if kind != "derived" {
		return domain.Invalid("spec.expression 僅適用於 derived 屬性")
	}
	refs, err := domain.ParseFormula(*expr)
	if err != nil {
		return domain.Invalid("spec.expression: %v", err)
	}
	for _, ref := range refs {
		a, err := sr.r.resolve(ref, "spec.expression", domain.AttributeTypes...)
		if err != nil {
			return err
		}
		if a != nil && a.ID == t.ID {
			return domain.Invalid("spec.expression: 衍生屬性循環")
		}
		if err := addDeps(ctx, tx, t.ID, "derived_from", a); err != nil {
			return err
		}
	}
	cyclic, err := reachesSelf(ctx, tx, t.ID, "derived_from")
	if err == nil && cyclic {
		return domain.Invalid("spec.expression: 衍生屬性循環")
	}
	return err
}

// groupable 保留未宣告能力的既有屬性行為，顯式能力只允許列出的操作。
func (a *attrDef) groupable() bool {
	return a.Capabilities == nil || slices.Contains(a.Capabilities, "group")
}
