package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// queryCatalog 只從同一個發布解讀資產與路線；物理欄位則另查即時目錄確認可用性。
type queryCatalog struct {
	*modelReader
	model     *AnalysisModel
	connector *connectors.SQLConnector
	source    string
	tables    map[int64]queryTable
	fields    map[int64]string
	bound     map[int64]queryBinding
	usedEdges map[int64]map[string]any
	relations []*EntityRelationOut
	guards    []string
	assets    map[int64]*TermOut
	usedRules map[string]bool
}
type queryTable struct {
	id                        int64
	ref, source, schema, name string
}
type queryStep struct {
	rel     *EntityRelationOut
	reverse bool
}

// asset 記錄此次編譯真正使用的資產版本，並以凍結定義及目前欄位權限共同校驗。
func (c *queryCatalog) asset(id int64) (*TermOut, error) {
	if t := c.assets[id]; t != nil {
		return t, nil
	}
	t, err := c.term(id)
	if err != nil {
		return nil, err
	}
	if a, ok := t.Spec.(*AttributeSpecOut); ok && !domain.RequestPrincipal(c.ctx).Has("reviewer") {
		var restricted bool
		if err := c.tx.QueryRow(c.ctx, "SELECT EXISTS(SELECT FROM attribute_def WHERE term_id=$1 AND sensitivity='restricted')", id).Scan(&restricted); err != nil {
			return nil, err
		}
		if restricted || optional(a.Sensitivity) == "restricted" {
			return nil, domain.Forbidden("受限屬性 %s 的執行需要 reviewer 權限", t.Code)
		}
	}
	c.assets[id] = t
	return t, nil
}

// table 依實體快照的主資料集鎖定來源。未指定主表時以已發布的主鍵綁定定位。
func (c *queryCatalog) table(entity int64) (queryTable, error) {
	if t, ok := c.tables[entity]; ok {
		return t, nil
	}
	t, err := c.asset(entity)
	if err != nil {
		return queryTable{}, err
	}
	e, ok := t.Spec.(*EntitySpecOut)
	if !ok {
		return queryTable{}, domain.Invalid("實體 %s 缺少定義", t.Code)
	}
	var ds int64
	if e.PrimaryDataset != nil {
		ds = e.PrimaryDataset.ID
	} else {
		if err := c.entityKeys(t, e); err != nil {
			return queryTable{}, err
		}
		if len(e.Keys) == 0 {
			return queryTable{}, domain.Invalid("實體 %s 缺少主資料集或主鍵", t.Code)
		}
		b, err := c.binding(e.Keys[0].ID, "")
		if err != nil {
			return queryTable{}, err
		}
		ds, err = datasetID(c.ctx, c.tx, b.Ref)
		if err != nil {
			return queryTable{}, err
		}
	}
	var row queryTable
	var active bool
	err = c.tx.QueryRow(c.ctx, `SELECT d.id,src.code||':'||concat_ws('.',nullif(d.schema_name,''),d.table_name),src.code,coalesce(d.schema_name,''),d.table_name,(src.kind='sql' AND src.status='active' AND d.kind IN('table','view') AND d.sync_state='active') FROM dataset d JOIN data_source src ON src.id=d.data_source_id WHERE d.id=$1`, ds).Scan(&row.id, &row.ref, &row.source, &row.schema, &row.name, &active)
	if store.IsNoRows(err) || err == nil && (!active || e.PrimaryDataset != nil && e.PrimaryDataset.Ref != row.ref) {
		return row, domain.Conflict("發布的資料集已變動或無法執行 %s", t.Code)
	}
	if err != nil {
		return row, err
	}
	if c.source != "" && row.source != c.source {
		return row, domain.Invalid("指標路徑跨越 SQL 資料源")
	}
	c.tables[entity] = row
	return row, nil
}

type queryBinding struct {
	Ref        string `json:"dataset_ref"`
	Field      string `json:"field"`
	DataType   string `json:"data_type"`
	Expression string `json:"expression"`
	Filter     string `json:"filter"`
	State      string `json:"verification_state"`
	Priority   int    `json:"priority"`
	EvidenceID int64  `json:"evidence_id,omitempty"`
	Primary    bool   `json:"is_primary"`
}

