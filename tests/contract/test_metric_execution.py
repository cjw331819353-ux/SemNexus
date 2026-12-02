"""真實來源的指標執行、數值基準及版本契約，使用相同測資驗收三種 SQL 方言。"""

import json
from decimal import Decimal

import pytest
from conftest import ok

V = "/api/v1"
JAN = {"start": "2026-01-01", "end": "2026-01-31"}


@pytest.fixture(scope="module")
def execution(api, ids, warehouse):
    """建立有兩個區域角色、兩期交易與多種度量的獨立資料集，再從公開介面發布。"""
    d, schema = ids.code("exec"), ids.code("querywh")
    warehouse.create_orders(schema)
    try:
        yield _publish(api, warehouse, d, schema)
    finally:
        warehouse.drop_schema(schema)


def _publish(api, wh, d, schema):
    """先匯入術語與實體鍵綁定，再一次審批及凍結，讓歷史查詢能直接重現。"""
    orders = f"{wh.ident(schema)}.{wh.ident('orders')}"
    area = f"{wh.ident(schema)}.{wh.ident('area')}"
    string_type = "VARCHAR2" if wh.dialect == "oracle" else "VARCHAR"
    key_type = "NUMBER(8)" if wh.dialect == "oracle" else "INT"
    tail = (
        " DUPLICATE KEY(id) DISTRIBUTED BY HASH(id) BUCKETS 1 PROPERTIES ('replication_num'='1')"
        if wh.dialect == "starrocks"
        else ""
    )
    wh.execute(
        f"CREATE TABLE {area} (id {key_type} NOT NULL, zone_code {string_type}(8), city {string_type}(16))"
        + tail
    )
    for i, (when, value, state, level) in enumerate(
        [
            ("2025-01-01", "10", "A", "B"),
            ("2025-01-02", "20", "B", "A"),
            ("2026-01-01", "10.10", "A", "B"),
            ("2026-01-02", "20.20", "A", "B"),
            ("2026-01-02", "0", "B", "A"),
            ("2026-01-03", "NULL", "B", "A"),
            ("2024-01-01", "9007199254740993.01", "A", "B"),
        ],
        1,
    ):
        level_col = '"LEVEL"' if wh.dialect == "oracle" else "`level`"
        wh.execute(
            f"INSERT INTO {orders} (id, dt, amount, status, {level_col}) "
            f"VALUES ({i}, DATE '{when}', {value}, '{state}', '{level}')"
        )
    wh.execute(
        f"INSERT INTO {area} VALUES(1,'A','East')", f"INSERT INTO {area} VALUES(2,'B','West')"
    )
    ok(api.admin.post(f"{V}/domains", json={"code": d, "name": d}), 201)
    ok(
        api.admin.post(
            f"{V}/datasources",
            json={
                "code": d,
                "name": d,
                "kind": "sql",
                "credential_ref": "env:SEMNEXUS_DS_CONTRACT_WH_URL",
                "config": {"schemas": [schema]},
            },
        ),
        201,
    )
    ok(api.admin.post(f"{V}/datasources/{d}:sync"))
    attrs = [
        ("id", "identifier", "integer", "id"),
        ("day", "time", "date", "dt"),
        ("amount", "measure", "decimal", "amount"),
        ("state", "dimension", "string", "status"),
        ("store_key", "identifier", "string", "level"),
    ]
    geo = [
        ("area_id", "identifier", "integer", "id"),
        ("zone", "dimension", "string", "zone_code"),
        ("city", "dimension", "string", "city"),
    ]

    def attributes(rows):
        """將測試目錄中的型別與主鍵轉為語義屬性。"""
        return [
            {"code": c, "name": c, "kind": k, "data_type": t, "is_key": c in ("id", "area_id")}
            for c, k, t, _ in rows
        ]

    dims = ["day", "state", {"attr": "city", "via": ["delivery"]}]
    metrics = [
        {
            "code": "total",
            "kind": "atomic",
            "aggregation": "sum",
            "measure": "amount",
            "dimensions": dims,
        },
        {
            "code": "counted",
            "kind": "atomic",
            "aggregation": "count",
            "measure": "id",
            "dimensions": dims,
        },
        {
            "code": "closing",
            "kind": "atomic",
            "aggregation": "last",
            "measure": "amount",
            "dimensions": dims,
            "non_additive_dimensions": ["day"],
        },
        {"code": "a_total", "kind": "derived", "base": "total", "modifiers": ["only_a"]},
        {
            "code": "limited",
            "kind": "derived",
            "base": "total",
            "modifiers": ["threshold"],
            "time_period": "last_2_days",
        },
        {
            "code": "mean",
            "kind": "composite",
            "formula": "{total} / {counted}",
            "zero_division": "null",
        },
        {
            "code": "zero",
            "kind": "composite",
            "formula": "{total} / ({counted} - {counted})",
            "zero_division": "zero",
        },
        {
            "code": "error_ratio",
            "kind": "composite",
            "formula": "{total} / ({counted} - {counted})",
            "zero_division": "error",
        },
        {
            "code": "yoy",
            "kind": "comparison",
            "base": "total",
            "comparison": {"offset": "yoy", "output": "ratio"},
            "zero_division": "null",
        },
    ]
    manifest = {
        "version": 2,
        "domain": d,
        "entities": [
            {
                "code": "orders",
                "name": "訂單",
                "primary_dataset": f"{d}:{orders}",
                "temporal_mode": "event",
                "event_time_attr": "day",
                "attributes": attributes(attrs),
            },
            {
                "code": "region",
                "name": "區域",
                "primary_dataset": f"{d}:{area}",
                "attributes": attributes(geo),
            },
        ],
        "time_expressions": [{"code": "last_2_days", "name": "近兩天"}],
        "dim_values": [{"code": "a_value", "name": "A 狀態"}],
        "term_relations": [{"from": "a_value", "to": "state", "rel_type": "value_of"}],
        "rules": [
            {
                "code": "only_a",
                "name": "A 限定",
                "kind": "filter",
                "entity": "orders",
                "condition": {"term": "a_value"},
            },
            {
                "code": "threshold",
                "name": "門檻",
                "kind": "filter",
                "entity": "orders",
                "parameters": [{"code": "minimum", "data_type": "decimal", "default": 15}],
                "condition": {"attr": "amount", "op": "ge", "values": [{"param": "minimum"}]},
            },
        ],
        "entity_relations": [
            {
                "from": "orders",
                "to": "region",
                "name": name,
                "cardinality": "many_to_one",
                "join_keys": [{"from": code, "to": "zone"}],
            }
            for name, code in [("delivery", "state"), ("store", "store_key")]
        ]
        + [
            {
                "from": "orders",
                "to": "region",
                "name": "tagged",
                "cardinality": "many_to_many",
                "join_keys": [{"from": "state", "to": "zone"}],
            }
        ],
        "metrics": [{**m, "name": m["code"]} for m in metrics],
        "models": [
            {
                "code": "analysis",
                "name": "交易分析",
                "model_kind": "analytical",
                "fact_entity": "orders",
                "roles": [
                    {"role_code": "fact", "role_kind": "fact", "entity": "orders"},
                    *[
                        {
                            "role_code": name,
                            "role_kind": "dimension",
                            "entity": "region",
                            "via": [name],
                        }
                        for name in ["delivery", "store"]
                    ],
                    {
                        "role_code": "tags",
                        "role_kind": "bridge",
                        "entity": "region",
                        "via": ["tagged"],
                        "dedup_keys": ["area_id"],
                    },
                ],
                "metrics": [m["code"] for m in metrics],
                "dimensions": [
                    {"role_code": r, "attr": a, "operations": ops}
                    for r, a, ops in [
                        ("fact", "state", ["group", "filter", "sort"]),
                        ("fact", "day", ["group", "filter", "sort"]),
                        ("delivery", "city", ["group", "filter"]),
                        ("store", "city", ["group"]),
                        ("tags", "city", ["group"]),
                    ]
                ],
            }
        ],
    }
    group = d + "_change"
    rep = ok(api.writer.post(f"{V}/metamodel:import", params={"change_set": group}, json=manifest))
    terms = {i["code"]: i["id"] for i in rep["items"]}
    for table, fields in [(orders, attrs), (area, geo)]:
        for code, kind, _, field in fields:
            ok(
                api.writer.post(
                    f"{V}/terms/{terms[code]}/field-bindings",
                    json={
                        "dataset": f"{d}:{table}",
                        "field": wh.ident(field),
                        "role": "key"
                        if kind == "identifier"
                        else "metric"
                        if kind == "measure"
                        else "dimension",
                    },
                ),
                201,
            )
    ok(
        api.writer.post(
            f"{V}/terms/{terms['a_value']}/value-mappings",
            json={
                "dataset": f"{d}:{orders}",
                "field": wh.ident("status"),
                "operator": "eq",
                "values": ["A"],
            },
        ),
        201,
    )
    ok(api.writer.post(f"{V}/change-sets/{group}:submit"))
    ok(api.reviewer.post(f"{V}/change-sets/{group}:approve"))
    rel = f"{V}/domains/{d}/releases"
    ok(api.reviewer.post(rel, json={"tag": "v1"}), 201)
    ok(api.reviewer.post(rel + "/v1:activate"))
    return d, terms, area


