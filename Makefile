.DEFAULT_GOAL := help
# Compose 以 deploy 為專案目錄；明確載入與 .env.example 同層的部署設定。
COMPOSE := docker compose $(if $(wildcard .env),--env-file .env) -f deploy/docker-compose.yml
# Python 工具（測試、lint、proto、演示數據）在語義引擎鏡像中運行
RUN_IN := $(COMPOSE) run --rm --no-deps -v $(CURDIR):/app engine

WEB_NODE := docker run --rm -v $(CURDIR)/web:/web -w /web node:22-bookworm-slim

.PHONY: go-gen go-check proto contract web-dev web-check help up down logs migrate seed test lint lock plugin mcp-stdio

.PHONY: admin-invite admin-reset auth-check

# 在操作員的終端顯示首名管理員的單次設定連結。
admin-invite:
	@$(COMPOSE) exec -T core semnexus-admin-invite

# 由可操作核心容器的部署人員替既有的本地 admin 換發重設密碼連結。
admin-reset:
	@$(COMPOSE) exec -T core semnexus-admin-invite -recover

help:
	@echo "make up               啟動全部服務（postgres / warehouse / migrate / engine / core / worker / sync / gateway / web）"
	@echo "make seed             寫入演示數據"
	@echo "make admin-invite     產生首名管理員 admin 的設定密碼連結（24 小時有效）"
	@echo "make admin-reset      替既有本地管理員 admin 換發密碼連結"
	@echo "make test             Python 引擎單元測試（Go 用 make go-check）"
	@echo "make lint             ruff + import-linter"
	@echo "make lock             生成 / 更新 uv.lock"
	@echo "make plugin           打包 Agent 插件到 dist/semnexus-plugin"
	@echo "make proto            從 proto/ 重新生成 Python gRPC 代碼（Go 用 make go-gen）"
	@echo "make go-gen           從 engine.proto 重新生成 Go gRPC 代碼"
	@echo "make go-check         Go 核心：gofmt + vet + 單元測試"
	@echo "make contract         驗收網關；CONTRACT_WAREHOUSE=oracle|starrocks 換測試數倉（默認 mysql）"
	@echo "make migrate          執行平台庫遷移（Go，semnexus-migrate）"
	@echo "make auth-check       驗證管理端帳號、權限與 OIDC 完整流程"
	@echo "make web-dev          前端熱更新開發 http://localhost:5173"
	@echo "make web-check        前端類型檢查 + 構建"

up:
	$(COMPOSE) up -d --build postgres warehouse migrate engine worker sync core gateway web
	$(COMPOSE) exec -T gateway nginx -s reload

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f gateway core engine worker sync

migrate:
	$(COMPOSE) run --rm migrate

seed:
	@$(COMPOSE) exec -T warehouse sh -c 'MYSQL_PWD="$$MYSQL_ROOT_PASSWORD" exec mysql -uroot' < scripts/demo/order_schema.sql
	@SEMNEXUS_API_KEY="$${SEMNEXUS_SEED_API_KEY:-dev-admin-key}" $(COMPOSE) run --rm -e SEMNEXUS_BASE_URL=http://gateway/api/v1 -e SEMNEXUS_API_KEY \
		engine python scripts/seed_demo.py

test:
	$(RUN_IN) sh -c "uv sync --all-packages --frozen -q && pytest engine/tests"

# 黑盒 HTTP 契約測試：起一套獨立的臨時環境（postgres + 遷移 + engine + Go 核心 + 網關），跑完即銷毀
CONTRACT_SERVICES := postgres engine worker core gateway
CONTRACT_BASE := http://gateway
CONTRACT_INTERNAL := http://core:8080
# 數據綁定用例的測試數倉：mysql（默認）| oracle | starrocks
CONTRACT_WAREHOUSE ?= mysql
ifeq ($(CONTRACT_WAREHOUSE),oracle)
CONTRACT_WH_SERVICE := wh-oracle
CONTRACT_WH_URL := oracle://system:semnexus@wh-oracle:1521/FREEPDB1
else ifeq ($(CONTRACT_WAREHOUSE),starrocks)
CONTRACT_WH_SERVICE := wh-starrocks
CONTRACT_WH_URL := starrocks://root@wh-starrocks:9030/
else
CONTRACT_WH_SERVICE := warehouse
CONTRACT_WH_URL := mysql://root:semnexus@warehouse:3306/
endif
CT := COMPOSE_PROFILES=$(CONTRACT_WAREHOUSE) SEMNEXUS_CONTRACT_WH_URL=$(CONTRACT_WH_URL) SEMNEXUS_CONTRACT_LEXICON_URL=$(CONTRACT_INTERNAL) docker compose -p semnexus-contract -f deploy/docker-compose.yml -f deploy/docker-compose.contract.yml

