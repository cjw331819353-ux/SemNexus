"""寫入演示數據（冪等）：公共 / 電商 / B2B 三個業務域、若干術語、黑話、數據集與綁定。

    SEMNEXUS_BASE_URL=http://localhost:8000/api/v1 SEMNEXUS_API_KEY=dev-admin-key \
        uv run python scripts/seed_demo.py
"""

from semnexus_client import SemNexusClient, SemNexusError


def ignore_conflict(fn, *a, **kw):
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
DATASETS = [
    {
        "schema_name": "dw",
        "table_name": "dws_trade_d",
        "source": "hive",
        "domain": "ecommerce",
        "description": "交易日汇总",
        "fields": [
            {"name": "dt"},
            {"name": "gmv_amt"},
            {"name": "pay_amt"},
            {"name": "refund_amt"},
            {"name": "order_status"},
            {"name": "new_user_cnt"},
            {"name": "cost_amt"},
        ],
    },
    {
        "schema_name": "dw",
        "table_name": "dim_customer",
        "source": "hive",
        "domain": "ecommerce",
        "description": "客户维表",
        "fields": [{"name": "customer_id"}, {"name": "customer_level"}],
    },
    {
        "schema_name": "crm",
        "table_name": "account",
        "source": "mysql",
        "domain": "b2b",
        "description": "B2B 客户",
        "fields": [{"name": "account_id"}, {"name": "account_tier"}],
    },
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
        _fb=dict(
            dataset="dw.dws_trade_d",
            field="gmv_amt",
            role="metric",
            expression="SUM(gmv_amt)",
            filter="order_status <> 'CANCEL'",
            is_primary=True,
        ),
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
        _fb=dict(
            dataset="dw.dws_trade_d",
            field="pay_amt",
            role="metric",
            expression="SUM(pay_amt) - SUM(refund_amt)",
            is_primary=True,
        ),
    ),
    dict(
        domain="ecommerce",
        subject="trade",
        code="gross_profit",
        name="毛利",
        term_type="metric",
        definition="销售额减去商品成本",
        aliases=[{"text": "毛利额"}],
        _fb=dict(
            dataset="dw.dws_trade_d",
            field="cost_amt",
            role="metric",
            expression="SUM(pay_amt) - SUM(refund_amt) - SUM(cost_amt)",
        ),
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
        _vm=dict(
            dataset="dw.dim_customer",
            field="customer_level",
            operator="in",
            values=["VIP3", "VIP4"],
        ),
    ),
    dict(
        domain="ecommerce",
        subject="user",
        code="new_user",
        name="新增用户",
        term_type="metric",
        definition="统计周期内首次注册的用户数",
        aliases=[{"text": "拉新", "alias_type": "slang"}, {"text": "新客", "alias_type": "slang"}],
        _fb=dict(
            dataset="dw.dws_trade_d",
            field="new_user_cnt",
            role="metric",
            expression="SUM(new_user_cnt)",
        ),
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
        _vm=dict(dataset="crm.account", field="account_tier", operator="eq", values=["KA"]),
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


def main() -> None:
    with SemNexusClient() as c:
        for code, name, desc in DOMAINS:
            ignore_conflict(c.create_domain, code, name, description=desc)
        for d, code, name, parent in SUBJECTS:
            ignore_conflict(c.create_subject, d, code, name, parent)
        for ds in DATASETS:
            ignore_conflict(c.create_dataset, **ds)
        for t in TERMS:
            t = dict(t)
            fb, vm = t.pop("_fb", None), t.pop("_vm", None)
            created = ignore_conflict(c.create_term, **t)
            if created is None:
                print(f"skip  {t['domain']}/{t['code']}（已存在）")
                continue
            if fb:
                c.add_field_binding(created["id"], **fb)
            if vm:
                c.add_value_mapping(created["id"], **vm)
            c.publish(created["id"])
            print(f"ok    {t['domain']}/{t['code']} → #{created['id']}")


if __name__ == "__main__":
    main()
