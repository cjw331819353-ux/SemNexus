package mcp

// 返回值裁剪：只保留 LLM 決策需要的字段，控制 token。輸入是 REST 響應解析出的通用 JSON 結構。

// obj 把任意值視為 JSON 對象（不是對象時返回空 map，避免 nil 判斷散落各處）。
func obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// arr 把任意值視為 JSON 數組。
func arr(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

// truthy 與 Python 真值判斷一致：nil / false / 0 / "" / 空容器為假。
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case interface{ String() string }: // json.Number
		s := x.String()
		return s != "0" && s != "0.0"
	}
	return true
}

// dropEmpty 去掉值為 nil、空數組、空對象的鍵（對應 Python 的 _drop_none）。
func dropEmpty(m map[string]any) map[string]any {
	for k, v := range m {
		switch x := v.(type) {
		case nil:
			delete(m, k)
		case []any:
			if len(x) == 0 {
				delete(m, k)
			}
		case []map[string]any:
			if len(x) == 0 {
				delete(m, k)
			}
		case map[string]any:
			if len(x) == 0 {
				delete(m, k)
			}
		}
	}
	return m
}

// orNil 把 Go 的 false 轉成 nil，用於「為假時不輸出」的字段（如 required）。
func orNil(v any) any {
	if truthy(v) {
		return v
	}
	return nil
}

// shapeTerm 術語摘要：id、code、name、type、domain（可選 definition）。
func shapeTerm(t map[string]any, withDefinition bool) map[string]any {
	out := map[string]any{}
	for _, k := range []string{"id", "code", "name", "type", "domain", "spec", "validity"} {
		out[k] = t[k]
	}
	if withDefinition {
		out["definition"] = t["definition"]
	}
	return dropEmpty(out)
}

// target 綁定的物理位置。表字段：dataset + field；API：再帶 location / json_path / api{method,path}。
func target(b map[string]any) map[string]any {
	ds := b["dataset_ref"]
	if !truthy(ds) {
		ds = b["dataset"]
	}
	kind := b["dataset_kind"]
	if _, ok := b["dataset_kind"]; !ok {
		kind = "table"
	}
	out := map[string]any{"dataset": ds, "field": b["field"], "kind": kind}
	if kind == "api" {
		out["location"], out["json_path"], out["api"] = b["location"], b["json_path"], b["api"]
	}
	return out
}

// shapeFieldBinding 字段綁定：位置 + role / expression / filter。
func shapeFieldBinding(b map[string]any) map[string]any {
	out := target(b)
	for _, k := range []string{"role", "expression", "filter"} {
		out[k] = b[k]
	}
	return dropEmpty(out)
}

// shapeValueMapping 值映射：位置 + operator / values。
func shapeValueMapping(v map[string]any) map[string]any {
	out := target(v)
	for _, k := range []string{"operator", "values"} {
		out[k] = v[k]
	}
	return dropEmpty(out)
}

// shapeList 對數組逐項套用 fn（輸出為 []any，便於 dropEmpty 判空）。
func shapeList(v any, fn func(map[string]any) map[string]any) []any {
	out := []any{}
	for _, x := range arr(v) {
		out = append(out, fn(obj(x)))
	}
	return out
}

// shapeDataset 數據集結構：表的列或 API 的方法、路徑、參數與響應字段。
func shapeDataset(d map[string]any) map[string]any {
	isAPI := d["kind"] == "api"
	fields := []any{}
	for _, x := range arr(d["fields"]) {
		f := obj(x)
		props := obj(f["props"])
		var location any
		if isAPI {
			location = f["location"]
		}
		fields = append(fields, dropEmpty(map[string]any{
			"name": f["name"], "type": f["data_type"], "description": f["description"], "location": location,
			"json_path": f["json_path"], "required": orNil(f["required"]), "primary_key": props["primary_key"],
			"enum": props["enum"],
		}))
	}
	var api any
	if isAPI {
		props := obj(d["props"])
		a := map[string]any{}
		for _, k := range []string{"method", "path", "base_url", "auth", "auth_mode", "request_content_type", "response_types"} {
			if truthy(props[k]) {
				a[k] = props[k]
			}
		}
		api = a
	}
	return dropEmpty(map[string]any{"ref": d["ref"], "kind": d["kind"], "description": d["description"], "api": api, "fields": fields})
}