contract:
	$(CT) up -d --build --wait $(CONTRACT_SERVICES) $(CONTRACT_WH_SERVICE)
	$(CT) run --rm --no-deps -v $(CURDIR):/app \
		-e SEMNEXUS_CONTRACT_BASE_URL=$(CONTRACT_BASE) \
		-e SEMNEXUS_CONTRACT_WAREHOUSE_URL=$(CONTRACT_WH_URL) \
		-e SEMNEXUS_CONTRACT_INTERNAL_TOKEN=dev-internal-token \
		-e SEMNEXUS_CONTRACT_INTERNAL_URL=$(CONTRACT_INTERNAL) \
			engine sh -c "uv sync --all-packages --frozen -q && pytest tests/contract $(PYTEST_ARGS)"; \
	rc=$$?; $(CT) down -v; exit $$rc

lint:
	$(RUN_IN) sh -c "uv sync --all-packages --frozen -q && ruff check . && lint-imports"

lock:
	docker run --rm -v $(CURDIR):/app -w /app ghcr.io/astral-sh/uv:python3.12-bookworm-slim uv lock

plugin:
	rm -rf dist/semnexus-plugin && mkdir -p dist/semnexus-plugin
	cp -R plugin/.claude-plugin plugin/.mcp.json dist/semnexus-plugin/
	cp -R skills dist/semnexus-plugin/skills
	find dist/semnexus-plugin \( -name .DS_Store -o -name __pycache__ \) -prune -exec rm -rf {} +
	@echo "插件已生成：dist/semnexus-plugin"

# 本機以 stdio 方式運行 Go MCP（連宿主機網關），調試 Agent 接入用
mcp-stdio:
	docker run --rm -i -e SEMNEXUS_BASE_URL=$${SEMNEXUS_BASE_URL:-http://host.docker.internal:8000/api/v1} \
		-e SEMNEXUS_API_KEY=$${SEMNEXUS_API_KEY:-dev-reader-key} -e SEMNEXUS_DEFAULT_DOMAIN -e SEMNEXUS_MCP_DEFAULT_RELEASE \
		--entrypoint semnexus-mcp semnexus-core:dev

web-dev:
	$(COMPOSE) --profile dev up web-dev

web-check:
	$(WEB_NODE) sh -c "npm ci --no-audit --no-fund && npm run build"

# 從 engine.proto 生成 Python gRPC 代碼（Go 代碼在 M1 用 buf 生成到 gen/）
proto:
	$(RUN_IN) sh -c "uv sync --all-packages --frozen -q && python -m grpc_tools.protoc -I proto \
		--python_out=proto/python --grpc_python_out=proto/python --pyi_out=proto/python \
		proto/semnexus_proto/engine/v1/engine.proto"

auth-check:
	sh tests/acceptance/verify_accounts.sh

# ---------- Go 核心 ----------
GO := docker run --rm -e GOTOOLCHAIN=local -v $(CURDIR):/src -w /src -v semnexus-gomod:/go/pkg/mod -v semnexus-gobuild:/root/.cache/go-build golang:1.24.8

# 從 engine.proto 生成 Go gRPC 代碼到 gen/
go-gen:
	$(GO) sh -c "go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.6 && \
		go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1 && \
		go install github.com/bufbuild/buf/cmd/buf@v1.50.0 && cd proto && buf generate"

# 格式、靜態檢查、單元測試
go-check:
	$(GO) sh -c 'test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }; go vet ./cmd/... ./internal/... ./gen/... && go test ./cmd/... ./internal/... ./gen/...'
