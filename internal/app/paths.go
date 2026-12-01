package app

import (
	"fmt"
	"slices"
)

// relationStep 是沿已核准方向走向單一實體的一跳關係。
type relationStep struct {
	name string
	to   int64
}

// paths 列舉四跳內的簡單路徑，保留每條路線供消歧，拒絕實測會扇出的邊。
func (c *checker) paths(origin int64) (map[int64][][]string, error) {
	if routes, ok := c.pathsByEntity[origin]; ok {
		return routes, nil
	}
	if c.edges == nil {
		c.edges = map[int64][]relationStep{}
		rows, err := c.tx.Query(c.ctx, "SELECT from_entity_id,to_entity_id,cardinality,name FROM entity_relation WHERE verification_state<>'rejected' ORDER BY id")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a, b int64
			var card, name string
			if err := rows.Scan(&a, &b, &card, &name); err != nil {
				rows.Close()
				return nil, err
			}
			if card == "many_to_one" || card == "one_to_one" {
				c.edges[a] = append(c.edges[a], relationStep{name, b})
			}
			if card == "one_to_many" || card == "one_to_one" {
				c.edges[b] = append(c.edges[b], relationStep{name, a})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := map[int64][][]string{origin: {{}}}
	type walk struct {
		at      int64
		visited []int64
		via     []string
	}
	queue := []walk{{at: origin, visited: []int64{origin}}}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if len(x.via) >= 4 {
			continue
		}
		for _, edge := range c.edges[x.at] {
			if slices.Contains(x.visited, edge.to) {
				continue
			}
			via := append(slices.Clone(x.via), edge.name)
			out[edge.to] = append(out[edge.to], via)
			queue = append(queue, walk{at: edge.to, visited: append(slices.Clone(x.visited), edge.to), via: via})
		}
	}
	if c.pathsByEntity == nil {
		c.pathsByEntity = map[int64]map[int64][][]string{}
	}
	c.pathsByEntity[origin] = out
	return out, nil
}

// matchPath 驗證明確指定的關係序列，或要求缺省的路徑唯一。
func matchPath(routes [][]string, via []string) error {
	if len(routes) == 0 {
		return fmt.Errorf("實體不可到達")
	}
	if via == nil {
		if len(routes) == 1 {
			return nil
		}
		return fmt.Errorf("路徑歧義，請指定 via")
	}
	n := 0
	for _, route := range routes {
		if slices.Equal(route, via) {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("via %v 無法識別唯一的合法路徑", via)
	}
	return nil
}

// checkPath 將使用者選擇的角色路徑與可達路徑比對，並回報至對應 spec 欄位。
func (c *checker) checkPath(origin, target int64, via []string, path string) error {
	routes, err := c.paths(origin)
	if err != nil {
		return err
	}
	if err := matchPath(routes[target], via); err != nil {
		c.add(path, "%v", err)
	}
	return nil
}
