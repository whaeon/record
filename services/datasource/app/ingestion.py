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

from .catalog import READ_SPECS, SNAPSHOT_DATE, WRITE_SPECS, WriteSpec
from .config import Settings
from .db import connect
from .provider import ProviderError, UnsupportedDataset
from .provider.base import FetchResult
from .providers import registry
from .routing import AllSourcesFailed, SourceRouter

_routers: dict[int, SourceRouter] = {}
_routers_lock = __import__("threading").Lock()


def get_router(settings: Settings) -> SourceRouter:
    """Return a process-wide router keyed by settings identity.

    Settings are immutable; keying on id keeps one breaker/rate-limiter per
    configured service instance.
    """
    key = id(settings)
    with _routers_lock:
        router = _routers.get(key)
        if router is None:
            router = SourceRouter(registry, settings)
            _routers[key] = router
        return router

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


def _dataset_day_date(dataset: str, params: dict[str, Any]) -> str | None:
    """Resolve the coverage-ledger date for one run.

    Snapshots use the sentinel date; dated datasets use the run's ``date``
    parameter. A range fetch without a single date is not attributed here (the
    backfill job records per-day rows when it lands).
    """
    spec = READ_SPECS.get(dataset)
    if spec is not None and spec.date_col is None:
        return SNAPSHOT_DATE
    date = params.get("date")
    if not date:
        return None
    return str(date)


def _dataset_row_count(
    conn: Any, settings: Settings, dataset: str, date: str
) -> int:
    """Count what is actually stored for this dataset/day.

    Using the real row count (instead of rows written by this run) keeps the
    ledger accurate for incremental daily_bars runs and for the ``all_present``
    short-circuit, where a success writes 0 rows but the day is fully covered.
    """
    spec = READ_SPECS.get(dataset)
    if spec is None:
        return 0
    table = sql.Identifier(settings.datasource_schema, spec.table)
    if dataset == "free_float":
        # Change-point model: the rows applicable to an as-of date are all
        # change points effective on/before it, not just that exact date.
        query = sql.SQL(
            "SELECT count(*) FROM {} WHERE effective_date <= %s"
        ).format(table)
        params: tuple[Any, ...] = (date,)
    elif spec.date_col is None:
        query = sql.SQL("SELECT count(*) FROM {}").format(table)
        params = ()
    else:
        query = sql.SQL("SELECT count(*) FROM {} WHERE {} = %s").format(
            table, sql.Identifier(spec.date_col)
        )
        params = (date,)
    with conn.cursor() as cur:
        cur.execute(query, params)
        return int(cur.fetchone()[0])


def _record_dataset_day(
    settings: Settings,
    dataset: str,
    date: str | None,
    *,
    status: str,
    error_code: str | None,
) -> None:
    """Upsert the daily coverage row for one dataset.

    A failed retry never downgrades an earlier success for the same day: the
    canonical rows are still there. It does refresh ``last_attempt_at`` and
    ``last_error_code`` so the failure stays visible. A later success clears the
    error and recomputes ``rows`` from the stored data.
    """
    if not date:
        return
    day_status = "success" if status == "success" else "failed"
    now = _now_iso()
    with connect(settings) as conn:
        rows = _dataset_row_count(conn, settings, dataset, date) if day_status == "success" else 0
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "INSERT INTO {schema}.dataset_days "
                    "(dataset, date, status, rows, last_error_code, fetched_at, last_attempt_at) "
                    "VALUES (%s, %s, %s, %s, %s, %s, %s) "
                    "ON CONFLICT (dataset, date) DO UPDATE SET "
                    "status = CASE WHEN EXCLUDED.status = 'success' THEN 'success' "
                    "ELSE dataset_days.status END, "
                    "rows = CASE WHEN EXCLUDED.status = 'success' THEN EXCLUDED.rows "
                    "ELSE dataset_days.rows END, "
                    "last_error_code = CASE WHEN EXCLUDED.status = 'success' THEN NULL "
                    "ELSE EXCLUDED.last_error_code END, "
                    "fetched_at = CASE WHEN EXCLUDED.status = 'success' THEN EXCLUDED.fetched_at "
                    "ELSE dataset_days.fetched_at END, "
                    "last_attempt_at = EXCLUDED.last_attempt_at"
                ).format(schema=sql.Identifier(settings.datasource_schema)),
                (
                    dataset,
                    date,
                    day_status,
                    rows,
                    error_code,
                    now,
                    now,
                ),
            )


