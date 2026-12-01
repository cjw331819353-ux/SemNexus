"""OpenAPI 3.x 數據源：每個 operation 解析為一個 kind=api 的數據集。

字段命名：`<location>.<路徑>`，保證同一接口內唯一，例如
  query.customer_level    path.shop_id    body.filters.level    response.data.items[].gmv
json_path 為該字段在請求體 / 響應體中的 JSONPath（$.data.items[*].gmv）。

config：
  spec:          內聯的 OpenAPI 文檔（dict）
  spec_url:      或文檔地址（JSON / YAML）；credential_ref 可提供拉取文檔用的 Bearer Token
  base_url:      覆蓋文檔中的 servers[0].url
  include_tags:  ["trade"]        只導入這些 tag 的接口
  include_paths: ["/v1/trade/*"]  只導入匹配的路徑
  max_depth:     6                響應 / 請求體展開的最大深度
"""

import re
from fnmatch import fnmatch
from typing import Any

import httpx
import yaml

from semnexus.connectors.base import ConnectorError, DatasetSpec, FieldSpec

METHODS = ("get", "post", "put", "patch", "delete")
_JSON_TYPES = ("application/json", "application/*+json", "*/*")


def load_spec(config: dict[str, Any], token: str | None = None) -> dict[str, Any]:
    if isinstance(config.get("spec"), dict):
        return config["spec"]
    url = config.get("spec_url")
    if not url:
        raise ConnectorError("openapi 數據源需要 config.spec 或 config.spec_url")
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    try:
        resp = httpx.get(url, headers=headers, timeout=15, follow_redirects=True)
        resp.raise_for_status()
    except httpx.HTTPError as e:
        raise ConnectorError(f"拉取 OpenAPI 文檔失敗：{e}") from e
    try:
        spec = yaml.safe_load(resp.text)  # YAML 是 JSON 的超集
    except yaml.YAMLError as e:
        raise ConnectorError(f"OpenAPI 文檔不是合法的 JSON / YAML：{e}") from e
    if not isinstance(spec, dict):
        raise ConnectorError("OpenAPI 文檔格式錯誤")
    return spec


class _Resolver:
    def __init__(self, spec: dict[str, Any]):
        self.spec = spec

    def __call__(self, node: Any, seen: frozenset[str] = frozenset()) -> tuple[Any, frozenset[str]]:
        """解析本地 $ref，返回 (節點, 已訪問的 ref 集合)；遇到循環引用返回空 schema。"""
        while isinstance(node, dict) and "$ref" in node:
            ref = node["$ref"]
            if not ref.startswith("#/"):
                raise ConnectorError(f"暫不支持外部引用：{ref}")
            if ref in seen:
                return {}, seen
            seen = seen | {ref}
            cur: Any = self.spec
            for part in ref[2:].split("/"):
                cur = (
                    cur.get(part.replace("~1", "/").replace("~0", "~"))
                    if isinstance(cur, dict)
                    else None
                )
            if cur is None:
                raise ConnectorError(f"無法解析引用：{ref}")
            node = cur
        return node, seen


def _merge_all_of(
    schema: dict[str, Any], resolve: _Resolver, seen: frozenset[str]
) -> dict[str, Any]:
    if "allOf" not in schema:
        return schema
    merged: dict[str, Any] = {"type": "object", "properties": {}, "required": []}
    for part in schema["allOf"]:
        p, _ = resolve(part, seen)
        p = _merge_all_of(p, resolve, seen)
        merged["properties"].update(p.get("properties", {}))
        merged["required"] += p.get("required", [])
    return merged


def _type_of(schema: dict[str, Any]) -> str | None:
    t = schema.get("type")
    if isinstance(t, list):  # OpenAPI 3.1
        t = next((x for x in t if x != "null"), None)
    fmt = schema.get("format")
    return f"{t}({fmt})" if t and fmt else t


def _leaf_props(schema: dict[str, Any]) -> dict[str, Any]:
    return {k: schema[k] for k in ("enum", "format", "example", "default") if k in schema}


