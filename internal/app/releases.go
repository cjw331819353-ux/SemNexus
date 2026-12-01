package app

// 語義模型發布（M5.2，docs/11-semantic-metamodel.md 第 6.3 節）：
// 把一個業務域當前全部已發布術語的版本凍結為一次發布；跨域依賴（如 common 域的時間口徑）按閉包一併凍結。
// 消費方可按 domain@tag 讀取凍結的快照，發布之間可以比較差異、導出清單。

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ReleaseTagPattern 發布標籤：字母數字開頭，可含 . _ -，如 2026.12.1、v3。
var ReleaseTagPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,63}$`)

// ReleaseOut 發布摘要。
type ReleaseOut struct {
	ID        int64     `json:"id"`
	Domain    string    `json:"domain"`
	Tag       string    `json:"tag"`
	Ref       string    `json:"ref"` // domain@tag
	Notes     *string   `json:"notes"`
	Status    string    `json:"status"`
	CreatedBy *string   `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	ItemCount int       `json:"item_count"`
}

// ReleaseItemOut 發布中的一個對象版本。
type ReleaseItemOut struct {
	Term    *TermRefOut `json:"term"`
	Version int         `json:"version"`
}

// ReleaseDetailOut 發布詳情：摘要 + 對象版本清單。
type ReleaseDetailOut struct {
	*ReleaseOut
	Items []ReleaseItemOut `json:"items"`
}

// ReleaseChangeOut 兩次發布之間版本變化的對象。
type ReleaseChangeOut struct {
	Term        *TermRefOut `json:"term"`
	FromVersion int         `json:"from_version"`
	ToVersion   int         `json:"to_version"`
}

// ReleaseDiffOut 兩次發布之間的差異；From 為 nil 表示與空發布比較（首次發布）。
type ReleaseDiffOut struct {
	Domain  string             `json:"domain"`
	From    *string            `json:"from"`
	To      string             `json:"to"`
	Added   []ReleaseItemOut   `json:"added"`
	Removed []ReleaseItemOut   `json:"removed"`
	Changed []ReleaseChangeOut `json:"changed"`
}

// ManifestOut 發布清單：凍結的全部快照，供 Git 存檔與下游分析引擎讀取。
type ManifestOut struct {
	Domain    string           `json:"domain" yaml:"domain"`
	Release   string           `json:"release" yaml:"release"`
	Notes     *string          `json:"notes" yaml:"notes"`
	CreatedAt time.Time        `json:"created_at" yaml:"created_at"`
	Terms     []map[string]any `json:"terms" yaml:"terms"`
}

const releaseSelect = `SELECT r.id, d.code, r.tag, d.code || '@' || r.tag, r.notes, r.status, r.created_by, r.created_at,
	(SELECT count(*) FROM release_item i WHERE i.release_id = r.id)
	FROM semantic_release r JOIN business_domain d ON d.id = r.domain_id`

// scanRelease 讀取一行發布摘要。
func scanRelease(row pgx.Row) (*ReleaseOut, error) {
	r := &ReleaseOut{}
	err := row.Scan(&r.ID, &r.Domain, &r.Tag, &r.Ref, &r.Notes, &r.Status, &r.CreatedBy, &r.CreatedAt, &r.ItemCount)
	return r, err
}

// getRelease 按業務域與標籤讀取發布，不存在返回 404。
func (s *Service) getRelease(ctx context.Context, tx pgx.Tx, domainCode, tag string) (*ReleaseOut, error) {
	r, err := scanRelease(tx.QueryRow(ctx, releaseSelect+` WHERE d.code = $1 AND r.tag = $2`, domainCode, tag))
	if store.IsNoRows(err) {
		if _, derr := s.GetDomain(ctx, tx, domainCode); derr != nil {
			return nil, derr
		}
		return nil, domain.NotFound("發布不存在：%s@%s", domainCode, tag)
	}
	return r, err
}

