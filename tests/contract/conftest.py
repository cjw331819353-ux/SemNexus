"""黑盒 HTTP 契約測試的公共設施。

這套測試是 Go 遷移的驗收標準：只依賴對外 HTTP 契約，不 import 任何服務端代碼，
同一套用例既能跑 Python 版，也能跑 Go 版。

環境變量：
  SEMNEXUS_CONTRACT_BASE_URL        被測服務地址（必填），如 http://service:8000
  SEMNEXUS_CONTRACT_ADMIN_KEY       admin 權限 Key（默認 dev-admin-key）
  SEMNEXUS_CONTRACT_READER_KEY      reader 權限 Key（默認 dev-reader-key）
  SEMNEXUS_CONTRACT_WRITER_KEY      writer 權限 Key（默認 dev-writer-key）
  SEMNEXUS_CONTRACT_REVIEWER_KEY    reviewer 權限 Key（默認 dev-reviewer-key）
  SEMNEXUS_CONTRACT_WAREHOUSE_URL   測試「物理數倉」的管理員連接串（數據綁定用例需要，用於建表 / 刪列），
                                    mysql:// | starrocks:// | oracle://user:pass@host:port/service
  SEMNEXUS_CONTRACT_INTERNAL_TOKEN  內部接口密鑰（內部接口用例需要）
  SEMNEXUS_CONTRACT_INTERNAL_URL    內部接口所在地址（默認同 BASE_URL）。經網關測試時網關不暴露 /internal，
                                    需指向提供內部接口的核心（引擎直連的那個）
被測服務需要的環境變量（見 deploy/docker-compose.contract.yml）：
  SEMNEXUS_DS_CONTRACT_WH_URL       指向上面的數倉，數據源以 env:SEMNEXUS_DS_CONTRACT_WH_URL 引用
  SEMNEXUS_DS_CONTRACT_BAD_URL      一個帶密碼、不可連接的 URL，用於驗證憑據脫敏

數據隔離：每次運行生成隨機前綴，所有業務域 / 數據源 / schema 都帶前綴，可在已有數據的環境中運行。
寫入後的讀取用 eventually() 輪詢，兼容異步索引的實現。
"""

import os
import time
import uuid
from collections.abc import Callable
from typing import Any

import httpx
import pytest

BASE_URL = os.environ.get("SEMNEXUS_CONTRACT_BASE_URL")
ADMIN_KEY = os.environ.get("SEMNEXUS_CONTRACT_ADMIN_KEY", "dev-admin-key")
READER_KEY = os.environ.get("SEMNEXUS_CONTRACT_READER_KEY", "dev-reader-key")
WRITER_KEY = os.environ.get("SEMNEXUS_CONTRACT_WRITER_KEY", "dev-writer-key")
REVIEWER_KEY = os.environ.get("SEMNEXUS_CONTRACT_REVIEWER_KEY", "dev-reviewer-key")
WAREHOUSE_URL = os.environ.get("SEMNEXUS_CONTRACT_WAREHOUSE_URL")
INTERNAL_TOKEN = os.environ.get("SEMNEXUS_CONTRACT_INTERNAL_TOKEN")
INTERNAL_URL = os.environ.get("SEMNEXUS_CONTRACT_INTERNAL_URL") or BASE_URL


def pytest_collection_modifyitems(config, items):
    """未配置被測地址時整套跳過（例如在普通單元測試中被收集到）。"""
    if BASE_URL:
        return
    skip = pytest.mark.skip(reason="SEMNEXUS_CONTRACT_BASE_URL 未設置")
    for item in items:
        item.add_marker(skip)


class Api:
    """帶角色的 HTTP 客戶端：api.admin / api.reviewer / api.writer / api.reader / api.anon。"""

    def __init__(self, base_url: str):
        def client(key: str | None) -> httpx.Client:
            headers = {"Authorization": f"Bearer {key}"} if key else {}
            return httpx.Client(base_url=base_url, headers=headers, timeout=60)

        self.admin = client(ADMIN_KEY)
        self.reviewer = client(REVIEWER_KEY)
        self.writer = client(WRITER_KEY)
        self.reader = client(READER_KEY)
        self.anon = client(None)
        self.internal = httpx.Client(base_url=INTERNAL_URL or "http://invalid", timeout=60)

    def close(self) -> None:
        for c in (self.admin, self.reviewer, self.writer, self.reader, self.anon, self.internal):
            c.close()


