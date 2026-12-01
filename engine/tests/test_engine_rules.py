from datetime import date

from semnexus_engine.normalize.rules import cn_to_int, find_time_expressions

TODAY = date(2026, 12, 1)  # 週二


def _one(text):
    ms = find_time_expressions(text, TODAY)
    assert len(ms) == 1, ms
    return ms[0]


def test_last_month():
    m = _one("上个月大客的gmv")
    assert (m.start, m.end, m.code) == (0, 3, "time.last_month")
    assert m.resolved == {"start": "2026-11-01", "end": "2026-11-30", "grain": "month"}


def test_last_quarter_and_week():
    assert _one("上季度").resolved["start"] == "2026-07-01"
    assert _one("上季度").resolved["end"] == "2026-09-30"
    assert _one("上周").resolved == {"start": "2026-11-23", "end": "2026-11-29", "grain": "week"}


def test_recent_n():
    m = _one("最近7天的销量")
    assert m.text == "最近7天"
    assert m.resolved == {"start": "2026-11-25", "end": "2026-12-01", "grain": "day"}
    m = _one("近三个月")
    assert m.resolved["start"] == "2026-09-02"


def test_cn_numbers():
    assert [cn_to_int(x) for x in ["三", "十", "十二", "二十", "两", "15"]] == [
        3,
        10,
        12,
        20,
        2,
        15,
    ]


def test_no_overlap():
    ms = find_time_expressions("今年和去年对比", TODAY)
    assert [m.code for m in ms] == ["time.this_year", "time.last_year"]
