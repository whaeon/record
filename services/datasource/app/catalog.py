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
            "date",
            "code",
            "free_float_shares",
            "free_float_mktcap",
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
