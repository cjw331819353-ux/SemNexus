package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	pb "github.com/cjw331819353-ux/SemNexus/gen/semnexus_proto/engine/v1"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/retrieval"
)

// NormalizeRequest 的 today 使用 ISO 日期；未指定時取配置時區的當天。
type NormalizeRequest struct {
	Release string  `json:"release,omitempty"`
	Text    string  `json:"text"`
	Domain  *string `json:"domain"`
	Dataset *string `json:"dataset"`
	Today   *string `json:"today"`
}

// fallbackResults 批量分析提取後剩餘的片段，各取五個全文與向量候選交給 Rank。
func (s *Service) fallbackResults(ctx context.Context, tx pgx.Tx, f searchScope, spans []*pb.Span) ([]*pb.FallbackResult, error) {
	f.DatasetID, f.DatasetRef = 0, "" // normalize 的 dataset 僅限定輸出綁定，不能改變實體消歧。
	texts := make([]string, len(spans))
	for i, span := range spans {
		texts[i] = span.Normalized
	}
	queries, err := s.prepare(ctx, texts, f.Version)
	if err != nil {
		return nil, err
	}
	results := make([]*pb.FallbackResult, 0, len(spans))
	for i, q := range queries {
		hits, err := s.recall(ctx, tx, f, q, fallbackSpan)
		if err != nil {
			return nil, err
		}
		result := &pb.FallbackResult{Span: spans[i]}
		for _, h := range hits[:min(len(hits), 5)] {
			c := &pb.HybridHit{TermId: h.TermID, Score: h.Score, Lexical: h.Lexical}
			if h.VectorSim != nil {
				c.HasVectorSim = true
				c.VectorSim = *h.VectorSim
			}
			result.Hits = append(result.Hits, c)
		}
		results = append(results, result)
	}
	return results, nil
}

// normalizedEntity 將引擎決策展開為公開模型。規則實體使用日期範圍，詞典候選則附有效綁定及前三個備選。
type normalizedEntity struct {
	Index         int               `json:"index"`
	Span          [2]int32          `json:"span"`
	Text          string            `json:"text"`
	Method        string            `json:"method"`
	Status        string            `json:"status"`
	Confidence    float64           `json:"confidence"`
	Term          brief             `json:"term"`
	Resolved      map[string]string `json:"resolved"`
	FieldBindings []bindingJSON     `json:"field_bindings"`
	ValueMappings []bindingJSON     `json:"value_mappings"`
	Alternatives  []map[string]any  `json:"alternatives"`
}

// entityFor 補上摘要、備選及物理字段。如果引擎快照的首選已下架便略過此實體。
func entityFor(e *pb.Entity, index int, meta map[int64]brief, bound map[int64]bindingSet) (normalizedEntity, bool) {
	out := normalizedEntity{Index: index, Span: [2]int32{e.Start, e.End}, Text: e.Text, Method: e.Method, Status: "accepted",
		Confidence: retrieval.RoundScore(e.Confidence), FieldBindings: []bindingJSON{}, ValueMappings: []bindingJSON{}, Alternatives: []map[string]any{}}
	if r := e.Rule; r != nil {
		out.Method = "rule"
		out.Term = brief{Code: r.Code, Name: r.Name, Type: "time_expr"}
		out.Resolved = map[string]string{"start": r.Start, "end": r.End, "grain": r.Grain}
		return out, true
	}
	if len(e.Candidates) == 0 {
		return out, false
	}
	top := e.Candidates[0].TermId
	b, ok := meta[top]
	if !ok {
		return out, false
	}
	out.Term = b
	if e.Status != "accepted" {
		out.Status = "needs_confirmation"
	}
	out.FieldBindings, out.ValueMappings = bound[top].Fields, bound[top].Values
	for _, c := range e.Candidates[1:min(4, len(e.Candidates))] {
		if alt, ok := meta[c.TermId]; ok {
			out.Alternatives = append(out.Alternatives, map[string]any{"term": alt, "score": retrieval.RoundScore(c.Score)})
		}
	}
	return out, true
}

// Normalize 編排 Extract、片段召回與 Rank，以 Unicode 字符偏移拼回原文，在同一事務寫入反饋索引。
func (s *Service) Normalize(ctx context.Context, tx pgx.Tx, actor domain.Principal, req NormalizeRequest) (map[string]any, error) {
	start := time.Now()
	f, err := s.scope(ctx, tx, oneDomain(req.Domain), optional(req.Dataset), req.Release)
	if err != nil {
		return nil, err
	}
	ctx = f.engineContext(ctx)
	today := start.In(s.Config.Search.Timezone).Format(time.DateOnly)
	if req.Today != nil {
		today = *req.Today
	}
	ex, err := s.Engine.Extract(ctx, &pb.ExtractRequest{Text: req.Text, Today: today, LexiconVersion: f.Version})
	if err != nil {
		return nil, err
	}
	fallback, err := s.fallbackResults(ctx, tx, f, ex.Fallback)
	if err != nil {
		return nil, err
	}
	ranked, err := s.Engine.Rank(ctx, &pb.RankRequest{Entities: ex.Entities, FallbackResults: fallback, RequestDomainIds: f.Requested, LexiconVersion: f.Version})
	if err != nil {
		return nil, err
	}
	var ids, tops []int64
	for _, e := range ranked.Entities {
		for _, c := range e.Candidates[:min(4, len(e.Candidates))] {
			ids = append(ids, c.TermId)
		}
		if len(e.Candidates) > 0 {
			tops = append(tops, e.Candidates[0].TermId)
		}
	}
	meta, err := s.newModelReader(ctx, tx, f.ReleaseID).briefs(ids)
	if err != nil {
		return nil, err
	}
	bound, err := f.queryBindings(ctx, tx, tops, true)
	if err != nil {
		return nil, err
	}

	runes := []rune(req.Text)
	cursor := int32(0)
	var text strings.Builder
	entities := make([]normalizedEntity, 0, len(ranked.Entities))
	pending := []int{}
	logged := []map[string]any{}
	for _, e := range ranked.Entities {
		ent, ok := entityFor(e, len(entities), meta, bound)
		if !ok {
			continue
		}
		if e.Start < cursor || e.End < e.Start || int(e.End) > len(runes) {
			return nil, fmt.Errorf("引擎返回無效字符範圍 [%d,%d)", e.Start, e.End)
		}
		text.WriteString(string(runes[cursor:e.Start]))
		text.WriteString(ent.Term.Name)
		cursor = e.End
		entities = append(entities, ent)
		if ent.Status == "needs_confirmation" {
			pending = append(pending, ent.Index)
		}
		logged = append(logged, map[string]any{"text": ent.Text, "term_id": ent.Term.ID, "code": ent.Term.Code, "status": ent.Status, "confidence": ent.Confidence})
	}
	text.WriteString(string(runes[cursor:]))
	spans := append(ex.Unmatched, ranked.Unmatched...)
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	unmatched := make([]map[string]any, 0, len(spans))
	words := make([]string, 0, len(spans))
	for _, span := range spans {
		unmatched = append(unmatched, map[string]any{"span": [2]int32{span.Start, span.End}, "text": span.Text})
		words = append(words, span.Text)
	}
	resp, err := logQuery(ctx, tx, actor, "normalize", req.Text, req, map[string]any{"entities": logged, "unmatched": words}, start)
	if req.Release != "" {
		resp["release"] = req.Release
	}
	resp["normalized_text"], resp["entities"], resp["needs_confirmation"], resp["unmatched"] = text.String(), entities, pending, unmatched
	return resp, err
}
