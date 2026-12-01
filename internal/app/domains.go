package app

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// ---------------- 輸出結構（字段與 Python schemas 一致） ----------------

// DomainOut 業務域。Subjects 為 nil 時序列化為 null（未請求主題域樹）。
type DomainOut struct {
	ID          int64          `json:"id"`
	Code        string         `json:"code"`
	Name        string         `json:"name"`
	Description *string        `json:"description"`
	Owner       *string        `json:"owner"`
	Status      string         `json:"status"`
	Subjects    []*SubjectNode `json:"subjects"`
}

// SubjectOut 主題域（不含子節點）。
type SubjectOut struct {
	ID          int64   `json:"id"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	ParentID    *int64  `json:"parent_id"`
	Description *string `json:"description"`
	SortOrder   int     `json:"sort_order"`
	Status      string  `json:"status"`
	domainID    int64
}

// SubjectNode 主題域樹節點；Children 至少是空數組。
type SubjectNode struct {
	SubjectOut
	Children []*SubjectNode `json:"children"`
}

// ---------------- 輸入結構 ----------------

// DomainCreate 新建業務域。
type DomainCreate struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Owner       *string `json:"owner"`
}

// DomainPatch 業務域局部更新；Set* 表示字段是否出現在請求中。
type DomainPatch struct {
	Name, Description, Owner, Status             *string
	SetName, SetDescription, SetOwner, SetStatus bool
}

// SubjectCreate 新建主題域。
type SubjectCreate struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	ParentCode  *string `json:"parent_code"`
	Description *string `json:"description"`
	SortOrder   int     `json:"sort_order"`
}

// SubjectPatch 主題域局部更新；SetParent 且 ParentCode 為空表示移到根節點。
type SubjectPatch struct {
	Name, Description, Status, ParentCode         *string
	SortOrder                                     *int
	SetName, SetDescription, SetStatus, SetParent bool
}

// ---------------- 業務域 ----------------

const domainCols = `id, code, name, description, owner, status`

// scanDomain 讀取一行業務域。
func scanDomain(row pgx.Row) (*DomainOut, error) {
	d := &DomainOut{}
	err := row.Scan(&d.ID, &d.Code, &d.Name, &d.Description, &d.Owner, &d.Status)
	return d, err
}

// GetDomain 按編碼查業務域，不存在返回 404。
func (s *Service) GetDomain(ctx context.Context, tx pgx.Tx, code string) (*DomainOut, error) {
	d, err := scanDomain(tx.QueryRow(ctx, `SELECT `+domainCols+` FROM business_domain WHERE code = $1`, code))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("業務域不存在：%s", code)
	}
	return d, err
}

// ListDomains 列出全部業務域；includeSubjects 時附帶主題域樹。
func (s *Service) ListDomains(ctx context.Context, tx pgx.Tx, includeSubjects bool) ([]*DomainOut, error) {
	rows, err := tx.Query(ctx, `SELECT `+domainCols+` FROM business_domain ORDER BY id`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*DomainOut, error) { return scanDomain(r) })
	if err != nil {
		return nil, err
	}
	if includeSubjects {
		for _, d := range out {
			if d.Subjects, err = s.SubjectTree(ctx, tx, d.ID); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// CreateDomain 新建業務域（調用方需 admin），編碼重複返回 409。
func (s *Service) CreateDomain(ctx context.Context, tx pgx.Tx, actor domain.Principal, in DomainCreate) (*DomainOut, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM business_domain WHERE code = $1)`, in.Code).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.Conflict("業務域已存在：%s", in.Code)
	}
	d, err := scanDomain(tx.QueryRow(ctx,
		`INSERT INTO business_domain (code, name, description, owner) VALUES ($1, $2, $3, $4) RETURNING `+domainCols,
		in.Code, in.Name, in.Description, in.Owner))
	if err != nil {
		return nil, err
	}
	return d, audit(ctx, tx, actor, "create", "business_domain", &d.ID, in)
}

// UpdateDomain 局部更新業務域。
func (s *Service) UpdateDomain(ctx context.Context, tx pgx.Tx, actor domain.Principal, code string, p DomainPatch) (*DomainOut, error) {
	d, err := s.GetDomain(ctx, tx, code)
	if err != nil {
		return nil, err
	}
	changes := map[string]any{}
	if p.SetName {
		d.Name, changes["name"] = *p.Name, *p.Name
	}
	if p.SetDescription {
		d.Description, changes["description"] = p.Description, p.Description
	}
	if p.SetOwner {
		d.Owner, changes["owner"] = p.Owner, p.Owner
	}
	if p.SetStatus {
		d.Status, changes["status"] = *p.Status, *p.Status
	}
	if _, err := tx.Exec(ctx,
		`UPDATE business_domain SET name = $2, description = $3, owner = $4, status = $5, updated_at = now() WHERE id = $1`,
		d.ID, d.Name, d.Description, d.Owner, d.Status); err != nil {
		return nil, err
	}
	return d, audit(ctx, tx, actor, "update", "business_domain", &d.ID, changes)
}