def run(api, execution, metric, **spec):
    """以 reader 走實際 HTTP 查詢，讓斷言能檢查成功與拒絕兩條路徑。"""
    return api.reader.post(
        f"{V}/metrics:query",
        json={"model": execution[0] + ":analysis", "metric": metric, "time_range": JAN, **spec},
    )


def test_executable_metrics(api, execution):
    """從凍結模型執行原子、派生、比率、同比及期末，並檢查角色與分組截斷。"""

    def scalar(metric, **kw):
        """取唯一的聚合值，保持 SQL NULL 與零的差異。"""
        return ok(run(api, execution, metric, **kw))["rows"][0]["value"]

    d = execution[0]
    inferred = ok(api.reader.post(f"{V}/metrics:query", json={
        "metric": d + ":total", "time_range": JAN, "dimensions": [{"attr": "state"}],
        "order_by": [{"attr": "state", "desc": True}], "limit": 1,
    }))
    assert inferred["model"] == d + ":analysis" and inferred["release"] == d + "@v1"
    assert inferred["dimensions"] == [{"role": "fact", "attr": d + ":state"}]
    assert inferred["rows"] == [{"dimensions": ["B"], "value": 0}]
    ambiguous = run(api, execution, "total", dimensions=[{"attr": "city"}])
    assert ambiguous.status_code == 422 and all(r in ambiguous.json()["detail"] for r in ("delivery", "store"))
    assert scalar("total") == 30.3 and scalar("counted") == 4
    assert scalar("a_total") == 30.3
    big = run(api, execution, "total", time_range={"start": "2024-01-01", "end": "2024-01-01"})
    assert big.json(parse_float=Decimal)["rows"][0]["value"] == Decimal("9007199254740993.01")
    for minimum, expected in [
        ("9007199254740993.01", Decimal("9007199254740993.01")),
        ("9007199254740993.02", None),
    ]:
        # JSON 常數直接傳入兩個相差一分的門檻，避免測試客戶端先轉為浮點數。
        req = {
            "model": execution[0] + ":analysis",
            "metric": "limited",
            "time_range": {"start": "2024-01-01", "end": "2024-01-01"},
            "parameters": {"threshold": {"minimum": "DECIMAL_LITERAL"}},
        }
        result = api.reader.post(
            f"{V}/metrics:query",
            content=json.dumps(req).replace('"DECIMAL_LITERAL"', minimum),
            headers={"Content-Type": "application/json"},
        )
        ok(result)
        assert result.json(parse_float=Decimal)["rows"][0]["value"] == expected
    assert abs(scalar("mean") - 7.575) < 0.0001
    assert abs(scalar("yoy") - 0.01) < 0.0001
    daily = ok(run(api, execution, "yoy", dimensions=[{"role": "fact", "attr": "day"}]))
    by_day = {str(r["dimensions"][0])[:10]: r["value"] for r in daily["rows"]}
    assert set(by_day) == {"2026-01-01", "2026-01-02", "2026-01-03"}
    assert abs(by_day["2026-01-01"] - 0.01) < 0.0001 and by_day["2026-01-03"] is None
    assert scalar("zero") == 0 and run(api, execution, "error_ratio").status_code == 422
    cutoff = {"start": "2026-01-01", "end": "2026-01-02"}
    assert scalar("closing", time_range=cutoff) == 20.2 and scalar("closing") is None
    assert scalar("limited", time_range=cutoff) == 20.2
    assert scalar("limited", time_range=cutoff, parameters={"threshold": {"minimum": 25}}) is None
    assert scalar("limited", time_range=cutoff, parameters={"threshold": {"minimum": 1}}) == 30.3
    assert scalar("limited") is None
    for role, expected in [
        ("delivery", {"East": 30.3, "West": 0}),
        ("store", {"West": 30.3, "East": 0}),
    ]:
        res = ok(run(api, execution, "total", dimensions=[{"role": role, "attr": "city"}]))
        assert {r["dimensions"][0]: r["value"] for r in res["rows"]} == expected
        assert (
            res["release"] == execution[0] + "@v1"
            and res["definition"]
            and res["assets"]
            and res["evidence"]["id"]
        )
    state = {"role": "fact", "attr": "state"}
    page = ok(
        run(
            api, execution, "total", dimensions=[state], order_by=[{**state, "desc": True}], limit=1
        )
    )
    assert page["truncated"] and page["rows"] == [{"dimensions": ["B"], "value": 0}]
    assert scalar("total", filters=[{**state, "op": "eq", "values": ["A"]}]) == 30.3
    assert (
        run(
            api,
            execution,
            "total",
            filters=[{"role": "store", "attr": "city", "op": "eq", "values": ["East"]}],
        ).status_code
        == 422
    )
    assert run(api, execution, "total", fields=["orders.amount"]).status_code == 422
    assert run(api, execution, "unlisted").status_code == 422


