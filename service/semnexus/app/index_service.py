"""索引同步：消費 outbox → 重建術語的 search_doc（分詞 + 向量）→ 遞增詞典版本。"""

import logging

from sqlalchemy import Text, cast, delete, func, literal_column, select, update
from sqlalchemy.orm import Session

from semnexus.app.lexicon_service import bump_version, lexicon_store, load_lexicon
from semnexus.infra.orm import AliasBinding, Outbox, SearchDoc, Term
from semnexus.nlp.embedding import get_embedder
from semnexus.nlp.text import normalize_text
from semnexus.nlp.tokenizer import get_tokenizer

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


def reindex_term(db: Session, term_id: int) -> int:
    db.execute(delete(SearchDoc).where(SearchDoc.term_id == term_id))
    t = db.get(Term, term_id)
    if t is None or t.status != "published":
        return 0
    docs = _docs_for(db, t)
    norms = [normalize_text(c) for *_, c in docs]
    embedder = get_embedder()
    vectors = embedder.embed(norms)
    tok = get_tokenizer()
    for (kind, ref_id, scope, content), norm, vec in zip(docs, norms, vectors, strict=True):
        tokens = " ".join(tok.search_tokens(norm))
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
                embedding_model=embedder.model,
                status="published",
            )
        )
    return len(docs)


def process_pending(db: Session, limit: int = 500) -> int:
    """處理一批 outbox 事件並提交。返回處理的事件數。"""
    rows = db.scalars(
        select(Outbox)
        .where(Outbox.processed_at.is_(None))
        .order_by(Outbox.id)
        .limit(limit)
        .with_for_update(skip_locked=True)
    ).all()
    if not rows:
        return 0
    term_ids = sorted({r.entity_id for r in rows if r.entity == "term"})
    # 先讓分詞器認識新詞，再分詞建索引
    get_tokenizer().sync(load_lexicon(db, -1).words())
    for tid in term_ids:
        reindex_term(db, tid)
    bump_version(db)
    db.execute(
        update(Outbox)
        .where(Outbox.id.in_([r.id for r in rows]))
        .values(processed_at=func.now(), attempts=Outbox.attempts + 1)
    )
    db.commit()
    lexicon_store.invalidate()
    log.info("indexed %d terms from %d outbox events", len(term_ids), len(rows))
    return len(rows)


def enqueue_all(db: Session) -> int:
    ids = list(db.scalars(select(Term.id)))
    for tid in ids:
        db.add(Outbox(entity="term", entity_id=tid, event="reindex"))
    db.commit()
    return len(ids)
