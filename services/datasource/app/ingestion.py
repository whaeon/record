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
import logging
import threading
import time
from datetime import datetime, timedelta, timezone
from typing import Any

from psycopg import sql
from psycopg.rows import dict_row

from .catalog import READ_SPECS, SNAPSHOT_DATE, WRITE_SPECS, WriteSpec
from .config import Settings
from .contract import DATASET_CONTRACTS
from .db import connect
from .memberships import apply_diff, diff_memberships, open_memberships
from .provider import ProviderError, UnsupportedDataset
from .provider.base import FetchResult
from .providers import registry
from .routing import AllSourcesFailed, SourceRouter
from .write_lock import WRITE_LOCK

log = logging.getLogger("datasource.ingestion")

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

# Datasets whose upstream legitimately has no rows for some days (a day before
# its coverage window, or a genuinely empty list). Those days are recorded in
# the coverage ledger as ``no_data`` instead of failing the run, so a historical
# backfill can walk over uncovered days without being marked failed.
NO_DATA_DATASETS = frozenset({"limit_pool", "suspension"})

# Daily datasets must only be fetched after the session closes; a pre-close
# request makes the upstream return the previous trading day's payload, which
# would be stored under the requested date.
CLOSE_CHECK_DATASETS = frozenset({"daily_bars", "limit_pool", "limit_reason"})
MARKET_CLOSE_HOUR = 15
MARKET_CLOSE_MINUTE = 5


