"""寫入演示數據（冪等），完整走一遍數據綁定流程：

1. 業務域 / 主題域 / 術語 / 黑話
2. 註冊演示數倉（docker-compose 的 MySQL 服務 warehouse，庫 dw、crm）為 SQL 數據源 demo_dw 並同步表結構
3. 註冊 OpenAPI 數據源 trade_api（內聯 scripts/demo/trade_api.yaml）並同步接口
4. 先建立 demo-v1，再以同一變更集發布 demo-v2 並驗證角色、證據與回復
5. 導入映射清單 scripts/demo/bindings.yaml（術語 → 表字段 / API 字段）

    make seed
    # 或：SEMNEXUS_BASE_URL=... SEMNEXUS_API_KEY=dev-admin-key uv run python scripts/seed_demo.py

演示數倉的表結構由 warehouse 容器首次啟動時執行 scripts/demo/dw_schema.sql 建好；
Go 核心 / 同步進程需要環境變量 SEMNEXUS_DS_DEMO_DW_URL（數據源憑據），docker-compose 已配置。
"""

from pathlib import Path

import yaml

from semnexus_client import SemNexusClient, SemNexusError

DEMO = Path(__file__).parent / "demo"


def ignore_conflict(fn, *a, **kw):
    """略過已存在的演示資源，其他 REST 錯誤保留給操作者。"""
    try:
        return fn(*a, **kw)
    except SemNexusError as e:
        if e.status != 409:
            raise
        return None


DOMAINS = [
    ("common", "公共", "跨业务域通用的口径，如同比、环比"),
    ("ecommerce", "电商", "线上零售业务"),
    ("b2b", "企业客户", "B2B 大客户销售业务"),
]
SUBJECTS = [
    ("ecommerce", "trade", "交易", None),
    ("ecommerce", "order", "订单", "trade"),
    ("ecommerce", "user", "用户", None),
    ("ecommerce", "member", "会员", "user"),
    ("b2b", "sales", "销售", None),
]
TERMS = [
    dict(
        domain="ecommerce",
        subject="trade",
        code="gmv",
        name="成交总额",
        name_en="GMV",
        term_type="metric",
        definition="统计周期内下单并支付的订单总金额（含退款前）",
        aliases=[
            {"text": "GMV", "alias_type": "abbr"},
            {"text": "流水", "scope_domain": "ecommerce"},
            {"text": "成交额", "alias_type": "synonym"},
            {"text": "盘子", "alias_type": "slang"},
        ],
    ),
    dict(
        domain="ecommerce",
        subject="trade",
        code="sales_amount",
        name="销售额",
        term_type="metric",
        definition="实际收款金额，扣除退款",
        formula="SUM(pay_amt) - SUM(refund_amt)",
        aliases=[
            {"text": "卖了多少钱", "alias_type": "colloquial"},
            {"text": "营收", "alias_type": "synonym"},
        ],
    ),
    dict(
        domain="ecommerce",
        subject="trade",
        code="gross_profit",
        name="毛利",
        term_type="metric",
        definition="销售额减去商品成本",
        aliases=[{"text": "毛利额"}],
    ),
    dict(
        domain="ecommerce",
        subject="member",
        code="high_value_customer",
        name="高价值客户",
        term_type="dim_value",
        definition="会员等级为 VIP3 及以上的客户",
        aliases=[
            {"text": "大客", "scope_domain": "ecommerce"},
            {"text": "高净值", "alias_type": "slang"},
            {"text": "金主", "alias_type": "slang"},
        ],
    ),
    dict(
        domain="ecommerce",
        subject="user",
        code="new_user",
        name="新增用户",
        term_type="metric",
        definition="统计周期内首次注册的用户数",
        aliases=[{"text": "拉新", "alias_type": "slang"}, {"text": "新客", "alias_type": "slang"}],
    ),
    dict(
        domain="b2b",
        subject="sales",
        code="key_account",
        name="大客户",
        name_en="Key Account",
        term_type="dim_value",
        definition="年合同额 500 万以上的企业客户",
        aliases=[{"text": "大客", "scope_domain": "b2b"}, {"text": "KA", "alias_type": "abbr"}],
    ),
    dict(
        domain="common",
        code="mom_change",
        name="环比变化",
        term_type="concept",
        definition="本期与上一相邻周期相比的变化量或变化率",
        aliases=[
            {"text": "环比"},
            {"text": "掉了多少", "alias_type": "colloquial"},
            {"text": "涨了多少", "alias_type": "colloquial"},
        ],
    ),
    dict(
        domain="common",
        code="yoy_change",
        name="同比变化",
        term_type="concept",
        definition="本期与去年同期相比的变化量或变化率",
        aliases=[{"text": "同比"}],
    ),
]


def publish_demo_term(c: SemNexusClient, term_id: int, *, updated: bool = False) -> None:
    """欄位映射齊備後才寫審批快照。重跑時只推進草稿或這次匯入實際更新的修訂。"""
    term = c.request("GET", f"/terms/{term_id}")
    state = term["status"]
    if state == "published" and updated:
        state = term["revision"]["status"]
    if state == "draft":
        c.transition(term_id, "submit")
        state = "in_review"
    if state == "in_review":
        c.transition(term_id, "approve")