@pytest.fixture(scope="session")
def api():
    a = Api(BASE_URL or "http://invalid")
    yield a
    a.close()


class Ids:
    """本次運行的唯一前綴，生成互不衝突的編碼。"""

    def __init__(self) -> None:
        self.run = "c" + uuid.uuid4().hex[:7]

    def code(self, name: str) -> str:
        """業務域 / 數據源 / schema 等編碼：<前綴>_<name>。"""
        return f"{self.run}_{name}"


@pytest.fixture(scope="session")
def ids() -> Ids:
    return Ids()


def ok(resp: httpx.Response, code: int = 200) -> Any:
    """斷言狀態碼並返回 JSON；失敗時帶上響應體便於排查。"""
    assert resp.status_code == code, (
        f"{resp.request.method} {resp.request.url} → {resp.status_code}: {resp.text}"
    )
    return resp.json() if resp.content else None


def eventually[T](fn: Callable[[], T], timeout: float = 15.0, interval: float = 0.3) -> T:
    """在超時前反覆執行 fn，直到不再拋斷言或「結果為空」類錯誤（兼容異步索引）。"""
    deadline = time.monotonic() + timeout
    while True:
        try:
            return fn()
        except (AssertionError, LookupError, StopIteration):  # 斷言失敗 / 結果為空都繼續等待
            if time.monotonic() > deadline:
                raise
            time.sleep(interval)


