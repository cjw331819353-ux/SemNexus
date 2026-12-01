# 一個鏡像承載 service / worker / mcp / engine，靠啟動命令區分
FROM ghcr.io/astral-sh/uv:python3.12-bookworm-slim

ENV UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_PROJECT_ENVIRONMENT=/opt/venv \
    PATH=/opt/venv/bin:$PATH \
    PYTHONUNBUFFERED=1

WORKDIR /app

# 先只拷貝依賴聲明，利用構建緩存
COPY pyproject.toml uv.lock ./
COPY service/pyproject.toml service/
COPY mcp/pyproject.toml mcp/
COPY sdk/pyproject.toml sdk/
COPY engine/pyproject.toml engine/
COPY proto/python/pyproject.toml proto/python/
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --frozen --all-packages --no-install-workspace

COPY . .
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --frozen --all-packages

# 預熱 jieba 詞典緩存
RUN python -c "import jieba; jieba.initialize()" 2>/dev/null || true

EXPOSE 8000 8001 50051
CMD ["semnexus-api"]
