#!/bin/sh
# 驗收使用獨立容器、卷與回環 IdP，啟用連結只經管線交給測試程序。
set -eu
project="semnexus-auth-$$"

# ct 將所有命令限制在本次驗收環境，結束時一併回收測試帳號與憑據。
ct() {
    docker compose -p "$project" -f deploy/docker-compose.yml -f deploy/docker-compose.contract.yml \
        -f deploy/docker-compose.auth-test.yml "$@"
}

trap 'ct down -v --remove-orphans' EXIT
ct up -d --build --wait postgres engine service core gateway web oidc-fixture
ct exec -T core semnexus-admin-invite | ct exec -T oidc-fixture python tests/acceptance/check_accounts.py
if ct exec -T core semnexus-admin-invite > /dev/null 2>&1; then
    echo "已設定管理員仍可重新初始化" >&2
    exit 1
fi
ct exec -T core semnexus-admin-invite -recover | ct exec -T oidc-fixture python tests/acceptance/check_accounts.py --recover
