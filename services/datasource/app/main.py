from __future__ import annotations

from contextlib import asynccontextmanager
from datetime import datetime

from fastapi import FastAPI
from fastapi.responses import JSONResponse

from . import db
from .api_datasets import router as datasets_router
from .api_transfer import router as transfer_router
from .api_uploads import router as uploads_router
from .catalog import metadata_payload
from .config import load_settings
from .contract import contract_payload
from .ingestion import get_router
from .minute_collector import get_collector
from .provider.akshare_provider import MARKET_TZ
from .providers import registry

settings = load_settings()


@asynccontextmanager
async def lifespan(app: FastAPI):
    db.ensure_schema(settings)
    collector = get_collector(settings)
    if collector is not None:
        collector.start()
    try:
        yield
    finally:
        if collector is not None:
            collector.stop()


app = FastAPI(title="Datasource Service", version="0.1.0", lifespan=lifespan)
app.state.settings = settings
app.include_router(datasets_router)
app.include_router(transfer_router)
app.include_router(uploads_router)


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


@app.get("/metadata")
def metadata() -> dict:
    """Dataset/field/source display metadata owned by this service.

    The web UI reads labels and purposes from here (through the Go proxy)
    instead of keeping a local dictionary.
    """
    return metadata_payload()


@app.get("/capabilities")
def capabilities() -> dict:
    return {
        "sources": registry.names(),
        "matrix": registry.capability_matrix(),
    }


@app.get("/intraday")
def intraday() -> dict:
    """Intraday collector diagnostics: interval, last poll, source, spool."""
    collector = get_collector(settings)
    if collector is None:
        return {"enabled": False, "running": False}
    return collector.status()


@app.get("/intraday/snapshot")
def intraday_snapshot() -> dict:
    """In-progress minute bars for server-side live strategy evaluation."""
    collector = get_collector(settings)
    if collector is None:
        return {"date": "", "bars": []}
    return collector.snapshot()


@app.get("/memberships")
def memberships(date: str = "", limit: int = 6000) -> dict:
    """Security-pool membership intervals as they stood on ``date``.

    ``securities`` answers "who is in the pool now"; this answers "who was in it
    on 2024-06-03, and what were they called then" from the interval table.
    """
    from .memberships import as_of

    if not date:
        date = datetime.now(MARKET_TZ).date().isoformat()
    try:
        datetime.strptime(date, "%Y-%m-%d")
    except ValueError:
        return JSONResponse(
            status_code=400,
            content={"error": "date must be YYYY-MM-DD", "code": "invalid_params"},
        )
    limit = max(1, min(int(limit), 10000))
    rows = as_of(settings, date, limit)
    return {"date": date, "rows": rows, "total": len(rows)}


@app.get("/routing")
def routing() -> dict:
    """Diagnostics: source order per dataset, circuit-breaker state, throttle
    parameters, the current upstream rate-limit / backoff status, and the
    intraday collector state."""
    router = get_router(settings)
    order = {
        name: [p.name for p in router.ordered_sources(name)] for name in registry_dataset_names()
    }
    collector = get_collector(settings)
    return {
        "order": order,
        "breakers": router.breaker.snapshot(),
        "min_interval_seconds": router.rate_limiter.min_interval,
        "jitter_seconds": router.rate_limiter.jitter,
        "rate_limit": router.rate_limit_guard.snapshot(),
        "intraday": collector.status() if collector is not None else {"enabled": False},
    }


def registry_dataset_names() -> list[str]:
    from .provider.base import DATASETS

    return list(DATASETS)
