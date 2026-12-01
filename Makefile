COMPOSE := docker compose -f deploy/docker-compose.yml
RUN_IN := $(COMPOSE) run --rm --no-deps -v $(CURDIR):/app service

.PHONY: help up down logs migrate seed test test-integration lint lock plugin mcp-stdio dev

help:
	@echo "make up               啟動 postgres + service + worker（docker）"
	@echo "make seed             寫入演示數據"
	@echo "make test             單元測試（容器內）"
	@echo "make test-integration 集成測試（需 postgres）"
	@echo "make lint             ruff + import-linter"
	@echo "make lock             生成 / 更新 uv.lock"
	@echo "make plugin           打包 Agent 插件到 dist/semnexus-plugin"
	@echo "make dev              本機 uv 啟動 API（需本機安裝 uv）"

up:
	$(COMPOSE) up -d --build postgres service worker

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f service worker

migrate:
	$(COMPOSE) run --rm service sh -c "cd service && alembic upgrade head"

seed:
	$(COMPOSE) run --rm -e SEMNEXUS_BASE_URL=http://service:8000/api/v1 -e SEMNEXUS_API_KEY=dev-admin-key \
		service python scripts/seed_demo.py

test:
	$(RUN_IN) sh -c "uv sync --all-packages --frozen -q && pytest service/tests/unit mcp/tests"

test-integration:
	$(COMPOSE) up -d postgres
	$(COMPOSE) run --rm -v $(CURDIR):/app \
		-e SEMNEXUS_TEST_DATABASE_URL=postgresql+psycopg://semnexus:semnexus@postgres:5432/semnexus_test \
		service sh -c "uv sync --all-packages --frozen -q && pytest service/tests/integration"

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

mcp-stdio:
	uv run semnexus-mcp --transport stdio

dev:
	cd service && uv run alembic upgrade head && uv run semnexus-api --reload
