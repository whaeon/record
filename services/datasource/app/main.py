from __future__ import annotations

from contextlib import asynccontextmanager

from fastapi import FastAPI

from . import db
from .api_datasets import router as datasets_router
from .config import load_settings
from .contract import contract_payload
from .ingestion import get_router
from .providers import registry

settings = load_settings()


@asynccontextmanager
async def lifespan(app: FastAPI):
    db.ensure_schema(settings)
    yield


app = FastAPI(title="Datasource Service", version="0.1.0", lifespan=lifespan)
app.state.settings = settings
app.include_router(datasets_router)


@app.get("/healthz")
def healthz() -> dict:
    ok = db.check_database(settings)
    return {
        "status": "ok" if ok else "degraded",
        "database": "up" if ok else "down",
        "schema": settings.datasource_schema,
    }


@app.get("/contract")
def contract() -> dict:
    """Machine-readable dataset contract consumed by the Go scheduler.

    Single source of truth for the dataset list, schedule membership and the
    completeness policy; the scheduler must not duplicate these rules.
    """
    return {"datasets": contract_payload()}


@app.get("/capabilities")
def capabilities() -> dict:
    return {
        "sources": registry.names(),
        "matrix": registry.capability_matrix(),
    }


@app.get("/routing")
def routing() -> dict:
    """Diagnostics: source order per dataset, circuit-breaker state, throttle
    parameters and the current upstream rate-limit / backoff status."""
    router = get_router(settings)
    order = {
        name: [p.name for p in router.ordered_sources(name)] for name in registry_dataset_names()
    }
    return {
        "order": order,
        "breakers": router.breaker.snapshot(),
        "min_interval_seconds": router.rate_limiter.min_interval,
        "jitter_seconds": router.rate_limiter.jitter,
        "rate_limit": router.rate_limit_guard.snapshot(),
    }


def registry_dataset_names() -> list[str]:
    from .provider.base import DATASETS

    return list(DATASETS)