// binding 選擇凍結的同表最高優先綁定；模稜兩可或含自由 SQL 的綁定不能冒充單一欄位。
func (c *queryCatalog) binding(attr int64, ref string) (queryBinding, error) {
	var a []queryBinding
	err := c.tx.QueryRow(c.ctx, "SELECT coalesce(snapshot->'field_bindings','[]') FROM release_term WHERE release_id=$1 AND id=$2", c.release, attr).Scan(&a)
	if err != nil {
		return queryBinding{}, err
	}
	var best *queryBinding
	ambiguous := false
	for i := range a {
		b := &a[i]
		if ref != "" && b.Ref != ref {
			continue
		}
		if best == nil || b.Priority > best.Priority || b.Priority == best.Priority && b.Primary && !best.Primary {
			best = b
			ambiguous = false
			continue
		}
		if b.Priority == best.Priority && b.Primary == best.Primary && *b != *best {
			ambiguous = true
		}
	}
	if best == nil || ambiguous {
		return queryBinding{}, domain.Invalid("屬性 %d 缺少唯一的發布欄位綁定", attr)
	}
	if best.State == "stale" || best.State == "rejected" || best.Expression != "" || best.Filter != "" {
		return queryBinding{}, domain.Conflict("屬性 %d 的凍結綁定無法按原始欄位執行", attr)
	}
	return *best, nil
}

// field 檢查凍結欄位仍存在、型別相符且未發生漂移，回傳已引用的來源識別字。
func (c *queryCatalog) field(id, entity int64) (string, error) {
	t, err := c.asset(id)
	if err != nil {
		return "", err
	}
	a, ok := t.Spec.(*AttributeSpecOut)
	if !ok || a.Entity == nil || a.Entity.ID != entity {
		return "", domain.Invalid("欄位 %s 與角色實體不符", t.Code)
	}
	if v, ok := c.fields[id]; ok {
		return v, nil
	}
	tab, err := c.table(entity)
	if err != nil {
		return "", err
	}
	b, err := c.binding(id, tab.ref)
	if err != nil {
		return "", err
	}
	var good bool
	err = c.tx.QueryRow(c.ctx, `SELECT EXISTS(SELECT FROM dataset_field f WHERE f.dataset_id=$1 AND f.name=$2 AND f.sync_state='active' AND ($3='' OR f.data_type=$3) AND NOT EXISTS(SELECT FROM field_binding b WHERE b.term_id=$4 AND b.field_id=f.id AND b.verification_state IN('stale','rejected')))`, tab.id, b.Field, b.DataType, id).Scan(&good)
	if err != nil {
		return "", err
	}
	if !good {
		return "", domain.Conflict("屬性 %s 的來源欄位已漂移，需複驗", t.Code)
	}
	v := c.connector.QuoteIdentifier(b.Field)
	c.bound[id] = b
	c.fields[id] = v
	return v, nil
}

// name 將已確認的 schema 和資料表分開引用，支援來源目錄中的保留字。
func (c *queryCatalog) name(t queryTable) string {
	q := c.connector.QuoteIdentifier
	if t.schema == "" {
		return q(t.name)
	}
	return q(t.schema) + "." + q(t.name)
}

// next 沿允許的基數方向遍歷凍結關係，橋接路徑可經宣告的多對多關係。
func (s queryStep) next() (int64, int64) {
	if s.reverse {
		return s.rel.To.ID, s.rel.From.ID
	}
	return s.rel.From.ID, s.rel.To.ID
}

