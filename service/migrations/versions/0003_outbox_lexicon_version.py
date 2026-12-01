"""Remember which committed lexicon snapshot covers a pending indexing event."""

from alembic import op

revision = "0003"
down_revision = "0002"
branch_labels = None
depends_on = None


def upgrade() -> None:
    """舊的待處理事件以 NULL 進入發布流程，已處理的事件仍由 processed_at 識別。"""
    op.execute("ALTER TABLE outbox ADD COLUMN lexicon_version BIGINT")


def downgrade() -> None:
    """移除 Go worker 專用的版本記錄，保留原有的待處理事件。"""
    op.execute("ALTER TABLE outbox DROP COLUMN lexicon_version")
