package app

import (
	"context"
	"fmt"

	"github.com/cjw331819353-ux/SemNexus/internal/connectors"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/jackc/pgx/v5"
)

// relationProof attaches only the measurements calculated by the server to an imported edge.
type relationProof struct {
	From, To, Name string
	Suggestion     RelationSuggestion
}

// saveModelProof freezes the evidence obtained during expansion. For a published owner the edge
// is still in its revision, so the evidence pointer travels with that revision until approval.
func (s *Service) saveModelProof(ctx context.Context, tx pgx.Tx, p domain.Principal, id int64, sg RelationSuggestion) error {
	state, verification := "inconclusive", "unverified"
	if sg.Status == "recommended" {
		state, verification = "passed", "data_verified"
	} else if sg.Status == "needs_review" {
		verification = "field_mapped"
	}
	e := &Evidence{Type: "relation_cardinality", Kind: "entity_relation", Subject: id, State: state, Result: sg.Profile, Scope: map[string]any{"from_column": sg.FromColumn, "to_column": sg.ToColumn, "sample_limit": connectors.ProfileLimit, "cardinality": sg.Cardinality}}
	if e.Result == nil {
		e.Result = map[string]any{}
	}
	if err := recordEvidence(ctx, tx, p, e); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "UPDATE entity_relation SET verification_state=$2,verified_at=$3,evidence_id=$4 WHERE id=$1", id, verification, e.At, e.ID)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	owner, err := relationOwner(ctx, tx, id)
	if err != nil {
		return err
	}
	rev, err := loadRevision(ctx, tx, owner)
	if err != nil {
		return err
	}
	if rev == nil || rev.Patch.Relations == nil {
		return domain.Conflict("待審關係 %d 不存在", id)
	}
	for i, r := range *rev.Patch.Relations {
		if r.ID == id {
			(*rev.Patch.Relations)[i].RelationVerification = RelationVerification{VerificationState: verification, VerifiedAt: &e.At, EvidenceID: &e.ID}
			_, err = tx.Exec(ctx, "UPDATE term_revision SET patch=$2 WHERE term_id=$1", owner, rev.Patch)
			return err
		}
	}
	return domain.Conflict("找不到待審關係 %d", id)
}

// expandedManifest groups generated terms and bindings in the accepted v2 wire format;
// IDs from the scratch transaction and review membership are excluded.
func (b *modelBuilder) expandedManifest() (map[string]any, error) {
	in := &b.in
	out := map[string]any{"version": 2, "domain": in.Domain}
	groups := map[string]string{"entity": "entities", "metric": "metrics", "dimension": "attributes", "attribute": "attributes", "dim_value": "dim_values", "rule": "rules", "time_expr": "time_expressions", "model": "models", "hierarchy": "hierarchies", "concept": "concepts"}
	add := func(group string, item any) { rows, _ := out[group].([]any); out[group] = append(rows, item) }
	for _, t := range in.Terms {
		if in.Reuse[t.Code] {
			// Describe the existing definition for a repeat preview without feeding it back into the write plan.
			existing, err := b.lookup(t.Code)
			if err != nil {
				return nil, err
			}
			spec, err := b.loadSpec(b.ctx, b.tx, existing)
			if err != nil {
				return nil, err
			}
			t.Spec, err = specMap(spec)
			if err != nil {
				return nil, err
			}
			portableSpec(t.Spec)
			t.Name, t.Definition, t.Governance = existing.Name, existing.Definition, existing.Governance
			aliases, err := b.ListAliases(b.ctx, b.tx, existing.ID)
			if err != nil {
				return nil, err
			}
			t.Aliases = nil
			for _, a := range aliases {
				if a.Status == "draft" || a.Status == "published" {
					t.Aliases = append(t.Aliases, AliasIn{Text: a.Text, AliasType: a.AliasType, Weight: &a.Weight, Locale: a.Locale, Ambiguous: a.Ambiguous, Clarification: a.Clarification, ScopeDomain: a.ScopeDomain, ScopeSubject: a.ScopeSubject})
				}
			}
		}
		row := map[string]any{"code": t.Code, "name": t.Name}
		for k, v := range t.Spec {
			row[k] = v
		}
		if t.Definition != nil {
			row["definition"] = *t.Definition
		}
		if len(t.Aliases) > 0 {
			var aliases []map[string]any
			for _, a := range t.Aliases {
				v, _ := specMap(a)
				for k, x := range v {
					if x == nil || x == "" {
						delete(v, k)
					}
				}
				aliases = append(aliases, v)
			}
			row["aliases"] = aliases
		}
		if t.Visibility != "" {
			row["visibility"] = t.Visibility
		}
		if t.TermType == "dimension" {
			row["term_type"] = "dimension"
		}
		for _, key := range t.GovernanceKeys {
			if key != "visibility" {
				m, _ := specMap(t.Governance)
				row[key] = m[key]
			}
		}
		add(groups[t.TermType], row)
	}
	for _, r := range in.Relations {
		row := map[string]any{"from": r.From, "to": r.To, "name": *r.Name, "cardinality": *r.Cardinality, "join_keys": r.JoinKeys}
		if r.Description != nil {
			row["description"] = r.Description
		}
		roles, _ := specMap(r.RelationRoles)
		for _, k := range r.RoleKeys {
			row[k] = roles[k]
		}
		add("entity_relations", row)
	}
	for _, r := range in.TermRelations {
		row := map[string]any{"from": r.From, "to": r.To, "rel_type": r.RelType}
		if r.Props != nil {
			row["props"] = r.Props
		}
		add("term_relations", row)
	}
	for _, it := range in.Bindings {
		row := map[string]any{"term": it.Term, "dataset": it.datasetRef(), "field": it.Field}
		if it.Role != nil {
			row["role"] = *it.Role
		} else {
			row["values"] = it.Values
			row["operator"] = it.Operator
		}
		if it.IsPrimary {
			row["is_primary"] = true
		}
		if it.Priority != 0 {
			row["priority"] = it.Priority
		}
		if it.Expression != nil {
			row["expression"] = *it.Expression
		}
		if it.Filter != nil {
			row["filter"] = *it.Filter
		}
		if it.Display != nil {
			row["display"] = *it.Display
		}
		add("bindings", row)
	}
	return out, nil
}

// ModelingDomain resolves omitted domain only from an unambiguous qualified dimension or suggested source.
func (s *Service) ModelingDomain(ctx context.Context, tx pgx.Tx, it ModelingItem) (string, error) {
	if it.Domain != "" {
		return it.Domain, nil
	}
	ref := it.Dimension
	if len(it.Suggestions) > 0 {
		switch v := it.Suggestions[0].From.(type) {
		case map[string]any:
			if d, ok := v["domain"].(string); ok && d != "" {
				return d, nil
			}
			ref = fmt.Sprint(v["id"])
		case string:
			ref = v
		case float64:
			ref = fmt.Sprint(v)
		}
	}
	id, err := s.ResolveTermRef(ctx, tx, ref)
	if err != nil {
		return "", err
	}
	t, err := termRefByID(ctx, tx, id)
	return t.Domain, err
}