// CreateRelease 凍結業務域當前全部已發布術語及其依賴閉包（reviewer）。
// 依賴閉包只收已發布或已廢棄的術語（它們都有發布過的版本）；缺少快照的版本當場補記。
func (s *Service) CreateRelease(ctx context.Context, tx pgx.Tx, actor domain.Principal, domainCode, tag string, notes *string) (*ReleaseDetailOut, error) {
	d, err := s.GetDomain(ctx, tx, domainCode)
	if err != nil {
		return nil, err
	}
	ids, err := int64Column(ctx, tx, `WITH RECURSIVE c(id) AS (
			SELECT id FROM term WHERE domain_id = $1 AND status = 'published'
			UNION
			SELECT dep.depends_on FROM term_dependency dep JOIN c ON dep.term_id = c.id
			  JOIN term x ON x.id = dep.depends_on WHERE x.status IN ('published', 'deprecated'))
		SELECT id FROM c ORDER BY id`, d.ID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, domain.Conflict("業務域 %s 沒有已發布的術語，不能創建發布", domainCode)
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO semantic_release (domain_id, tag, notes, created_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (domain_id, tag) DO NOTHING RETURNING id`, d.ID, tag, notes, actor.Name).Scan(&id)
	if store.IsNoRows(err) {
		return nil, domain.Conflict("發布標籤已存在：%s@%s", domainCode, tag)
	}
	if err != nil {
		return nil, err
	}
	for _, termID := range ids {
		version, err := s.ensureVersion(ctx, tx, termID, actor.Name)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO release_item (release_id, term_id, version) VALUES ($1, $2, $3)`,
			id, termID, version); err != nil {
			return nil, err
		}
	}
	if err := audit(ctx, tx, actor, "create", "release", &id, map[string]any{"domain": domainCode, "tag": tag}); err != nil {
		return nil, err
	}
	return s.GetRelease(ctx, tx, domainCode, tag)
}

// ListReleases 列出業務域的發布（新的在前）。
func (s *Service) ListReleases(ctx context.Context, tx pgx.Tx, domainCode string) ([]*ReleaseOut, error) {
	d, err := s.GetDomain(ctx, tx, domainCode)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, releaseSelect+` WHERE r.domain_id = $1 ORDER BY r.id DESC`, d.ID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*ReleaseOut, error) { return scanRelease(r) })
	if out == nil {
		out = []*ReleaseOut{}
	}
	return out, err
}

// releaseItems 讀取發布的對象版本（術語摘要取當前名稱，按類型、編碼排序）。
func releaseItems(ctx context.Context, tx pgx.Tx, releaseID int64) ([]ReleaseItemOut, map[int64]int, error) {
	rows, err := tx.Query(ctx, `SELECT i.term_id, i.version FROM release_item i JOIN term t ON t.id = i.term_id
		WHERE i.release_id = $1 ORDER BY t.term_type, t.code, t.id`, releaseID)
	if err != nil {
		return nil, nil, err
	}
	type pair struct {
		id      int64
		version int
	}
	pairs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pair, error) {
		var p pair
		err := r.Scan(&p.id, &p.version)
		return p, err
	})
	if err != nil {
		return nil, nil, err
	}
	ids := make([]int64, 0, len(pairs))
	versions := map[int64]int{}
	for _, p := range pairs {
		ids = append(ids, p.id)
		versions[p.id] = p.version
	}
	m, err := loadMetaTerms(ctx, tx, ids)
	if err != nil {
		return nil, nil, err
	}
	items := []ReleaseItemOut{}
	for _, p := range pairs {
		if t := m[p.id]; t != nil {
			items = append(items, ReleaseItemOut{Term: t.ref(), Version: p.version})
		}
	}
	return items, versions, nil
}

// GetRelease 讀取發布詳情。
func (s *Service) GetRelease(ctx context.Context, tx pgx.Tx, domainCode, tag string) (*ReleaseDetailOut, error) {
	r, err := s.getRelease(ctx, tx, domainCode, tag)
	if err != nil {
		return nil, err
	}
	items, _, err := releaseItems(ctx, tx, r.ID)
	return &ReleaseDetailOut{ReleaseOut: r, Items: items}, err
}

// RetireRelease 把發布標記為停用（reviewer）；停用的發布仍可讀取，但不再推薦消費方使用。
func (s *Service) RetireRelease(ctx context.Context, tx pgx.Tx, actor domain.Principal, domainCode, tag string) (*ReleaseDetailOut, error) {
	r, err := s.getRelease(ctx, tx, domainCode, tag)
	if err != nil {
		return nil, err
	}
	if r.Status == "retired" {
		return nil, domain.Conflict("發布已停用：%s", r.Ref)
	}
	if _, err := tx.Exec(ctx, `UPDATE semantic_release SET status = 'retired' WHERE id = $1`, r.ID); err != nil {
		return nil, err
	}
	if err := audit(ctx, tx, actor, "retire", "release", &r.ID, nil); err != nil {
		return nil, err
	}
	return s.GetRelease(ctx, tx, domainCode, tag)
}

