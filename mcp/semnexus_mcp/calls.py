"""調用 service 的統一封裝：線程池執行同步 SDK，錯誤轉成帶處理建議的 ToolError。"""

from collections.abc import Callable
from functools import partial
from typing import Any

import anyio
from mcp.server.mcpserver.exceptions import ToolError

from semnexus_client import SemNexusError
from semnexus_mcp.config import get_config

_HINTS = {
    401: "API Key 缺失或無效：請用戶檢查 MCP 配置中的 SEMNEXUS_API_KEY。",
    403: "當前 API Key 權限不足，請告知用戶。",
    404: "參數取值不存在：先調用 list_domains 獲取正確的業務域 code / 主題域 path，數據集用 schema.table。",
    409: "重複或狀態衝突，按錯誤信息告知用戶即可，不要重試。",
    503: "請稍後重試。語義引擎離線期間，可用 search_terms 查找已知名稱或別名。",
    422: "參數格式錯誤：調用 get_usage_guide(topic='parameters') 查看取值約定後重試。",
}


async def call[T](fn: Callable[..., T], *args: Any, **kw: Any) -> T:
    try:
        return await anyio.to_thread.run_sync(partial(fn, *args, **kw))
    except SemNexusError as e:
        if e.status == 0:
            raise ToolError(
                f"無法連接 SemNexus（{get_config().base_url}）：{e.detail}。"
                "請告知用戶服務不可用，不要退回到憑常識解釋業務口徑。"
            ) from e
        hint = _HINTS.get(e.status, "")
        raise ToolError(f"SemNexus 返回錯誤 {e.status}：{e.detail}。{hint}") from e


def default_domain(domain: str | None) -> str | None:
    return domain or get_config().default_domain
