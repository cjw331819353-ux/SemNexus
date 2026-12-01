from typing import Literal

TermType = Literal["metric", "dimension", "dim_value", "entity", "time_expr", "concept"]
TermStatus = Literal["draft", "in_review", "published", "deprecated"]
AliasType = Literal["slang", "abbr", "colloquial", "english", "typo", "legacy", "synonym"]
BindingRole = Literal["metric", "dimension", "filter", "key"]
ValueOperator = Literal["eq", "in", "between", "like", "ne", "not_in"]
Role = Literal["reader", "writer", "reviewer", "admin"]

ROLE_LEVEL: dict[str, int] = {"reader": 0, "writer": 1, "reviewer": 2, "admin": 3}

# ---- 數據綁定層 ----
DataSourceKind = Literal["sql", "openapi"]
DatasetKind = Literal["table", "view", "api"]
FieldLocation = Literal["column", "query", "path", "header", "cookie", "body", "response"]
SyncState = Literal["active", "missing"]
PARAM_LOCATIONS = frozenset({"query", "path", "header", "cookie", "body"})
