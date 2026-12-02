"""SemNexus REST 客戶端（同步）。返回值均為 dict / list，保持與 OpenAPI 一致。"""

import os
from typing import Any

import httpx


class SemNexusError(Exception):
    def __init__(self, status: int, detail: str):
        super().__init__(f"[{status}] {detail}")
        self.status = status
        self.detail = detail


def _clean(d: dict[str, Any]) -> dict[str, Any]:
    return {k: v for k, v in d.items() if v is not None}


class SemNexusClient:
    def __init__(
        self,
        base_url: str | None = None,
        api_key: str | None = None,
        timeout: float = 15.0,
        transport: httpx.BaseTransport | None = None,
    ):
        base_url = base_url or os.environ.get("SEMNEXUS_BASE_URL", "http://localhost:8000/api/v1")
        api_key = api_key or os.environ.get("SEMNEXUS_API_KEY", "")
        self._http = httpx.Client(
            base_url=base_url.rstrip("/"),
            timeout=timeout,
            transport=transport,
            headers={"Authorization": f"Bearer {api_key}", "User-Agent": "semnexus-client/0.1"},
        )

    # ---------- 底層 ----------
    def request(self, method: str, path: str, **kw: Any) -> Any:
        try:
            resp = self._http.request(method, path, **kw)
        except httpx.TransportError as e:  # 連接失敗、超時等
            raise SemNexusError(0, f"無法連接 {self._http.base_url}：{e}") from e
        if resp.status_code >= 400:
            try:
                body = resp.json()
                detail = body.get("detail") or body  # 清單導入的 422 返回逐條結果
            except ValueError:
                detail = resp.text
            raise SemNexusError(resp.status_code, str(detail))
        return None if resp.status_code == 204 else resp.json()

    def close(self) -> None:
        self._http.close()

    def __enter__(self) -> "SemNexusClient":
        return self

    def __exit__(self, *_: Any) -> None:
        self.close()

    # ---------- 讀 ----------
    def list_domains(self, include_subjects: bool = True) -> list[dict]:
        return self.request("GET", "/domains", params={"include_subjects": include_subjects})

    def search(
        self,
        query: str,
        *,
        domains: list[str] | None = None,
        subject: str | None = None,
        term_types: list[str] | None = None,
        dataset: str | None = None,
        top_k: int = 5,
        include: list[str] | None = None,
        rerank: bool = False,
        release: str | None = None,
    ) -> dict:
        body = _clean(
            {
                "query": query,
                "domains": domains,
                "subject": subject,
                "term_types": term_types,
                "dataset": dataset,
                "top_k": top_k,
                "include": include,
                "rerank": rerank,
                "release": release,
            }
        )
        return self.request("POST", "/search", json=body)

    def normalize(
        self,
        text: str,
        *,
        domain: str | None = None,
        dataset: str | None = None,
        today: str | None = None,
        release: str | None = None,
    ) -> dict:
        return self.request(
            "POST",
            "/normalize",
            json=_clean(
                {
                    "text": text,
                    "domain": domain,
                    "dataset": dataset,
                    "today": today,
                    "release": release,
                }
            ),
        )

    def resolve(
        self,
        phrases: list[str],
        *,
        domain: str | None = None,
        dataset: str | None = None,
        release: str | None = None,
    ) -> dict:
        return self.request(
            "POST",
            "/resolve",
            json=_clean(
                {"phrases": phrases, "domain": domain, "dataset": dataset, "release": release}
            ),
        )

    def get_term(self, term_id: int, *, release: str | None = None) -> dict:
        """讀取指定版本的術語、spec、已發布別名及物理綁定。"""
        return self.request("GET", f"/terms/{term_id}/context", params=_clean({"release": release}))

    def explain_metric(self, ref: int | str, *, release: str | None = None) -> dict:
        """依 id 或 domain:code 展開指標，所有依賴沿用指定發布。"""
        return self.request("GET", f"/metrics/{ref}/explain", params=_clean({"release": release}))

    def query_metric(self, model: str | None = None, metric: str | None = None, **spec: Any) -> dict:
        """查單一指標可傳 metric= 或單一位置引數。原本的 (model, metric) 呼叫同樣適用。"""
        if metric is None:
            metric, model = model, None
        if not metric:
            raise ValueError("請提供指標")
        return self.request("POST", "/metrics:query", json=_clean({"model": model, "metric": metric, **spec}))

    def get_entity_model(self, ref: int | str, *, release: str | None = None) -> dict:
        """讀取已發布實體的主鍵、屬性、關係和相關指標。"""
        return self.request(
            "GET",
            f"/entities/{ref}/model",
            params=_clean({"release": release, "published_only": True}),
        )

    def find_term(self, domain: str, code: str) -> dict | None:
        page = self.request("GET", "/terms", params={"domain": domain, "code": code})
        return page["items"][0] if page["items"] else None

    def lookup_bindings(
        self, term_ids: list[int], dataset: str | None = None, *, release: str | None = None
    ) -> list[dict]:
        return self.request(
            "POST",
            "/bindings/lookup",
            json=_clean({"term_ids": term_ids, "dataset": dataset, "release": release}),
        )

    # ---------- 低風險寫 ----------
    def feedback(
        self,
        query_id: str,
        accepted: bool,
        *,
        entity_index: int | None = None,
        correct_term_id: int | None = None,
        comment: str | None = None,
    ) -> dict:
        return self.request(
            "POST",
            "/feedback",
            json=_clean(
                {
                    "query_id": query_id,
                    "accepted": accepted,
                    "entity_index": entity_index,
                    "correct_term_id": correct_term_id,
                    "comment": comment,
                }
            ),
        )

    def suggest_alias(
        self,
        alias: str,
        term_id: int,
        *,
        domain: str | None = None,
        alias_type: str = "slang",
        reason: str | None = None,
        source: str = "api",
    ) -> dict:
        return self.request(
            "POST",
            "/suggestions",
            json=_clean(
                {
                    "alias": alias,
                    "term_id": term_id,
                    "domain": domain,
                    "alias_type": alias_type,
                    "reason": reason,
                    "source": source,
                }
            ),
        )

    # ---------- 管理 ----------
    def create_domain(self, code: str | None = None, name: str | None = None, **kw: Any) -> dict:
        """可只傳名稱建立業務域；既有 (code, name) 呼叫保留自訂永久編碼。"""
        if name is None:
            name, code = code, None
        return self.request("POST", "/domains", json=_clean({"code": code, "name": name, **kw}))

    def create_subject(
        self, domain: str, code: str | None = None, name: str | None = None,
        parent_code: str | None = None, **kw: Any
    ) -> dict:
        """可在所選業務域依名稱新增子分類，提供編碼時沿用外部識別。"""
        if name is None:
            name, code = code, None
        return self.request(
            "POST",
            f"/domains/{domain}/subjects",
            json=_clean({"code": code, "name": name, "parent_code": parent_code, **kw}),
        )

    def create_term(self, **body: Any) -> dict:
        return self.request("POST", "/terms", json=body)

    def transition(self, term_id: int, action: str) -> dict:
        return self.request("POST", f"/terms/{term_id}:{action}")

    def publish(self, term_id: int) -> dict:
        self.transition(term_id, "submit")
        return self.transition(term_id, "approve")

    def create_dataset(self, **body: Any) -> dict:
        return self.request("POST", "/datasets", json=body)

    def add_field_binding(self, term_id: int, **body: Any) -> dict:
        return self.request("POST", f"/terms/{term_id}/field-bindings", json=body)

    def add_value_mapping(self, term_id: int, **body: Any) -> dict:
        return self.request("POST", f"/terms/{term_id}/value-mappings", json=body)

    # ---------- 數據綁定層 ----------
    def get_dataset(self, ref: str, include_missing: bool = False) -> dict:
        return self.request("GET", f"/datasets/{ref}", params={"include_missing": include_missing})

    def list_datasets(self, source: str | None = None, kind: str | None = None) -> list[dict]:
        return self.request("GET", "/datasets", params=_clean({"source": source, "kind": kind}))

    def list_datasources(self) -> list[dict]:
        return self.request("GET", "/datasources")

    def create_datasource(self, **body: Any) -> dict:
        return self.request("POST", "/datasources", json=body)

    def test_datasource(self, code: str) -> dict:
        return self.request("POST", f"/datasources/{code}:test")

    def sync_datasource(self, code: str, dry_run: bool = False) -> dict:
        return self.request("POST", f"/datasources/{code}:sync", params={"dry_run": dry_run})

    def datasource_health(self, code: str) -> dict:
        return self.request("GET", f"/datasources/{code}/health")

    def import_bindings(self, manifest: dict | str, dry_run: bool = False) -> dict:
        """導入映射清單：dict（JSON）或 YAML 文本。出錯時拋 SemNexusError(422)。"""
        return self._import("/bindings:import", manifest, dry_run)

    def import_metamodel(self, manifest: dict | str, dry_run: bool = False, change_set: str | None = None) -> dict:
        """匯入元模型草稿，試跑會校驗引用並回滾整批修改。"""
        return self._import("/metamodel:import", manifest, dry_run, change_set)

    def _import(self, path: str, manifest: dict | str, dry_run: bool, change_set: str | None = None) -> dict:
        """依輸入型別選擇 JSON 或 YAML，兩種清單共用相同的傳輸格式。"""
        params: dict[str, bool | str] = {"dry_run": dry_run}
        if change_set:
            params["change_set"] = change_set
        if isinstance(manifest, str):
            return self.request(
                "POST",
                path,
                params=params,
                content=manifest.encode(),
                headers={"Content-Type": "application/yaml"},
            )
        return self.request("POST", path, params=params, json=manifest)
