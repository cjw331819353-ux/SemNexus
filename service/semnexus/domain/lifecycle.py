"""術語生命週期狀態機：draft → in_review → published → deprecated"""

from semnexus.domain.errors import Conflict

# action -> (允許的源狀態, 目標狀態, 所需最低角色)
TRANSITIONS: dict[str, tuple[frozenset[str], str, str]] = {
    "submit": (frozenset({"draft"}), "in_review", "writer"),
    "reject": (frozenset({"in_review"}), "draft", "reviewer"),
    "approve": (frozenset({"in_review"}), "published", "reviewer"),
    "deprecate": (frozenset({"published"}), "deprecated", "reviewer"),
}


def next_status(current: str, action: str) -> str:
    if action not in TRANSITIONS:
        raise Conflict(f"未知操作：{action}")
    sources, target, _ = TRANSITIONS[action]
    if current not in sources:
        raise Conflict(
            f"狀態 {current} 不能執行 {action}（允許的源狀態：{', '.join(sorted(sources))}）"
        )
    return target


def required_role(action: str) -> str:
    return TRANSITIONS[action][2]
