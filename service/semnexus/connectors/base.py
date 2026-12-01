"""連接器協議：把物理數據源（SQL 庫 / OpenAPI）讀成統一的數據集描述。

連接器只負責「讀元數據」，不寫平台數據庫；落庫、差異比對由 app.datasource_service 完成。
"""

from dataclasses import dataclass, field
from typing import Any, Protocol


class ConnectorError(Exception):
    """連接 / 解析失敗。message 中不得包含憑據明文（由調用方再做一次脫敏）。"""


@dataclass(slots=True)
class FieldSpec:
    name: str
    data_type: str | None = None
    description: str | None = None
    location: str = "column"  # column | query | path | header | cookie | body | response
    json_path: str | None = None
    required: bool = False
    ordinal: int | None = None
    props: dict[str, Any] = field(default_factory=dict)


@dataclass(slots=True)
class DatasetSpec:
    name: str  # 表名 / API operation 名
    schema: str | None = None
    kind: str = "table"  # table | view | api
    description: str | None = None
    fields: list[FieldSpec] = field(default_factory=list)
    props: dict[str, Any] = field(default_factory=dict)

    @property
    def key(self) -> tuple[str | None, str]:
        return (self.schema, self.name)


class Connector(Protocol):
    def test(self) -> dict[str, Any]:
        """驗證連通性，返回服務端信息。"""
        ...

    def introspect(self) -> list[DatasetSpec]:
        """讀取全部（按配置過濾後的）數據集及字段。"""
        ...
