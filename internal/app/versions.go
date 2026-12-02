package app

// 元模型的版本與治理（M5.2，docs/11-semantic-metamodel.md 第 6 節）：
//   - 待審修訂：已發布術語的修改先存在 term_revision，當前發布版繼續對外；submit / approve 後才生效並升版本；
//   - 版本快照：每次審批寫一份自包含快照 term_version，可查詢、可比較；
//   - 依賴追溯（lineage）與廢棄保護。

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ---------------- 待審修訂 ----------------

// revisionRow 是 term_revision 的一行。
type revisionRow struct {
	Patch       TermPatch
	ChangeNote  *string
	Status      string
	BaseVersion int
	CreatedBy   *string
	UpdatedBy   *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RevisionBrief 是術語輸出中附帶的修訂摘要。
type RevisionBrief struct {
	Status      string    `json:"status"`
	BaseVersion int       `json:"base_version"`
	ChangeNote  *string   `json:"change_note"`
	UpdatedBy   *string   `json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// RevisionOut 是 GET /terms/{id}/revision 的結果：修訂狀態、相對當前發布版的差異、以及生效後的預覽。
type RevisionOut struct {
	Aliases         []*AliasBindingOut    `json:"aliases,omitempty"`
	EntityRelations *[]*EntityRelationOut `json:"entity_relations,omitempty"`
	TermID          int64                 `json:"term_id"`
	Status          string                `json:"status"`
	BaseVersion     int                   `json:"base_version"`
	ChangeNote      *string               `json:"change_note"`
	CreatedBy       *string               `json:"created_by"`
	UpdatedBy       *string               `json:"updated_by"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
	Changes         []domain.Change       `json:"changes"`
	Preview         *TermOut              `json:"preview"`
}

// loadRevision 讀取術語的待審修訂；沒有返回 nil。
func loadRevision(ctx context.Context, tx pgx.Tx, id int64) (*revisionRow, error) {
	r := &revisionRow{}
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT patch, change_note, status, base_version, created_by, updated_by, created_at, updated_at
		FROM term_revision WHERE term_id = $1`, id).
		Scan(&raw, &r.ChangeNote, &r.Status, &r.BaseVersion, &r.CreatedBy, &r.UpdatedBy, &r.CreatedAt, &r.UpdatedAt)
	if store.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, json.Unmarshal(raw, &r.Patch)
}

// mergePatch 把後一次修改疊加到累積的修訂上：後出現的字段覆蓋先前的值。
func mergePatch(a, b TermPatch) TermPatch {
	if len(b.Aliases) > 0 {
		for _, v := range b.Aliases {
			a.Aliases = slices.DeleteFunc(a.Aliases, func(x AliasIn) bool {
				return x.Text == v.Text && eqStr(x.ScopeDomain, v.ScopeDomain) && eqStr(x.ScopeSubject, v.ScopeSubject)
			})
			a.Aliases = append(a.Aliases, v)
		}
	}
	if b.Relations != nil {
		a.Relations = b.Relations
	}
	a.Governance.apply(b.Governance, b.GovernanceKeys)
	for _, k := range b.GovernanceKeys {
		if !slices.Contains(a.GovernanceKeys, k) {
			a.GovernanceKeys = append(a.GovernanceKeys, k)
		}
	}
	if b.SetSubject {
		a.Subject, a.SetSubject = b.Subject, true
	}
	if b.SetName {
		a.Name, a.SetName = b.Name, true
	}
	if b.SetNameEn {
		a.NameEn, a.SetNameEn = b.NameEn, true
	}
	if b.SetTermType {
		a.TermType, a.SetTermType = b.TermType, true
	}
	if b.SetDefinition {
		a.Definition, a.SetDefinition = b.Definition, true
	}
	if b.SetFormula {
		a.Formula, a.SetFormula = b.Formula, true
	}
	if b.SetOwner {
		a.Owner, a.SetOwner = b.Owner, true
	}
	if b.SetExtra {
		a.Extra, a.SetExtra = b.Extra, true
	}
	if b.SetSpec {
		a.Spec, a.SetSpec = b.Spec, true
	}
	return a
}

// trialApply 在保存點中試應用修改並運行 check，結束後總是回滾：用於修訂的保存校驗、提交校驗和預覽。
func (s *Service) trialApply(ctx context.Context, tx pgx.Tx, actor domain.Principal, t *TermOut, p TermPatch, check func(pgx.Tx) error) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	cp := *t
	if err := s.applyPatch(ctx, sp, actor, &cp, p); err != nil {
		return err
	}
	if check != nil {
		return check(sp)
	}
	return nil
}

// reviseTerm 把對已發布術語的修改累積到待審修訂中。修訂審核中時不能再改（先駁回）。
// 保存前在保存點裡試應用一次，結構錯誤（422 / 404 / 409）立即返回。
func (s *Service) reviseTerm(ctx context.Context, tx pgx.Tx, actor domain.Principal, t *TermOut, p TermPatch, note *string) (*TermOut, error) {
	rev, err := loadRevision(ctx, tx, t.ID)
	if err != nil {
		return nil, err
	}
	merged := p
	if rev != nil {
		if rev.Status == "in_review" {
			return nil, domain.Conflict("修訂正在審核中，請先駁回再修改")
		}
		merged = mergePatch(rev.Patch, p)
		if note == nil {
			note = rev.ChangeNote
		}
	}
	if err := s.trialApply(ctx, tx, actor, t, merged, nil); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO term_revision (term_id, patch, change_note, status, base_version, created_by, updated_by)
		VALUES ($1, $2, $3, 'draft', $4, $5, $5)
		ON CONFLICT (term_id) DO UPDATE SET patch = EXCLUDED.patch, change_note = EXCLUDED.change_note,
			updated_by = EXCLUDED.updated_by, updated_at = now()`,
		t.ID, raw, note, t.Version, actor.Name); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "revise", "term", &t.ID, p); err != nil {
		return nil, err
	}
	return s.TermWithSpec(ctx, tx, t.ID)
}