def test_automatic_baselines(api, execution):
    """獨立期望值、容差邊界、指定分組與缺失分組產生不可變且可追溯的證據。"""
    d, terms, _ = execution
    url = f"{V}/metrics/{terms['total']}/baselines"

    def baseline(scope, expected, tolerance):
        """使用 writer 登記獨立基準，回傳給 reader 驗證實際比對來源。"""
        return ok(
            api.writer.post(
                url, json={"scope": scope, "expected": expected, "tolerance": tolerance}
            ),
            201,
        )["id"]

    matching = baseline({"period": "2026-01"}, 30.31, 0.01)
    failed = baseline(
        {"time_range": JAN, "model": d + ":analysis", "release": d + "@current"}, 29, 0
    )
    baseline({"period": "2025-01"}, 3, 0)
    total = ok(run(api, execution, "total"))
    checks = {e["result"]["baseline_id"]: e for e in total["baseline_checks"]}
    assert (
        set(checks) == {matching, failed}
        and checks[matching]["state"] == "passed"
        and checks[failed]["state"] == "failed"
    )
    assert Decimal(str(checks[failed]["result"]["actual"])) == Decimal("30.30")
    assert checks[failed]["result"]["execution_id"] == total["evidence"]["id"]
    dim = {"role": "fact", "attr": "state"}
    grouped = {"period": "2026-01", "dimensions": [dim]}
    expected = baseline({**grouped, "dimensions": [{"attr": "state"}], "group": ["A"]}, 30.3, 0)
    missing = baseline({**grouped, "group": ["Z"]}, 0, 0)
    got = ok(run(api, execution, "total", dimensions=[dim]))
    assert {c["result"]["baseline_id"]: c["state"] for c in got["baseline_checks"]} == {
        expected: "passed",
        missing: "inconclusive",
    }
    page = ok(
        run(api, execution, "total", dimensions=[dim], order_by=[{**dim, "desc": True}], limit=1)
    )
    outside = next(c for c in page["baseline_checks"] if c["result"]["baseline_id"] == expected)
    assert outside["state"] == "inconclusive"
    assert outside["result"]["reason"] == "group_outside_returned_page"
    replay = ok(
        api.reader.post(
            url + f"/{expected}:verify", json={}
        )
    )
    assert replay["rows"] == [{"dimensions": ["A"], "value": 30.3}]
    assert [c["result"]["baseline_id"] for c in replay["baseline_checks"]] == [expected]
    assert replay["baseline_checks"][0]["state"] == "passed"
    assert api.reader.post(url + f"/{failed}:verify", json={"expected": 30.3}).status_code == 422
    hist = ok(
        api.reader.get(
            f"{V}/evidence", params={"subject_kind": "metric", "subject_id": terms["total"]}
        )
    )
    assert any(e["id"] == checks[matching]["id"] for e in hist)


