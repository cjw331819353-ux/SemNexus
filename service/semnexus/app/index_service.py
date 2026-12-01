"""索引同步：消費 outbox → 遞增並提交詞典版本 → 重建術語的 search_doc（分詞 + 向量）。

分詞與向量由智能語義引擎完成。先提交新的詞典版本，再帶著這個版本號調用引擎：
引擎發現版本落後會拉取已提交的術語 / 別名快照，從而在分詞時認識剛加入的業務詞。
"""

import logging

from sqlalchemy import Text, cast, delete, func, literal_column, select, update
from sqlalchemy.orm import Session

from semnexus.app.lexicon_service import bump_version, current_version, version_cache
from semnexus.config import get_settings
from semnexus.infra.engine import get_engine
from semnexus.infra.orm import AliasBinding, Outbox, SearchDoc, Term

log = logging.getLogger(__name__)


def _docs_for(db: Session, t: Term) -> list[tuple[str, int | None, int | None, str]]:
    """返回 [(doc_kind, ref_id, scope_domain_id, content)]"""
    docs: list[tuple[str, int | None, int | None, str]] = [
        ("term_name", None, None, " ".join(filter(None, (t.name, t.name_en))))
    ]
    for b in db.scalars(
        select(AliasBinding).where(AliasBinding.term_id == t.id, AliasBinding.status == "published")
    ):
        docs.append(("alias", b.id, b.scope_domain_id, b.alias.text))
    if t.definition or t.formula:
        subject = f"［{t.subject.name}］" if t.subject else ""
        body = "；".join(filter(None, (t.definition, t.formula)))
        docs.append(("definition", None, None, f"{t.name}{subject}：{body}"))
    return docs


def reindex_term(db: Session, term_id: int, lexicon_version: int) -> int:
    """刪除並重建一個術語的檢索文檔；未發布的術語只刪除。返回文檔數。"""
    db.execute(delete(SearchDoc).where(SearchDoc.term_id == term_id))
    t = db.get(Term, term_id)
    if t is None or t.status != "published":
        return 0
    docs = _docs_for(db, t)
    eng = get_engine()
    analyses = eng.analyze([c for *_, c in docs], lexicon_version)
    vectors, model, dim = eng.embed([a.normalized for a in analyses])
    expected = get_settings().embedding_dim
    if dim != expected:
        raise RuntimeError(
            f"引擎向量維度 {dim} 與數據庫列維度 {expected} 不一致，請統一 SEMNEXUS_EMBEDDING_DIM"
        )
    for (kind, ref_id, scope, content), a, vec in zip(docs, analyses, vectors, strict=True):
        tokens = " ".join(a.tokens)
        db.add(
            SearchDoc(
                term_id=t.id,
                doc_kind=kind,
                ref_id=ref_id,
                domain_id=t.domain_id,
                scope_domain_id=scope,
                subject_path=t.subject.path if t.subject else None,
                term_type=t.term_type,
                content=content,
                tsv=func.to_tsvector(literal_column("'simple'::regconfig"), cast(tokens, Text)),
                embedding=vec,
                embedding_model=model,
                status="published",
            )
        )
    return len(docs)


def process_pending(db: Session, limit: int = 500) -> int:
    """處理一批 outbox 事件並提交。返回處理的事件數。"""
    has_pending = db.scalar(select(Outbox.id).where(Outbox.processed_at.is_(None)).limit(1))
    if not has_pending:
        return 0
    # 先發布新詞典版本（獨立提交），引擎據此拉取已提交的術語 / 別名
    bump_version(db)
    db.commit()
    version_cache.invalidate()
    version = current_version(db)

    rows = db.scalars(
        select(Outbox)
        .where(Outbox.processed_at.is_(None))
        .order_by(Outbox.id)
        .limit(limit)
        .with_for_update(skip_locked=True)
    ).all()
    if not rows:  # 被其他 worker 搶先處理
        db.commit()
        return 0
    term_ids = sorted({r.entity_id for r in rows if r.entity == "term"})
    for tid in term_ids:
        reindex_term(db, tid, version)
    db.execute(
        update(Outbox)
        .where(Outbox.id.in_([r.id for r in rows]))
        .values(processed_at=func.now(), attempts=Outbox.attempts + 1)
    )
    db.commit()
    log.info(
        "indexed %d terms from %d outbox events (lexicon v%s)", len(term_ids), len(rows), version
    )
    return len(rows)


def enqueue_all(db: Session) -> int:
    """把所有術語加入重建隊列（更換模型 / 分詞規則後全量重建）。"""
    ids = list(db.scalars(select(Term.id)))
    for tid in ids:
        db.add(Outbox(entity="term", entity_id=tid, event="reindex"))
    db.commit()
    return len(ids)