// reviewRevision 對已發布術語的待審修訂執行 submit / reject / approve。
// submit：試應用並運行完整性校驗；approve：應用修改、升版本、校驗、要求依賴已發布、寫快照。
func (s *Service) reviewRevision(ctx context.Context, tx pgx.Tx, actor domain.Principal, t *TermOut, rev *revisionRow, action string) (*TermOut, error) {
	want := map[string]string{"submit": "draft", "reject": "in_review", "approve": "in_review"}[action]
	if want == "" || rev.Status != want {
		return nil, domain.Conflict("修訂狀態 %s 不能執行 %s", rev.Status, action)
	}
	setStatus := func(status string) error {
		_, err := tx.Exec(ctx, `UPDATE term_revision SET status = $2, updated_by = $3, updated_at = now() WHERE term_id = $1`,
			t.ID, status, actor.Name)
		return err
	}
	switch action {
	case "submit":
		if err := s.trialApply(ctx, tx, actor, t, rev.Patch, func(sp pgx.Tx) error {
			return s.requireValid(ctx, sp, t.ID)
		}); err != nil {
			return nil, err
		}
		if err := setStatus("in_review"); err != nil {
			return nil, err
		}
	case "reject":
		if err := setStatus("draft"); err != nil {
			return nil, err
		}
	case "approve":
		if err := s.applyPatch(ctx, tx, actor, t, rev.Patch); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE term SET version = version + 1 WHERE id = $1`, t.ID); err != nil {
			return nil, err
		}
		if err := s.requireValid(ctx, tx, t.ID); err != nil {
			return nil, err
		}
		if err := requireDepsPublished(ctx, tx, t.ID); err != nil {
			return nil, err
		}
		if err := publishDraftAliases(ctx, tx, t.ID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM term_revision WHERE term_id = $1`, t.ID); err != nil {
			return nil, err
		}
		if err := s.recordVersion(ctx, tx, t.ID, rev.ChangeNote, actor.Name); err != nil {
			return nil, err
		}
		if err := enqueueTerm(ctx, tx, t.ID); err != nil {
			return nil, err
		}
	}
	if err := audit(ctx, tx, actor, action+"_revision", "term", &t.ID, nil); err != nil {
		return nil, err
	}
	return s.TermWithSpec(ctx, tx, t.ID)
}

