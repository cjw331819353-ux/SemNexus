package app

import (
	"context"
	"fmt"
	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
	"github.com/jackc/pgx/v5"
	"slices"
)

// Level 是從粗到細的層級屬性及可選的展示欄位。
type Level[T any] struct {
	Attr  *T `json:"attr"`
	Label *T `json:"label_attr,omitempty"`
}

// HierarchySpec 保存層級順序與一子一父的約束。
type HierarchySpec[T any] struct {
	Levels []Level[T] `json:"levels"`
	Strict bool       `json:"strict"`
}

// saveHierarchy 解析層級引用，登記依賴以隨發布閉包凍結。
func saveHierarchy(ctx context.Context, tx pgx.Tx, id int64, sr *specReader) error {
	h := HierarchySpec[int64]{Strict: true, Levels: []Level[int64]{}}
	if v := sr.boolean("strict"); v != nil {
		h.Strict = *v
	}
	seen := map[int64]bool{}
	for i, v := range sr.list("levels") {
		obj, ok := v.(map[string]any)
		path := fmt.Sprintf("spec.levels[%d]", i)
		if !ok {
			sr.r.fail(path, "必須是對象")
			continue
		}
		r := newSpecReader(obj, path, sr.r)
		attr, err := r.ref("attr", domain.AttributeTypes...)
		if err != nil {
			return err
		}
		label, err := r.ref("label_attr", domain.AttributeTypes...)
		if err != nil {
			return err
		}
		r.finish()
		if attr == nil || seen[attr.ID] {
			sr.r.fail(path, "層級缺少屬性或重複")
			continue
		}
		seen[attr.ID] = true
		h.Levels = append(h.Levels, Level[int64]{termID(attr), termID(label)})
		if err := addDeps(ctx, tx, id, "hierarchy_level", attr, label); err != nil {
			return err
		}
	}
	sr.finish()
	if err := sr.r.err(); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "INSERT INTO hierarchy_def VALUES($1,$2,$3)", id, h.Levels, h.Strict)
	return err
}

// loadHierarchy 讀取權威的層級引用，區分未建模與空層級的草稿。
func loadHierarchy(ctx context.Context, tx pgx.Tx, id int64) (*HierarchySpec[int64], error) {
	h := &HierarchySpec[int64]{}
	err := tx.QueryRow(ctx, "SELECT levels,strict FROM hierarchy_def WHERE term_id=$1", id).Scan(&h.Levels, &h.Strict)
	if store.IsNoRows(err) {
		return nil, nil
	}
	return h, err
}

