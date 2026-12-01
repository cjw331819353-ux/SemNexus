import logging

from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from sqlalchemy.exc import IntegrityError

from semnexus import __version__
from semnexus.api import internal
from semnexus.api.v1 import router as v1_router
from semnexus.config import get_settings
from semnexus.domain.errors import AppError
from semnexus.infra.engine import get_engine

PROBLEM = "application/problem+json"


def _problem(status: int, title: str, detail: str, request: Request) -> JSONResponse:
    return JSONResponse(
        {
            "type": "about:blank",
            "title": title,
            "status": status,
            "detail": detail,
            "instance": str(request.url.path),
        },
        status_code=status,
        media_type=PROBLEM,
    )


def create_app() -> FastAPI:
    app = FastAPI(
        title="SemNexus",
        version=__version__,
        description="語義管理平台：業務域 / 主題域、術語與黑話管理、語義歸一化、混合檢索",
    )
    app.include_router(v1_router, prefix="/api/v1")
    app.include_router(internal.router)

    @app.get("/healthz", tags=["運維"])
    def healthz() -> dict:
        """存活檢查；同時報告智能語義引擎是否可達（引擎不可用不影響核心存活）。"""
        try:
            st = get_engine().status(timeout=0.5)
            engine = {
                "status": "ok",
                "lexicon_version": st.lexicon_version,
                "embedding_model": st.embedding_model,
            }
        except AppError as e:
            engine = {"status": "unavailable", "detail": e.detail}
        return {"status": "ok", "version": __version__, "engine": engine}

    @app.exception_handler(AppError)
    async def app_error(request: Request, exc: AppError):
        return _problem(exc.status, exc.title, exc.detail, request)

    @app.exception_handler(IntegrityError)
    async def integrity_error(request: Request, exc: IntegrityError):
        return _problem(409, "Conflict", str(exc.orig).split("\n")[0], request)

    return app


app = create_app()


def run() -> None:
    import argparse

    import uvicorn

    parser = argparse.ArgumentParser("semnexus-api")
    parser.add_argument("--reload", action="store_true")
    args = parser.parse_args()
    s = get_settings()
    logging.basicConfig(level=logging.INFO)
    uvicorn.run("semnexus.main:app", host=s.host, port=s.port, reload=args.reload)