// DeleteDomain 刪除業務域及其全部主題域；仍有術語時返回 409。
func (s *Service) DeleteDomain(ctx context.Context, tx pgx.Tx, actor domain.Principal, code string) error {
	d, err := s.GetDomain(ctx, tx, code)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM term WHERE domain_id = $1`, d.ID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return domain.Conflict("業務域下仍有術語，不能刪除（可改為 inactive）")
	}
	// 單條語句刪除整棵主題域樹：自引用外鍵在語句結束時才檢查
	if _, err := tx.Exec(ctx, `DELETE FROM subject_area WHERE domain_id = $1`, d.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM business_domain WHERE id = $1`, d.ID); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete", "business_domain", &d.ID, nil)
}

// ---------------- 主題域 ----------------

const subjectCols = `id, code, name, path, parent_id, description, sort_order, status, domain_id`

// scanSubject 讀取一行主題域。
func scanSubject(row pgx.Row) (*SubjectOut, error) {
	x := &SubjectOut{}
	err := row.Scan(&x.ID, &x.Code, &x.Name, &x.Path, &x.ParentID, &x.Description, &x.SortOrder, &x.Status, &x.domainID)
	return x, err
}

// SubjectTree 構建業務域的主題域樹，同層按 sort_order、id 排序。
func (s *Service) SubjectTree(ctx context.Context, tx pgx.Tx, domainID int64) ([]*SubjectNode, error) {
	rows, err := tx.Query(ctx,
		`SELECT `+subjectCols+` FROM subject_area WHERE domain_id = $1 ORDER BY sort_order, id`, domainID)
	if err != nil {
		return nil, err
	}
	subjects, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*SubjectOut, error) { return scanSubject(r) })
	if err != nil {
		return nil, err
	}
	nodes := make(map[int64]*SubjectNode, len(subjects))
	for _, x := range subjects {
		nodes[x.ID] = &SubjectNode{SubjectOut: *x, Children: []*SubjectNode{}}
	}
	roots := []*SubjectNode{}
	for _, x := range subjects {
		n := nodes[x.ID]
		if x.ParentID != nil && nodes[*x.ParentID] != nil {
			parent := nodes[*x.ParentID]
			parent.Children = append(parent.Children, n)
		} else {
			roots = append(roots, n)
		}
	}
	return roots, nil
}

// ResolveSubject 按編碼或完整路徑查找業務域下的主題域，不存在返回 404。
func (s *Service) ResolveSubject(ctx context.Context, tx pgx.Tx, d *DomainOut, ref string) (*SubjectOut, error) {
	x, err := scanSubject(tx.QueryRow(ctx,
		`SELECT `+subjectCols+` FROM subject_area WHERE domain_id = $1 AND (code = $2 OR path = $2)`, d.ID, ref))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("主題域不存在：%s/%s", d.Code, ref)
	}
	return x, err
}

// getSubject 按 id 查主題域，不存在返回 404。
func (s *Service) getSubject(ctx context.Context, tx pgx.Tx, id int64) (*SubjectOut, error) {
	x, err := scanSubject(tx.QueryRow(ctx, `SELECT `+subjectCols+` FROM subject_area WHERE id = $1`, id))
	if store.IsNoRows(err) {
		return nil, domain.NotFound("主題域不存在：%d", id)
	}
	return x, err
}

// CreateSubject 在業務域（或父主題域）下新建主題域，路徑 = 父路徑.code。
func (s *Service) CreateSubject(ctx context.Context, tx pgx.Tx, actor domain.Principal, domainCode string, in SubjectCreate) (*SubjectOut, error) {
	d, err := s.GetDomain(ctx, tx, domainCode)
	if err != nil {
		return nil, err
	}
	var exists bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM subject_area WHERE domain_id = $1 AND code = $2)`, d.ID, in.Code).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, domain.Conflict("主題域 code 已存在：%s", in.Code)
	}
	path := d.Code + "." + in.Code
	var parentID *int64
	if in.ParentCode != nil && *in.ParentCode != "" {
		parent, err := s.ResolveSubject(ctx, tx, d, *in.ParentCode)
		if err != nil {
			return nil, err
		}
		path, parentID = parent.Path+"."+in.Code, &parent.ID
	}
	x, err := scanSubject(tx.QueryRow(ctx,
		`INSERT INTO subject_area (domain_id, parent_id, code, name, path, description, sort_order)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+subjectCols,
		d.ID, parentID, in.Code, in.Name, path, in.Description, in.SortOrder))
	if err != nil {
		return nil, err
	}
	return x, audit(ctx, tx, actor, "create", "subject_area", &x.ID, in)
}

