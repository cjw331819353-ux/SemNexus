"""憑據解析。平台只保存憑據「引用」，運行時解析出明文，用完即棄，不落庫、不出現在響應中。

支持的引用格式：
- env:VAR_NAME   從進程環境變量讀取（容器 / K8s Secret 注入）
後續可擴展 vault:path#key、file:/run/secrets/x 等。
"""

import os
import re

from semnexus.connectors.base import ConnectorError

_REF = re.compile(r"^(env):([A-Za-z_][A-Za-z0-9_]*)$")
# config 頂層禁止出現的鍵：憑據必須走 credential_ref
_SECRET_KEY = re.compile(r"pass(word)?|secret|token|api[_-]?key|credential|private[_-]?key", re.I)


def validate_credential_ref(ref: str | None) -> None:
    if ref is not None and not _REF.match(ref):
        raise ConnectorError("credential_ref 格式應為 env:VAR_NAME")


def resolve_credential(ref: str | None) -> str | None:
    if not ref:
        return None
    m = _REF.match(ref)
    if not m:
        raise ConnectorError("credential_ref 格式應為 env:VAR_NAME")
    value = os.environ.get(m.group(2))
    if value is None:
        raise ConnectorError(f"憑據環境變量未設置：{m.group(2)}")
    return value


def find_secret_keys(config: dict, skip: frozenset[str] = frozenset({"spec"})) -> list[str]:
    """返回 config 頂層疑似明文憑據的鍵名（內聯 OpenAPI 文檔 spec 不檢查）。"""
    return [k for k in config if k not in skip and _SECRET_KEY.search(k)]


def redact(text: str, *secrets: str | None) -> str:
    for s in secrets:
        if s:
            text = text.replace(s, "***")
    # URL 中的 user:password@ 一律脫敏
    return re.sub(r"(://[^:/@\s]+:)[^@\s]+@", r"\1***@", text)
