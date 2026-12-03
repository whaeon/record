from __future__ import annotations

from contextlib import asynccontextmanager

from fastapi import FastAPI

from . import db
from .api_datasets import router as datasets_router
from .config import load_settings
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


@app.get("/capabilities")
def capabilities() -> dict:
    return {
        "sources": registry.names(),
        "matrix": registry.capability_matrix(),
    }
