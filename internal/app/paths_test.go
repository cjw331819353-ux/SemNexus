package app

import (
	"slices"
	"testing"
)

// TestPaths 保留同一終點的各條簡單路徑，拒絕歧義、循環及超過四跳的路線。
func TestPaths(t *testing.T) {
	c := checker{edges: map[int64][]relationStep{1: {{"direct", 2}, {"shop", 3}}, 3: {{"area", 2}}, 2: {{"back", 1}, {"a", 4}}, 4: {{"b", 5}}, 5: {{"c", 6}}, 6: {{"d", 7}}}}
	routes, err := c.paths(1)
	if err != nil || len(routes[2]) != 2 || len(routes[7]) > 0 || !slices.Equal(routes[1][0], []string{}) {
		t.Fatal(routes, err)
	}
	if matchPath(routes[2], nil) == nil || matchPath(routes[2], []string{"shop", "area"}) != nil || matchPath(routes[2], []string{"area"}) == nil {
		t.Fatal(routes)
	}
}
