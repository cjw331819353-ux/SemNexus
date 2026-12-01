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
                detail = resp.json().get("detail", resp.text)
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
    ) -> dict:
        return self.request(
            "POST",
            "/normalize",
            json=_clean({"text": text, "domain": domain, "dataset": dataset, "today": today}),
        )

    def resolve(
        self, phrases: list[str], *, domain: str | None = None, dataset: str | None = None
    ) -> dict:
        return self.request(
            "POST",
            "/resolve",
            json=_clean({"phrases": phrases, "domain": domain, "dataset": dataset}),
        )

    def get_term(self, term_id: int) -> dict:
        return self.request("GET", f"/terms/{term_id}/context")

    def find_term(self, domain: str, code: str) -> dict | None:
        page = self.request("GET", "/terms", params={"domain": domain, "code": code})
        return page["items"][0] if page["items"] else None

    def lookup_bindings(self, term_ids: list[int], dataset: str | None = None) -> list[dict]:
        return self.request(
            "POST", "/bindings/lookup", json=_clean({"term_ids": term_ids, "dataset": dataset})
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
    def create_domain(self, code: str, name: str, **kw: Any) -> dict:
        return self.request("POST", "/domains", json={"code": code, "name": name, **kw})

    def create_subject(
        self, domain: str, code: str, name: str, parent_code: str | None = None, **kw: Any
    ) -> dict:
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
