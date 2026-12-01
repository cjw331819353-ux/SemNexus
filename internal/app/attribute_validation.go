package app

import "github.com/jackc/pgx/v5"

// checkEntityRoles 檢查模式所需的時間屬性、展示屬性和組合鍵屬性是否屬於該實體。
func (c *checker) checkEntityRoles(id int64, e *entityDef) error {
	mode := optional(e.TemporalMode)
	if (optional(e.EntityKind) == "transaction" || optional(e.EntityKind) == "event") && mode == "" {
		c.add("spec.temporal_mode", "交易與事件實體需要指定時間模式")
	}
	for _, r := range []struct {
		key, required string
		attr          *int64
	}{{"event_time_attr", "event", e.EventTime}, {"snapshot_time_attr", "snapshot", e.SnapshotTime}, {"valid_from_attr", "effective_dated", e.ValidFrom}, {"valid_to_attr", "effective_dated", e.ValidTo}, {"display_attr", "", e.Display}} {
		if r.attr == nil {
			if r.required != "" && mode == r.required {
				c.add("spec."+r.key, "時間模式 %s 要求此屬性", mode)
			}
			continue
		}
		if err := c.checkOwnedAttr(id, *r.attr, "spec."+r.key, r.required != ""); err != nil {
			return err
		}
	}
	for _, key := range e.AlternateKeys {
		for _, attr := range key.Attrs {
			if err := c.checkOwnedAttr(id, attr, "spec.alternate_keys."+key.Name, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkOwnedAttr 驗證屬性歸屬與時間角色；缺定義的屬性也會產生可定位的 issue。
func (c *checker) checkOwnedAttr(entity, attr int64, path string, temporal bool) error {
	a, err := c.attr(attr)
	if err != nil {
		return err
	}
	if a == nil || a.Entity == nil || *a.Entity != entity {
		c.add(path, "必須引用本實體的屬性")
	} else if temporal && a.Kind != "time" {
		c.add(path, "時間錨點必須是 kind=time 的屬性")
	}
	return nil
}

// enumValues 只使用 value_of 指派的非廢棄取值；物理值來自這些取值已登記的值映射。
func (c *checker) enumValues(id int64, a *attrDef) ([]string, error) {
	if a.ValueDomain == nil || a.ValueDomain.Kind != "enumeration" {
		return nil, nil
	}
	rows, err := c.tx.Query(c.ctx, `WITH members AS (SELECT t.id,t.code,t.name FROM term_relation r JOIN term t ON t.id=r.from_term_id WHERE r.to_term_id=$1 AND r.rel_type='value_of' AND t.status<>'deprecated')
 SELECT code FROM members UNION SELECT name FROM members UNION SELECT jsonb_array_elements_text(v.match_values) FROM members m JOIN value_mapping v ON v.term_id=m.id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// checkAttributeSemantics 在提交時核對已解析的衍生依賴可達性，並以目前的枚舉成員檢查宣告的值域。
func (c *checker) checkAttributeSemantics(id int64, a *attrDef) error {
	members, err := c.enumValues(id, a)
	if err != nil {
		return err
	}
	if err := a.ValueDomain.Validate(optional(a.DataType), members); err != nil {
		c.add("spec.value_domain", "%v", err)
	}
	if a.Kind != "derived" {
		return nil
	}
	if a.Expression == nil || *a.Expression == "" {
		c.add("spec.expression", "衍生屬性需要運算式")
		return nil
	}
	if a.Entity == nil {
		return nil
	}
	refs, err := int64Column(c.ctx, c.tx, "SELECT depends_on FROM term_dependency WHERE term_id=$1 AND kind='derived_from'", id)
	if err != nil {
		return err
	}
	reach, err := c.reachable(*a.Entity)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		owner, err := c.attrEntity(ref)
		if err != nil {
			return err
		}
		if owner == nil || !reach[*owner] {
			c.add("spec.expression", "屬性 %s 無法從所屬實體到達", c.name(ref))
		}
	}
	return nil
}