def approve_group(c: SemNexusClient, report: dict) -> None:
    """提交並一次核准匯入的整批依賴，重跑遇到相同內容時直接沿用。"""
    group = report.get("change_set")
    if group:
        url = f"/change-sets/{group['code']}"
        c.request("POST", url+":submit")
        result = c.request("POST", url+":approve", json={"comment": "演示模型与字段绑定已核对"})
        if result["state"] != "approved":
            raise RuntimeError(f"批次未核准 {result}")


def main() -> None:
    """匯入域、來源、模型與映射，發布前建立完整快照，再以讀取接口驗證示例。"""
    with SemNexusClient() as c:
        for code, name, desc in DOMAINS:
            ignore_conflict(c.create_domain, code, name, description=desc)
        for d, code, name, parent in SUBJECTS:
            ignore_conflict(c.create_subject, d, code, name, parent)
        base_terms = []
        for t in TERMS:
            term = ignore_conflict(c.create_term, **t) or c.find_term(t["domain"], t["code"])
            base_terms.append(term["id"])

        ignore_conflict(
            c.create_datasource,
            code="demo_dw",
            name="演示数仓（MySQL）",
            kind="sql",
            domain="ecommerce",
            credential_ref="env:SEMNEXUS_DS_DEMO_DW_URL",
            config={"schemas": ["dw", "crm"]},
            sync_interval_minutes=60,
        )
        spec = yaml.safe_load((DEMO / "trade_api.yaml").read_text(encoding="utf-8"))
        ignore_conflict(
            c.create_datasource,
            code="trade_api",
            name="交易服务 API",
            kind="openapi",
            domain="ecommerce",
            config={"spec": spec},
        )
        for code in ("demo_dw", "trade_api"):
            run = c.sync_datasource(code)
            st = run["stats"]
            print(
                f"sync  {code}: {run['status']} 数据集 {st.get('datasets_total')}，"
                f"新增字段 {st.get('fields_added')}"
                + (f"，错误：{run['error']}" if run["error"] else "")
            )

        tags = {r["tag"] for r in c.request("GET", "/domains/ecommerce/releases")}
        bindings = yaml.safe_load((DEMO / "bindings.yaml").read_text(encoding="utf-8"))
        if "demo-v1" not in tags:
            first = c.import_metamodel((DEMO / "metamodel-v1.yaml").read_text(encoding="utf-8"), change_set="demo_v1")
            known = {t["code"] for t in TERMS} | {i["code"] for i in first["items"]}
            c.import_bindings({**bindings, "bindings": [b for b in bindings["bindings"] if b["term"].split("/")[-1] in known]})
            for term_id in base_terms:
                publish_demo_term(c, term_id)
            approve_group(c, first)
            c.request("POST", "/domains/ecommerce/releases", json={"tag": "demo-v1"})
        model = c.import_metamodel((DEMO / "metamodel.yaml").read_text(encoding="utf-8"), change_set="demo_v2")
        print(f"model 新增 {model['created']}，更新 {model['updated']}，未变 {model['unchanged']}")
        res = c.import_bindings((DEMO / "bindings.yaml").read_text(encoding="utf-8"))
        print(f"bind  新增 {res['created']}，更新 {res['updated']}，未变 {res['unchanged']}")

        approve_group(c, model)
        if "demo-v2" not in tags:
            wrong = next(i for i in model["items"] if i["code"] == "incorrect_single_order")
            proof = c.request("POST", f"/entity-relations/{wrong['id']}:verify")
            if proof["state"] != "failed":
                raise RuntimeError(f"基数反例未被识别 {proof}")
            for code in ("date_levels", "geo_levels"):
                proof = c.request("POST", f"/hierarchies/ecommerce:{code}:verify")
                if proof["state"] != "passed":
                    raise RuntimeError(f"层级 {code} 验证未通过 {proof}")
            c.request("POST", "/domains/ecommerce/releases", json={"tag": "demo-v2"})
            for tag in ("demo-v2", "demo-v1", "demo-v2"):
                c.request("POST", f"/domains/ecommerce/releases/{tag}:activate")
                active = c.request("GET", "/domains/ecommerce/releases/current")
                if active["tag"] != tag:
                    raise RuntimeError("演示发布指针切换失败")
        matrix = c.request("GET", "/models/ecommerce:sales_model", params={"release": "ecommerce@demo-v2"})
        print(f"model {matrix['model']['name']} · {len(matrix['roles'])} 个角色 · {len(matrix['matrix'])} 项分析契约")
        for code in ("pay_amount", "pay_buyers", "pay_amount_30d", "avg_order_value"):
            explanation = c.explain_metric(f"ecommerce:{code}", release="ecommerce@demo-v1")
            if not explanation["modeled"]:
                raise RuntimeError(f"示例指標沒有定義：{code}")
            print(
                f"model {code} · {explanation['release']} · {len(explanation['nodes'])} 個口徑節點"
            )


if __name__ == "__main__":
    main()
