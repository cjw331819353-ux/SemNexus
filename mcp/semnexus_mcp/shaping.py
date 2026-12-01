"""返回值裁剪：只保留 LLM 決策需要的字段，控制 token。"""

from typing import Any


def _drop_none(d: dict[str, Any]) -> dict[str, Any]:
    return {k: v for k, v in d.items() if v not in (None, [], {})}


def term(t: dict[str, Any], with_definition: bool = True) -> dict[str, Any]:
    keys = ["id", "code", "name", "type", "domain"] + (["definition"] if with_definition else [])
    return _drop_none({k: t.get(k) for k in keys})


def _target(b: dict[str, Any]) -> dict[str, Any]:
    """綁定的物理位置。表字段：dataset + field；API：再帶 location / json_path / api{method,path}。"""
    out = {
        "dataset": b.get("dataset_ref") or b.get("dataset"),
        "field": b.get("field"),
        "kind": b.get("dataset_kind", "table"),
    }
    if b.get("dataset_kind") == "api":
        out |= {"location": b.get("location"), "json_path": b.get("json_path"), "api": b.get("api")}
    return out


def field_binding(b: dict[str, Any]) -> dict[str, Any]:
    return _drop_none(_target(b) | {k: b.get(k) for k in ("role", "expression", "filter")})


def value_mapping(v: dict[str, Any]) -> dict[str, Any]:
    return _drop_none(_target(v) | {k: v.get(k) for k in ("operator", "values")})


def dataset(d: dict[str, Any]) -> dict[str, Any]:
    fields = []
    for f in d.get("fields", []):
        props = f.get("props") or {}
        fields.append(
            _drop_none(
                {
                    "name": f["name"],
                    "type": f.get("data_type"),
                    "description": f.get("description"),
                    "location": f.get("location") if d.get("kind") == "api" else None,
                    "json_path": f.get("json_path"),
                    "required": f.get("required") or None,
                    "primary_key": props.get("primary_key"),
                    "enum": props.get("enum"),
                }
            )
        )
    return _drop_none(
        {
            "ref": d["ref"],
            "kind": d.get("kind"),
            "description": d.get("description"),
            "api": {
                k: d["props"].get(k) for k in ("method", "path", "base_url") if d["props"].get(k)
            }
            if d.get("kind") == "api"
            else None,
            "fields": fields,
        }
    )


def normalize_result(r: dict[str, Any]) -> dict[str, Any]:
    ents = []
    for e in r.get("entities", []):
        ents.append(
            _drop_none(
                {
                    "index": e["index"],
                    "text": e["text"],
                    "status": e["status"],
                    "confidence": e["confidence"],
                    "term": term(e["term"], with_definition=e["status"] != "accepted"),
                    "resolved": e.get("resolved"),
                    "field_bindings": [field_binding(b) for b in e.get("field_bindings", [])],
                    "value_mappings": [value_mapping(v) for v in e.get("value_mappings", [])],
                    "alternatives": [
                        {**term(a["term"]), "score": a["score"]} for a in e.get("alternatives", [])
                    ]
                    if e["status"] != "accepted"
                    else None,
                }
            )
        )
    return _drop_none(
        {
            "query_id": r["query_id"],
            "normalized_text": r["normalized_text"],
            "entities": ents,
            "needs_confirmation": r.get("needs_confirmation"),
            "unmatched": [u["text"] for u in r.get("unmatched", [])],
        }
    )


def search_status(r: dict[str, Any]) -> dict[str, Any]:
    """向使用搜尋結果的每個工具傳遞當次查詢的降級標記與重試建議。"""
    if r.get("degraded"):
        return {
            "degraded": True,
            "hint": "語義引擎暫時無法使用，目前只比對字面和全文。請用已知術語或別名重試，語義相近但寫法不同的結果需在引擎恢復後確認。",
        }
    return {}


def search_result(r: dict[str, Any]) -> dict[str, Any]:
    """保留查詢識別碼及術語摘要，降級時提示 Agent 以精確名稱重試。"""
    hits = []
    for h in r.get("hits", []):
        hits.append(
            _drop_none(
                {
                    **term(h["term"]),
                    "subject": h["term"].get("subject"),
                    "score": h["score"],
                    "aliases": h.get("aliases"),
                    "field_bindings": [field_binding(b) for b in h.get("field_bindings") or []],
                    "value_mappings": [value_mapping(v) for v in h.get("value_mappings") or []],
                }
            )
        )
    return {"query_id": r["query_id"], "hits": hits, **search_status(r)}


def domains(ds: list[dict[str, Any]]) -> list[dict[str, Any]]:
    def node(s: dict[str, Any]) -> dict[str, Any]:
        return _drop_none(
            {
                "path": s["path"],
                "name": s["name"],
                "children": [node(c) for c in s.get("children", [])],
            }
        )

    return [
        _drop_none(
            {
                "code": d["code"],
                "name": d["name"],
                "description": d.get("description"),
                "subjects": [node(s) for s in d.get("subjects") or []],
            }
        )
        for d in ds
        if d.get("status", "active") == "active"
    ]
