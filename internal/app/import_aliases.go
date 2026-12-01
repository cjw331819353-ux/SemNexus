package app

import (
	"context"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
	"slices"
	"strings"
)

// aliasContents 以名稱與範圍排序後忽略資料庫產生的流水 ID，預覽與實際審批可得同一摘要。
func aliasContents(rows []*AliasBindingOut) []AliasBindingOut {
	out := []AliasBindingOut{}
	for _, v := range rows {
		copy := *v
		copy.ID = 0
		out = append(out, copy)
	}
	slices.SortFunc(out, func(a, b AliasBindingOut) int { return strings.Compare(canonical(a), canonical(b)) })
	return out
}

// applyImportAliases 按規範化詞與作用域合併匯入，其他別名繼續保留。草稿與發布修訂共用同一保存點。
func (s *Service) applyImportAliases(ctx context.Context, tx pgx.Tx, p domain.Principal, t *TermOut, aliases []AliasIn) error {
	for _, v := range aliases {
		id, err := s.getOrCreateAlias(ctx, tx, v.Text)
		if err != nil {
			return err
		}
		prior, err := scanBinding(tx.QueryRow(ctx, bindingSelect+" WHERE b.alias_id=$1 AND b.term_id=$2 AND sd.code IS NOT DISTINCT FROM $3::varchar AND ss.path IS NOT DISTINCT FROM $4::varchar", id, t.ID, v.ScopeDomain, v.ScopeSubject))
		if store.IsNoRows(err) {
			if _, err = s.AddAlias(ctx, tx, p, t, v, "manual", "draft"); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		weight := 1.0
		if v.Weight != nil {
			weight = *v.Weight
		}
		if v.Locale == "" {
			v.Locale = "zh"
		}
		if v.AliasType == "" {
			v.AliasType = "slang"
		}
		if prior.Weight == weight && prior.AliasType == v.AliasType && prior.Locale == v.Locale && prior.Ambiguous == v.Ambiguous && eqStr(prior.Clarification, v.Clarification) {
			continue
		}
		if _, err = tx.Exec(ctx, "UPDATE alias_binding SET locale=$2,ambiguous=$3,clarification=$4,weight=$5,alias_type=$6 WHERE id=$1", prior.ID, v.Locale, v.Ambiguous, v.Clarification, weight, v.AliasType); err != nil {
			return err
		}
	}
	return nil
}
