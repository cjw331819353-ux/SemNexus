from typing import Any

from semnexus.connectors.base import Connector, ConnectorError, DatasetSpec, FieldSpec
from semnexus.connectors.openapi import OpenAPIConnector
from semnexus.connectors.secrets import resolve_credential
from semnexus.connectors.sql import SqlConnector


def build_connector(kind: str, config: dict[str, Any], credential_ref: str | None) -> Connector:
    """按數據源類型創建連接器；憑據在此刻才解析為明文。"""
    secret = resolve_credential(credential_ref)
    if kind == "sql":
        if not secret:
            raise ConnectorError("sql 數據源需要 credential_ref（指向完整連接 URL 的環境變量）")
        return SqlConnector(secret, config)
    if kind == "openapi":
        return OpenAPIConnector(config, secret)
    raise ConnectorError(f"不支持的數據源類型：{kind}")


__all__ = [
    "Connector",
    "ConnectorError",
    "DatasetSpec",
    "FieldSpec",
    "build_connector",
    "OpenAPIConnector",
    "SqlConnector",
]
