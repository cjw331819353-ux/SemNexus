from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class AnalyzeRequest(_message.Message):
    __slots__ = ("texts", "lexicon_version", "with_pinyin")
    TEXTS_FIELD_NUMBER: _ClassVar[int]
    LEXICON_VERSION_FIELD_NUMBER: _ClassVar[int]
    WITH_PINYIN_FIELD_NUMBER: _ClassVar[int]
    texts: _containers.RepeatedScalarFieldContainer[str]
    lexicon_version: int
    with_pinyin: bool
    def __init__(self, texts: _Optional[_Iterable[str]] = ..., lexicon_version: _Optional[int] = ..., with_pinyin: _Optional[bool] = ...) -> None: ...

class Analysis(_message.Message):
    __slots__ = ("text", "normalized", "tokens", "pinyin", "has_cjk")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    NORMALIZED_FIELD_NUMBER: _ClassVar[int]
    TOKENS_FIELD_NUMBER: _ClassVar[int]
    PINYIN_FIELD_NUMBER: _ClassVar[int]
    HAS_CJK_FIELD_NUMBER: _ClassVar[int]
    text: str
    normalized: str
    tokens: _containers.RepeatedScalarFieldContainer[str]
    pinyin: str
    has_cjk: bool
    def __init__(self, text: _Optional[str] = ..., normalized: _Optional[str] = ..., tokens: _Optional[_Iterable[str]] = ..., pinyin: _Optional[str] = ..., has_cjk: _Optional[bool] = ...) -> None: ...

class AnalyzeResponse(_message.Message):
    __slots__ = ("items", "lexicon_version")
    ITEMS_FIELD_NUMBER: _ClassVar[int]
    LEXICON_VERSION_FIELD_NUMBER: _ClassVar[int]
    items: _containers.RepeatedCompositeFieldContainer[Analysis]
    lexicon_version: int
    def __init__(self, items: _Optional[_Iterable[_Union[Analysis, _Mapping]]] = ..., lexicon_version: _Optional[int] = ...) -> None: ...

class EmbedRequest(_message.Message):
    __slots__ = ("texts",)
    TEXTS_FIELD_NUMBER: _ClassVar[int]
    texts: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, texts: _Optional[_Iterable[str]] = ...) -> None: ...

class Vector(_message.Message):
    __slots__ = ("values",)
    VALUES_FIELD_NUMBER: _ClassVar[int]
    values: _containers.RepeatedScalarFieldContainer[float]
    def __init__(self, values: _Optional[_Iterable[float]] = ...) -> None: ...

class EmbedResponse(_message.Message):
    __slots__ = ("vectors", "model", "dim")
    VECTORS_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    DIM_FIELD_NUMBER: _ClassVar[int]
    vectors: _containers.RepeatedCompositeFieldContainer[Vector]
    model: str
    dim: int
    def __init__(self, vectors: _Optional[_Iterable[_Union[Vector, _Mapping]]] = ..., model: _Optional[str] = ..., dim: _Optional[int] = ...) -> None: ...

class TermFilter(_message.Message):
    __slots__ = ("has_domain_filter", "domain_ids", "subject_path", "term_types")
    HAS_DOMAIN_FILTER_FIELD_NUMBER: _ClassVar[int]
    DOMAIN_IDS_FIELD_NUMBER: _ClassVar[int]
    SUBJECT_PATH_FIELD_NUMBER: _ClassVar[int]
    TERM_TYPES_FIELD_NUMBER: _ClassVar[int]
    has_domain_filter: bool
    domain_ids: _containers.RepeatedScalarFieldContainer[int]
    subject_path: str
    term_types: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, has_domain_filter: _Optional[bool] = ..., domain_ids: _Optional[_Iterable[int]] = ..., subject_path: _Optional[str] = ..., term_types: _Optional[_Iterable[str]] = ...) -> None: ...

