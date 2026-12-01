import pytest

from semnexus.app.common import Principal
from semnexus.domain.errors import Conflict, Forbidden
from semnexus.domain.lifecycle import next_status


def test_happy_path():
    s = "draft"
    for action, expect in [
        ("submit", "in_review"),
        ("approve", "published"),
        ("deprecate", "deprecated"),
    ]:
        s = next_status(s, action)
        assert s == expect


def test_illegal_transition():
    with pytest.raises(Conflict):
        next_status("draft", "approve")


def test_roles():
    Principal("a", "admin").require("reviewer")
    with pytest.raises(Forbidden):
        Principal("w", "writer").require("reviewer")
