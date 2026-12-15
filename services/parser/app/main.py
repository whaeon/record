from __future__ import annotations

import logging
from contextlib import asynccontextmanager
from typing import Any

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from starlette.concurrency import run_in_threadpool

from . import db, service
from .config import load_settings

settings = load_settings()
log = logging.getLogger("parser")


@asynccontextmanager
async def lifespan(app: FastAPI):
    service.ensure_schema(settings)
    yield


app = FastAPI(title="Parser Service", version="0.1.0", lifespan=lifespan)
app.state.settings = settings


def _error(status: int, code: str, message: str) -> JSONResponse:
    return JSONResponse(status_code=status, content={"error": message, "code": code})


@app.exception_handler(service.ParserServiceError)
async def parser_error_handler(_request: Request, exc: service.ParserServiceError) -> JSONResponse:
    return _error(exc.status, exc.code, exc.message)


@app.exception_handler(RequestValidationError)
async def validation_error_handler(_request: Request, exc: RequestValidationError) -> JSONResponse:
    return _error(400, "invalid_params", str(exc.errors()[:1]))


@app.exception_handler(Exception)
async def generic_error_handler(_request: Request, exc: Exception) -> JSONResponse:
    log.exception("parser service error")
    return _error(500, "internal", f"{type(exc).__name__}: {str(exc)[:200]}")


async def _body(request: Request) -> dict[str, Any]:
    try:
        body = await request.json()
    except Exception as exc:  # noqa: BLE001
        raise service.ParserServiceError(400, "invalid_params", "invalid JSON body") from exc
    if not isinstance(body, dict):
        raise service.ParserServiceError(400, "invalid_params", "body must be a JSON object")
    return body


@app.get("/healthz")
def healthz() -> Any:
    ok = db.check_database(settings)
    payload = {
        "status": "ok" if ok else "degraded",
        "database": "up" if ok else "down",
        "schema": settings.parser_schema,
    }
    if not ok:
        return JSONResponse(status_code=503, content=payload)
    return payload


@app.post("/parse")
async def parse(request: Request) -> Any:
    body = await _body(request)
    text = body.get("text")
    record = body.get("record", False)
    if not isinstance(record, bool):
        raise service.ParserServiceError(400, "invalid_params", "record must be a boolean")
    return await run_in_threadpool(service.parse_text, settings, text, record)


@app.get("/guide")
async def guide() -> Any:
    return await run_in_threadpool(service.guide, settings)


# ---- admin: grammar versions ----


@app.get("/admin/grammars")
async def list_grammars(status: str | None = None) -> Any:
    return await run_in_threadpool(service.list_grammars, settings, status)


@app.post("/admin/grammars")
async def create_grammar(request: Request) -> Any:
    body = await _body(request)
    note = body.get("note", "")
    if not isinstance(note, str):
        raise service.ParserServiceError(400, "invalid_params", "note must be a string")
    definition = body.get("definition") if "definition" in body else None
    return await run_in_threadpool(service.create_draft, settings, note, definition)


@app.get("/admin/grammars/{grammar_id}")
async def get_grammar(grammar_id: int) -> Any:
    return await run_in_threadpool(service.get_grammar, settings, grammar_id)


@app.put("/admin/grammars/{grammar_id}")
async def update_grammar(grammar_id: int, request: Request) -> Any:
    body = await _body(request)
    if "definition" not in body:
        raise service.ParserServiceError(400, "invalid_params", "definition is required")
    note = body.get("note")
    if note is not None and not isinstance(note, str):
        raise service.ParserServiceError(400, "invalid_params", "note must be a string")
    return await run_in_threadpool(service.update_draft, settings, grammar_id, body["definition"], note)


@app.delete("/admin/grammars/{grammar_id}")
async def delete_grammar(grammar_id: int) -> Any:
    return await run_in_threadpool(service.delete_draft, settings, grammar_id)


@app.post("/admin/grammars/{grammar_id}/validate")
async def validate_grammar(grammar_id: int, request: Request) -> Any:
    try:
        body = await request.json() if await request.body() else {}
    except Exception as exc:  # noqa: BLE001
        raise service.ParserServiceError(400, "invalid_params", "invalid JSON body") from exc
    if not isinstance(body, dict):
        raise service.ParserServiceError(400, "invalid_params", "body must be a JSON object")
    return await run_in_threadpool(service.validate_grammar, settings, grammar_id, body.get("field_contract"))


@app.post("/admin/grammars/{grammar_id}/test")
async def test_grammar(grammar_id: int, request: Request) -> Any:
    body = await _body(request)
    texts = body.get("texts")
    compare_active = bool(body.get("compare_active", False))
    return await run_in_threadpool(service.test_grammar, settings, grammar_id, texts, compare_active)


@app.post("/admin/grammars/{grammar_id}/publish")
async def publish_grammar(grammar_id: int, request: Request) -> Any:
    try:
        body = await request.json() if await request.body() else {}
    except Exception as exc:  # noqa: BLE001
        raise service.ParserServiceError(400, "invalid_params", "invalid JSON body") from exc
    if not isinstance(body, dict):
        raise service.ParserServiceError(400, "invalid_params", "body must be a JSON object")
    return await run_in_threadpool(service.publish_grammar, settings, grammar_id, body.get("field_contract"))


@app.post("/admin/grammars/{grammar_id}/activate")
async def activate_grammar(grammar_id: int, request: Request) -> Any:
    try:
        body = await request.json() if await request.body() else {}
    except Exception as exc:  # noqa: BLE001
        raise service.ParserServiceError(400, "invalid_params", "invalid JSON body") from exc
    if not isinstance(body, dict):
        raise service.ParserServiceError(400, "invalid_params", "body must be a JSON object")
    return await run_in_threadpool(service.activate_grammar, settings, grammar_id, body.get("field_contract"))


# ---- admin: unknown fragments ----


@app.get("/admin/unknowns")
async def list_unknowns(
    limit: int = 100,
    status: str | None = None,
    grammar_version: int | None = None,
    q: str | None = None,
) -> Any:
    return await run_in_threadpool(
        service.list_unknowns, settings, limit, status, grammar_version, q
    )


@app.post("/admin/unknowns/recheck")
async def recheck_unknowns(request: Request) -> Any:
    try:
        body = await request.json() if await request.body() else {}
    except Exception as exc:  # noqa: BLE001
        raise service.ParserServiceError(400, "invalid_params", "invalid JSON body") from exc
    if not isinstance(body, dict):
        raise service.ParserServiceError(400, "invalid_params", "body must be a JSON object")
    grammar_id = body.get("grammar_id")
    if grammar_id is not None and not isinstance(grammar_id, int):
        raise service.ParserServiceError(400, "invalid_params", "grammar_id must be an integer")
    apply = bool(body.get("apply", False))
    return await run_in_threadpool(service.recheck_unknowns, settings, grammar_id, apply)


@app.get("/admin/unknowns/{normalized}/samples")
async def unknown_samples(normalized: str, limit: int = 20) -> Any:
    return await run_in_threadpool(service.unknown_samples, settings, normalized, limit)


@app.post("/admin/unknowns/{normalized}/status")
async def set_unknown_status(normalized: str, request: Request) -> Any:
    body = await _body(request)
    return await run_in_threadpool(service.set_unknown_status, settings, normalized, body.get("status"))