def _flatten(
    schema: Any,
    name: str,
    path: str,
    location: str,
    resolve: _Resolver,
    required: bool,
    depth: int,
    max_depth: int,
    out: list[FieldSpec],
    seen: frozenset[str] = frozenset(),
) -> None:
    schema, seen = resolve(schema, seen)
    if not isinstance(schema, dict):
        return
    schema = _merge_all_of(schema, resolve, seen)
    for key in ("oneOf", "anyOf"):  # 多態只取第一個分支，避免字段爆炸
        if key in schema and schema[key]:
            schema, seen = resolve(schema[key][0], seen)
            schema = _merge_all_of(schema, resolve, seen)
    props = schema.get("properties")
    if props and depth < max_depth:
        req = set(schema.get("required", []))
        for k, v in props.items():
            _flatten(
                v,
                f"{name}.{k}",
                f"{path}.{k}",
                location,
                resolve,
                k in req,
                depth + 1,
                max_depth,
                out,
                seen,
            )
        return
    items = schema.get("items")
    if schema.get("type") == "array" and items is not None and depth < max_depth:
        item, _ = resolve(items, seen)
        if isinstance(item, dict) and (item.get("properties") or item.get("allOf")):
            _flatten(
                item,
                f"{name}[]",
                f"{path}[*]",
                location,
                resolve,
                required,
                depth + 1,
                max_depth,
                out,
                seen,
            )
            return
    out.append(
        FieldSpec(
            name=name,
            data_type=_type_of(schema),
            description=schema.get("description"),
            location=location,
            json_path=path,
            required=required,
            props=_leaf_props(schema),
        )
    )


def _json_schema(content: dict[str, Any] | None) -> Any:
    if not content:
        return None
    for ct in _JSON_TYPES:
        if ct in content:
            return content[ct].get("schema")
    return next(iter(content.values()), {}).get("schema")


def _slug(text: str) -> str:
    return re.sub(r"[^0-9a-zA-Z]+", "_", text).strip("_").lower()


def parse_openapi(spec: dict[str, Any], config: dict[str, Any] | None = None) -> list[DatasetSpec]:
    config = config or {}
    version = str(spec.get("openapi", ""))
    if not version.startswith("3"):
        raise ConnectorError("只支持 OpenAPI 3.x（Swagger 2.0 請先轉換）")
    resolve = _Resolver(spec)
    max_depth = int(config.get("max_depth", 6))
    include_tags = set(config.get("include_tags") or [])
    include_paths = config.get("include_paths") or []
    servers = spec.get("servers") or [{}]
    base_url = config.get("base_url") or servers[0].get("url")

    out: list[DatasetSpec] = []
    for path, item in (spec.get("paths") or {}).items():
        item, _ = resolve(item)
        if include_paths and not any(fnmatch(path, p) for p in include_paths):
            continue
        common = item.get("parameters", [])
        for method in METHODS:
            op = item.get(method)
            if not op:
                continue
            tags = op.get("tags", [])
            if include_tags and not include_tags & set(tags):
                continue
            fields: list[FieldSpec] = []
            # 參數：operation 級覆蓋 path 級同名參數
            params: dict[tuple[str, str], dict] = {}
            for p in [*common, *op.get("parameters", [])]:
                p, _ = resolve(p)
                params[(p["in"], p["name"])] = p
            for (loc, pname), p in params.items():
                schema, _ = resolve(p.get("schema", {}))
                fields.append(
                    FieldSpec(
                        name=f"{loc}.{pname}",
                        data_type=_type_of(schema),
                        description=p.get("description") or schema.get("description"),
                        location=loc,
                        required=bool(p.get("required", loc == "path")),
                        props=_leaf_props(schema),
                    )
                )
            body, _ = resolve(op.get("requestBody") or {})
            if (bs := _json_schema(body.get("content"))) is not None:
                _flatten(
                    bs,
                    "body",
                    "$",
                    "body",
                    resolve,
                    bool(body.get("required")),
                    0,
                    max_depth,
                    fields,
                )
            responses = op.get("responses") or {}
            ok = next(
                (responses[c] for c in ("200", "201", "2XX", "default") if c in responses), None
            )
            if ok is not None:
                ok, _ = resolve(ok)
                if (rs := _json_schema(ok.get("content"))) is not None:
                    _flatten(rs, "response", "$", "response", resolve, False, 0, max_depth, fields)
            for i, f in enumerate(fields):
                f.ordinal = i
            out.append(
                DatasetSpec(
                    name=op.get("operationId") or _slug(f"{method}_{path}"),
                    kind="api",
                    description=op.get("summary") or op.get("description"),
                    fields=fields,
                    props={
                        "method": method.upper(),
                        "path": path,
                        "base_url": base_url,
                        "tags": tags,
                    },
                )
            )
    return out


class OpenAPIConnector:
    def __init__(self, config: dict[str, Any], token: str | None):
        self.config = config
        self.token = token

    def test(self) -> dict[str, Any]:
        spec = load_spec(self.config, self.token)
        info = spec.get("info", {})
        return {
            "openapi": spec.get("openapi"),
            "title": info.get("title"),
            "version": info.get("version"),
            "operations": len(parse_openapi(spec, self.config)),
        }

    def introspect(self) -> list[DatasetSpec]:
        return parse_openapi(load_spec(self.config, self.token), self.config)