def _finish_run(
    settings: Settings,
    run_id: int,
    dataset: str,
    day_date: str | None,
    *,
    status: str,
    rows_fetched: int,
    source: str = "",
    attempts: list[dict] | None = None,
    error_code: str | None = None,
    error_detail: str | None = None,
    raw_payload: str | None = None,
) -> None:
    attempts_json = json.dumps(attempts or [], ensure_ascii=False, default=str)
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "UPDATE {}.fetch_runs SET finished_at=%s, status=%s, rows_fetched=%s, "
                    "source=%s, attempts=%s, error_code=%s, error_detail=%s, raw_payload=%s "
                    "WHERE id=%s"
                ).format(sql.Identifier(settings.datasource_schema)),
                (
                    _now_iso(),
                    status,
                    rows_fetched,
                    source,
                    attempts_json,
                    error_code,
                    (error_detail or "")[:RAW_PAYLOAD_LIMIT] or None,
                    _summary(raw_payload) or None,
                    run_id,
                ),
            )
    _record_dataset_day(
        settings,
        dataset,
        day_date,
        status=status,
        error_code=error_code,
    )


def _all_security_codes(settings: Settings) -> list[str]:
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL("SELECT code FROM {}.securities ORDER BY code").format(
                    sql.Identifier(settings.datasource_schema)
                )
            )
            return [str(r[0]) for r in cur.fetchall()]


def _daily_bar_codes_present(settings: Settings, date: str) -> set[str]:
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL("SELECT code FROM {}.daily_bars WHERE date=%s").format(
                    sql.Identifier(settings.datasource_schema)
                ),
                (date,),
            )
            return {str(r[0]) for r in cur.fetchall()}


def _incremental_daily_bars_params(
    settings: Settings, params: dict[str, Any]
) -> tuple[dict[str, Any], bool]:
    """Restrict a single-day daily_bars fetch to codes still missing for that
    date. Returns (params, all_present). ``all_present`` short-circuits the run
    when every security already has a bar for the day (repeat calls are cheap).

    Only applies to single-day fetches without an explicit ``codes`` list; range
    fetches and explicit code lists are left untouched.
    """
    date = params.get("date")
    start = params.get("start") or date
    end = params.get("end") or date
    if not date or start != end or params.get("codes") is not None:
        return params, False
    all_codes = _all_security_codes(settings)
    if not all_codes:
        # No securities snapshot yet; let the provider fetch the full market.
        return params, False
    present = _daily_bar_codes_present(settings, str(date))
    missing = [c for c in all_codes if c not in present]
    if not missing:
        return params, True
    new_params = dict(params)
    new_params["codes"] = missing
    return new_params, False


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
    """Return (is_valid, reason). Rejects empty, all-zero and sharp-drop runs.

    ``suspension`` is the exception: "no suspended stocks that day" is a
    legitimate state, so an empty result is valid.
    """
    if not rows:
        if dataset == "suspension":
            return True, ""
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


def _only_changed_rows(
    settings: Settings, spec: WriteSpec, rows: list[dict[str, Any]]
) -> list[dict[str, Any]]:
    """Keep rows whose key is new or whose data columns changed.

    Used by change-only datasets (free_float change points): re-fetching the
    same history is a no-op, so a day without upstream changes writes 0 rows
    while still being a successful run.
    """
    key_cols = list(spec.conflict_keys)
    value_cols = [
        c for c in spec.columns if c not in spec.conflict_keys and c != "schema_version"
    ]
    table = sql.Identifier(settings.datasource_schema, spec.table)
    select_cols = key_cols + value_cols
    query = sql.SQL("SELECT {} FROM {}").format(
        sql.SQL(", ").join(sql.Identifier(c) for c in select_cols), table
    )
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(query)
            existing = {
                tuple(row[: len(key_cols)]): tuple(row[len(key_cols):])
                for row in cur.fetchall()
            }
    changed: list[dict[str, Any]] = []
    for row in rows:
        key = tuple(row.get(c) for c in key_cols)
        value = tuple(row.get(c) for c in value_cols)
        if existing.get(key) != value:
            changed.append(row)
    return changed