class DictSearchRequest(_message.Message):
    __slots__ = ("query", "filter", "limit", "lexicon_version")
    QUERY_FIELD_NUMBER: _ClassVar[int]
    FILTER_FIELD_NUMBER: _ClassVar[int]
    LIMIT_FIELD_NUMBER: _ClassVar[int]
    LEXICON_VERSION_FIELD_NUMBER: _ClassVar[int]
    query: str
    filter: TermFilter
    limit: int
    lexicon_version: int
    def __init__(self, query: _Optional[str] = ..., filter: _Optional[_Union[TermFilter, _Mapping]] = ..., limit: _Optional[int] = ..., lexicon_version: _Optional[int] = ...) -> None: ...

class DocHit(_message.Message):
    __slots__ = ("term_id", "score", "doc_kind", "text", "ambiguous", "clarification")
    TERM_ID_FIELD_NUMBER: _ClassVar[int]
    SCORE_FIELD_NUMBER: _ClassVar[int]
    DOC_KIND_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    AMBIGUOUS_FIELD_NUMBER: _ClassVar[int]
    CLARIFICATION_FIELD_NUMBER: _ClassVar[int]
    term_id: int
    score: float
    doc_kind: str
    text: str
    ambiguous: bool
    clarification: str
    def __init__(self, term_id: _Optional[int] = ..., score: _Optional[float] = ..., doc_kind: _Optional[str] = ..., text: _Optional[str] = ..., ambiguous: _Optional[bool] = ..., clarification: _Optional[str] = ...) -> None: ...

class DictSearchResponse(_message.Message):
    __slots__ = ("hits",)
    HITS_FIELD_NUMBER: _ClassVar[int]
    hits: _containers.RepeatedCompositeFieldContainer[DocHit]
    def __init__(self, hits: _Optional[_Iterable[_Union[DocHit, _Mapping]]] = ...) -> None: ...

class Candidate(_message.Message):
    __slots__ = ("term_id", "method", "term_domain_id", "has_base", "base", "scope_domain_id", "weight", "score")
    TERM_ID_FIELD_NUMBER: _ClassVar[int]
    METHOD_FIELD_NUMBER: _ClassVar[int]
    TERM_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    HAS_BASE_FIELD_NUMBER: _ClassVar[int]
    BASE_FIELD_NUMBER: _ClassVar[int]
    SCOPE_DOMAIN_ID_FIELD_NUMBER: _ClassVar[int]
    WEIGHT_FIELD_NUMBER: _ClassVar[int]
    SCORE_FIELD_NUMBER: _ClassVar[int]
    term_id: int
    method: str
    term_domain_id: int
    has_base: bool
    base: float
    scope_domain_id: int
    weight: float
    score: float
    def __init__(self, term_id: _Optional[int] = ..., method: _Optional[str] = ..., term_domain_id: _Optional[int] = ..., has_base: _Optional[bool] = ..., base: _Optional[float] = ..., scope_domain_id: _Optional[int] = ..., weight: _Optional[float] = ..., score: _Optional[float] = ...) -> None: ...

class RuleMatch(_message.Message):
    __slots__ = ("code", "name", "start", "end", "grain")
    CODE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    START_FIELD_NUMBER: _ClassVar[int]
    END_FIELD_NUMBER: _ClassVar[int]
    GRAIN_FIELD_NUMBER: _ClassVar[int]
    code: str
    name: str
    start: str
    end: str
    grain: str
    def __init__(self, code: _Optional[str] = ..., name: _Optional[str] = ..., start: _Optional[str] = ..., end: _Optional[str] = ..., grain: _Optional[str] = ...) -> None: ...

