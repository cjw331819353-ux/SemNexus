"""返回值裁剪：只保留 LLM 決策需要的字段，控制 token。"""

from typing import Any


def _drop_none(d: dict[str, Any]) -> dict[str, Any]:
    return {k: v for k, v in d.items() if v not in (None, [], {})}


def term(t: dict[str, Any], with_definition: bool = True) -> dict[str, Any]:
    keys = ["id", "code", "name", "type", "domain"] + (["definition"] if with_definition else [])
    return _drop_none({k: t.get(k) for k in keys})


def field_binding(b: dict[str, Any]) -> dict[str, Any]:
    return _drop_none({k: b.get(k) for k in ("dataset", "field", "role", "expression", "filter")})


def value_mapping(v: dict[str, Any]) -> dict[str, Any]:
    return _drop_none({k: v.get(k) for k in ("dataset", "field", "operator", "values")})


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


def search_result(r: dict[str, Any]) -> dict[str, Any]:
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
    return {"query_id": r["query_id"], "hits": hits}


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