def test_current_and_fanout(api, execution, warehouse):
    """固定舊版或回復 current 時維持舊口徑，資料中的重複目標鍵會使查詢明確失敗。"""
    d, terms, area = execution
    term = f"{V}/terms/{terms['total']}"
    spec = ok(api.reader.get(term))["spec"]
    ok(api.writer.patch(term, json={"spec": {**spec, "aggregation": "max", "additivity": None}}))
    ok(api.writer.post(term + ":submit"))
    ok(api.reviewer.post(term + ":approve"))
    releases = f"{V}/domains/{d}/releases"
    ok(api.reviewer.post(releases, json={"tag": "v2"}), 201)
    ok(api.reviewer.post(releases + "/v2:activate"))
    assert ok(run(api, execution, "total"))["rows"][0]["value"] == 20.2
    assert ok(run(api, execution, "total", release=d + "@v1"))["rows"][0]["value"] == 30.3
    ok(api.reviewer.post(releases + "/v1:activate"))
    warehouse.execute(f"INSERT INTO {area} VALUES(3,'A','East')")
    denied = run(api, execution, "total", dimensions=[{"role": "delivery", "attr": "city"}])
    assert denied.status_code == 409, denied.text
    grouped = ok(run(api, execution, "total", dimensions=[{"role": "tags", "attr": "city"}]))
    assert {r["dimensions"][0]: r["value"] for r in grouped["rows"]} == {"East": 30.3, "West": 0}


