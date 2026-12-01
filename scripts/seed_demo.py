"""寫入演示數據（冪等），完整走一遍數據綁定流程：

1. 業務域 / 主題域 / 術語 / 黑話
2. 在平台庫中建演示「數倉」schema（dw、crm），註冊為 SQL 數據源 demo_dw 並同步表結構
3. 註冊 OpenAPI 數據源 trade_api（內聯 scripts/demo/trade_api.yaml）並同步接口
4. 導入映射清單 scripts/demo/bindings.yaml（術語 → 表字段 / API 字段）

    make seed
    # 或：SEMNEXUS_BASE_URL=... SEMNEXUS_API_KEY=dev-admin-key SEMNEXUS_DATABASE_URL=... \
    #     uv run python scripts/seed_demo.py

步驟 2 需要 SEMNEXUS_DATABASE_URL（建演示 schema），service 進程需要環境變量
SEMNEXUS_DS_DEMO_DW_URL（數據源憑據），docker-compose 已配置。
"""

import os
from pathlib import Path

import yaml

from semnexus_client import SemNexusClient, SemNexusError

DEMO = Path(__file__).parent / "demo"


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


def main() -> None:
    with SemNexusClient() as c:
        for code, name, desc in DOMAINS:
            ignore_conflict(c.create_domain, code, name, description=desc)
        for d, code, name, parent in SUBJECTS:
            ignore_conflict(c.create_subject, d, code, name, parent)
        for t in TERMS:
            created = ignore_conflict(c.create_term, **t)
            if created is None:
                print(f"skip  term {t['domain']}/{t['code']}（已存在）")
                continue
            c.publish(created["id"])
            print(f"ok    term {t['domain']}/{t['code']} → #{created['id']}")

        ensure_demo_warehouse()
        ignore_conflict(
            c.create_datasource,
            code="demo_dw",
            name="演示数仓（PostgreSQL）",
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

        res = c.import_bindings((DEMO / "bindings.yaml").read_text(encoding="utf-8"))
        print(f"bind  新增 {res['created']}，更新 {res['updated']}，未变 {res['unchanged']}")


def ensure_demo_warehouse() -> None:
    url = os.environ.get("SEMNEXUS_DATABASE_URL")
    if not url:
        print("skip  演示数仓 schema（未设置 SEMNEXUS_DATABASE_URL）")
        return
    from sqlalchemy import create_engine

    engine = create_engine(url)
    with engine.begin() as conn:
        conn.exec_driver_sql((DEMO / "dw_schema.sql").read_text(encoding="utf-8"))
    engine.dispose()
    print("ok    演示数仓 schema dw / crm")


if __name__ == "__main__":
    main()
