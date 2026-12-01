"""M6.4 的時間、除零、快照、公式與維度層級契約。"""

from conftest import ok

V = "/api/v1"


def test_metric_policies(api, ids):
    """沿正常匯入、草稿校驗與基準登記接口逐一核對七組規則。"""
    dom = ids.code("policy")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    model = {"domain": dom, "entities": [{"code": "stock", "name": "庫存", "attributes": [
        {"code": code, "name": code, "kind": kind, "data_type": typ, "is_key": kind == "identifier"}
        for code, kind, typ in [("key", "identifier", "integer"), ("day", "time", "date"),
                                 ("month", "dimension", "string"), ("qty", "measure", "decimal")]]}],
        "time_expressions": [{"code": "period", "name": "期間"}],
        "hierarchies": [{"code": "calendar", "name": "日曆", "levels": [{"attr": "month"}, {"attr": "day"}]}],
        "metrics": [{"code": "amount", "name": "總額", "kind": "atomic", "measure": "qty",
                     "aggregation": "sum", "dimensions": ["calendar"]}]}
    report = ok(api.writer.post(f"{V}/metamodel:import", json=model))
    assert report["applied"], report
    item = {i["code"]: i["id"] for i in report["items"]}

    def create(code, spec):
        """建立草稿以測試允許保存、但不可送審的未完成口徑。"""
        return ok(api.writer.post(f"{V}/terms", json={"domain": dom, "code": code, "name": code,
                  "term_type": "metric", "spec": spec}), 201)["id"]

    def validate(id_, spec=None):
        """更新草稿並返回完整性問題的位置。"""
        url = f"{V}/terms/{id_}"
        if spec is not None:
            ok(api.writer.patch(url, json={"spec": spec}))
        return [v["path"] for v in ok(api.reader.post(url+":validate"))["issues"]]

    derived = create("period_amount", {"kind": "derived", "base": "amount", "time_period": "period"})
    assert "spec.time_attr" in validate(derived)
    assert not validate(item["stock"], {"temporal_mode": "snapshot", "snapshot_time_attr": "day"})
    assert not validate(derived)
    spec = {"kind": "atomic", "measure": "qty", "aggregation": "last", "dimensions": ["calendar"]}
    snap = create("closing", spec)
    assert "spec.non_additive_dimensions" in validate(snap)
    assert "spec.non_additive_dimensions" in validate(snap, {**spec, "non_additive_dimensions": ["day", "key"]})
    assert not validate(snap, {**spec, "non_additive_dimensions": ["day"]})
    closing = ok(api.reader.get(f"{V}/terms/{snap}"))["spec"]
    assert closing["additivity"] == "semi_additive" and closing["effective_time_attr"]["code"] == "day"
    spec = {"kind": "composite", "formula": "case when {amount} > 0 then round({amount}/{closing}, 2) else 0 end"}
    rate = create("rate", spec)
    assert "spec.zero_division" in validate(rate)
    assert not validate(rate, {**spec, "zero_division": "zero", "null_policy": "ignore"})
    assert ok(api.reader.get(f"{V}/terms/{rate}"))["spec"]["formula_ast"]["op"] == "case"
    assert api.writer.patch(f"{V}/terms/{rate}", json={"spec": {**spec, "formula": "other({amount})"}}).status_code == 422
    cmp = {"kind": "comparison", "comparison": {"offset": "yoy", "output": "ratio"}}
    yoy = create("yoy", cmp)
    assert {"spec.base", "spec.time_attr", "spec.zero_division"} <= set(validate(yoy))
    assert not validate(yoy, {**cmp, "base_metric": "amount", "zero_division": "null"})
    explained = ok(api.reader.get(f"{V}/terms/{yoy}"))["spec"]
    assert explained["additivity"] == "non_additive" and explained["format"] == "0.0%"
    assert explained["format_inferred"] and not validate(yoy, explained)
    assert "spec.levels" in validate(item["calendar"], {"levels": [{"attr": "day"}]})
    assert not validate(item["calendar"], {"levels": [{"attr": "month"}, {"attr": "day"}]})
    evidence = ok(api.writer.post(f"{V}/metrics/{yoy}/baselines", json={
        "scope": {"period": "2026-01"}, "expected": 1.25, "tolerance": 0.01}), 201)
    assert evidence["evidence_type"] == "metric_baseline" and evidence["result"]["expected"] == 1.25


def test_legacy_manifest_preserves_unspecified_policies(api, ids):
    """M5 除法與無錨點週期可忠實匯入，版本 2 及正式提交要求作者補上口徑。"""
    dom = ids.code("legacy")
    ok(api.admin.post(f"{V}/domains", json={"code": dom, "name": dom}), 201)
    manifest = {"domain": dom, "entities": [{"code": "sale", "name": "銷售", "attributes": [
        {"code": "key", "name": "鍵", "kind": "identifier", "data_type": "integer", "is_key": True}]}],
        "time_expressions": [{"code": "period", "name": "一週"}], "metrics": [
            {"code": "n", "name": "筆數", "kind": "atomic", "aggregation": "count", "measure": "key"},
            {"code": "weekly", "name": "每週筆數", "kind": "derived", "base": "n", "time_period": "period"},
            {"code": "ratio", "name": "比率", "kind": "composite", "formula": "{n} / {n}"}]}
    url = f"{V}/metamodel:import"
    assert api.writer.post(url, json={**manifest, "version": 2}).status_code == 422
    result = ok(api.writer.post(url, json={**manifest, "version": 1}))
    assert result["applied"] and {i["path"] for i in result["warnings"]} == {
        "weekly.spec.time_attr", "ratio.spec.zero_division"}
    ratio = next(i["id"] for i in result["items"] if i["code"] == "ratio")
    assert not ok(api.reader.post(f"{V}/terms/{ratio}:validate"))["valid"]
    assert api.writer.post(f"{V}/terms/{ratio}:submit").status_code == 422
