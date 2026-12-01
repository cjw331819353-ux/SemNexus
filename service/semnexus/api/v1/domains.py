from fastapi import APIRouter, Depends, Query, status
from sqlalchemy.orm import Session

from semnexus.api.deps import commit, get_db, require
from semnexus.app import domain_service as svc
from semnexus.app.common import Principal
from semnexus.schemas.domain import (
    DomainCreate,
    DomainOut,
    DomainUpdate,
    SubjectCreate,
    SubjectNode,
    SubjectOut,
    SubjectUpdate,
)

router = APIRouter(tags=["業務域 / 主題域"])


@router.get("/domains", response_model=list[DomainOut])
def list_domains(
    include_subjects: bool = Query(False, description="同時返回主題域樹"),
    db: Session = Depends(get_db),
    _: Principal = Depends(require("reader")),
):
    return svc.list_domains(db, include_subjects)


@router.post("/domains", response_model=DomainOut, status_code=status.HTTP_201_CREATED)
def create_domain(
    data: DomainCreate, db: Session = Depends(get_db), p: Principal = Depends(require("admin"))
):
    d = svc.create_domain(db, data, p)
    commit(db)
    return d


@router.get("/domains/{code}", response_model=DomainOut)
def get_domain(code: str, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))):
    out = DomainOut.model_validate(svc.get_domain(db, code))
    out.subjects = svc.subject_tree(db, svc.get_domain(db, code))
    return out


@router.patch("/domains/{code}", response_model=DomainOut)
def update_domain(
    code: str,
    data: DomainUpdate,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("admin")),
):
    d = svc.update_domain(db, code, data, p)
    commit(db)
    return d


@router.delete("/domains/{code}", status_code=status.HTTP_204_NO_CONTENT)
def delete_domain(
    code: str, db: Session = Depends(get_db), p: Principal = Depends(require("admin"))
):
    svc.delete_domain(db, code, p)
    commit(db)


@router.get("/domains/{code}/subjects", response_model=list[SubjectNode])
def list_subjects(
    code: str, db: Session = Depends(get_db), _: Principal = Depends(require("reader"))
):
    return svc.subject_tree(db, svc.get_domain(db, code))


@router.post(
    "/domains/{code}/subjects", response_model=SubjectOut, status_code=status.HTTP_201_CREATED
)
def create_subject(
    code: str,
    data: SubjectCreate,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    s = svc.create_subject(db, code, data, p)
    commit(db)
    return s


@router.patch("/subjects/{subject_id:int}", response_model=SubjectOut)
def update_subject(
    subject_id: int,
    data: SubjectUpdate,
    db: Session = Depends(get_db),
    p: Principal = Depends(require("writer")),
):
    s = svc.update_subject(db, subject_id, data, p)
    commit(db)
    return s


@router.delete("/subjects/{subject_id:int}", status_code=status.HTTP_204_NO_CONTENT)
def delete_subject(
    subject_id: int, db: Session = Depends(get_db), p: Principal = Depends(require("writer"))
):
    svc.delete_subject(db, subject_id, p)
    commit(db)
