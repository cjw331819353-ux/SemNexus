"""黑盒 HTTP 契約測試的公共設施。

這套測試是 Go 遷移的驗收標準：只依賴對外 HTTP 契約，不 import 任何服務端代碼，
同一套用例既能跑 Python 版，也能跑 Go 版。

環境變量：
  SEMNEXUS_CONTRACT_BASE_URL        被測服務地址（必填），如 http://service:8000
  SEMNEXUS_CONTRACT_ADMIN_KEY       admin 權限 Key（默認 dev-admin-key）
  SEMNEXUS_CONTRACT_READER_KEY      reader 權限 Key（默認 dev-reader-key）
  SEMNEXUS_CONTRACT_WRITER_KEY      writer 權限 Key（默認 dev-writer-key）
  SEMNEXUS_CONTRACT_REVIEWER_KEY    reviewer 權限 Key（默認 dev-reviewer-key）
  SEMNEXUS_CONTRACT_WAREHOUSE_URL   演示「物理數倉」的連接串（數據綁定用例需要，用於建表 / 刪列）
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


def warehouse_sql(statement: str) -> None:
    """在演示數倉上執行 DDL（模擬物理數據源的變化）。"""
    if not WAREHOUSE_URL:
        pytest.skip("SEMNEXUS_CONTRACT_WAREHOUSE_URL 未設置")
    from sqlalchemy import create_engine

    engine = create_engine(WAREHOUSE_URL)
    with engine.begin() as conn:
        conn.exec_driver_sql(statement)
    engine.dispose()
