"""Canonical dataset read catalog.

Defines how each dataset is queried from the ``datasource`` schema: output
columns, the date column, sort order and allowed equality filters. Kept free of
any provider/source concept so the read API exposes datasets only.
"""

from __future__ import annotations

from dataclasses import dataclass

from .provider.base import DATASETS


@dataclass(frozen=True)
class ReadSpec:
    table: str
    columns: tuple[str, ...]
    date_col: str | None
    has_code: bool
    sort: tuple[str, ...]
    extra_eq: tuple[str, ...] = ()


READ_SPECS: dict[str, ReadSpec] = {
    "securities": ReadSpec(
        table="securities",
        columns=(
            "code",
            "name",
            "board",
            "list_date",
            "is_st",
            "schema_version",
            "fetched_at",
        ),
        date_col=None,
        has_code=True,
        sort=("code",),
        extra_eq=("board",),
    ),
    "daily_bars": ReadSpec(
        table="daily_bars",
        columns=(
            "date",
            "code",
            "open",
            "high",
            "low",
            "close",
            "pre_close",
            "pct_chg",
            "volume",
            "amount",
            "turnover",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
    ),
    "minute_bars": ReadSpec(
        table="minute_bars",
        columns=(
            "date",
            "ts",
            "code",
            "open",
            "high",
            "low",
            "close",
            "volume",
            "amount",
            "schema_version",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code", "ts"),
    ),
    "limit_pool": ReadSpec(
        table="limit_pool",
        columns=(
            "date",
            "code",
            "status",
            "limit_price",
            "close",
            "pct",
            "consecutive_count",
            "industry",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
        extra_eq=("status",),
    ),
    "limit_reason": ReadSpec(
        table="limit_reason",
        columns=(
            "date",
            "code",
            "status",
            "reason",
            "limit_type",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
        extra_eq=("status",),
    ),
    "free_float": ReadSpec(
        table="free_float",
        columns=(
            "effective_date",
            "code",
            "free_float_shares",
            "schema_version",
            "fetched_at",
        ),
        date_col="effective_date",
        has_code=True,
        sort=("code", "effective_date"),
    ),
    "suspension": ReadSpec(
        table="suspension",
        columns=(
            "date",
            "code",
            "name",
            "suspend_start",
            "suspend_end",
            "suspend_duration",
            "reason",
            "market",
            "resume_date",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
    ),
}

# Guard the catalog against drift from the canonical dataset list.
assert set(READ_SPECS) == set(DATASETS), "read catalog out of sync with DATASETS"

DEFAULT_LIMIT = 200
MAX_LIMIT = 5000

# Snapshot datasets have no date column, so their coverage ledger row uses this
# sentinel date. It keeps dataset_days keyed uniformly without inventing a real
# trade date.
SNAPSHOT_DATE = "1970-01-01"


@dataclass(frozen=True)
class WriteSpec:
    """How normalized rows are persisted for one dataset."""

    table: str
    columns: tuple[str, ...]
    conflict_keys: tuple[str, ...]
    # Change-only datasets (free_float change points) count only new/changed
    # rows so "no upstream change" is a successful 0-row run instead of
    # rewriting identical history every day.
    change_only: bool = False
    # High-volume datasets (minute_bars) omit the per-row fetched_at to keep the
    # row narrow; collection time lives in fetch_runs/spool instead.
    has_fetched_at: bool = True


# Columns must match schema.sql column order minus fetched_at (set at write time).
WRITE_SPECS: dict[str, WriteSpec] = {
    "securities": WriteSpec(
        table="securities",
        columns=(
            "code",
            "name",
            "board",
            "list_date",
            "is_st",
            "schema_version",
        ),
        conflict_keys=("code",),
    ),
    "daily_bars": WriteSpec(
        table="daily_bars",
        columns=(
            "date",
            "code",
            "open",
            "high",
            "low",
            "close",
            "pre_close",
            "pct_chg",
            "volume",
            "amount",
            "turnover",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "minute_bars": WriteSpec(
        table="minute_bars",
        columns=(
            "date",
            "ts",
            "code",
            "open",
            "high",
            "low",
            "close",
            "volume",
            "amount",
            "schema_version",
        ),
        conflict_keys=("code", "ts"),
        has_fetched_at=False,
    ),
    "limit_pool": WriteSpec(
        table="limit_pool",
        columns=(
            "date",
            "code",
            "status",
            "limit_price",
            "close",
            "pct",
            "consecutive_count",
            "industry",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "limit_reason": WriteSpec(
        table="limit_reason",
        columns=(
            "date",
            "code",
            "status",
            "reason",
            "limit_type",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "free_float": WriteSpec(
        table="free_float",
        columns=(
            "code",
            "effective_date",
            "free_float_shares",
            "schema_version",
        ),
        conflict_keys=("code", "effective_date"),
        change_only=True,
    ),
    "suspension": WriteSpec(
        table="suspension",
        columns=(
            "date",
            "code",
            "name",
            "suspend_start",
            "suspend_end",
            "suspend_duration",
            "reason",
            "market",
            "resume_date",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
}

assert set(WRITE_SPECS) == set(DATASETS), "write specs out of sync with DATASETS"
