package domain

import (
	"reflect"
	"testing"
)

// TestDiffJSON 覆蓋對象、數組、新增 / 刪除、忽略鍵與結構體 / map 混合比較。
func TestDiffJSON(t *testing.T) {
	type spec struct {
		Kind string   `json:"kind"`
		Dims []string `json:"dims"`
	}
	a := map[string]any{"name": "收入", "version": 1, "spec": spec{Kind: "atomic", Dims: []string{"a", "b"}},
		"extra": map[string]any{"x": 1}}
	b := map[string]any{"name": "收入額", "version": 2, "spec": map[string]any{"kind": "atomic", "dims": []any{"a"}},
		"owner": "alice", "extra": map[string]any{"x": 1.0}}
	got, err := DiffJSON(a, b, "version")
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{Path: "name", From: "收入", To: "收入額"},
		{Path: "owner", From: nil, To: "alice"},
		{Path: "spec.dims[1]", From: "b", To: nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DiffJSON = %#v", got)
	}
	same, _ := DiffJSON(a, a)
	if len(same) != 0 {
		t.Fatalf("相同文檔不應有差異：%v", same)
	}
	root, _ := DiffJSON(1, "x")
	if len(root) != 1 || root[0].Path != "." {
		t.Fatalf("根節點差異：%v", root)
	}
}
