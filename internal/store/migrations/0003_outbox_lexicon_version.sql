-- 0003：outbox 增加詞典版本
-- 由原 Alembic 遷移以 offline 模式導出。

ALTER TABLE outbox ADD COLUMN lexicon_version BIGINT;
