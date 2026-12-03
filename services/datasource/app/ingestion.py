"""Collection orchestration: fetch -> validate -> idempotent write -> run record.

Flow for one dataset/params run:
1. Insert a ``fetch_runs`` row with status ``running``.
2. Call the provider registry (source selection lives there).
3. Validate the normalized rows (empty / all-zero / sharp drop => ``invalid``).
4. Only for valid rows, upsert into the canonical table (idempotent by PK).
5. Finalize ``fetch_runs`` with status / rows_fetched / error / raw summary.

A failed or invalid run never writes dataset rows, so the tables only ever hold
validated data.
"""

from __future__ import annotations

import json
import time
from datetime import datetime, timezone
from typing import Any

from psycopg import sql
from psycopg.rows import dict_row

from .catalog import WRITE_SPECS, WriteSpec
from .config import Settings
from .db import connect
from .provider import ProviderError
from .provider.base import FetchResult
from .providers import registry

# A run is invalid when its row count is below this fraction of the previous
# successful run for the same dataset+params (guards against partial upstream).
SHARP_DROP_RATIO = 0.5
RAW_PAYLOAD_LIMIT = 4000


def _now_iso() -> str:
    return datetime.now(timezone.utc).isoformat()


def _params_key(params: dict[str, Any]) -> str:
    return json.dumps(params, ensure_ascii=False, sort_keys=True)


def _summary(value: Any, limit: int = RAW_PAYLOAD_LIMIT) -> str:
    if value is None:
        return ""
    if not isinstance(value, str):
        try:
            value = json.dumps(value, ensure_ascii=False, default=str)
        except Exception:  # noqa: BLE001
            value = str(value)
    return value[:limit]


def _start_run(
    settings: Settings,
    dataset: str,
    params: dict[str, Any],
    source: str,
) -> int:
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "INSERT INTO {}.fetch_runs "
                    "(dataset, params, source, started_at, status, rows_fetched, request_summary) "
                    "VALUES (%s, %s, %s, %s, 'running', 0, %s) RETURNING id"
                ).format(sql.Identifier(settings.datasource_schema)),
                (
                    dataset,
                    _params_key(params),
                    source,
                    _now_iso(),
                    _summary(params),
                ),
            )
            return int(cur.fetchone()[0])


def _finish_run(
    settings: Settings,
    run_id: int,
    *,
    status: str,
    rows_fetched: int,
    error_code: str | None = None,
    error_detail: str | None = None,
    raw_payload: str | None = None,
) -> None:
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "UPDATE {}.fetch_runs SET finished_at=%s, status=%s, rows_fetched=%s, "
                    "error_code=%s, error_detail=%s, raw_payload=%s WHERE id=%s"
                ).format(sql.Identifier(settings.datasource_schema)),
                (
                    _now_iso(),
                    status,
                    rows_fetched,
                    error_code,
                    (error_detail or "")[:RAW_PAYLOAD_LIMIT] or None,
                    _summary(raw_payload) or None,
                    run_id,
                ),
            )


def _previous_success_count(
    settings: Settings, dataset: str, params: dict[str, Any]
) -> int | None:
    with connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(
                sql.SQL(
                    "SELECT rows_fetched FROM {}.fetch_runs "
                    "WHERE dataset=%s AND params=%s AND status='success' "
                    "ORDER BY id DESC LIMIT 1"
                ).format(sql.Identifier(settings.datasource_schema)),
                (dataset, _params_key(params)),
            )
            row = cur.fetchone()
            return int(row["rows_fetched"]) if row else None


def _numeric_values(rows: list[dict[str, Any]]) -> list[float]:
    vals: list[float] = []
    for row in rows:
        for key, value in row.items():
            if isinstance(value, bool):
                continue
            if isinstance(value, (int, float)):
                vals.append(float(value))
    return vals


def validate_rows(
    dataset: str,
    rows: list[dict[str, Any]],
    previous_count: int | None,
) -> tuple[bool, str]:
    """Return (is_valid, reason). Rejects empty, all-zero and sharp-drop runs."""
    if not rows:
        return False, "empty result set"

    numeric = _numeric_values(rows)
    if numeric and all(v == 0 for v in numeric):
        return False, "all numeric fields are zero"

    if previous_count is not None and previous_count > 0:
        if len(rows) < previous_count * SHARP_DROP_RATIO:
            return False, (
                f"row count dropped sharply: {len(rows)} < "
                f"{previous_count} * {SHARP_DROP_RATIO}"
            )
    return True, ""


def _upsert(settings: Settings, spec: WriteSpec, rows: list[dict[str, Any]]) -> int:
    if not rows:
        return 0
    fetched_at = _now_iso()
    columns = list(spec.columns) + ["fetched_at"]
    col_sql = sql.SQL(", ").join(sql.Identifier(c) for c in columns)
    placeholders = sql.SQL(", ").join(sql.Placeholder() for _ in columns)
    conflict = sql.SQL(", ").join(sql.Identifier(k) for k in spec.conflict_keys)
    update_cols = [c for c in spec.columns if c not in spec.conflict_keys] + ["fetched_at"]
    set_sql = sql.SQL(", ").join(
        sql.SQL("{}=EXCLUDED.{}").format(sql.Identifier(c), sql.Identifier(c))
        for c in update_cols
    )
    query = sql.SQL(
        "INSERT INTO {}.{} ({}) VALUES ({}) ON CONFLICT ({}) DO UPDATE SET {}"
    ).format(
        sql.Identifier(settings.datasource_schema),
        sql.Identifier(spec.table),
        col_sql,
        placeholders,
        conflict,
        set_sql,
    )

    values = [
        tuple(row.get(c) for c in spec.columns) + (fetched_at,)
        for row in rows
    ]
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.executemany(query, values)
    return len(values)


def run_fetch(
    settings: Settings,
    dataset: str,
    params: dict[str, Any],
    *,
    source: str | None = None,
) -> dict[str, Any]:
    """Execute one collection run. Returns a dataset-facing result summary.

    Raises ``ProviderError`` on upstream/param failure after recording it; the
    caller maps it to an HTTP error. Invalid data raises a ProviderError with
    code ``invalid_data`` (mapped to 502 by the API).
    """
    spec = WRITE_SPECS[dataset]
    run_id = _start_run(settings, dataset, params, source or "")
    started = time.monotonic()

    try:
        result: FetchResult = registry.fetch(dataset, params, source=source)
    except ProviderError as exc:
        _finish_run(
            settings,
            run_id,
            status="failed",
            rows_fetched=0,
            error_code=exc.code,
            error_detail=exc.message,
            raw_payload=exc.raw,
        )
        raise

    previous = _previous_success_count(settings, dataset, params)
    valid, reason = validate_rows(dataset, result.rows, previous)
    if not valid:
        _finish_run(
            settings,
            run_id,
            status="invalid",
            rows_fetched=0,
            error_code="invalid_data",
            error_detail=reason,
            raw_payload=result.raw,
        )
        raise ProviderError(
            "invalid_data",
            f"dataset {dataset!r} failed validation: {reason}",
            dataset=dataset,
        )

    written = _upsert(settings, spec, result.rows)
    elapsed_ms = int((time.monotonic() - started) * 1000)
    _finish_run(
        settings,
        run_id,
        status="success",
        rows_fetched=written,
        raw_payload=result.raw,
    )
    return {
        "dataset": dataset,
        "run_id": run_id,
        "rows_written": written,
        "schema_version": result.schema_version,
        "elapsed_ms": elapsed_ms,
        "meta": result.meta,
    }
