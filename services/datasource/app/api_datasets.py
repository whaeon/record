"""Dataset-facing API: read canonical datasets and trigger collection.

Routes are named by dataset only; no provider/source name is accepted or
returned. Source selection is internal (see registry). The ``source`` query
param exists solely for debugging and only when ``allow_pin_source`` is enabled.
"""

from __future__ import annotations

import asyncio
from typing import Any

from fastapi import APIRouter, Request
from fastapi.responses import JSONResponse

from .catalog import MAX_LIMIT, READ_SPECS
from .config import Settings, load_settings
from .contract import DATASET_CONTRACTS
from .ingestion import run_fetch
from .provider import ProviderError, UnsupportedDataset
from .provider.base import DATASETS, ParamSpec, validate_params
from .providers import registry
from .store import read_dataset

router = APIRouter(prefix="/datasets", tags=["datasets"])

# Serializes collection runs so we never hammer upstream concurrently.
_fetch_lock = asyncio.Lock()

_DATE_PATTERN_HINT = "YYYY-MM-DD"


def _error(status: int, code: str, message: str) -> JSONResponse:
    return JSONResponse(status_code=status, content={"error": message, "code": code})


def _provider_error_status(exc: ProviderError) -> int:
    if exc.code in ("unknown_dataset",):
        return 404
    if exc.code in ("invalid_params", "unknown_source"):
        return 400
    if exc.code == "unsupported_dataset":
        # The dataset exists but no source can serve it right now.
        return 503
    if exc.code == "invalid_data":
        # Upstream returned data that failed validation; nothing was written.
        return 502
    if exc.code == "all_sources_failed":
        # Every candidate source failed or was invalid; nothing was written.
        return 502
    if exc.code in ("out_of_range",):
        return 404
    if exc.code in ("rate_limited", "upstream_timeout", "upstream_error"):
        return 502
    return 500


def _settings(request: Request) -> Settings:
    settings = getattr(request.app.state, "settings", None)
    return settings or load_settings()


def _read_params() -> list[ParamSpec]:
    return [
        ParamSpec("date"),
        ParamSpec("start"),
        ParamSpec("end"),
        ParamSpec("code"),
        ParamSpec("codes"),
        ParamSpec("board"),
        ParamSpec("status"),
        ParamSpec("limit"),
        ParamSpec("offset"),
    ]


def _known_dataset(name: str) -> bool:
    return name in DATASETS


@router.get("")
def list_datasets() -> dict[str, Any]:
    matrix = registry.capability_matrix()
    datasets = []
    for name in DATASETS:
        entries = matrix.get(name, [])
        supported = any(e.get("supported") for e in entries)
        params: list[str] = sorted(
            {p for e in entries if e.get("supported") for p in e.get("params", [])}
        )
        datasets.append(
            {
                "name": name,
                "supported": supported,
                "fetch_params": params,
                "read_params": sorted(
                    _describe_read_params(name)
                ),
                "contract": DATASET_CONTRACTS[name].as_dict(),
            }
        )
    return {"datasets": datasets}


def _describe_read_params(name: str) -> list[str]:
    spec = READ_SPECS.get(name)
    if spec is None:
        return []
    params = ["limit", "offset"]
    if spec.date_col:
        params += ["date", "start", "end"]
    if spec.has_code:
        params += ["code", "codes"]
    params += list(spec.extra_eq)
    return params


@router.get("/{name}")
def get_dataset(
    name: str,
    request: Request,
    date: str | None = None,
    start: str | None = None,
    end: str | None = None,
    code: str | None = None,
    codes: str | None = None,
    board: str | None = None,
    status: str | None = None,
    limit: int = 200,
    offset: int = 0,
) -> Any:
    if not _known_dataset(name):
        return _error(404, "unknown_dataset", f"unknown dataset {name!r}")
    spec = READ_SPECS[name]

    filters: dict[str, Any] = {}
    if date:
        filters["date"] = date
    if start:
        filters["start"] = start
    if end:
        filters["end"] = end
    if code:
        filters["code"] = code
    if codes:
        filters["codes"] = [c.strip() for c in codes.split(",") if c.strip()]
    if board:
        filters["board"] = board
    if status:
        filters["status"] = status

    for key in ("date", "start", "end"):
        value = filters.get(key)
        if value and _invalid_date(value):
            return _error(400, "invalid_params", f"{key} must be {_DATE_PATTERN_HINT}")

    if limit < 1 or limit > MAX_LIMIT:
        return _error(400, "invalid_params", f"limit must be 1..{MAX_LIMIT}")
    if offset < 0:
        return _error(400, "invalid_params", "offset must be >= 0")

    result = read_dataset(_settings(request), name, spec, filters, limit, offset)
    result["dataset"] = name
    return result


def _invalid_date(value: str) -> bool:
    from datetime import datetime

    try:
        datetime.strptime(value, "%Y-%m-%d")
    except ValueError:
        return True
    return False


@router.post("/{name}/fetch")
async def fetch_dataset(name: str, request: Request) -> Any:
    if not _known_dataset(name):
        return _error(404, "unknown_dataset", f"unknown dataset {name!r}")

    try:
        body = await request.json()
    except Exception:  # noqa: BLE001
        body = None
    if body is None:
        body = {}
    if not isinstance(body, dict):
        return _error(400, "invalid_params", "body must be a JSON object")

    params = dict(body)

    # Explicit "re-fetch and replace": bypasses the completeness pre-check and
    # asks the run to diff and replace the scoped rows. Not a dataset parameter,
    # so it is taken out before contract validation.
    force = bool(params.pop("force", False))

    # Debug-only explicit source pinning; disabled unless configured.
    settings = _settings(request)
    pinned = None
    if "source" in params:
        if not getattr(settings, "allow_pin_source", False):
            return _error(
                400,
                "invalid_params",
                "explicit source is disabled; request by dataset only",
            )
        pinned = params.pop("source")

    # Validate against the dataset's param contract (source-agnostic).
    specs, spec_error = _fetch_param_specs(name)
    if spec_error is not None:
        return spec_error
    try:
        validate_params(specs, params)
    except ProviderError as exc:
        return _error(_provider_error_status(exc), exc.code, exc.message)

    try:
        async with _fetch_lock:
            result = await asyncio.to_thread(
                run_fetch, settings, name, params, source=pinned, force=force
            )
    except UnsupportedDataset as exc:
        return _error(503, exc.code, exc.message)
    except ProviderError as exc:
        return _error(_provider_error_status(exc), exc.code, exc.message)

    # Response intentionally omits the provider name; only dataset data + meta.
    return result


def _fetch_param_specs(name: str) -> tuple[list[ParamSpec], JSONResponse | None]:
    entries = registry.capability_matrix().get(name, [])
    supported = [e for e in entries if e.get("supported")]
    if not supported:
        return [], _error(503, "unsupported_dataset", f"no source serves {name!r}")
    # Union of params any source accepts; validation stays source-agnostic.
    names: set[str] = set()
    for e in supported:
        names.update(e.get("params", []))
    return [ParamSpec(p) for p in sorted(names)], None