def _upsert(settings: Settings, spec: WriteSpec, rows: list[dict[str, Any]]) -> int:
    if not rows:
        return 0
    if spec.change_only:
        rows = _only_changed_rows(settings, spec, rows)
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
    """Execute one collection run with multi-source fallback.

    Walks the ordered, breaker-filtered source chain. Each attempt is recorded;
    the first source that produces valid data wins and is written. A failed or
    invalid attempt trips that source's circuit and we try the next source.

    Raises ``ProviderError`` (incl. ``all_sources_failed``) after recording it;
    the caller maps it to an HTTP error. Invalid data that no source can beat
    raises ``invalid_data`` (mapped to 502).
    """
    spec = WRITE_SPECS[dataset]
    day_date = _dataset_day_date(dataset, params)
    router = get_router(settings)
    # Incremental daily_bars: only request codes still missing for the day.
    # Pinned-source debug runs and explicit code lists skip this. ``run_params``
    # stays stable for the run record / sharp-drop comparison; ``fetch_params``
    # carries the restricted code list to the provider.
    fetch_params = params
    incremental = False
    if dataset == "daily_bars" and source is None:
        fetch_params, all_present = _incremental_daily_bars_params(settings, params)
        incremental = fetch_params is not params
        if all_present:
            run_id = _start_run(settings, dataset, params, "")
            _finish_run(
                settings, run_id, dataset, day_date, status="success", rows_fetched=0,
                attempts=[{"source": "incremental", "outcome": "skipped", "code": "all_present"}],
                raw_payload="all codes already present for the day",
            )
            return {
                "dataset": dataset,
                "run_id": run_id,
                "rows_written": 0,
                "schema_version": 0,
                "elapsed_ms": 0,
                "meta": {"path": "incremental", "skipped": "all_present", "attempts": []},
            }

    run_id = _start_run(settings, dataset, params, source or "")
    started = time.monotonic()
    attempts: list[dict[str, Any]] = []
    if incremental:
        attempts.append(
            {
                "source": "incremental",
                "outcome": "restricted",
                "code": "missing_codes",
                "detail": f"{len(fetch_params.get('codes', []))} codes missing for {params.get('date')}",
            }
        )

    # A debug-pinned source bypasses routing and the breaker chain.
    if source is not None:
        chain = [registry.get(source)] if registry.get(source) else []
        if not chain:
            _finish_run(
                settings, run_id, dataset, day_date, status="failed", rows_fetched=0,
                error_code="unknown_source", error_detail=f"unknown source {source!r}",
                attempts=attempts,
            )
            raise ProviderError(
                "unknown_source", f"unknown source {source!r}", dataset=dataset, source=source
            )
    else:
        all_ordered = router.ordered_sources(dataset)
        if not all_ordered:
            _finish_run(
                settings, run_id, dataset, day_date, status="failed", rows_fetched=0,
                error_code="unsupported_dataset",
                error_detail=f"no source serves {dataset!r}", attempts=attempts,
            )
            raise UnsupportedDataset(dataset)
        chain = router.candidates(dataset)
        # Record circuit-open sources as skipped attempts for traceability.
        open_names = {p.name for p in all_ordered} - {p.name for p in chain}
        for name in sorted(open_names):
            attempts.append({"source": name, "outcome": "skipped", "code": "circuit_open"})
        if not chain:
            _finish_run(
                settings, run_id, dataset, day_date, status="failed", rows_fetched=0,
                error_code="all_sources_failed",
                error_detail="all sources are circuit-open (cooling down)",
                attempts=attempts,
            )
            raise AllSourcesFailed(dataset, attempts)

    previous = _previous_success_count(settings, dataset, params)
    last_error: ProviderError | None = None
    raw_chunks: list[str] = []

    for provider in chain:
        if source is None:
            router.rate_limiter.wait()
        attempt_started = time.monotonic()
        try:
            result: FetchResult = provider.fetch(dataset, fetch_params)
        except ProviderError as exc:
            # Rate limited: persist rows collected before the limit, trip the
            # backoff guard, abort the round (no hard retry). The next round
            # continues from the remaining codes.
            if exc.code == "rate_limited":
                if source is None:
                    router.rate_limit_guard.trip()
                partial = getattr(exc, "partial_rows", None) or []
                written = _upsert(settings, spec, partial) if partial else 0
                attempts.append(
                    {
                        "source": provider.name,
                        "outcome": "rate_limited",
                        "code": exc.code,
                        "rows": written,
                        "elapsed_ms": int((time.monotonic() - attempt_started) * 1000),
                    }
                )
                backoff = router.rate_limit_guard.remaining_seconds()
                _finish_run(
                    settings, run_id, dataset, day_date, status="failed", rows_fetched=written,
                    source=provider.name, attempts=attempts,
                    error_code="rate_limited",
                    error_detail=(
                        f"upstream rate limited; {written} rows kept, "
                        f"backoff {backoff:.1f}s"
                    ),
                    raw_payload="\n".join(raw_chunks + ([exc.raw] if exc.raw else [])),
                )
                raise ProviderError(
                    "rate_limited",
                    f"upstream rate limited; {written} rows kept, backoff {backoff:.1f}s",
                    dataset=dataset,
                    source=provider.name,
                )
            if source is None:
                router.breaker.record_failure(provider.name)
            attempts.append(
                {
                    "source": provider.name,
                    "outcome": "failed",
                    "code": exc.code,
                    "elapsed_ms": int((time.monotonic() - attempt_started) * 1000),
                }
            )
            if exc.raw:
                raw_chunks.append(exc.raw)
            last_error = exc
            continue

        # Incremental runs only fetch the missing subset, so a sharp-drop check
        # against the last full run would falsely reject them. Skip it there.
        valid, reason = validate_rows(
            dataset, result.rows, None if incremental else previous
        )
        if not valid:
            if source is None:
                router.breaker.record_failure(provider.name)
            attempts.append(
                {
                    "source": provider.name,
                    "outcome": "invalid",
                    "code": "invalid_data",
                    "detail": reason,
                    "elapsed_ms": int((time.monotonic() - attempt_started) * 1000),
                }
            )
            if result.raw:
                raw_chunks.append(result.raw)
            last_error = ProviderError(
                "invalid_data",
                f"dataset {dataset!r} failed validation: {reason}",
                dataset=dataset,
                source=provider.name,
            )
            continue

        # Valid: write and win.
        if source is None:
            router.breaker.record_success(provider.name)
            router.rate_limit_guard.record_success()
        written = _upsert(settings, spec, result.rows)
        elapsed_ms = int((time.monotonic() - started) * 1000)
        attempts.append(
            {
                "source": provider.name,
                "outcome": "success",
                "rows": len(result.rows),
                "elapsed_ms": int((time.monotonic() - attempt_started) * 1000),
            }
        )
        _finish_run(
            settings, run_id, dataset, day_date, status="success", rows_fetched=written,
            source=provider.name, attempts=attempts, raw_payload=result.raw,
        )
        return {
            "dataset": dataset,
            "run_id": run_id,
            "rows_written": written,
            "schema_version": result.schema_version,
            "elapsed_ms": elapsed_ms,
            "meta": {**result.meta, "attempts": attempts},
        }

    # Every candidate failed or was invalid.
    final_code = "all_sources_failed" if source is None else (last_error.code if last_error else "upstream_error")
    _finish_run(
        settings, run_id, dataset, day_date, status="failed", rows_fetched=0,
        error_code=final_code,
        error_detail=last_error.message if last_error else "all sources failed",
        attempts=attempts,
        raw_payload="\n".join(raw_chunks),
    )
    if source is not None and last_error is not None:
        raise last_error
    raise AllSourcesFailed(dataset, attempts)