def test_model_choice_is_release_scoped(api, execution):
    """第二個分析模型只出現在新快照，舊標籤仍能自動選定原口徑。"""
    d = execution[0]
    alt = ok(api.writer.post(f"{V}/terms", json={
        "domain": d, "name": "另一口徑", "code": "second_analysis", "term_type": "model",
        "spec": {"model_kind": "analytical", "fact_entity": "orders", "metrics": ["total"],
                 "roles": [{"role_code": "fact", "role_kind": "fact", "entity": "orders"}]},
    }), 201)
    ok(api.writer.post(f"{V}/terms/{alt['id']}:submit"))
    ok(api.reviewer.post(f"{V}/terms/{alt['id']}:approve"))
    ok(api.reviewer.post(f"{V}/domains/{d}/releases", json={"tag": "two_models"}), 201)
    query = {"metric": "total", "release": d + "@two_models", "time_range": JAN}
    response = api.reader.post(f"{V}/metrics:query", json=query)
    assert response.status_code == 422 and "second_analysis" in response.json()["detail"]
    assert ok(api.reader.post(f"{V}/metrics:query", json={**query, "release": d + "@v1"}))["model"] == d + ":analysis"
    assert ok(api.reader.post(f"{V}/metrics:query", json={**query, "model": "second_analysis"}))["model"] == d + ":second_analysis"
