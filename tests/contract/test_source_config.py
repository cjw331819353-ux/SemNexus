"""資料源連線設定的公開 REST 契約。"""

import pytest
from conftest import ok


@pytest.mark.parametrize(
    "definition",
    [
        {
            "base_url": "https://orders.invalid/v1",
            "endpoints": [{"operation_id": "orders", "method": "GET", "path": "/orders"}],
        },
        {"spec": {"openapi": "3.1.0", "paths": {"/orders": {"get": {"operationId": "orders"}}}}},
    ],
    ids=["manual", "inline"],
)
def test_local_definition_checks_header_credentials(api, ids, definition):
    """本地定義能離線同步，驗證設定須回報缺少的 Header 憑證，補正後可再次驗證。"""
    code = ids.code("local_key_manual" if "endpoints" in definition else "local_key_inline")
    path = f"/api/v1/datasources/{code}"
    missing = "SEMNEXUS_UNSET_" + code.upper()
    config = {**definition, "headers": {"X-API-Key": "env:" + missing}}
    ok(
        api.admin.post(
            "/api/v1/datasources",
            json={"code": code, "kind": "openapi", "name": "訂單", "config": config},
        ),
        201,
    )
    result = ok(api.writer.post(path + ":test"))
    assert not result["ok"] and missing in result["error"]
    assert ok(api.writer.post(path + ":sync"))["status"] == "success"
    ok(api.admin.patch(path, json={"config_patch": {"headers": {"Accept": "application/json"}}}))
    assert ok(api.writer.post(path + ":test"))["ok"]


def test_edit_connection_without_replacing_inline_spec(api, ids):
    """回應只給規格摘要；調整位址仍能同步原有 operation，錯誤更新也不會覆蓋設定。"""
    code = ids.code("settings")
    endpoint = f"/api/v1/datasources/{code}"
    operation = {
        "operationId": "orders",
        "x-semnexus-function-type": "custom",
        "x-semnexus-function-label": "清單",
    }
    spec = {"openapi": "3.1.0", "paths": {"/orders": {"get": operation}}}
    initial = {"spec": spec, "include_paths": ["/orders"]}
    created = ok(
        api.admin.post(
            "/api/v1/datasources",
            json={
                "code": code,
                "kind": "openapi",
                "name": "訂單接口",
                "config": initial,
            },
        ),
        201,
    )
    assert created["config"]["spec"]["inline"]
    base = "https://orders.example/v2"
    changed = ok(api.admin.patch(endpoint, json={"config_patch": {"base_url": base}}))
    assert changed["config"]["include_paths"] == ["/orders"]
    invalid = api.admin.patch(
        endpoint, json={"config_patch": {"headers": {"X-Api-Key": "test-private-value"}}}
    )
    assert invalid.status_code == 422 and "test-private-value" not in invalid.text
    assert ok(api.reader.get(endpoint))["config"] == changed["config"]
    assert ok(api.writer.post(endpoint + ":test"))["info"]["operations"] == 1
    assert ok(api.writer.post(endpoint + ":sync"))["status"] == "success"
    (dataset,) = ok(api.reader.get("/api/v1/datasets", params={"source": code}))
    assert dataset["name"] == "orders" and dataset["props"]["base_url"] == base
    assert not {"function_type", "function_label"} & dataset["props"].keys()
    cleared = ok(api.admin.patch(endpoint, json={"config_patch": {"base_url": None}}))
    assert "base_url" not in cleared["config"] and cleared["config"]["spec"]["inline"]


def test_fetch_endpoints_and_legacy_config(api, ids):
    """驗證 GET 和 POST 可直接定義取數接口，帶舊用途標記的接口仍以同一識別碼同步。"""
    code = ids.code("rest")
    path = f"/api/v1/datasources/{code}"
    obj = {"type": "object", "properties": {"amount": {"type": "number"}}}
    read = {
        "operation_id": "getOrder",
        "method": "GET",
        "path": "/orders/{id}",
    }
    search = {
        "operation_id": "findOrder",
        "method": "POST",
        "path": "/orders/search",
        "parameters": [
            {"in": "query", "name": "page", "type": "integer"},
            {"in": "cookie", "name": "locale", "type": "string"},
        ],
        "request": {"content_type": "application/json", "schema": obj, "required": True},
        "responses": [
            {"status": "202", "content_type": "application/json", "schema": obj},
            {"status": "204"},
            {"status": "400", "content_type": "text/plain"},
        ],
    }
    cfg = {"base_url": "https://orders.invalid/v1", "endpoints": [read, search]}
    saved = ok(
        api.admin.post(
            "/api/v1/datasources",
            json={"code": code, "name": "手動接口", "kind": "openapi", "config": cfg},
        ),
        201,
    )
    assert saved["config"] == cfg
    assert ok(api.writer.post(path + ":test"))["info"]["operations"] == 2
    assert ok(api.writer.post(path + ":sync"))["status"] == "success"
    datasets = {
        d["name"]: d for d in ok(api.reader.get("/api/v1/datasets", params={"source": code}))
    }
    assert datasets["getOrder"]["props"]["method"] == "GET"
    assert all(
        not {"function_type", "function_label"} & d["props"].keys() for d in datasets.values()
    )
    (field,) = datasets["getOrder"]["fields"]
    assert field["name"] == "path.id" and field["required"]
    picked = datasets["findOrder"]
    assert picked["props"]["method"] == "POST"
    assert picked["props"]["request_content_type"] == "application/json"
    assert picked["props"]["response_types"] == {
        "202": "application/json",
        "204": "",
        "400": "text/plain",
    }
    assert {f["name"] for f in picked["fields"]} == {
        "body.amount",
        "response.amount",
        "query.page",
        "cookie.locale",
    }
    for patch in (
        {"endpoints": [read, dict(read, operation_id="another")]},
        {"endpoints": [read, dict(search, operation_id="getOrder")]},
        {"endpoints": [dict(read, request=search["request"])]},
        {"endpoints": [dict(read, method="FETCH")]},
        {"endpoints": [dict(read, method="HEAD", responses=search["responses"])]},
        {"spec_url": "openapi.json"},
        {
            "endpoints": [
                dict(read, parameters=[{"in": "path", "name": "missing", "type": "string"}])
            ]
        },
        {
            "auth": {
                "type": "token_request",
                "url": "/issue",
                "params": {"client_secret": "invalid-private-value"},
            }
        },
    ):
        error = api.admin.patch(path, json={"config_patch": patch})
        assert error.status_code == 422 and "invalid-private-value" not in error.text
    assert ok(api.reader.get(path))["config"] == cfg
    changed = dict(
        search, function_type="custom", function_label="搜尋訂單", path="/v2/orders/search"
    )
    ok(
        api.admin.patch(
            path,
            json={"config_patch": {"endpoints": [changed], "include_tags": ["old-import-filter"]}},
        )
    )
    assert ok(api.writer.post(path + ":sync"))["status"] == "success"
    (active,) = [
        d
        for d in ok(api.reader.get("/api/v1/datasets", params={"source": code}))
        if d["sync_state"] == "active"
    ]
    assert active["id"] == picked["id"] and active["props"]["method"] == "POST"
    assert active["props"]["path"] == changed["path"]
    assert not {"function_type", "function_label"} & active["props"].keys()
