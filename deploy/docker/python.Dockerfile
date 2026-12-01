# Python 智能語義引擎（gRPC）鏡像；也用於運行 Python 測試、lint 與演示數據腳本
FROM ghcr.io/astral-sh/uv:python3.12-bookworm-slim

ENV UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_PROJECT_ENVIRONMENT=/opt/venv \
    PATH=/opt/venv/bin:$PATH \
    PYTHONUNBUFFERED=1

WORKDIR /app

# 先只拷貝依賴聲明，利用構建緩存
COPY pyproject.toml uv.lock ./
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

EXPOSE 50051
CMD ["semnexus-engine"]
