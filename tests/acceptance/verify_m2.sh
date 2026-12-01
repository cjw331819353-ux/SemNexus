#!/bin/sh
# 專用 Compose 項目不公開端口，停機演練與測試資料都在本次驗收的資料卷內。
set -eu
project="semnexus-m2-$$"
export SEMNEXUS_EMBEDDING_PROVIDER=hash SEMNEXUS_INDEX_SYNC=true

# ct 套用契約測試的端口與憑據設定，每次調用都指向同一個隨機隔離項目。
ct() {
    docker compose -p "$project" -f deploy/docker-compose.yml -f deploy/docker-compose.contract.yml "$@"
}

# check 在同一個 service 容器運行各階段，使 Python 基線結果能留到 Go 評分階段。
check() {
    ct exec -T service python tests/acceptance/check_m2.py "$1"
}

trap 'ct down -v --remove-orphans' EXIT
SEMNEXUS_CONTRACT_LEXICON_URL=http://service:8000 ct up -d --build --wait postgres engine service core gateway
ct exec -T -e SEMNEXUS_BASE_URL=http://gateway/api/v1 -e SEMNEXUS_API_KEY=dev-admin-key service python scripts/seed_demo.py
ct exec -T service semnexus-worker --reindex-all --once
check baseline
SEMNEXUS_CONTRACT_LEXICON_URL=http://core:8080 ct up -d --wait engine
ct run --rm --no-deps worker --reindex-all --once
check parity
if [ "$1" = verify-m2 ]; then
    ct stop engine
    check outage
    ct up -d --no-deps worker
    check pending
    ct start engine
    check recovery
fi
