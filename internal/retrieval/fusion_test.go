package retrieval

import (
	"math"
	"slices"
	"testing"
)

// TestFuse 檢查相同術語多文件去重、公共域加權與向量弱相關校準在同一排序中的交互。
func TestFuse(t *testing.T) {
	channels := []Channel{
		{Name: "bm25", Weight: 1, Docs: []Doc{{TermID: 7, Score: .9}, {TermID: 7, Score: .8}, {TermID: 8, Score: .7}}},
		{Name: "vector", Weight: 1, Docs: []Doc{{TermID: 9, Score: .2}, {TermID: 8, Score: .8}}},
	}
	hits := Fuse(channels, 60, map[int64]float64{7: .9})
	if len(hits) != 3 || hits[0].TermID != 8 || hits[1].TermID != 7 || hits[2].TermID != 9 {
		t.Fatal(hits)
	}
	if hits[0].Matches[0].Rank != 2 || !hits[0].Lexical || math.Abs(hits[0].Score-61.0/62) > 1e-9 {
		t.Fatal(hits[0])
	}
	if hits[1].Score != .45 || hits[2].Score != .1 || hits[2].Lexical {
		t.Fatal(hits)
	}
}

// TestLocalQuery 驗證停機時的全形折疊及中文雙字召回，並確認 SQL tsquery 運算子無法混入詞元。
func TestLocalQuery(t *testing.T) {
	q, words := LocalQuery(" ＧＭＶ！成交總額 ")
	if q != "gmv!成交總額" || !slices.Contains(words, "成交") || !slices.Contains(words, "gmv") {
		t.Fatal(q, words)
	}
	if q := tsQuery([]string{"gmv", "成交", "gmv", "|", "!*", "a:b", "p_2"}); q != "gmv | p_2 | 成交" {
		t.Fatal(q)
	}
}
