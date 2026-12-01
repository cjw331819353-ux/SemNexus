from fastapi import APIRouter, Body, Depends, Query, status
from sqlalchemy.orm import Session

from semnexus.api.deps import commit, get_db, require
from semnexus.app import term_service as svc
from semnexus.app.binding_service import load_bindings
from semnexus.app.common import Principal
from semnexus.domain.enums import TermStatus, TermType
from semnexus.schemas.binding import TermBindings
from semnexus.schemas.term import (
    AliasBindingOut,
    AliasIn,
    DeprecateIn,
    TermCreate,
    TermOut,
    TermPage,
    TermUpdate,
)

router = APIRouter(tags=["術語 / 別名"])


@router.get("/terms", response_model=TermPage)
def list_terms(
    domain: str | None = None,
    subject: str | None = None,
    term_type: TermType | None = None,
    status_: TermStatus | None = Query(None, alias="status"),
    code: str | None = None,
    q: str | None = Query(None, description="按名稱模糊過濾"),
    offset: int = Query(0, ge=0),
    limit: int = Query(20, ge=1, le=200),
    db: Session = Depends(get_db),
    _: Principal = Depends(require("reader")),
):
    items, total = svc.list_terms(
        db,
        domain=domain,
        subject=subject,
        term_type=term_type,
        status=status_,
        code=code,
        q=q,
        offset=offset,
        limit=limit,
    )
    return TermPage(items=[svc.term_out(t) for t in items], total=total)


@router.post("/terms", response_model=TermOut, status_code=status.HTTP_201_CREATED)
def create_term(
    data: TermCreate, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
):
    t = svc.create_term(db, data, p)
    commit(db)
    return svc.term_out(t)


@router.get("/terms/{term_id:int}", response_model=TermOut)
def get_term(
    term_id: int, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    return svc.term_out(svc.get_term(db, term_id))


@router.get("/terms/{term_id:int}/context")
def term_context(
    term_id: int, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
) -> dict:
    """術語完整上下文：定義、已發布別名、字段綁定、值映射。"""
    t = svc.get_term(db, term_id)
    b: TermBindings = load_bindings(db, [t.id])[t.id]
    return {
        "term": svc.term_out(t),
        "aliases": [
            svc.binding_out(a) for a in svc.list_aliases(db, t.id) if a.status == "published"
        ],
        "field_bindings": b.field_bindings,
        "value_mappings": b.value_mappings,
    }


@router.patch("/terms/{term_id:int}", response_model=TermOut)
def update_term(
    term_id: int,
    data: TermUpdate,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    t = svc.update_term(db, term_id, data, p)
    commit(db)
    return svc.term_out(t)


def _transition(action: str):
    def handler(
        term_id: int, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
    ):
        t = svc.transition(db, term_id, action, p)
        commit(db)
        return svc.term_out(t)

    return handler


for _action in ("submit", "approve", "reject"):
    router.add_api_route(
        f"/terms/{{term_id:int}}:{_action}",
        _transition(_action),
        methods=["POST"],
        response_model=TermOut,
        summary=f"{_action} term",
    )


@router.post("/terms/{term_id:int}:deprecate", response_model=TermOut)
def deprecate(
    term_id: int,
    data: DeprecateIn = Body(default_factory=DeprecateIn),
    db: Session = Depends(get_db),
    p: Principal = Depends(require("reviewer")),
):
    t = svc.transition(db, term_id, "deprecate", p, data.replaced_by)
    commit(db)
    return svc.term_out(t)


# ---------------- 別名 ----------------
@router.get("/terms/{term_id:int}/aliases", response_model=list[AliasBindingOut])
def list_aliases(
    term_id: int, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    return [svc.binding_out(b) for b in svc.list_aliases(db, term_id)]


@router.post(
    "/terms/{term_id:int}/aliases",
    response_model=AliasBindingOut,
    status_code=status.HTTP_201_CREATED,
)
def add_alias(
    term_id: int,
    data: AliasIn,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    b = svc.add_alias(db, svc.get_term(db, term_id), data, p)
    commit(db)
    return svc.binding_out(b)


@router.post("/alias-bindings/{binding_id:int}:approve", response_model=AliasBindingOut)
def approve_alias(
    binding_id: int, db: Session = Depends(get_db), p: Principal = Depends(require("reviewer"))
):
    b = svc.approve_binding(db, binding_id, p)
    commit(db)
    return svc.binding_out(b)


@router.delete("/alias-bindings/{binding_id:int}", status_code=status.HTTP_204_NO_CONTENT)
def delete_alias(
    binding_id: int, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
):
    svc.delete_binding(db, binding_id, p)
    commit(db)