// shapeNormalize 歸一化結果：已接受的實體不帶定義與候選，待確認的帶候選。
func shapeNormalize(r map[string]any) map[string]any {
	ents := []any{}
	for _, x := range arr(r["entities"]) {
		e := obj(x)
		accepted := e["status"] == "accepted"
		var alts any
		if !accepted {
			list := []any{}
			for _, a := range arr(e["alternatives"]) {
				am := obj(a)
				t := shapeTerm(obj(am["term"]), true)
				t["score"] = am["score"]
				list = append(list, t)
			}
			alts = list
		}
		ents = append(ents, dropEmpty(map[string]any{
			"index": e["index"], "text": e["text"], "status": e["status"], "confidence": e["confidence"],
			"term": shapeTerm(obj(e["term"]), !accepted), "resolved": e["resolved"],
			"field_bindings": shapeList(e["field_bindings"], shapeFieldBinding),
			"value_mappings": shapeList(e["value_mappings"], shapeValueMapping),
			"alternatives":   alts,
		}))
	}
	unmatched := []any{}
	for _, u := range arr(r["unmatched"]) {
		unmatched = append(unmatched, obj(u)["text"])
	}
	return dropEmpty(map[string]any{
		"query_id": r["query_id"], "release": r["release"], "normalized_text": r["normalized_text"], "entities": ents,
		"needs_confirmation": r["needs_confirmation"], "unmatched": unmatched,
	})
}

// searchStatus 向使用搜尋結果的每個工具傳遞當次查詢的降級標記與重試建議。
func searchStatus(r map[string]any) map[string]any {
	if truthy(r["degraded"]) {
		return map[string]any{
			"degraded": true,
			"hint":     "語義引擎暫時無法使用，目前只比對字面和全文。請用已知術語或別名重試，語義相近但寫法不同的結果需在引擎恢復後確認。",
		}
	}
	return map[string]any{}
}

// shapeHit 一條檢索命中：術語摘要 + 主題域、得分、別名與綁定。
func shapeHit(h map[string]any) map[string]any {
	t := obj(h["term"])
	out := shapeTerm(t, true)
	out["subject"], out["score"], out["aliases"] = t["subject"], h["score"], h["aliases"]
	out["field_bindings"] = shapeList(h["field_bindings"], shapeFieldBinding)
	out["value_mappings"] = shapeList(h["value_mappings"], shapeValueMapping)
	return dropEmpty(out)
}

// shapeSearch 保留查詢識別碼及術語摘要，降級時提示 Agent 以精確名稱重試。
func shapeSearch(r map[string]any) map[string]any {
	hits := []any{}
	for _, h := range arr(r["hits"]) {
		hits = append(hits, shapeHit(obj(h)))
	}
	out := clean(map[string]any{"query_id": r["query_id"], "release": r["release"], "hits": hits})
	for k, v := range searchStatus(r) {
		out[k] = v
	}
	return out
}

// shapeDomains 只保留啟用的業務域及其主題域樹（path / name / children）。
func shapeDomains(v any) []any {
	var node func(s map[string]any) map[string]any
	node = func(s map[string]any) map[string]any {
		return dropEmpty(map[string]any{"path": s["path"], "name": s["name"], "children": shapeList(s["children"], node)})
	}
	out := []any{}
	for _, x := range arr(v) {
		d := obj(x)
		if st, ok := d["status"]; ok && st != "active" {
			continue
		}
		out = append(out, dropEmpty(map[string]any{
			"code": d["code"], "name": d["name"], "description": d["description"],
			"subjects": shapeList(d["subjects"], node),
		}))
	}
	return out
}