class Warehouse:
    """測試用物理數倉：按 URL scheme 區分 MySQL / StarRocks / Oracle，生成對應方言的 DDL 並執行。

    「schema」在 MySQL / StarRocks 是庫（database），在 Oracle 是用戶。Oracle 未加引號的標識符
    會被轉成大寫，因此 ident() 統一給出平台同步後看到的名字。
    """

    def __init__(self, url: str):
        from urllib.parse import unquote, urlsplit

        u = urlsplit(url)
        self.dialect = u.scheme.split("+")[0]
        if self.dialect not in ("mysql", "starrocks", "oracle"):
            raise ValueError(f"不支持的數倉類型：{u.scheme}")
        self.host = u.hostname or "localhost"
        self.port = u.port or {"mysql": 3306, "starrocks": 9030, "oracle": 1521}[self.dialect]
        self.user = unquote(u.username or "")
        self.password = unquote(u.password or "")
        self.service = u.path.lstrip("/")

    def ident(self, name: str) -> str:
        """平台同步後看到的標識符（Oracle 為大寫）。"""
        return name.upper() if self.dialect == "oracle" else name

    def execute(self, *statements: str) -> None:
        """逐條執行 DDL（兩種驅動都不支持一次執行多條）。"""
        if self.dialect == "oracle":
            import oracledb

            conn = oracledb.connect(
                user=self.user, password=self.password, dsn=f"{self.host}:{self.port}/{self.service}"
            )
        else:
            import pymysql

            conn = pymysql.connect(
                host=self.host, port=self.port, user=self.user, password=self.password,
                charset="utf8mb4", autocommit=True,
            )
        try:
            with conn.cursor() as cur:
                for stmt in statements:
                    cur.execute(stmt)
            conn.commit()
        finally:
            conn.close()

    # ---------- 用例需要的幾個 DDL ----------

    def create_orders(self, schema: str) -> None:
        """建 schema 與 orders（5 列，id 主鍵、dt 非空、帶表 / 列注釋）及一張會被排除的 tmp_scratch。"""
        self.drop_schema(schema)
        if self.dialect == "oracle":
            self.execute(
                f"CREATE USER {schema} IDENTIFIED BY \"Pw_{schema}\" QUOTA UNLIMITED ON USERS",
                f"""CREATE TABLE {schema}.orders (id NUMBER(19) PRIMARY KEY, dt DATE NOT NULL,
                    amount NUMBER(18,2), status VARCHAR2(16), \"LEVEL\" VARCHAR2(8))""",
                f"COMMENT ON TABLE {schema}.orders IS '订单明细'",
                f"COMMENT ON COLUMN {schema}.orders.amount IS '订单金额'",
                f"CREATE TABLE {schema}.tmp_scratch (x NUMBER(10))",
            )
        elif self.dialect == "starrocks":
            props = "DISTRIBUTED BY HASH(id) BUCKETS 1 PROPERTIES ('replication_num' = '1')"
            self.execute(
                f"CREATE DATABASE {schema}",
                f"""CREATE TABLE {schema}.orders (id BIGINT NOT NULL, dt DATE NOT NULL,
                    amount DECIMAL(18,2) COMMENT '订单金额', status VARCHAR(16), level VARCHAR(8))
                    PRIMARY KEY (id) COMMENT '订单明细' {props}""",
                f"CREATE TABLE {schema}.tmp_scratch (id INT) DUPLICATE KEY (id) "
                f"DISTRIBUTED BY HASH(id) BUCKETS 1 PROPERTIES ('replication_num' = '1')",
            )
        else:
            self.execute(
                f"CREATE DATABASE {schema}",
                f"""CREATE TABLE {schema}.orders (id BIGINT PRIMARY KEY, dt DATE NOT NULL,
                    amount DECIMAL(18,2) COMMENT '订单金额', status VARCHAR(16), level VARCHAR(8))
                    COMMENT = '订单明细'""",
                f"CREATE TABLE {schema}.tmp_scratch (x INT)",
            )

    def drop_column(self, schema: str, table: str, column: str) -> None:
        """刪列；StarRocks 的 schema change 是異步作業，等它完成。"""
        self.execute(f"ALTER TABLE {schema}.{table} DROP COLUMN {column}")
        self._wait_schema_change(schema, table)

    def add_decimal_column(self, schema: str, table: str, column: str) -> None:
        """加回一個 DECIMAL(18,2) 列。"""
        typ = "NUMBER(18,2)" if self.dialect == "oracle" else "DECIMAL(18,2)"
        self.execute(f"ALTER TABLE {schema}.{table} ADD {'' if self.dialect == 'oracle' else 'COLUMN '}{column} {typ}")
        self._wait_schema_change(schema, table)

    def drop_schema(self, schema: str) -> None:
        """刪除 schema（Oracle 為用戶）及其下所有對象，不存在時忽略。"""
        if self.dialect == "oracle":
            self.execute(
                f"""BEGIN EXECUTE IMMEDIATE 'DROP USER {schema} CASCADE';
                    EXCEPTION WHEN OTHERS THEN IF SQLCODE != -1918 THEN RAISE; END IF; END;"""
            )
        else:
            self.execute(f"DROP DATABASE IF EXISTS {schema}" + (" FORCE" if self.dialect == "starrocks" else ""))

    def _wait_schema_change(self, schema: str, table: str, timeout: float = 120) -> None:
        """StarRocks：輪詢 SHOW ALTER TABLE COLUMN 直到最近一個作業 FINISHED。"""
        if self.dialect != "starrocks":
            return
        import pymysql

        deadline = time.monotonic() + timeout
        conn = pymysql.connect(host=self.host, port=self.port, user=self.user,
                               password=self.password, autocommit=True)
        try:
            while True:
                with conn.cursor(pymysql.cursors.DictCursor) as cur:
                    cur.execute(f"SHOW ALTER TABLE COLUMN FROM {schema} WHERE TableName = '{table}'")
                    jobs = cur.fetchall()
                states = [j["State"] for j in jobs]
                if not states or all(s in ("FINISHED", "CANCELLED") for s in states):
                    return
                if time.monotonic() > deadline:
                    raise TimeoutError(f"StarRocks schema change 未完成：{states}")
                time.sleep(1)
        finally:
            conn.close()


@pytest.fixture(scope="session")
def warehouse() -> Warehouse:
    """數據綁定用例的物理數倉；未配置時跳過。"""
    if not WAREHOUSE_URL:
        pytest.skip("SEMNEXUS_CONTRACT_WAREHOUSE_URL 未設置")
    return Warehouse(WAREHOUSE_URL)