// path 列舉最長四跳的簡單路徑，顯式角色必須逐跳相符，隱式引用必須只有一條可行路線。
func (c *queryCatalog) path(from, to int64, via []string, bridge bool) ([]queryStep, error) {
	var matches [][]queryStep
	var walk func(int64, []queryStep, map[int64]bool)
	walk = func(at int64, path []queryStep, seen map[int64]bool) {
		if at == to && (len(via) == 0 || len(path) == len(via)) {
			matches = append(matches, slices.Clone(path))
			return
		}
		if len(path) >= 4 || len(matches) > 1 || len(via) > 0 && len(path) >= len(via) {
			return
		}
		for _, r := range c.relations {
			if r.From == nil || r.To == nil || r.VerificationState == "rejected" || r.VerificationState == "stale" || len(via) > 0 && r.Name != via[len(path)] {
				continue
			}
			for _, rev := range []bool{false, true} {
				step := queryStep{r, rev}
				src, dst := step.next()
				if src != at || seen[dst] {
					continue
				}
				if !(r.Cardinality == "one_to_one" || !rev && r.Cardinality == "many_to_one" || rev && r.Cardinality == "one_to_many" || bridge && r.Cardinality == "many_to_many") {
					continue
				}
				seen[dst] = true
				walk(dst, append(path, step), seen)
				delete(seen, dst)
			}
		}
	}
	walk(from, nil, map[int64]bool{from: true})
	if len(matches) != 1 {
		return nil, domain.Invalid("從實體 %d 到 %d 的路徑不存在或有歧義，請檢查模型角色", from, to)
	}
	return matches[0], nil
}

// queryScan 按一個原子度量所需的角色與規則組裝 JOIN，使不同運算元的條件互不影響。
type queryScan struct {
	c       *queryCatalog
	aliases map[string]string
	joins   []string
	bridge  bool
}

// route 共用相同路徑前綴；每個可扇出的普通 JOIN 都在相同唯讀快照另行核對目標鍵。
func (s *queryScan) route(entity int64, via []string, bridge bool) (string, error) {
	steps, err := s.c.path(s.c.model.Fact.ID, entity, via, bridge)
	if err != nil {
		return "", err
	}
	alias, path := "t0", ""
	for _, step := range steps {
		from, to := step.next()
		r := step.rel
		s.c.usedEdges[r.ID] = map[string]any{"name": r.Name, "from": r.From.ID, "to": r.To.ID, "verification_state": r.VerificationState, "evidence_id": r.EvidenceID}
		path += fmt.Sprintf("/%d:%t", r.ID, step.reverse)
		if r.Cardinality == "many_to_many" {
			s.bridge = true
		}
		if a, ok := s.aliases[path]; ok {
			alias = a
			continue
		}
		dest, err := s.c.table(to)
		if err != nil {
			return "", err
		}
		next := fmt.Sprintf("t%d", len(s.aliases)+1)
		var on, keys, present []string
		for _, k := range r.JoinKeys {
			a, b := k.From, k.To
			if step.reverse {
				a, b = b, a
			}
			if a == nil || b == nil {
				return "", domain.Invalid("關係 %s 缺少鍵", r.Name)
			}
			x, err := s.c.field(a.ID, from)
			if err != nil {
				return "", err
			}
			y, err := s.c.field(b.ID, to)
			if err != nil {
				return "", err
			}
			on = append(on, alias+"."+x+"="+next+"."+y)
			keys = append(keys, y)
			present = append(present, y+" IS NOT NULL")
		}
		if len(on) == 0 {
			return "", domain.Invalid("關係 %s 缺少可執行關聯鍵", r.Name)
		}
		table := s.c.name(dest)
		join := " LEFT JOIN "
		if !step.reverse && r.Optional != nil && !*r.Optional {
			join = " JOIN "
		}
		s.joins = append(s.joins, join+table+" "+next+" ON "+strings.Join(on, " AND "))
		if r.Cardinality != "many_to_many" {
			guard := "SELECT 1 FROM " + table + " WHERE " + strings.Join(present, " AND ") + " GROUP BY " + strings.Join(keys, ",") + " HAVING COUNT(*)>1" + s.c.rowLimit(1)
			if !slices.Contains(s.c.guards, guard) {
				s.c.guards = append(s.c.guards, guard)
			}
		}
		s.aliases[path] = next
		alias = next
	}
	return alias, nil
}

// rowLimit 只接受程式已驗證的整數，產生方言的結果列上限。
func (c *queryCatalog) rowLimit(n int) string {
	if c.connector.MetricDialect() == "oracle" {
		return fmt.Sprintf(" FETCH FIRST %d ROWS ONLY", n)
	}
	return fmt.Sprintf(" LIMIT %d", n)
}

// attrRef 取得快照條件樹已展開的屬性或規則引用。
func attrRef(v any) (TermRefOut, error) {
	var out TermRefOut
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	if err != nil || out.ID < 1 {
		return out, domain.Invalid("發布的條件缺少資產引用")
	}
	return out, nil
}