// hierarchySpec 展開各級與展示屬性，供 API、快照及指標的有效維度使用。
func hierarchySpec(ctx context.Context, tx pgx.Tx, id int64) (any, error) {
	h, err := loadHierarchy(ctx, tx, id)
	if err != nil || h == nil {
		return nil, err
	}
	var ids []int64
	for _, l := range h.Levels {
		ids = append(ids, idsOf(l.Attr, l.Label)...)
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	out := &HierarchySpec[TermRefOut]{Strict: h.Strict, Levels: []Level[TermRefOut]{}}
	for _, l := range h.Levels {
		out.Levels = append(out.Levels, Level[TermRefOut]{refOf(m, l.Attr), refOf(m, l.Label)})
	}
	return out, nil
}

// checkHierarchy 每個細層應能唯一回到前一粗層，展示屬性與該層同實體。
func (c *checker) checkHierarchy(id int64) (bool, error) {
	h, err := loadHierarchy(c.ctx, c.tx, id)
	if err != nil {
		return false, err
	}
	if h == nil || len(h.Levels) < 2 {
		c.add("spec.levels", "層級至少需要兩層")
		return true, nil
	}
	if h.Strict {
		var failed bool
		err := c.tx.QueryRow(c.ctx, `SELECT COALESCE((SELECT state='failed' FROM semantic_evidence WHERE subject_kind='hierarchy' AND subject_id=$1 AND scope->'levels'=$2::jsonb AND (expires_at IS NULL OR expires_at>now()) ORDER BY id DESC LIMIT 1),false)`, id, h.Levels).Scan(&failed)
		if err != nil {
			return true, err
		}
		if failed {
			c.add("spec.levels", "資料驗證發現同一子層值對應多個父層值")
		}
	}
	var previous *int64
	for i, l := range h.Levels {
		owner, err := c.attrEntity(*l.Attr)
		if err != nil {
			return true, err
		}
		path := fmt.Sprintf("spec.levels[%d]", i)
		if owner == nil {
			c.add(path, "層級屬性尚未建模")
			continue
		}
		if l.Label != nil {
			if err := c.checkOwnedAttr(*owner, *l.Label, path+".label_attr", false); err != nil {
				return true, err
			}
		}
		if previous != nil {
			if err := c.checkPath(*owner, *previous, nil, path); err != nil {
				return true, err
			}
		}
		previous = owner
	}
	return true, nil
}

// VerifyHierarchy 逐對查證粗細層。跨表明確重用合法語義路徑及其物理鍵，並保存觀察到的最大父數。
func (s *Service) VerifyHierarchy(ctx context.Context, tx pgx.Tx, p domain.Principal, ref string) (*Evidence, error) {
	id, err := s.ResolveTermRef(ctx, tx, ref, "hierarchy")
	if err != nil {
		return nil, err
	}
	h, err := loadHierarchy(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if h == nil || len(h.Levels) < 2 {
		return nil, domain.Invalid("層級至少兩層")
	}
	c := newChecker(ctx, tx)
	results := []map[string]any{}
	e := &Evidence{Type: "hierarchy_cardinality", Kind: "hierarchy", Subject: id, State: "passed", Scope: map[string]any{"strict": h.Strict, "levels": h.Levels, "sample_limit": connectors.ProfileLimit}, Result: map[string]any{}}
	for i := 1; i < len(h.Levels); i++ {
		child, parent := *h.Levels[i].Attr, *h.Levels[i-1].Attr
		stat, state, err := s.levelProfile(c, child, parent)
		if err != nil {
			return nil, err
		}
		results = append(results, stat)
		if state == "failed" || e.State == "passed" && state != "passed" {
			e.State = state
		}
	}
	e.Result["levels"] = results
	return e, recordEvidence(ctx, tx, p, e)
}

// levelProfile 將兩層之間的語義路徑轉成只讀取樣，用 inconclusive 表示尚缺可使用的鍵。
func (s *Service) levelProfile(c *checker, child, parent int64) (map[string]any, string, error) {
	stat := map[string]any{"child": child, "parent": parent}
	from, err := c.attrEntity(child)
	if err != nil || from == nil {
		return stat, "inconclusive", err
	}
	to, err := c.attrEntity(parent)
	if err != nil || to == nil {
		return stat, "inconclusive", err
	}
	a, err := joinProfileTarget(c.ctx, c.tx, *from, child)
	if err != nil {
		return nil, "", err
	}
	b, err := joinProfileTarget(c.ctx, c.tx, *to, parent)
	if err != nil {
		return nil, "", err
	}
	if a == nil || b == nil {
		return stat, "inconclusive", nil
	}
	if a.Source != b.Source || a.Kind != "sql" {
		return stat, "unsupported", nil
	}
	routes, err := c.paths(*from)
	if err != nil {
		return nil, "", err
	}
	if len(routes[*to]) != 1 {
		return stat, "inconclusive", nil
	}
	at := *from
	ds := a.Dataset
	var steps []connectors.ProfileJoin
	for _, name := range routes[*to][0] {
		rows, err := queryEntityRelations(c.ctx, c.tx, "WHERE (from_entity_id=$1 OR to_entity_id=$1) AND name=$2 AND verification_state<>'rejected'", at, name)
		if err != nil {
			return nil, "", err
		}
		if len(rows) != 1 {
			return stat, "inconclusive", nil
		}
		row := rows[0]
		next := row.To
		left, right := "from", "to"
		if row.From != at {
			next = row.From
			left, right = right, left
		}
		step := connectors.ProfileJoin{}
		var target int64
		for _, pair := range row.JoinKeys {
			x, err := joinProfileTarget(c.ctx, c.tx, at, pair[left])
			if err != nil {
				return nil, "", err
			}
			y, err := joinProfileTarget(c.ctx, c.tx, next, pair[right])
			if err != nil {
				return nil, "", err
			}
			if x == nil || y == nil || x.Dataset != ds || x.Source != a.Source || y.Source != a.Source || target != 0 && y.Dataset != target {
				return stat, "inconclusive", nil
			}
			target = y.Dataset
			step.Target = connectors.DatasetRef{Schema: y.Schema, Table: y.Table}
			step.Left = append(step.Left, x.Field)
			step.Right = append(step.Right, y.Field)
		}
		if target == 0 {
			return stat, "inconclusive", nil
		}
		steps = append(steps, step)
		at = next
		ds = target
	}
	if ds != b.Dataset {
		return stat, "inconclusive", nil
	}
	conn, secrets, err := s.sourceConnector(c.ctx, c.tx, a)
	if err != nil {
		return nil, "", err
	}
	n, max, err := conn.HierarchyPath(c.ctx, connectors.DatasetRef{Schema: a.Schema, Table: a.Table, Columns: []string{a.Field}}, b.Field, steps)
	if err != nil {
		stat["reason"] = connectors.Redact(err.Error(), secrets...)
		return stat, "inconclusive", nil
	}
	stat["distinct_children"] = n
	stat["max_parents"] = max
	if n == 0 || max == 0 {
		return stat, "inconclusive", nil
	}
	if max > 1 {
		return stat, "failed", nil
	}
	return stat, "passed", nil
}

// expandedDims 展開層級引用成各層屬性，保留首見順序與其角色路徑。
func (c *checker) expandedDims(m *metricDef) ([]int64, map[int64][]string, error) {
	var dims []int64
	via := map[int64][]string{}
	for _, id := range m.Dimensions {
		t, err := c.term(id)
		if err != nil {
			return nil, nil, err
		}
		items := []int64{id}
		if t.TermType == "hierarchy" {
			h, err := loadHierarchy(c.ctx, c.tx, id)
			if err != nil {
				return nil, nil, err
			}
			if h == nil || len(h.Levels) < 2 {
				c.add("spec.dimensions", "引用的層級未完成")
				continue
			}
			items = nil
			for _, l := range h.Levels {
				items = append(items, *l.Attr)
			}
		}
		for _, attr := range items {
			if !slices.Contains(dims, attr) {
				dims = append(dims, attr)
				via[attr] = m.Via[id]
			}
		}
	}
	return dims, via, nil
}
