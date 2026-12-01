"""索引 worker：輪詢 outbox，刷新檢索文檔與詞典版本。

semnexus-worker               # 常駐
semnexus-worker --once        # 處理完積壓後退出
semnexus-worker --reindex-all # 全量重建
"""

import argparse
import logging
import signal
import time

from semnexus.app.index_service import enqueue_all, process_pending
from semnexus.infra.db import get_sessionmaker
from semnexus.workers.sync import sync_due

log = logging.getLogger("semnexus.worker")


def main() -> None:
    parser = argparse.ArgumentParser("semnexus-worker")
    parser.add_argument("--once", action="store_true")
    parser.add_argument("--reindex-all", action="store_true")
    parser.add_argument("--interval", type=float, default=1.0)
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")

    stop = False

    def _stop(*_):
        nonlocal stop
        stop = True

    signal.signal(signal.SIGTERM, _stop)
    signal.signal(signal.SIGINT, _stop)

    Session = get_sessionmaker()
    if args.reindex_all:
        with Session() as db:
            log.info("enqueued %d terms", enqueue_all(db))

    last_sync_check = 0.0
    while not stop:
        # 每分鐘檢查一次到期的數據源同步（同步產生的 outbox 事件在下一輪被索引）
        if not args.once and time.monotonic() - last_sync_check >= 60:
            last_sync_check = time.monotonic()
            try:
                sync_due()
            except Exception:
                log.exception("scheduled sync failed")
        try:
            with Session() as db:
                n = process_pending(db)
        except Exception:
            log.exception("indexing failed")
            n = 0
        if args.once and n == 0:
            break
        if n == 0:
            time.sleep(args.interval)


if __name__ == "__main__":
    main()
