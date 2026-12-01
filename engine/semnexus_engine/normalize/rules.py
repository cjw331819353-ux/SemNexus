"""確定性規則：時間表達式識別與解析（輸入為歸一化後的簡體文本）。

TODO(P1)：按業務域配置財年起始月；規則外置為 YAML 以支持域級覆蓋。
"""

import calendar
import re
from dataclasses import dataclass
from datetime import date, timedelta

_CN_DIGITS = {
    "零": 0,
    "一": 1,
    "二": 2,
    "两": 2,
    "三": 3,
    "四": 4,
    "五": 5,
    "六": 6,
    "七": 7,
    "八": 8,
    "九": 9,
}


def cn_to_int(s: str) -> int:
    if s.isdigit():
        return int(s)
    if "十" in s:
        tens, _, ones = s.partition("十")
        return (_CN_DIGITS.get(tens, 1) if tens else 1) * 10 + (
            _CN_DIGITS.get(ones, 0) if ones else 0
        )
    return _CN_DIGITS.get(s, 0)


@dataclass(frozen=True, slots=True)
class RuleMatch:
    start: int
    end: int
    text: str
    code: str
    name: str
    resolved: dict


_FIXED: list[tuple[str, str, str]] = [
    (r"前天", "day_before_yesterday", "前天"),
    (r"昨天|昨日", "yesterday", "昨天"),
    (r"今天|今日", "today", "今天"),
    (r"上个星期|上星期|上礼拜|上周", "last_week", "上周"),
    (r"这个星期|本星期|这星期|本周|这周", "this_week", "本周"),
    (r"上个月|上月", "last_month", "上月"),
    (r"这个月|本月|当月|这月", "this_month", "本月"),
    (r"上个季度|上季度|上季", "last_quarter", "上季度"),
    (r"这个季度|本季度|这季度|本季", "this_quarter", "本季度"),
    (r"去年|上年", "last_year", "去年"),
    (r"今年|本年", "this_year", "今年"),
]
_RECENT = re.compile(r"(?:最近|过去|近)(\d+|[一二两三四五六七八九十]+)(?:个)?(天|日|周|星期|月|年)")
_UNIT_NAME = {"天": "天", "日": "天", "周": "周", "星期": "周", "月": "个月", "年": "年"}


def _add_months(d: date, months: int) -> date:
    y, m = divmod(d.month - 1 + months, 12)
    y += d.year
    m += 1
    return date(y, m, min(d.day, calendar.monthrange(y, m)[1]))


def _month_range(d: date) -> tuple[date, date]:
    return d.replace(day=1), d.replace(day=calendar.monthrange(d.year, d.month)[1])


def _quarter_range(d: date) -> tuple[date, date]:
    qs = (d.month - 1) // 3 * 3 + 1
    start = date(d.year, qs, 1)
    end_m = qs + 2
    return start, date(d.year, end_m, calendar.monthrange(d.year, end_m)[1])


def resolve_fixed(code: str, today: date) -> tuple[date, date, str]:
    match code:
        case "today":
            return today, today, "day"
        case "yesterday":
            d = today - timedelta(days=1)
            return d, d, "day"
        case "day_before_yesterday":
            d = today - timedelta(days=2)
            return d, d, "day"
        case "this_week":
            s = today - timedelta(days=today.weekday())
            return s, s + timedelta(days=6), "week"
        case "last_week":
            s = today - timedelta(days=today.weekday() + 7)
            return s, s + timedelta(days=6), "week"
        case "this_month":
            return (*_month_range(today), "month")
        case "last_month":
            return (*_month_range(today.replace(day=1) - timedelta(days=1)), "month")
        case "this_quarter":
            return (*_quarter_range(today), "quarter")
        case "last_quarter":
            return (*_quarter_range(_quarter_range(today)[0] - timedelta(days=1)), "quarter")
        case "this_year":
            return date(today.year, 1, 1), date(today.year, 12, 31), "year"
        case "last_year":
            return date(today.year - 1, 1, 1), date(today.year - 1, 12, 31), "year"
    raise ValueError(code)


def resolve_recent(n: int, unit: str, today: date) -> tuple[date, date, str]:
    match unit:
        case "天" | "日":
            return today - timedelta(days=n - 1), today, "day"
        case "周" | "星期":
            return today - timedelta(days=7 * n - 1), today, "week"
        case "月":
            return _add_months(today, -n) + timedelta(days=1), today, "month"
        case "年":
            return _add_months(today, -12 * n) + timedelta(days=1), today, "year"
    raise ValueError(unit)


def find_time_expressions(text: str, today: date) -> list[RuleMatch]:
    found: list[RuleMatch] = []
    for m in _RECENT.finditer(text):
        n = cn_to_int(m.group(1))
        if n <= 0:
            continue
        s, e, grain = resolve_recent(n, m.group(2), today)
        found.append(
            RuleMatch(
                m.start(),
                m.end(),
                m.group(0),
                f"time.recent_{n}_{grain}",
                f"近{n}{_UNIT_NAME[m.group(2)]}",
                {"start": s.isoformat(), "end": e.isoformat(), "grain": grain},
            )
        )
    for pattern, code, name in _FIXED:
        for m in re.finditer(pattern, text):
            s, e, grain = resolve_fixed(code, today)
            found.append(
                RuleMatch(
                    m.start(),
                    m.end(),
                    m.group(0),
                    f"time.{code}",
                    name,
                    {"start": s.isoformat(), "end": e.isoformat(), "grain": grain},
                )
            )
    # 重疊時保留更長的匹配
    found.sort(key=lambda r: (r.start, -(r.end - r.start)))
    out: list[RuleMatch] = []
    last_end = -1
    for r in found:
        if r.start >= last_end:
            out.append(r)
            last_end = r.end
    return out
