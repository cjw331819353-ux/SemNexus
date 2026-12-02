package app

import (
	"slices"
	"time"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// Governance 保存共用的治理資料。日期採 ISO 日曆日，快照與清單可直接往返。
type Governance struct {
	Steward     *string        `json:"steward"`
	Tags        []string       `json:"tags"`
	Scope       map[string]any `json:"scope"`
	ValidFrom   *string        `json:"valid_from"`
	ValidTo     *string        `json:"valid_to"`
	ExternalIRI *string        `json:"external_iri"`
	// Visibility 區分使用者詞彙（public）與計算管線（internal）；internal 不進入檢索與詞典。
	Visibility string `json:"visibility"`
}

// apply 只覆蓋請求裡出現的欄位，保留未編輯值並允許明確清空。
func (g *Governance) apply(v Governance, keys []string) {
	for _, k := range keys {
		switch k {
		case "steward":
			g.Steward = v.Steward
		case "tags":
			g.Tags = v.Tags
		case "scope":
			g.Scope = v.Scope
		case "valid_from":
			g.ValidFrom = v.ValidFrom
		case "valid_to":
			g.ValidTo = v.ValidTo
		case "external_iri":
			g.ExternalIRI = v.ExternalIRI
		case "visibility":
			g.Visibility = v.Visibility
		}
	}
}

// validate 核對合併後的業務生效區間與適用範圍，供直接寫入、匯入和修訂共用。
func (g *Governance) validate() error {
	if g.Tags == nil {
		g.Tags = []string{}
	}
	if g.Visibility != "" && !slices.Contains(domain.Visibilities, g.Visibility) {
		return domain.Invalid("visibility 必須是 public 或 internal")
	}
	for _, date := range []*string{g.ValidFrom, g.ValidTo} {
		if date != nil {
			if _, err := time.Parse(time.DateOnly, *date); err != nil {
				return domain.Invalid("生效期必須是 ISO 日期")
			}
		}
	}
	if g.ValidFrom != nil && g.ValidTo != nil && *g.ValidFrom > *g.ValidTo {
		return domain.Invalid("valid_to 必須晚於或等於 valid_from")
	}
	for k, v := range g.Scope {
		if k != "applicable" && k != "excluded" {
			return domain.Invalid("scope.%s: 未知欄位", k)
		}
		if err := validateBoundary(v, "scope."+k); err != nil {
			return err
		}
	}
	return nil
}

// validateBoundary 接受敘述文字或既有語義條件樹，使適用範圍與概念邊界共用文法。
func validateBoundary(v any, path string) error {
	if _, ok := v.(string); ok {
		return nil
	}
	_, err := domain.ParseCondition(v, path)
	if err != nil {
		return domain.Invalid("%s", err)
	}
	return nil
}
