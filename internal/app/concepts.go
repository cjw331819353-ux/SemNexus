package app

import (
	"context"
	"encoding/json"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
	"strings"
)

// ConceptSpec 描述概念邊界及可用於澄清業務問題的例子。
type ConceptSpec struct {
	Kind      *string  `json:"concept_kind"`
	Inclusion any      `json:"inclusion"`
	Exclusion any      `json:"exclusion"`
	Positive  []string `json:"positive_examples"`
	Negative  []string `json:"negative_examples"`
	Source    *string  `json:"definition_source"`
}

// scopeDeclared 檢查等價關係是否指明了域或場景，防止空範圍產生全域等價。
func scopeDeclared(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case map[string]any:
		for _, key := range []string{"domain", "scenario", "subject"} {
			if s, ok := x[key].(string); ok && strings.TrimSpace(s) != "" {
				return true
			}
		}
	}
	return false
}

// saveConcept 檢查概念類別與文字或條件樹邊界後，將完整定義保存到類型表。
func saveConcept(ctx context.Context, tx pgx.Tx, id int64, sr *specReader) error {
	d := ConceptSpec{Kind: sr.str("concept_kind", domain.ConceptKinds, 16), Positive: sr.strList("positive_examples", nil), Negative: sr.strList("negative_examples", nil), Source: sr.str("definition_source", nil, 0)}
	d.Inclusion, _ = sr.get("inclusion")
	d.Exclusion, _ = sr.get("exclusion")
	for k, v := range map[string]any{"inclusion": d.Inclusion, "exclusion": d.Exclusion} {
		if v != nil {
			if err := validateBoundary(v, "spec."+k); err != nil {
				return err
			}
		}
	}
	sr.finish()
	if err := sr.r.err(); err != nil {
		return err
	}
	inc, err := json.Marshal(d.Inclusion)
	if err != nil {
		return err
	}
	exc, err := json.Marshal(d.Exclusion)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO concept_def(term_id,concept_kind,inclusion,exclusion,positive_examples,negative_examples,definition_source)
 VALUES($1,$2,$3,$4,coalesce($5::text[],'{}'),coalesce($6::text[],'{}'),$7)`, id, d.Kind, inc, exc, d.Positive, d.Negative, d.Source)
	return err
}

// loadConcept 從權威資料表還原定義，舊版純文字概念繼續以無 spec 呈現。
func loadConcept(ctx context.Context, tx pgx.Tx, id int64) (any, error) {
	d := &ConceptSpec{}
	err := tx.QueryRow(ctx, `SELECT concept_kind,inclusion,exclusion,positive_examples,negative_examples,definition_source FROM concept_def WHERE term_id=$1`, id).Scan(&d.Kind, &d.Inclusion, &d.Exclusion, &d.Positive, &d.Negative, &d.Source)
	if store.IsNoRows(err) {
		return nil, nil
	}
	return d, err
}
