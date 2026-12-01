"""對外核心服務：檢索、歸一化、解析、反饋、別名建議。"""

from fastapi import APIRouter, Depends, Query, status
from sqlalchemy.orm import Session

from semnexus.api.deps import commit, get_db, get_lexicon, require
from semnexus.app import feedback_service, normalize_service, search_service
from semnexus.app.common import Principal
from semnexus.nlp.lexicon import Lexicon
from semnexus.schemas.search import (
    FeedbackIn,
    FeedbackOut,
    NormalizeRequest,
    NormalizeResponse,
    ResolveRequest,
    ResolveResponse,
    SearchRequest,
    SearchResponse,
    SuggestionIn,
    SuggestionOut,
)

router = APIRouter(tags=["語義服務"])


@router.post("/search", response_model=SearchResponse, response_model_exclude_none=True)
def search(
    req: SearchRequest,
    db: Session = Depends(get_db),
    lex: Lexicon = Depends(get_lexicon),
    p: Principal = Depends(require("reader")),
):
    resp = search_service.search(db, lex, req, p)
    db.commit()
    return resp


@router.post("/normalize", response_model=NormalizeResponse)
def normalize(
    req: NormalizeRequest,
    db: Session = Depends(get_db),
    lex: Lexicon = Depends(get_lexicon),
    p: Principal = Depends(require("reader")),
):
    resp = normalize_service.normalize(db, lex, req, p)
    db.commit()
    return resp


@router.post("/resolve", response_model=ResolveResponse, response_model_exclude_none=True)
def resolve(
    req: ResolveRequest,
    db: Session = Depends(get_db),
    lex: Lexicon = Depends(get_lexicon),
    p: Principal = Depends(require("reader")),
):
    resp = search_service.resolve(db, lex, req, p)
    db.commit()
    return resp


@router.post("/feedback", response_model=FeedbackOut, status_code=status.HTTP_201_CREATED)
def feedback(
    data: FeedbackIn, db: Session = Depends(get_db), p: Principal = Depends(require("reader"))
):
    out = feedback_service.submit_feedback(db, data, p)
    db.commit()
    return out


@router.post("/suggestions", response_model=SuggestionOut, status_code=status.HTTP_201_CREATED)
def suggest(
    data: SuggestionIn, db: Session = Depends(get_db), p: Principal = Depends(require("reader"))
):
    """任何調用方都可以提交別名建議，但必須經審核才生效。"""
    s = feedback_service.create_suggestion(db, data, p)
    db.commit()
    return feedback_service.suggestion_out(db, s)


@router.get("/suggestions", response_model=list[SuggestionOut])
def list_suggestions(
    status_: str | None = Query("pending", alias="status"),
    offset: int = Query(0, ge=0),
    limit: int = Query(50, ge=1, le=200),
    db: Session = Depends(get_db),
    _: Principal = Depends(require("writer")),
):
    return [
        feedback_service.suggestion_out(db, s)
        for s in feedback_service.list_suggestions(db, status_, offset, limit)
    ]


@router.post("/suggestions/{sid:int}:accept", response_model=SuggestionOut)
def accept(sid: int, db: Session = Depends(get_db), p: Principal = Depends(require("reviewer"))):
    s = feedback_service.review_suggestion(db, sid, True, p)
    commit(db)
    return feedback_service.suggestion_out(db, s)


@router.post("/suggestions/{sid:int}:reject", response_model=SuggestionOut)
def reject(sid: int, db: Session = Depends(get_db), p: Principal = Depends(require("reviewer"))):
    s = feedback_service.review_suggestion(db, sid, False, p)
    commit(db)
    return feedback_service.suggestion_out(db, s)
