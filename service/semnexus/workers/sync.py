"""數據源同步命令行。

semnexus-sync dw_pg              # 同步指定數據源
semnexus-sync dw_pg --dry-run    # 只看差異
semnexus-sync --due              # 同步所有到期的數據源
semnexus-sync --watch            # Compose sync 進程，每分鐘檢查一次
"""

import argparse
import json
import logging
import sys
import time

from semnexus.app.binding_service import get_source
from semnexus.app.datasource_service import due_sources, run_out, sync_source
from semnexus.app.index_service import process_pending
from semnexus.config import get_settings
from semnexus.infra.db import get_sessionmaker

log = logging.getLogger("semnexus.sync")


def sync_due() -> int:
    """同步所有到期數據源，返回同步數量。"""
    Session = get_sessionmaker()
    n = 0
    with Session() as db:
        codes = [s.code for s in due_sources(db)]
    for code in codes:
        with Session() as db:
            run = sync_source(db, get_source(db, code), None)
            db.commit()
            log.info("scheduled sync %s: %s", code, run.status)
            n += 1
    return n


def main() -> None:
    """執行單次同步，或每分鐘檢查到期數據源並將索引事件留給 Go worker。"""
    p = argparse.ArgumentParser("semnexus-sync")
    p.add_argument("source", nargs="?")
    p.add_argument("--dry-run", action="store_true")
    p.add_argument("--due", action="store_true")
    p.add_argument("--watch", action="store_true", help="每分鐘同步已到期的數據源")
    a = p.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    if a.watch:
        while True:
            try:
                sync_due()
            except Exception:
                log.exception("scheduled sync failed")
            time.sleep(60)
    if a.due:
        print(f"synced {sync_due()} source(s)")
        return
    if not a.source:
        p.error("需要指定數據源 code 或 --due")
    with get_sessionmaker()() as db:
        s = get_source(db, a.source)
        run = sync_source(db, s, None, dry_run=a.dry_run)
        db.commit()
        if get_settings().index_sync:
            while process_pending(db):
                pass
        print(
            json.dumps(run_out(run, s.code).model_dump(mode="json"), ensure_ascii=False, indent=2)
        )
    sys.exit(0 if run.status == "success" else 1)


if __name__ == "__main__":
    main()
