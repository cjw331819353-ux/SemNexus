"""SQL 數據源：通過 SQLAlchemy Inspector 讀取 schema / 表 / 視圖 / 列 / 主鍵 / 註釋。

憑據（credential_ref）解析出的是完整 SQLAlchemy URL，例如
postgresql+psycopg://user:pwd@host:5432/db、mysql+pymysql://...、sqlite:////path/x.db。
非 PostgreSQL 驅動按需安裝：uv sync --extra mysql / clickhouse / hive。

config（全部可選）：
  schemas:        ["dw", "ods"]        讀取哪些 schema，默認數據庫默認 schema
  include:        ["dws_*", "dim_*"]   表名通配，默認全部
  exclude:        ["tmp_*"]
  include_views:  true
  max_tables:     2000                  防止一次同步過大
"""

from fnmatch import fnmatch
from typing import Any

from sqlalchemy import create_engine, inspect, text
from sqlalchemy.engine import Engine
from sqlalchemy.exc import SQLAlchemyError
from sqlalchemy.pool import NullPool

from semnexus.connectors.base import ConnectorError, DatasetSpec, FieldSpec


def _type_str(col_type: Any) -> str:
    try:
        return str(col_type)
    except Exception:  # 某些方言類型無法在無方言時編譯
        return type(col_type).__name__


class SqlConnector:
    def __init__(self, url: str, config: dict[str, Any]):
        self.url = url
        self.config = config

    def _engine(self) -> Engine:
        try:
            return create_engine(self.url, poolclass=NullPool)
        except (SQLAlchemyError, ImportError, ValueError) as e:
            raise ConnectorError(f"無法創建連接（驅動未安裝或 URL 無效）：{e}") from e

    def test(self) -> dict[str, Any]:
        engine = self._engine()
        try:
            with engine.connect() as conn:
                conn.execute(text("SELECT 1"))
                info = conn.dialect.server_version_info
            return {
                "dialect": engine.dialect.name,
                "server_version": ".".join(map(str, info)) if info else None,
            }
        except SQLAlchemyError as e:
            raise ConnectorError(
                f"連接失敗：{e.__class__.__name__}: {e.orig if hasattr(e, 'orig') else e}"
            ) from e
        finally:
            engine.dispose()

    def _wanted(self, name: str) -> bool:
        include = self.config.get("include") or ["*"]
        exclude = self.config.get("exclude") or []
        return any(fnmatch(name, p) for p in include) and not any(fnmatch(name, p) for p in exclude)

    def introspect(self) -> list[DatasetSpec]:
        engine = self._engine()
        max_tables = int(self.config.get("max_tables", 2000))
        try:
            insp = inspect(engine)
            schemas = self.config.get("schemas") or [insp.default_schema_name]
            out: list[DatasetSpec] = []
            for schema in schemas:
                names = [(n, "table") for n in insp.get_table_names(schema=schema)]
                if self.config.get("include_views", True):
                    names += [(n, "view") for n in insp.get_view_names(schema=schema)]
                for name, kind in sorted(names):
                    if not self._wanted(name):
                        continue
                    if len(out) >= max_tables:
                        raise ConnectorError(
                            f"表數量超過 max_tables={max_tables}，請收窄 include 或調大上限"
                        )
                    out.append(self._table(insp, schema, name, kind))
            return out
        except SQLAlchemyError as e:
            raise ConnectorError(f"讀取元數據失敗：{e.__class__.__name__}: {e}") from e
        finally:
            engine.dispose()

    def _table(self, insp: Any, schema: str | None, name: str, kind: str) -> DatasetSpec:
        try:
            pk = set(insp.get_pk_constraint(name, schema=schema).get("constrained_columns") or [])
        except (NotImplementedError, SQLAlchemyError):
            pk = set()
        try:
            comment = insp.get_table_comment(name, schema=schema).get("text")
        except (NotImplementedError, SQLAlchemyError):
            comment = None
        fields = []
        for i, c in enumerate(insp.get_columns(name, schema=schema)):
            props = {"primary_key": True} if c["name"] in pk else {}
            if c.get("default") is not None:
                props["default"] = str(c["default"])
            fields.append(
                FieldSpec(
                    name=c["name"],
                    data_type=_type_str(c["type"]),
                    description=c.get("comment"),
                    location="column",
                    required=not c.get("nullable", True),
                    ordinal=i,
                    props=props,
                )
            )
        return DatasetSpec(name=name, schema=schema, kind=kind, description=comment, fields=fields)