class Entity(_message.Message):
    __slots__ = ("start", "end", "text", "method", "candidates", "rule", "status", "confidence")
    START_FIELD_NUMBER: _ClassVar[int]
    END_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    METHOD_FIELD_NUMBER: _ClassVar[int]
    CANDIDATES_FIELD_NUMBER: _ClassVar[int]
    RULE_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    CONFIDENCE_FIELD_NUMBER: _ClassVar[int]
    start: int
    end: int
    text: str
    method: str
    candidates: _containers.RepeatedCompositeFieldContainer[Candidate]
    rule: RuleMatch
    status: str
    confidence: float
    def __init__(self, start: _Optional[int] = ..., end: _Optional[int] = ..., text: _Optional[str] = ..., method: _Optional[str] = ..., candidates: _Optional[_Iterable[_Union[Candidate, _Mapping]]] = ..., rule: _Optional[_Union[RuleMatch, _Mapping]] = ..., status: _Optional[str] = ..., confidence: _Optional[float] = ...) -> None: ...

class Span(_message.Message):
    __slots__ = ("start", "end", "text", "normalized")
    START_FIELD_NUMBER: _ClassVar[int]
    END_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    NORMALIZED_FIELD_NUMBER: _ClassVar[int]
    start: int
    end: int
    text: str
    normalized: str
    def __init__(self, start: _Optional[int] = ..., end: _Optional[int] = ..., text: _Optional[str] = ..., normalized: _Optional[str] = ...) -> None: ...

class ExtractRequest(_message.Message):
    __slots__ = ("text", "today", "lexicon_version")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    TODAY_FIELD_NUMBER: _ClassVar[int]
    LEXICON_VERSION_FIELD_NUMBER: _ClassVar[int]
    text: str
    today: str
    lexicon_version: int
    def __init__(self, text: _Optional[str] = ..., today: _Optional[str] = ..., lexicon_version: _Optional[int] = ...) -> None: ...

class ExtractResponse(_message.Message):
    __slots__ = ("normalized", "entities", "fallback", "unmatched")
    NORMALIZED_FIELD_NUMBER: _ClassVar[int]
    ENTITIES_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_FIELD_NUMBER: _ClassVar[int]
    UNMATCHED_FIELD_NUMBER: _ClassVar[int]
    normalized: str
    entities: _containers.RepeatedCompositeFieldContainer[Entity]
    fallback: _containers.RepeatedCompositeFieldContainer[Span]
    unmatched: _containers.RepeatedCompositeFieldContainer[Span]
    def __init__(self, normalized: _Optional[str] = ..., entities: _Optional[_Iterable[_Union[Entity, _Mapping]]] = ..., fallback: _Optional[_Iterable[_Union[Span, _Mapping]]] = ..., unmatched: _Optional[_Iterable[_Union[Span, _Mapping]]] = ...) -> None: ...

class HybridHit(_message.Message):
    __slots__ = ("term_id", "score", "lexical", "has_vector_sim", "vector_sim")
    TERM_ID_FIELD_NUMBER: _ClassVar[int]
    SCORE_FIELD_NUMBER: _ClassVar[int]
    LEXICAL_FIELD_NUMBER: _ClassVar[int]
    HAS_VECTOR_SIM_FIELD_NUMBER: _ClassVar[int]
    VECTOR_SIM_FIELD_NUMBER: _ClassVar[int]
    term_id: int
    score: float
    lexical: bool
    has_vector_sim: bool
    vector_sim: float
    def __init__(self, term_id: _Optional[int] = ..., score: _Optional[float] = ..., lexical: _Optional[bool] = ..., has_vector_sim: _Optional[bool] = ..., vector_sim: _Optional[float] = ...) -> None: ...

class FallbackResult(_message.Message):
    __slots__ = ("span", "hits")
    SPAN_FIELD_NUMBER: _ClassVar[int]
    HITS_FIELD_NUMBER: _ClassVar[int]
    span: Span
    hits: _containers.RepeatedCompositeFieldContainer[HybridHit]
    def __init__(self, span: _Optional[_Union[Span, _Mapping]] = ..., hits: _Optional[_Iterable[_Union[HybridHit, _Mapping]]] = ...) -> None: ...

