package app

import (
	"context"
	"testing"
)

// TestAbstractMeasure 用同一個已建模度量比較抽象與具體實體的原子指標校驗。
func TestAbstractMeasure(t *testing.T) {
	c := newChecker(context.Background(), nil)
	owner, measure := int64(10), int64(11)
	entity := &entityDef{EntitySemantics: EntitySemantics[int64]{Abstract: true}}
	c.entities[owner] = entity
	c.attrs[measure] = &attrDef{Kind: "measure", Entity: &owner, DataType: ptr("decimal")}
	m := &metricDef{Measure: &measure, Aggregation: ptr("sum")}
	if _, err := c.checkAtomic(m); err != nil || len(c.issues) != 1 || c.issues[0].Path != "spec.measure" {
		t.Fatalf("抽象實體可被直接度量 %v %v", err, c.issues)
	}
	c.issues = nil
	entity.Abstract = false
	if _, err := c.checkAtomic(m); err != nil || len(c.issues) != 0 {
		t.Fatalf("具體實體校驗失敗 %v %v", err, c.issues)
	}
}

// TestTemporalRoles 用快取屬性驗證各種時間模式、跨實體角色、顯式操作與空白衍生運算式。
func TestTemporalRoles(t *testing.T) {
	c := newChecker(context.Background(), nil)
	id := int64(1)
	other := int64(2)
	attr := int64(3)
	c.attrs[attr] = &attrDef{Kind: "time", Entity: &id}
	for _, mode := range []string{"event", "snapshot", "effective_dated"} {
		e := &entityDef{EntitySemantics: EntitySemantics[int64]{TemporalMode: &mode}}
		c.issues = nil
		if err := c.checkEntityRoles(id, e); err != nil || len(c.issues) == 0 {
			t.Fatal(mode, err, c.issues)
		}
		e.EventTime = &attr
		e.SnapshotTime = &attr
		e.ValidFrom = &attr
		e.ValidTo = &attr
		c.issues = nil
		if err := c.checkEntityRoles(id, e); err != nil || len(c.issues) != 0 {
			t.Fatal(mode, err, c.issues)
		}
		if err := c.checkEntityRoles(other, e); err != nil || len(c.issues) == 0 {
			t.Fatal("跨實體", err)
		}
	}
	c.issues = nil
	e := &entityDef{EntitySemantics: EntitySemantics[int64]{EntityKind: ptr("transaction")}}
	if err := c.checkEntityRoles(id, e); err != nil || len(c.issues) == 0 {
		t.Fatal("缺時間模式", err)
	}
	a := &attrDef{Kind: "derived", AttributeSemantics: AttributeSemantics{Capabilities: []string{}}}
	c.issues = nil
	if err := c.checkAttributeSemantics(attr, a); err != nil || len(c.issues) == 0 || a.groupable() {
		t.Fatal("屬性能力", err, c.issues)
	}
}
