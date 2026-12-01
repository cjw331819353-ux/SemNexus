"""詞典加載與熱更新：按 lexicon_state.version 判斷是否需要重建。"""

import threading
import time

from sqlalchemy import select, text
from sqlalchemy.orm import Session

from semnexus.config import get_settings
from semnexus.infra.orm import AliasBinding, BusinessDomain, Term
from semnexus.nlp.lexicon import LexEntry, Lexicon, TermMeta
from semnexus.nlp.text import normalize_text
from semnexus.nlp.tokenizer import get_tokenizer


def current_version(db: Session) -> int:
    return int(db.execute(text("SELECT version FROM lexicon_state WHERE id = 1")).scalar_one())


def bump_version(db: Session) -> None:
    db.execute(
        text("UPDATE lexicon_state SET version = version + 1, updated_at = now() WHERE id = 1")
    )


def load_lexicon(db: Session, version: int | None = None) -> Lexicon:
    version = current_version(db) if version is None else version
    terms = db.scalars(select(Term).where(Term.status == "published")).unique().all()
    metas = [
        TermMeta(
            id=t.id,
            code=t.code,
            name=t.name,
            term_type=t.term_type,
            domain_id=t.domain_id,
            domain_code=t.domain.code,
            subject_path=t.subject.path if t.subject else None,
            definition=t.definition,
        )
        for t in terms
    ]
    entries: list[LexEntry] = []
    for t in terms:
        for name in filter(None, (t.name, t.name_en)):
            entries.append(LexEntry(t.id, normalize_text(name), "term_name"))
    bindings = (
        db.scalars(
            select(AliasBinding)
            .join(Term, Term.id == AliasBinding.term_id)
            .where(AliasBinding.status == "published", Term.status == "published")
        )
        .unique()
        .all()
    )
    for b in bindings:
        entries.append(
            LexEntry(
                term_id=b.term_id,
                surface=b.alias.text_norm,
                method="alias_exact",
                alias_type=b.alias_type,
                scope_domain_id=b.scope_domain_id,
                weight=b.weight,
                binding_id=b.id,
            )
        )
    domains = dict(db.execute(select(BusinessDomain.code, BusinessDomain.id)).all())
    return Lexicon(version, metas, entries, domains)


class LexiconStore:
    def __init__(self, refresh_seconds: float):
        self.refresh_seconds = refresh_seconds
        self._lex: Lexicon | None = None
        self._checked = 0.0
        self._lock = threading.Lock()

    def get(self, db: Session) -> Lexicon:
        now = time.monotonic()
        if self._lex is not None and now - self._checked < self.refresh_seconds:
            return self._lex
        version = current_version(db)
        self._checked = now
        if self._lex is None or self._lex.version != version:
            with self._lock:
                if self._lex is None or self._lex.version != version:
                    lex = load_lexicon(db, version)
                    get_tokenizer().sync(lex.words())
                    self._lex = lex
        return self._lex

    def invalidate(self) -> None:
        self._checked = 0.0


lexicon_store = LexiconStore(get_settings().lexicon_refresh_seconds)