// subtreeIDs 返回以 x 為根的子樹（含自身）的全部 id。
func subtreeIDs(ctx context.Context, tx pgx.Tx, x *SubjectOut) ([]int64, error) {
	rows, err := tx.Query(ctx,
		`SELECT id FROM subject_area WHERE domain_id = $1 AND (path = $2 OR path LIKE $3)`,
		x.domainID, x.Path, likeEscape(x.Path)+".%")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// UpdateSubject 更新主題域屬性；SetParent 時移動整棵子樹並重算路徑，相關術語重建索引。
func (s *Service) UpdateSubject(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64, p SubjectPatch) (*SubjectOut, error) {
	x, err := s.getSubject(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if p.SetName {
		x.Name = *p.Name
	}
	if p.SetDescription {
		x.Description = p.Description
	}
	if p.SortOrder != nil {
		x.SortOrder = *p.SortOrder
	}
	if p.SetStatus {
		x.Status = *p.Status
	}
	if _, err := tx.Exec(ctx,
		`UPDATE subject_area SET name = $2, description = $3, sort_order = $4, status = $5, updated_at = now() WHERE id = $1`,
		x.ID, x.Name, x.Description, x.SortOrder, x.Status); err != nil {
		return nil, err
	}

	if p.SetParent {
		ids, err := subtreeIDs(ctx, tx, x)
		if err != nil {
			return nil, err
		}
		var dcode string
		if err := tx.QueryRow(ctx, `SELECT code FROM business_domain WHERE id = $1`, x.domainID).Scan(&dcode); err != nil {
			return nil, err
		}
		newPath, newParent := dcode+"."+x.Code, (*int64)(nil)
		if p.ParentCode != nil && *p.ParentCode != "" {
			parent, err := s.ResolveSubject(ctx, tx, &DomainOut{ID: x.domainID, Code: dcode}, *p.ParentCode)
			if err != nil {
				return nil, err
			}
			for _, sid := range ids {
				if sid == parent.ID {
					return nil, domain.Invalid("不能把主題域移動到自己的子樹下")
				}
			}
			newPath, newParent = parent.Path+"."+x.Code, &parent.ID
		}
		if _, err := tx.Exec(ctx, `UPDATE subject_area SET parent_id = $2, updated_at = now() WHERE id = $1`, x.ID, newParent); err != nil {
			return nil, err
		}
		x.ParentID = newParent
		if newPath != x.Path {
			if _, err := tx.Exec(ctx,
				`UPDATE subject_area SET path = $1 || substr(path, $2) WHERE id = ANY($3)`,
				newPath, len([]rune(x.Path))+1, ids); err != nil {
				return nil, err
			}
			// 主題路徑冗餘在檢索文檔中，需要重建
			rows, err := tx.Query(ctx, `SELECT id FROM term WHERE subject_id = ANY($1)`, ids)
			if err != nil {
				return nil, err
			}
			termIDs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
			if err != nil {
				return nil, err
			}
			for _, tid := range termIDs {
				if err := enqueueTerm(ctx, tx, tid); err != nil {
					return nil, err
				}
			}
			x.Path = newPath
		}
	}
	return x, audit(ctx, tx, actor, "update", "subject_area", &x.ID, p)
}

// DeleteSubject 刪除主題域及其子樹；子樹下仍有術語時返回 409。
func (s *Service) DeleteSubject(ctx context.Context, tx pgx.Tx, actor domain.Principal, id int64) error {
	x, err := s.getSubject(ctx, tx, id)
	if err != nil {
		return err
	}
	ids, err := subtreeIDs(ctx, tx, x)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM term WHERE subject_id = ANY($1)`, ids).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return domain.Conflict("主題域（含子主題）下仍有術語，不能刪除")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM subject_area WHERE id = ANY($1)`, ids); err != nil {
		return err
	}
	return audit(ctx, tx, actor, "delete", "subject_area", ptr(id), nil)
}