// DiffReleases 比較兩次發布：from 為空時取同一業務域中更早的上一次發布（沒有則與空發布比較）。
func (s *Service) DiffReleases(ctx context.Context, tx pgx.Tx, domainCode, tag, from string) (*ReleaseDiffOut, error) {
	to, err := s.getRelease(ctx, tx, domainCode, tag)
	if err != nil {
		return nil, err
	}
	out := &ReleaseDiffOut{Domain: domainCode, To: tag, Added: []ReleaseItemOut{}, Removed: []ReleaseItemOut{},
		Changed: []ReleaseChangeOut{}}
	var fromID int64
	if from != "" {
		r, err := s.getRelease(ctx, tx, domainCode, from)
		if err != nil {
			return nil, err
		}
		fromID, out.From = r.ID, &r.Tag
	} else {
		var prev string
		err := tx.QueryRow(ctx, `SELECT id, tag FROM semantic_release WHERE domain_id = (SELECT domain_id FROM semantic_release WHERE id = $1)
			AND id < $1 ORDER BY id DESC LIMIT 1`, to.ID).Scan(&fromID, &prev)
		if err != nil && !store.IsNoRows(err) {
			return nil, err
		}
		if err == nil {
			out.From = &prev
		}
	}
	toItems, toVersions, err := releaseItems(ctx, tx, to.ID)
	if err != nil {
		return nil, err
	}
	fromItems, fromVersions := []ReleaseItemOut{}, map[int64]int{}
	if fromID != 0 {
		if fromItems, fromVersions, err = releaseItems(ctx, tx, fromID); err != nil {
			return nil, err
		}
	}
	for _, it := range toItems {
		v, ok := fromVersions[it.Term.ID]
		switch {
		case !ok:
			out.Added = append(out.Added, it)
		case v != it.Version:
			out.Changed = append(out.Changed, ReleaseChangeOut{Term: it.Term, FromVersion: v, ToVersion: it.Version})
		}
	}
	for _, it := range fromItems {
		if _, ok := toVersions[it.Term.ID]; !ok {
			out.Removed = append(out.Removed, it)
		}
	}
	return out, nil
}

// Manifest 導出發布的全部快照（按類型、編碼排序），每項附 version。
func (s *Service) Manifest(ctx context.Context, tx pgx.Tx, domainCode, tag string) (*ManifestOut, error) {
	r, err := s.getRelease(ctx, tx, domainCode, tag)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT v.version, v.snapshot FROM release_item i
		JOIN term_version v ON v.term_id = i.term_id AND v.version = i.version JOIN term t ON t.id = i.term_id
		WHERE i.release_id = $1 ORDER BY t.term_type, t.code, t.id`, r.ID)
	if err != nil {
		return nil, err
	}
	terms, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		var version int
		var snap map[string]any
		if err := row.Scan(&version, &snap); err != nil {
			return nil, err
		}
		snap["version"] = version
		return snap, nil
	})
	if err != nil {
		return nil, err
	}
	if terms == nil {
		terms = []map[string]any{}
	}
	return &ManifestOut{Domain: domainCode, Release: r.Tag, Notes: r.Notes, CreatedAt: r.CreatedAt, Terms: terms}, nil
}

// ParseReleaseRef 解析 domain@tag 形式的發布引用。
func ParseReleaseRef(ref string) (string, string, error) {
	d, tag, ok := strings.Cut(ref, "@")
	if !ok || !domain.CodePattern.MatchString(d) || !ReleaseTagPattern.MatchString(tag) {
		return "", "", domain.Invalid("release: 格式應為 domain@tag，如 ecommerce@2026.12.1")
	}
	return d, tag, nil
}

// TermInRelease 按發布讀取術語的凍結快照：返回快照中的術語對象，並附上 version 與 release；
// 術語不在該發布中返回 404。
func (s *Service) TermInRelease(ctx context.Context, tx pgx.Tx, id int64, ref string) (map[string]any, error) {
	d, tag, err := ParseReleaseRef(ref)
	if err != nil {
		return nil, err
	}
	r, err := s.getRelease(ctx, tx, d, tag)
	if err != nil {
		return nil, err
	}
	var snap map[string]any
	err = tx.QueryRow(ctx, `SELECT v.snapshot FROM release_item i
		JOIN term_version v ON v.term_id = i.term_id AND v.version = i.version
		WHERE i.release_id = $1 AND i.term_id = $2`, r.ID, id).Scan(&snap)
	if store.IsNoRows(err) {
		return nil, domain.NotFound("術語 %d 不在發布 %s 中", id, r.Ref)
	}
	if err != nil {
		return nil, err
	}
	term, _ := snap["term"].(map[string]any)
	if term == nil {
		term = map[string]any{}
	}
	term["release"] = r.Ref
	return term, nil
}