def _session_closed(day: str) -> bool:
    """True when the given trading day's session has already closed."""
    try:
        target = datetime.strptime(day[:10], "%Y-%m-%d").date()
    except ValueError:
        return True
    now = datetime.now(timezone(timedelta(hours=8)))
    today = now.date()
    if target > today:
        return False
    if target < today:
        return True
    return (now.hour, now.minute) >= (MARKET_CLOSE_HOUR, MARKET_CLOSE_MINUTE)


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

    Snapshots are dated by their collection day (one ledger row per snapshot
    run, so "how many stocks on date X" is answerable). Dated datasets use the
    run's ``date`` parameter. A range fetch without a single date is not
    attributed here (the backfill job records per-day rows when it lands).
    """
    spec = READ_SPECS.get(dataset)
    if spec is not None and spec.date_col is None:
        return datetime.now().date().isoformat()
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
    elif dataset == "securities":
        # Only the active universe counts; retired codes stay in the table for
        # history but are no longer part of "how many stocks today".
        query = sql.SQL(
            "SELECT count(*) FROM {} WHERE retired_date IS NULL"
        ).format(table)
        params = ()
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


def _coverage_count(conn: Any, settings: Settings, dataset: str, day: str) -> int:
    """How much of a dataset is present for a day, in the unit its contract means.

    Most datasets are counted in rows. ``minute_bars`` is counted in *codes*:
    a day with 5,000 rows can still be 20 codes of 240 bars, so counting rows
    would call a barely-started session complete.
    """
    if DATASET_CONTRACTS.get(dataset, None) and dataset == "minute_bars":
        spec = READ_SPECS[dataset]
        table = sql.Identifier(settings.datasource_schema, spec.table)
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL("SELECT count(DISTINCT code) FROM {} WHERE date = %s").format(table),
                (day,),
            )
            return int(cur.fetchone()[0])
    return _dataset_row_count(conn, settings, dataset, day)


def _completeness_floor(
    conn: Any, settings: Settings, dataset: str, day: str
) -> int:
    """Minimum canonical coverage for the day to count as collected."""
    contract = DATASET_CONTRACTS.get(dataset)
    if contract is None:
        return 0
    floor = int(contract.min_rows)
    if contract.coverage_of:
        reference = _coverage_count(conn, settings, contract.coverage_of, day)
        scaled = int(reference * float(contract.coverage_ratio))
        if scaled > floor:
            floor = scaled
    return floor


def _skip_if_complete(
    settings: Settings, dataset: str, params: dict[str, Any]
) -> dict[str, Any] | None:
    """Return a skip result when the day already holds complete canonical data.

    Runs before any upstream call, so a manual retry or a repeated click cannot
    re-download a complete day. Partial scopes (a code batch, a date range) are
    left to the run itself: "these five codes" is not "the day is complete".
    """
    spec = READ_SPECS.get(dataset)
    if spec is None:
        return None
    if params.get("codes") or params.get("code"):
        return None
    if params.get("start") and params.get("end") and not params.get("date"):
        return None
    if spec.date_col is None:
        # Snapshots have no "day" to be complete for: the question is whether the
        # universe was already refreshed today. One snapshot per day is enough;
        # tomorrow's run must still refresh, so this cannot use the row count.
        day = datetime.now().date().isoformat()
        with connect(settings) as conn:
            with conn.cursor() as cur:
                cur.execute(
                    sql.SQL(
                        "SELECT 1 FROM {}.dataset_days WHERE dataset=%s AND date=%s "
                        "AND status='success'"
                    ).format(sql.Identifier(settings.datasource_schema)),
                    (dataset, day),
                )
                if cur.fetchone() is None:
                    return None
                present = _coverage_count(conn, settings, dataset, day)
        return {
            "dataset": dataset,
            "run_id": 0,
            "rows_written": 0,
            "schema_version": 0,
            "elapsed_ms": 0,
            "skipped": "already_complete",
            "existing_rows": present,
            "meta": {"path": "precheck", "skipped": "snapshot_fresh", "rows": present},
        }
    day = params.get("date")
    if not day:
        return None
    day = str(day)
    with connect(settings) as conn:
        present = _coverage_count(conn, settings, dataset, day)
        floor = _completeness_floor(conn, settings, dataset, day)
    if floor <= 0 or present < floor:
        return None
    return {
        "dataset": dataset,
        "run_id": 0,
        "rows_written": 0,
        "schema_version": 0,
        "elapsed_ms": 0,
        "skipped": "already_complete",
        "existing_rows": present,
        "meta": {"path": "precheck", "skipped": "already_complete", "rows": present, "floor": floor},
    }


def _scope_where(
    spec: WriteSpec,
    params: dict[str, Any],
    date_col: str | None,
    *,
    alias: str = "",
) -> tuple[Any, list[Any]]:
    """WHERE fragment selecting the rows a force re-fetch is allowed to replace."""
    prefix = (alias + ".") if alias else ""
    clauses = []
    args: list[Any] = []
    date = params.get("date")
    if date and date_col:
        args.append(str(date))
        clauses.append(sql.SQL("{} = %s").format(sql.SQL(prefix + date_col)))
    codes = params.get("codes")
    if codes:
        args.append(list(codes))
        clauses.append(sql.SQL("{} = ANY(%s)").format(sql.SQL(prefix + "code")))
    elif params.get("code"):
        args.append(str(params["code"]))
        clauses.append(sql.SQL("{} = %s").format(sql.SQL(prefix + "code")))
    if not clauses:
        return sql.SQL("TRUE"), []
    return sql.SQL(" AND ").join(clauses), args


def _force_replace(
    settings: Settings,
    dataset: str,
    spec: WriteSpec,
    rows: list[dict[str, Any]],
    params: dict[str, Any],
) -> tuple[int, dict[str, int]]:
    """Replace the scoped rows with ``rows`` and report the diff.

    Only called for an explicit force re-fetch of a dated dataset, after the new
    payload passed validation. The old rows are deleted only here, in the same
    transaction that writes the new ones, and only inside the requested scope.
    """
    table = sql.Identifier(settings.datasource_schema, spec.table)
    keys = list(spec.conflict_keys)
    values = [c for c in spec.columns if c not in keys]
    date_col = READ_SPECS[dataset].date_col
    where, where_args = _scope_where(spec, params, date_col, alias="t")
    key_match = sql.SQL(" AND ").join(
        sql.SQL("n.{} = t.{}").format(sql.Identifier(k), sql.Identifier(k)) for k in keys
    )
    diff_sql = sql.SQL(
        """
        SELECT
          count(*) FILTER (WHERE o.{k1} IS NULL) AS added,
          count(*) FILTER (WHERE n.{k1} IS NULL) AS deleted,
          count(*) FILTER (
            WHERE o.{k1} IS NOT NULL AND n.{k1} IS NOT NULL
              AND ({o_vals}) IS DISTINCT FROM ({n_vals})
          ) AS updated
        FROM _force_new n
        FULL OUTER JOIN (SELECT * FROM {table} t WHERE {where}) o
          ON {on}
        """
    ).format(
        o_vals=sql.SQL(", ").join(sql.SQL("o.{}").format(sql.Identifier(c)) for c in values),
        n_vals=sql.SQL(", ").join(sql.SQL("n.{}").format(sql.Identifier(c)) for c in values),
        table=table,
        where=where,
        on=sql.SQL(" AND ").join(
            sql.SQL("o.{} = n.{}").format(sql.Identifier(k), sql.Identifier(k)) for k in keys
        ),
        k1=sql.Identifier(keys[0]),
    )
    insert_sql = sql.SQL("INSERT INTO _force_new ({}) VALUES ({})").format(
        sql.SQL(", ").join(sql.Identifier(c) for c in spec.columns),
        sql.SQL(", ").join(sql.Placeholder() for _ in spec.columns),
    )
    upsert_cols = list(spec.columns)
    if spec.has_fetched_at:
        upsert_cols.append("fetched_at")
    fetched_at = _now_iso()
    upsert = sql.SQL("INSERT INTO {table} ({cols}) VALUES ({vals}) ON CONFLICT ({conf}) DO UPDATE SET {sets}").format(
        table=table,
        cols=sql.SQL(", ").join(sql.Identifier(c) for c in upsert_cols),
        vals=sql.SQL(", ").join(sql.Placeholder() for _ in upsert_cols),
        conf=sql.SQL(", ").join(sql.Identifier(k) for k in keys),
        sets=sql.SQL(", ").join(
            sql.SQL("{}=EXCLUDED.{}").format(sql.Identifier(c), sql.Identifier(c))
            for c in upsert_cols
            if c not in keys
        ),
    )
    scoped = [tuple(row.get(c) for c in spec.columns) for row in rows]
    payload = [
        values + ((fetched_at,) if spec.has_fetched_at else ()) for values in scoped
    ]
    with connect(settings) as conn:
        with conn.transaction():
            with conn.cursor() as cur:
                # Copy only the write columns: LIKE would also require the
                # per-row fetched_at that this service fills at write time.
                cur.execute(
                    sql.SQL(
                        "CREATE TEMP TABLE _force_new ON COMMIT DROP AS "
                        "SELECT {cols} FROM {table} WITH NO DATA"
                    ).format(
                        cols=sql.SQL(", ").join(sql.Identifier(c) for c in spec.columns),
                        table=table,
                    )
                )
                if scoped:
                    cur.executemany(insert_sql, scoped)
                cur.execute(diff_sql, where_args)
                added, deleted, updated = (int(v or 0) for v in cur.fetchone())
                if payload:
                    cur.executemany(upsert, payload)
                cur.execute(
                    sql.SQL("DELETE FROM {table} t WHERE {where} AND NOT EXISTS (SELECT 1 FROM _force_new n WHERE {on})").format(
                        table=table, where=where, on=key_match
                    ),
                    where_args,
                )
    diff = {"added": added, "updated": updated, "deleted": deleted}
    return len(scoped), diff


def _upsert_dataset_days(
    settings: Settings,
    entries: list[tuple[str, str, str, int, str | None]],
) -> None:
    """Upsert coverage-ledger rows. Entries are (dataset, date, status, rows, error_code).

    Failures never downgrade an earlier success or no_data for the same day: the
    canonical rows / upstream coverage fact are still valid. They only refresh
    ``last_attempt_at`` and ``last_error_code`` so the failure stays visible. A
    later success upgrades a no_data day and recomputes ``rows`` from the stored
    data.
    """
    if not entries:
        return
    now = _now_iso()
    values = [
        (dataset, date, status, rows, error_code, now, now)
        for dataset, date, status, rows, error_code in entries
    ]
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.executemany(
                sql.SQL(
                    "INSERT INTO {schema}.dataset_days "
                    "(dataset, date, status, rows, last_error_code, fetched_at, last_attempt_at) "
                    "VALUES (%s, %s, %s, %s, %s, %s, %s) "
                    "ON CONFLICT (dataset, date) DO UPDATE SET "
                    "status = CASE "
                    "WHEN EXCLUDED.status = 'success' THEN 'success' "
                    "WHEN dataset_days.status = 'success' THEN 'success' "
                    "WHEN EXCLUDED.status = 'no_data' THEN 'no_data' "
                    "WHEN dataset_days.status = 'no_data' THEN 'no_data' "
                    "ELSE 'failed' END, "
                    # A success always wins; a no_data never erases an earlier
                    # success, so its rows/fetched_at are kept for that day. In
                    # every other overlap the incoming row is the better answer
                    # (no_data over failed clears the error, failed over no_data
                    # keeps no_data's rows at 0).
                    "rows = CASE "
                    "WHEN EXCLUDED.status = 'success' THEN EXCLUDED.rows "
                    "WHEN dataset_days.status = 'success' THEN dataset_days.rows "
                    "ELSE EXCLUDED.rows END, "
                    "last_error_code = CASE WHEN EXCLUDED.status IN ('success', 'no_data') "
                    "THEN NULL ELSE EXCLUDED.last_error_code END, "
                    # T-76: any new attempt clears the manual acknowledgement.
                    # A repeated failure reactivates the day; a success or
                    # no_data resolves it (the acknowledgement is irrelevant).
                    "acknowledged_at = NULL, "
                    "ack_note = NULL, "
                    "fetched_at = CASE "
                    "WHEN EXCLUDED.status = 'success' THEN EXCLUDED.fetched_at "
                    "WHEN dataset_days.status = 'success' THEN dataset_days.fetched_at "
                    "ELSE EXCLUDED.fetched_at END, "
                    "last_attempt_at = EXCLUDED.last_attempt_at"
                ).format(schema=sql.Identifier(settings.datasource_schema)),
                values,
            )


def _record_dated_range(
    settings: Settings, dataset: str, start: str, end: str
) -> None:
    """Write one success ledger row per day covered by a successful range fetch.

    Backfill units pass ``start``/``end`` (plus a code batch) instead of a single
    ``date``, so the regular per-day recorder is skipped. The stored row count is
    recomputed from the canonical table for every day in range, which makes
    repeated batches covering the same days accumulate to the real total. Days
    with no stored rows stay absent (still "missing"), and failures never call
    this, so an uncollected day is not marked failed.
    """
    spec = READ_SPECS.get(dataset)
    if spec is None or spec.date_col is None:
        return
    table = sql.Identifier(settings.datasource_schema, spec.table)
    date_col = sql.Identifier(spec.date_col)
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "SELECT {date_col}, count(*) FROM {table} "
                    "WHERE {date_col} >= %s AND {date_col} <= %s GROUP BY {date_col}"
                ).format(date_col=date_col, table=table),
                (start, end),
            )
            days = [(str(d), int(n)) for d, n in cur.fetchall()]
    if not days:
        return
    _upsert_dataset_days(
        settings, [(dataset, day, "success", rows, None) for day, rows in days]
    )


def _record_dataset_day(
    settings: Settings,
    dataset: str,
    date: str | None,
    *,
    status: str,
    error_code: str | None,
) -> None:
    """Upsert the coverage row for one dataset/day (see _upsert_dataset_days)."""
    if not date:
        return
    day_status = status if status in ("success", "no_data") else "failed"
    # Never open a ledger row for a weekend *dated* dataset: Saturday/Sunday are
    # never trading days, so a failed manual attempt must not leave a permanent
    # "failed" day on the health page. Snapshot datasets are exempt — their
    # ledger date is the collection day, and refreshing the universe on a
    # weekend is legitimate. Holiday weekdays are cleaned up by the main app's
    # ledger heal, which owns the trading calendar.
    spec = READ_SPECS.get(dataset)
    if spec is not None and spec.date_col is not None:
        try:
            if datetime.strptime(date, "%Y-%m-%d").weekday() >= 5:
                return
        except ValueError:
            pass
    rows = 0
    if day_status == "success":
        with connect(settings) as conn:
            rows = _dataset_row_count(conn, settings, dataset, date)
    _upsert_dataset_days(settings, [(dataset, date, day_status, rows, error_code)])


def _record_free_float_range(
    settings: Settings, start: str, end: str, rows: list[dict[str, Any]]
) -> None:
    """Record coverage for every day of a free_float change-point range fetch.

    A range fetch answers "all equity change points inside the window", so every
    day in [start, end] is collected; ``rows`` counts the change points that
    became effective on that day.
    """
    try:
        day = datetime.strptime(start, "%Y-%m-%d").date()
        stop = datetime.strptime(end, "%Y-%m-%d").date()
    except ValueError:
        return
    # Never claim coverage for days that have not happened yet.
    today = datetime.now().date()
    if stop > today:
        stop = today
    if day > stop:
        return
    counts: dict[str, int] = {}
    for row in rows:
        key = str(row.get("effective_date") or "")
        if key:
            counts[key] = counts.get(key, 0) + 1
    entries: list[tuple[str, str, str, int, str | None]] = []
    while day <= stop:
        iso = day.isoformat()
        entries.append(("free_float", iso, "success", counts.get(iso, 0), None))
        day += timedelta(days=1)
    _upsert_dataset_days(settings, entries)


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
    day_status: str | None = None,
    diff: dict[str, int] | None = None,
) -> None:
    attempts_json = json.dumps(attempts or [], ensure_ascii=False, default=str)
    diff_json = json.dumps(diff, ensure_ascii=False) if diff is not None else None
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "UPDATE {}.fetch_runs SET finished_at=%s, status=%s, rows_fetched=%s, "
                    "source=%s, attempts=%s, error_code=%s, error_detail=%s, raw_payload=%s, "
                    "diff_json=%s WHERE id=%s"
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
                    diff_json,
                    run_id,
                ),
            )
    _record_dataset_day(
        settings,
        dataset,
        day_date,
        status=day_status or status,
        error_code=error_code,
    )


def _all_security_codes(settings: Settings) -> list[str]:
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "SELECT code FROM {}.securities WHERE retired_date IS NULL ORDER BY code"
                ).format(sql.Identifier(settings.datasource_schema))
            )
            return [str(r[0]) for r in cur.fetchall()]


def _update_security_universe(
    settings: Settings, rows: list[dict[str, Any]], day: str
) -> None:
    """Record the snapshot universe for ``day``.

    Called only after a full snapshot passed validation, so a truncated or
    failed upstream response never mass-retires the universe. Codes present in
    the snapshot are marked seen (and un-retired if they come back); codes that
    were active but absent are marked retired, keeping the row for history.
    """
    codes = [str(r.get("code")) for r in rows if r.get("code")]
    if not codes:
        return
    schema = sql.Identifier(settings.datasource_schema)
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "UPDATE {}.securities SET last_seen_date=%s, retired_date=NULL, "
                    "first_seen_date=COALESCE(first_seen_date, %s) "
                    "WHERE code = ANY(%s)"
                ).format(schema),
                (day, day, codes),
            )
            cur.execute(
                sql.SQL(
                    "UPDATE {}.securities SET retired_date=%s "
                    "WHERE retired_date IS NULL AND NOT (code = ANY(%s))"
                ).format(schema),
                (day, codes),
            )
            # T-93: mirror the same snapshot into the interval table so any
            # historical date can be answered later. Only validated snapshots
            # reach here, so a truncated response cannot mass-close intervals.
            diff = diff_memberships(open_memberships(settings), rows, day)
            apply_diff(settings, diff, day, conn=conn)
            if diff.total:
                log.info(
                    "memberships %s: opened=%d closed=%d replaced=%d",
                    day,
                    len(diff.opened),
                    len(diff.closed),
                    len(diff.replaced),
                )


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
    *,
    allow_empty: bool = False,
) -> tuple[bool, str]:
    """Return (is_valid, reason). Rejects empty, all-zero and sharp-drop runs.

    ``suspension`` is the exception: "no suspended stocks that day" is a
    legitimate state, so an empty result is valid. ``allow_empty`` extends that
    to other explicitly-empty-capable runs (e.g. a bounded free_float
    change-point window with no changes).
    """
    if not rows:
        if allow_empty or dataset == "suspension":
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
    columns = list(spec.columns)
    if spec.has_fetched_at:
        columns.append("fetched_at")
    col_sql = sql.SQL(", ").join(sql.Identifier(c) for c in columns)
    placeholders = sql.SQL(", ").join(sql.Placeholder() for _ in columns)
    conflict = sql.SQL(", ").join(sql.Identifier(k) for k in spec.conflict_keys)
    update_cols = [c for c in spec.columns if c not in spec.conflict_keys]
    if spec.has_fetched_at:
        update_cols.append("fetched_at")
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
        tuple(row.get(c) for c in spec.columns)
        + ((fetched_at,) if spec.has_fetched_at else ())
        for row in rows
    ]
    if spec.table == "daily_bars":
        # Yearly partitions are created on demand so the first trading day of a
        # new year cannot fail with "no partition of relation found".
        from .partitions import ensure_partition_for_date

        for day in {str(row.get("date")) for row in rows if row.get("date")}:
            ensure_partition_for_date(settings, day)
    with WRITE_LOCK:
        with connect(settings) as conn:
            with conn.cursor() as cur:
                cur.executemany(query, values)
    return len(values)


def write_rows(settings: Settings, dataset: str, rows: list[dict[str, Any]]) -> int:
    """Idempotent upsert of canonical rows (used by the intraday collector).

    Same statement as a fetch run, without the run bookkeeping: a minute bar
    produced by aggregation is not an upstream fetch and must not create a
    ``fetch_runs`` row.
    """
    spec = WRITE_SPECS.get(dataset)
    if spec is None:
        raise KeyError(f"unknown dataset {dataset!r}")
    return _upsert(settings, spec, rows)


def record_day_rows(settings: Settings, dataset: str, day: str) -> None:
    """Refresh the ``dataset_days`` row count for one day from stored rows."""
    _record_dated_range(settings, dataset, day, day)


def record_days(settings: Settings, dataset: str, dates: list[str] | set[str]) -> None:
    """Refresh ``dataset_days`` for specific dates from the canonical table.

    Used after bulk imports (TDX upload) that write rows into a dated dataset
    without going through the per-day collection bookkeeping: the health page
    must report the same day count and row counts as the database. Only dates
    that actually hold canonical rows are marked success.
    """
    wanted = sorted({d for d in dates if d})
    if not wanted:
        return
    spec = READ_SPECS.get(dataset)
    if spec is None or spec.date_col is None:
        return
    table = sql.Identifier(settings.datasource_schema, spec.table)
    date_col = sql.Identifier(spec.date_col)
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL(
                    "SELECT {date_col}, count(*) FROM {table} "
                    "WHERE {date_col} = ANY(%s) GROUP BY {date_col}"
                ).format(date_col=date_col, table=table),
                (wanted,),
            )
            counts = [(str(day), int(n)) for day, n in cur.fetchall()]
    entries = [(dataset, day, "success", n, None) for day, n in counts if n > 0]
    _upsert_dataset_days(settings, entries)


# Number of fetch runs currently holding the upstream. The intraday loop yields
# while this is non-zero so the two never drive the same source at once.
_active_fetches = 0
_active_lock = threading.Lock()


def fetch_active() -> bool:
    with _active_lock:
        return _active_fetches > 0


def run_fetch(
    settings: Settings,
    dataset: str,
    params: dict[str, Any],
    *,
    source: str | None = None,
    force: bool = False,
) -> dict[str, Any]:
    """Public entry point: runs one fetch and marks the upstream as busy.

    ``force`` re-fetches even when the day already looks complete and replaces
    the stored rows with the new payload, reporting the diff. Without it, a
    complete day is skipped before any upstream request.
    """
    global _active_fetches
    with _active_lock:
        _active_fetches += 1
    try:
        return _run_fetch(settings, dataset, params, source=source, force=force)
    finally:
        with _active_lock:
            _active_fetches -= 1


def _run_fetch(
    settings: Settings,
    dataset: str,
    params: dict[str, Any],
    *,
    source: str | None = None,
    force: bool = False,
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
    if dataset in CLOSE_CHECK_DATASETS:
        day = params.get("date")
        if day and not _session_closed(str(day)):
            raise ProviderError(
                "not_ready",
                f"market session for {day} has not closed yet; retry after 15:05 Asia/Shanghai",
                dataset=dataset,
            )
    day_date = _dataset_day_date(dataset, params)
    if not force:
        skipped = _skip_if_complete(settings, dataset, params)
        if skipped is not None:
            return skipped
    router = get_router(settings)
    # Incremental daily_bars: only request codes still missing for the day.
    # Pinned-source debug runs and explicit code lists skip this. ``run_params``
    # stays stable for the run record / sharp-drop comparison; ``fetch_params``
    # carries the restricted code list to the provider.
    fetch_params = params
    incremental = False
    # A forced re-fetch must see the full day: restricting it to the codes that
    # are still missing would diff (and replace) only a fragment of the day.
    if dataset == "daily_bars" and source is None and not force:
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
            # out_of_range is a deterministic "the upstream has no rows for this
            # date/range", not an availability failure. Counting it would trip
            # the breaker during a historical backfill that deliberately walks
            # over uncovered days.
            if source is None and exc.code != "out_of_range":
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
        # A bounded free_float change-point window may legitimately hold no
        # changes, so an empty result is valid there too.
        bounded_ff_range = (
            dataset == "free_float"
            and not params.get("date")
            and bool(params.get("start") and params.get("end"))
        )
        # The sharp-drop heuristic is calibrated for whole-market snapshots and
        # is meaningless on a bounded change-point window, where a legitimate
        # count can be tiny, so skip it there as well.
        valid, reason = validate_rows(
            dataset,
            result.rows,
            None if incremental or bounded_ff_range else previous,
            allow_empty=bounded_ff_range,
        )
        force_whole_day = (
            force
            and READ_SPECS[dataset].date_col is not None
            and not spec.change_only
            and dataset not in ("minute_bars", "securities")
            and not fetch_params.get("codes")
            and not fetch_params.get("code")
            and bool(fetch_params.get("date"))
        )
        if valid and force_whole_day:
            # A forced re-fetch may only replace old data with a full payload.
            # A short upstream answer (partial outage, empty tail) must not
            # delete the rows already stored for the day.
            with connect(settings) as conn:
                floor = _completeness_floor(
                    conn, settings, dataset, str(fetch_params.get("date"))
                )
            if len(result.rows) < floor:
                valid = False
                reason = (
                    f"incomplete payload: {len(result.rows)} rows below the "
                    f"completeness floor {floor}"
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
        diff: dict[str, int] | None = None
        if (
            force
            and READ_SPECS[dataset].date_col is not None
            and not spec.change_only
            and dataset != "securities"
        ):
            # Explicit re-fetch: replace the scoped rows and report the change.
            written, diff = _force_replace(
                settings, dataset, spec, result.rows, params
            )
        else:
            written = _upsert(settings, spec, result.rows)
        if dataset == "securities":
            # Track the active universe and detect retirements for this day.
            _update_security_universe(
                settings, result.rows, day_date or datetime.now().date().isoformat()
            )
        # A range fetch (backfill batch) carries no single date, so attribute
        # the stored rows to every day it covers.
        if (
            dataset != "free_float"
            and not params.get("date")
            and params.get("start")
            and params.get("end")
        ):
            _record_dated_range(
                settings, dataset, str(params["start"]), str(params["end"])
            )
        if bounded_ff_range:
            # Attribute the change-point window to every day it covers so the
            # coverage ledger reflects the backfill instead of leaving the whole
            # range "never collected".
            _record_free_float_range(
                settings, str(params["start"]), str(params["end"]), result.rows
            )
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
            source=provider.name, attempts=attempts, raw_payload=result.raw, diff=diff,
        )
        response = {
            "dataset": dataset,
            "run_id": run_id,
            "rows_written": written,
            "schema_version": result.schema_version,
            "elapsed_ms": elapsed_ms,
            "meta": {**result.meta, "attempts": attempts},
        }
        if diff is not None:
            response["diff"] = diff
        return response

    # Every candidate failed or was invalid.
    real_attempts = [
        a for a in attempts if a.get("outcome") not in ("skipped", "restricted")
    ]
    only_out_of_range = bool(real_attempts) and all(
        a.get("code") == "out_of_range" for a in real_attempts
    )
    if only_out_of_range and dataset in NO_DATA_DATASETS:
        # The upstream genuinely does not cover this day (outside its retained
        # window / no announcement). That is "no data", not a failure: record it
        # in the ledger as no_data and let a historical backfill continue.
        _finish_run(
            settings, run_id, dataset, day_date, status="success", rows_fetched=0,
            attempts=attempts, day_status="no_data",
            raw_payload="\n".join(raw_chunks) or "no_data: upstream has no rows for this date",
        )
        return {
            "dataset": dataset,
            "run_id": run_id,
            "rows_written": 0,
            "schema_version": 0,
            "elapsed_ms": int((time.monotonic() - started) * 1000),
            "meta": {"no_data": True, "attempts": attempts},
        }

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