// GetRevision 讀取待審修訂，並給出生效後的預覽與相對當前發布版的差異；沒有修訂返回 404。
func (s *Service) GetRevision(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) (*RevisionOut, error) {
	current, err := s.TermWithSpec(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	rev, err := loadRevision(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, domain.NotFound("術語沒有待審修訂：%d", id)
	}
	out := &RevisionOut{TermID: id, Status: rev.Status, BaseVersion: rev.BaseVersion, ChangeNote: rev.ChangeNote,
		CreatedBy: rev.CreatedBy, UpdatedBy: rev.UpdatedBy, CreatedAt: rev.CreatedAt, UpdatedAt: rev.UpdatedAt}
	base, err := s.GetTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	err = s.trialApply(ctx, tx, actor, base, rev.Patch, func(sp pgx.Tx) error {
		var err error
		out.Preview, err = s.TermWithSpec(ctx, sp, id)
		if err == nil && len(rev.Patch.Aliases) > 0 {
			out.Aliases, err = s.ListAliases(ctx, sp, id)
		}
		if err == nil && rev.Patch.Relations != nil {
			rels, e := entityRelationsOut(ctx, sp, *rev.Patch.Relations)
			if e != nil {
				return e
			}
			out.EntityRelations = &rels
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Preview.Revision = nil
	current.Revision = nil
	out.Changes, err = domain.DiffJSON(current, out.Preview, "revision")
	if err == nil && out.Aliases != nil {
		v, e := s.ListAliases(ctx, tx, id)
		if e != nil {
			return nil, e
		}
		changes, e := domain.DiffJSON(map[string]any{"aliases": aliasContents(v)}, map[string]any{"aliases": aliasContents(out.Aliases)})
		if e != nil {
			return nil, e
		}
		out.Changes = append(out.Changes, changes...)
	}
	if err == nil && out.EntityRelations != nil {
		rows, e := queryEntityRelations(ctx, tx, "WHERE from_entity_id=$1", id)
		if e != nil {
			return nil, e
		}
		old, e := entityRelationsOut(ctx, tx, rows)
		if e != nil {
			return nil, e
		}
		changes, e := domain.DiffJSON(map[string]any{"entity_relations": old}, map[string]any{"entity_relations": out.EntityRelations})
		if e != nil {
			return nil, e
		}
		out.Changes = append(out.Changes, changes...)
	}
	return out, err
}

// DiscardRevision 丟棄待審修訂（writer）。
func (s *Service) DiscardRevision(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	tag, err := tx.Exec(ctx, `DELETE FROM term_revision WHERE term_id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.GetTerm(ctx, tx, id); err != nil {
			return err
		}
		return domain.NotFound("術語沒有待審修訂：%d", id)
	}
	return audit(ctx, tx, actor, "discard_revision", "term", &id, nil)
}

// revisionBrief 讀取修訂摘要；沒有返回 nil。
func revisionBrief(ctx context.Context, tx pgx.Tx, id int64) (*RevisionBrief, error) {
	rev, err := loadRevision(ctx, tx, id)
	if err != nil || rev == nil {
		return nil, err
	}
	return &RevisionBrief{Status: rev.Status, BaseVersion: rev.BaseVersion, ChangeNote: rev.ChangeNote,
		UpdatedBy: rev.UpdatedBy, UpdatedAt: rev.UpdatedAt}, nil
}

// ---------------- 版本快照 ----------------

// snapshot 生成術語當前狀態的自包含快照：術語（含 spec）、已發布別名、綁定、出向語義關係。
// 綁定與別名去掉行 id，使「刪了又重建」的同一綁定不產生差異。
func (s *Service) snapshot(ctx context.Context, tx pgx.Tx, id int64) (map[string]any, error) {
	t, err := s.TermWithSpec(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	t.Revision = nil
	// 建立方式不屬於口徑，不寫入快照，避免手建與推導的同一對象產生版本差異。
	t.Origin, t.GeneratedBy = "", nil
	aliases, err := s.ListAliases(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	published := []map[string]any{}
	for _, a := range aliases {
		if a.Status == "published" {
			published = append(published, map[string]any{"text": a.Text, "alias_type": a.AliasType,
				"scope_domain": a.ScopeDomain, "scope_subject": a.ScopeSubject, "weight": a.Weight, "locale": a.Locale, "ambiguous": a.Ambiguous, "clarification": a.Clarification})
		}
	}
	fields, err := fieldBindingRows(ctx, tx, `b.term_id = $1`, id)
	if err != nil {
		return nil, err
	}
	values, err := valueMappingRows(ctx, tx, `b.term_id = $1`, id)
	if err != nil {
		return nil, err
	}
	for _, rows := range [][]bindingJSON{fields, values} {
		for _, b := range rows {
			delete(b, "id")
			delete(b, "term_id")
		}
	}
	rels, err := queryRelations(ctx, tx, `WHERE from_term_id = $1`, id)
	if err != nil {
		return nil, err
	}
	relOut, err := relationsOut(ctx, tx, rels)
	if err != nil {
		return nil, err
	}
	relations := []map[string]any{}
	for _, r := range relOut {
		relations = append(relations, map[string]any{"to": r.To, "rel_type": r.RelType, "props": r.Props})
	}
	snap := map[string]any{"term": t, "aliases": published, "field_bindings": fields, "value_mappings": values,
		"relations": relations}
	if t.TermType == "entity" {
		rows, err := queryEntityRelations(ctx, tx, "WHERE from_entity_id=$1", t.ID)
		if err != nil {
			return nil, err
		}
		out, err := entityRelationsOut(ctx, tx, rows)
		if err != nil {
			return nil, err
		}
		snap["entity_relations"] = out
	}
	return snap, nil
}

// recordVersion 為當前版本寫一次快照，並行補記不覆蓋已被發布引用的歷史。
func (s *Service) recordVersion(ctx context.Context, tx pgx.Tx, id int64, note *string, actor string) error {
	snap, err := s.snapshot(ctx, tx, id)
	if err != nil {
		return err
	}
	hash, err := domain.CanonicalHash(snap)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO term_version (term_id, version, snapshot, change_note, approved_by,content_hash)
		SELECT id, version, $2, $3, $4,$5 FROM term WHERE id = $1
		ON CONFLICT (term_id, version) DO NOTHING`, id, snap, note, actor, hash)
	return err
}

// ensureVersion 返回術語當前版本號，並保證該版本有快照（M5.2 之前發布的術語在首次被發布凍結時補記）。
func (s *Service) ensureVersion(ctx context.Context, tx pgx.Tx, id int64, actor string) (int, error) {
	var version int
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT t.version, EXISTS (SELECT 1 FROM term_version v WHERE v.term_id = t.id AND v.version = t.version)
		FROM term t WHERE t.id = $1 FOR SHARE OF t`, id).Scan(&version, &exists); err != nil {
		return 0, err
	}
	if !exists {
		if err := s.recordVersion(ctx, tx, id, ptr("發布時補記的快照"), actor); err != nil {
			return 0, err
		}
	}
	if exists {
		var raw json.RawMessage
		err := tx.QueryRow(ctx, "SELECT snapshot FROM term_version WHERE term_id=$1 AND version=$2 AND content_hash IS NULL", id, version).Scan(&raw)
		if err == nil {
			hash, err := domain.CanonicalHash(raw)
			if err != nil {
				return 0, err
			}
			if _, err := tx.Exec(ctx, "UPDATE term_version SET content_hash=$3 WHERE term_id=$1 AND version=$2 AND content_hash IS NULL", id, version, hash); err != nil {
				return 0, err
			}
		} else if !store.IsNoRows(err) {
			return 0, err
		}
	}
	return version, nil
}

// VersionBrief 版本列表項。
type VersionBrief struct {
	ContentHash *string   `json:"content_hash"`
	Version     int       `json:"version"`
	ChangeNote  *string   `json:"change_note"`
	ApprovedBy  *string   `json:"approved_by"`
	ApprovedAt  time.Time `json:"approved_at"`
}

// VersionOut 單個版本：摘要 + 快照。
type VersionOut struct {
	TermID int64 `json:"term_id"`
	VersionBrief
	Snapshot map[string]any `json:"snapshot"`
}

// VersionDiffOut 兩個版本之間的差異。
type VersionDiffOut struct {
	TermID  int64           `json:"term_id"`
	From    int             `json:"from"`
	To      int             `json:"to"`
	Changes []domain.Change `json:"changes"`
}

// ListVersions 列出術語的全部版本快照（新版本在前）。
func (s *Service) ListVersions(ctx context.Context, tx pgx.Tx, id int64) ([]VersionBrief, error) {
	if _, err := s.GetTerm(ctx, tx, id); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT version, change_note, approved_by, approved_at,content_hash FROM term_version
		WHERE term_id = $1 ORDER BY version DESC`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (VersionBrief, error) {
		var v VersionBrief
		err := r.Scan(&v.Version, &v.ChangeNote, &v.ApprovedBy, &v.ApprovedAt, &v.ContentHash)
		return v, err
	})
	if out == nil {
		out = []VersionBrief{}
	}
	return out, err
}

// GetVersion 讀取一個版本的快照；不存在返回 404。
func (s *Service) GetVersion(ctx context.Context, tx pgx.Tx, id int64, version int) (*VersionOut, error) {
	v := &VersionOut{TermID: id}
	err := tx.QueryRow(ctx, `SELECT version, change_note, approved_by, approved_at,content_hash, snapshot FROM term_version
		WHERE term_id = $1 AND version = $2`, id, version).
		Scan(&v.Version, &v.ChangeNote, &v.ApprovedBy, &v.ApprovedAt, &v.ContentHash, &v.Snapshot)
	if store.IsNoRows(err) {
		return nil, domain.NotFound("術語 %d 沒有版本 %d 的快照", id, version)
	}
	return v, err
}

// DiffVersions 比較兩個版本的快照；to 為 0 時取最新版本。版本號本身不計入差異。
func (s *Service) DiffVersions(ctx context.Context, tx pgx.Tx, id int64, from, to int) (*VersionDiffOut, error) {
	if to == 0 {
		if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM term_version WHERE term_id = $1`, id).Scan(&to); err != nil {
			return nil, err
		}
	}
	a, err := s.GetVersion(ctx, tx, id, from)
	if err != nil {
		return nil, err
	}
	b, err := s.GetVersion(ctx, tx, id, to)
	if err != nil {
		return nil, err
	}
	changes, err := domain.DiffJSON(a.Snapshot, b.Snapshot, "version")
	return &VersionDiffOut{TermID: id, From: from, To: to, Changes: changes}, err
}

// ---------------- 依賴追溯 ----------------

// LineageEdge 依賴邊：From 依賴 To。
type LineageEdge struct {
	From int64  `json:"from"`
	To   int64  `json:"to"`
	Kind string `json:"kind"`
}

// LineageOut 依賴追溯結果：節點是術語摘要，邊指向被依賴的一方。
type LineageOut struct {
	Root      *TermRefOut   `json:"root"`
	Direction string        `json:"direction"`
	Depth     int           `json:"depth"`
	Nodes     []*TermRefOut `json:"nodes"`
	Edges     []LineageEdge `json:"edges"`
}

// Lineage 沿依賴圖追溯：up 為它依賴的對象（上游），down 為依賴它的對象（下游），both 兩個方向都取。
func (s *Service) Lineage(ctx context.Context, tx pgx.Tx, id int64, direction string, depth int) (*LineageOut, error) {
	root, err := getMetaTerm(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	out := &LineageOut{Root: root.ref(), Direction: direction, Depth: depth, Nodes: []*TermRefOut{}, Edges: []LineageEdge{}}
	seen := map[LineageEdge]bool{}
	for _, dir := range []string{"up", "down"} {
		if direction != dir && direction != "both" {
			continue
		}
		// up：沿 term_id → depends_on；down：沿 depends_on → term_id
		start, next := "term_id", "depends_on"
		if dir == "down" {
			start, next = "depends_on", "term_id"
		}
		rows, err := tx.Query(ctx, fmt.Sprintf(`WITH RECURSIVE edges(term_id,depends_on,kind) AS (SELECT from_id,to_id,edge_type FROM semantic_edge),w(term_id, depends_on, kind, depth) AS (
				SELECT term_id, depends_on, kind, 1 FROM edges WHERE %[1]s = $1
				UNION
				SELECT d.term_id, d.depends_on, d.kind, w.depth + 1 FROM edges d
				  JOIN w ON d.%[1]s = w.%[2]s WHERE w.depth < $2)
			SELECT DISTINCT term_id, depends_on, kind FROM w ORDER BY 1, 2, 3`, start, next), id, depth)
		if err != nil {
			return nil, err
		}
		edges, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (LineageEdge, error) {
			var e LineageEdge
			err := r.Scan(&e.From, &e.To, &e.Kind)
			return e, err
		})
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if !seen[e] {
				seen[e] = true
				out.Edges = append(out.Edges, e)
			}
		}
	}
	ids := []int64{}
	for _, e := range out.Edges {
		ids = append(ids, e.From, e.To)
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	added := map[int64]bool{id: true}
	for _, x := range ids {
		if !added[x] && m[x] != nil {
			added[x] = true
			out.Nodes = append(out.Nodes, m[x].ref())
		}
	}
	return out, nil
}

// publishedDependents 返回依賴該術語的已發布術語（domain:code），用於廢棄保護。
func publishedDependents(ctx context.Context, tx pgx.Tx, id int64) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT d.code || ':' || x.code FROM term_dependency dep
		JOIN term x ON x.id = dep.term_id JOIN business_domain d ON d.id = x.domain_id
		WHERE dep.depends_on = $1 AND x.status = 'published' ORDER BY 1`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return out, err
}
