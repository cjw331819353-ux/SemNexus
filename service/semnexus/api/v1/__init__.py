from fastapi import APIRouter

from semnexus.api.v1 import admin, bindings, datasources, domains, semantic, terms

router = APIRouter()
router.include_router(domains.router)
router.include_router(terms.router)
router.include_router(bindings.router)
router.include_router(datasources.router)
router.include_router(semantic.router)
router.include_router(admin.router)
