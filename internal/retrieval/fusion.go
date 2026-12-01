// Package retrieval 實作 PostgreSQL 字面與向量召回、按術語融合及分數校準。
package retrieval

import (
	"math"
	"sort"
)

// Doc 是單一路召回的檢索文件，同一術語可能有多個別名與定義文件。
type Doc struct {
	Ambiguous     bool
	Clarification string
	TermID        int64
	Kind, Text    string
	Score         float64
}

// Match 記錄該通道第一次命中的術語排名及原始分數，供 explain 與消歧使用。
type Match struct {
	Channel string  `json:"channel"`
	Rank    int     `json:"rank"`
	Score   float64 `json:"score"`
	Kind    string  `json:"doc_kind"`
	Text    string  `json:"text"`
}

// Channel 按檢索器的排名保存一組命中及其 RRF 權重。
type Channel struct {
	Name   string
	Weight float64
	Docs   []Doc
}

// Hit 是合併同一術語的結果，保留原始向量相似度供歸一化的兜底片段判斷。
type Hit struct {
	Ambiguous     bool
	Clarification string
	TermID        int64
	Score         float64
	Matches       []Match
	Lexical       bool
	VectorSim     *float64
}

// RoundScore 對外保留四位小數，與 Python 的四捨六入五成雙一致。
func RoundScore(score float64) float64 { return math.RoundToEven(score*1e4) / 1e4 }

// Fuse 為每路相異術語排名，加權求和後按有效通道的最高可能分歸一化。
// 公共域降權在校準前套用，只有向量命中的術語再乘上非負餘弦相似度。
func Fuse(channels []Channel, k int, boosts map[int64]float64) []Hit {
	byID := make(map[int64]*Hit)
	total := 0.0
	for _, ch := range channels {
		if len(ch.Docs) == 0 || ch.Weight == 0 {
			continue
		}
		total += ch.Weight
		seen := make(map[int64]bool)
		for _, doc := range ch.Docs {
			h := byID[doc.TermID]
			if h == nil {
				h = &Hit{TermID: doc.TermID}
				byID[doc.TermID] = h
			}
			if doc.Ambiguous {
				h.Ambiguous = true
				if h.Clarification == "" {
					h.Clarification = doc.Clarification
				}
			}
			if seen[doc.TermID] {
				continue
			}
			seen[doc.TermID] = true
			rank := len(seen)
			h.Score += ch.Weight / float64(k+rank)
			h.Matches = append(h.Matches, Match{ch.Name, rank, RoundScore(doc.Score), doc.Kind, doc.Text})
			if ch.Name == "vector" {
				sim := doc.Score
				h.VectorSim = &sim
			} else {
				h.Lexical = true
			}
		}
	}
	hits := make([]Hit, 0, len(byID))
	for _, h := range byID {
		h.Score /= total / float64(k+1)
		if boost, ok := boosts[h.TermID]; ok {
			h.Score *= boost
		}
		h.Score = math.Min(1, h.Score)
		if !h.Lexical {
			h.Score = RoundScore(h.Score * math.Max(0, *h.VectorSim))
		}
		hits = append(hits, *h)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].TermID < hits[j].TermID
		}
		return hits[i].Score > hits[j].Score
	})
	return hits
}