class RankRequest(_message.Message):
    __slots__ = ("entities", "fallback_results", "request_domain_ids", "lexicon_version")
    ENTITIES_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_RESULTS_FIELD_NUMBER: _ClassVar[int]
    REQUEST_DOMAIN_IDS_FIELD_NUMBER: _ClassVar[int]
    LEXICON_VERSION_FIELD_NUMBER: _ClassVar[int]
    entities: _containers.RepeatedCompositeFieldContainer[Entity]
    fallback_results: _containers.RepeatedCompositeFieldContainer[FallbackResult]
    request_domain_ids: _containers.RepeatedScalarFieldContainer[int]
    lexicon_version: int
    def __init__(self, entities: _Optional[_Iterable[_Union[Entity, _Mapping]]] = ..., fallback_results: _Optional[_Iterable[_Union[FallbackResult, _Mapping]]] = ..., request_domain_ids: _Optional[_Iterable[int]] = ..., lexicon_version: _Optional[int] = ...) -> None: ...

class RankResponse(_message.Message):
    __slots__ = ("entities", "unmatched")
    ENTITIES_FIELD_NUMBER: _ClassVar[int]
    UNMATCHED_FIELD_NUMBER: _ClassVar[int]
    entities: _containers.RepeatedCompositeFieldContainer[Entity]
    unmatched: _containers.RepeatedCompositeFieldContainer[Span]
    def __init__(self, entities: _Optional[_Iterable[_Union[Entity, _Mapping]]] = ..., unmatched: _Optional[_Iterable[_Union[Span, _Mapping]]] = ...) -> None: ...

class RerankDoc(_message.Message):
    __slots__ = ("id", "text")
    ID_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    id: int
    text: str
    def __init__(self, id: _Optional[int] = ..., text: _Optional[str] = ...) -> None: ...

class RerankRequest(_message.Message):
    __slots__ = ("query", "docs")
    QUERY_FIELD_NUMBER: _ClassVar[int]
    DOCS_FIELD_NUMBER: _ClassVar[int]
    query: str
    docs: _containers.RepeatedCompositeFieldContainer[RerankDoc]
    def __init__(self, query: _Optional[str] = ..., docs: _Optional[_Iterable[_Union[RerankDoc, _Mapping]]] = ...) -> None: ...

class RerankScore(_message.Message):
    __slots__ = ("id", "score")
    ID_FIELD_NUMBER: _ClassVar[int]
    SCORE_FIELD_NUMBER: _ClassVar[int]
    id: int
    score: float
    def __init__(self, id: _Optional[int] = ..., score: _Optional[float] = ...) -> None: ...

class RerankResponse(_message.Message):
    __slots__ = ("scores", "model")
    SCORES_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    scores: _containers.RepeatedCompositeFieldContainer[RerankScore]
    model: str
    def __init__(self, scores: _Optional[_Iterable[_Union[RerankScore, _Mapping]]] = ..., model: _Optional[str] = ...) -> None: ...

class StatusRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class StatusResponse(_message.Message):
    __slots__ = ("version", "lexicon_version", "lexicon_size", "embedding_model", "embedding_dim")
    VERSION_FIELD_NUMBER: _ClassVar[int]
    LEXICON_VERSION_FIELD_NUMBER: _ClassVar[int]
    LEXICON_SIZE_FIELD_NUMBER: _ClassVar[int]
    EMBEDDING_MODEL_FIELD_NUMBER: _ClassVar[int]
    EMBEDDING_DIM_FIELD_NUMBER: _ClassVar[int]
    version: str
    lexicon_version: int
    lexicon_size: int
    embedding_model: str
    embedding_dim: int
    def __init__(self, version: _Optional[str] = ..., lexicon_version: _Optional[int] = ..., lexicon_size: _Optional[int] = ..., embedding_model: _Optional[str] = ..., embedding_dim: _Optional[int] = ...) -> None: ...
