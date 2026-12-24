"""Machine-readable dataset contract.

This is the single source of truth for *which* canonical datasets exist, whether
they join the post-close schedule, and how "complete for a day" is judged. The
Go scheduler reads it over ``GET /contract`` instead of hard-coding a dataset
list or completeness switch, so adding a dataset cannot silently skip
collection.

Keep this file in sync with ``docs/DATASETS.md``; the assertion below (and the
catalog assertions) fail fast if a canonical dataset is missing a contract.
"""

from __future__ import annotations

from dataclasses import dataclass

from .catalog import DATASET_DISPLAY, READ_SPECS, WRITE_SPECS
from .provider.base import DATASETS


@dataclass(frozen=True)
class DatasetContract:
    """Collection policy for one canonical dataset.

    ``min_rows`` is the absolute row floor for a day. ``coverage_of`` adds a
    relative floor: rows must also cover ``coverage_ratio`` of the named
    dataset's rows (e.g. daily_bars covers 90% of securities). ``empty_ok``
    marks an empty result as a legitimate state, but only when a successful
    collection record exists for that day -- "never collected" is not complete.
    """

    name: str
    default_scheduled: bool
    min_rows: int
    coverage_of: str | None = None
    coverage_ratio: float = 1.0
    empty_ok: bool = False
    supports_range: bool = False
    backfillable: bool = False
    snapshot: bool = False
    # Collection/storage shape (T-120). Go reads these instead of hard-coding
    # dataset names for scheduling, backfill units, ledger healing and read
    # semantics. Table/date_col/has_fetched_at are derived from READ/WRITE specs.
    row_scope: str = "date"  # date | as_of | snapshot_active
    coverage_unit: str = "rows"  # rows | codes
    close_check: bool = False
    no_data_on_out_of_range: bool = False
    accept_empty_rows: bool = False
    backfill_unit: str = "day"  # day | trading_day | code_batch | range
    ledger_source: bool = True
    min_schema_version: int = 0
    auto_backfill: bool = True

    def as_dict(self) -> dict:
        read = READ_SPECS[self.name]
        write = WRITE_SPECS[self.name]
        return {
            "name": self.name,
            "purpose": DATASET_DISPLAY[self.name].purpose,
            "default_scheduled": self.default_scheduled,
            "min_rows": self.min_rows,
            "coverage_of": self.coverage_of,
            "coverage_ratio": self.coverage_ratio,
            "empty_ok": self.empty_ok,
            "supports_range": self.supports_range,
            "backfillable": self.backfillable,
            "snapshot": self.snapshot,
            "table": read.table,
            "date_col": read.date_col,
            "has_fetched_at": write.has_fetched_at,
            "row_scope": self.row_scope,
            "coverage_unit": self.coverage_unit,
            "close_check": self.close_check,
            "no_data_on_out_of_range": self.no_data_on_out_of_range,
            "accept_empty_rows": self.accept_empty_rows,
            "backfill_unit": self.backfill_unit,
            "ledger_source": self.ledger_source,
            "min_schema_version": self.min_schema_version,
            "auto_backfill": self.auto_backfill,
        }


DATASET_CONTRACTS: dict[str, DatasetContract] = {
    "securities": DatasetContract(
        name="securities",
        default_scheduled=True,
        min_rows=500,
        snapshot=True,
        row_scope="snapshot_active",
        ledger_source=False,
        auto_backfill=False,
    ),
    "daily_bars": DatasetContract(
        name="daily_bars",
        default_scheduled=True,
        min_rows=500,
        coverage_of="securities",
        coverage_ratio=0.9,
        supports_range=True,
        backfillable=True,
        close_check=True,
        backfill_unit="code_batch",
    ),
    "corporate_actions": DatasetContract(
        name="corporate_actions",
        # Sparse ex-dividend/ex-rights events, fetched per code batch and
        # filtered by ex-date in the requested range.
        default_scheduled=False,
        min_rows=0,
        empty_ok=True,
        supports_range=True,
        backfillable=True,
        accept_empty_rows=True,
        backfill_unit="code_batch",
        auto_backfill=False,
    ),
    "minute_bars": DatasetContract(
        name="minute_bars",
        # Collected by the datasource service's intraday loop, not the
        # post-close scheduler; coverage is still tracked in dataset_days.
        default_scheduled=False,
        min_rows=500,
        coverage_of="securities",
        coverage_ratio=0.9,
        supports_range=True,
        backfillable=True,
        coverage_unit="codes",
        auto_backfill=False,
    ),
    "limit_pool": DatasetContract(
        name="limit_pool",
        default_scheduled=True,
        min_rows=1,
        backfillable=True,
        close_check=True,
        no_data_on_out_of_range=True,
        backfill_unit="trading_day",
        min_schema_version=3,
    ),
    "limit_reason": DatasetContract(
        name="limit_reason",
        default_scheduled=True,
        min_rows=0,
        empty_ok=True,
        backfillable=True,
        close_check=True,
        backfill_unit="trading_day",
    ),
    "free_float": DatasetContract(
        name="free_float",
        default_scheduled=True,
        min_rows=500,
        backfillable=True,
        row_scope="as_of",
        backfill_unit="range",
        ledger_source=False,
    ),
    "suspension": DatasetContract(
        name="suspension",
        default_scheduled=True,
        min_rows=0,
        empty_ok=True,
        backfillable=True,
        no_data_on_out_of_range=True,
        accept_empty_rows=True,
        backfill_unit="trading_day",
    ),
    "indices": DatasetContract(
        name="indices",
        default_scheduled=True,
        min_rows=1,
        backfillable=False,
        backfill_unit="day",
        auto_backfill=False,
    ),
    "index_daily_bars": DatasetContract(
        name="index_daily_bars",
        default_scheduled=True,
        min_rows=1,
        supports_range=True,
        backfillable=True,
        close_check=True,
        backfill_unit="range",
        auto_backfill=False,
    ),
    "index_minute_bars": DatasetContract(
        name="index_minute_bars",
        default_scheduled=True,
        min_rows=1,
        supports_range=True,
        backfillable=True,
        close_check=True,
        no_data_on_out_of_range=True,
        backfill_unit="day",
        auto_backfill=False,
    ),
    "index_quotes": DatasetContract(
        name="index_quotes",
        default_scheduled=True,
        min_rows=1,
        backfillable=False,
        backfill_unit="day",
        auto_backfill=False,
    ),
}

# Guard the contract against drift from the canonical dataset list.
assert set(DATASET_CONTRACTS) == set(DATASETS), "dataset contract out of sync with DATASETS"
for _spec in DATASET_CONTRACTS.values():
    assert not _spec.empty_ok or _spec.min_rows == 0, (
        f"{_spec.name}: empty_ok requires min_rows=0"
    )
    if _spec.coverage_of is not None:
        assert _spec.coverage_of in DATASETS, (
            f"{_spec.name}: coverage_of refers to unknown dataset {_spec.coverage_of!r}"
        )
        assert 0 < _spec.coverage_ratio <= 1, (
            f"{_spec.name}: coverage_ratio must be in (0, 1]"
        )
    assert _spec.row_scope in ("date", "as_of", "snapshot_active"), (
        f"{_spec.name}: invalid row_scope {_spec.row_scope!r}"
    )
    assert _spec.coverage_unit in ("rows", "codes"), (
        f"{_spec.name}: invalid coverage_unit {_spec.coverage_unit!r}"
    )
    assert _spec.backfill_unit in ("day", "trading_day", "code_batch", "range"), (
        f"{_spec.name}: invalid backfill_unit {_spec.backfill_unit!r}"
    )
    _read = READ_SPECS[_spec.name]
    _write = WRITE_SPECS[_spec.name]
    if _spec.snapshot:
        assert _read.date_col is None and _spec.row_scope == "snapshot_active", (
            f"{_spec.name}: snapshot must have no date column and snapshot_active row scope"
        )
    else:
        assert _read.date_col is not None and _spec.row_scope in ("date", "as_of"), (
            f"{_spec.name}: dated dataset needs a date column and date/as_of row scope"
        )
    assert _spec.ledger_source == (_spec.row_scope == "date"), (
        f"{_spec.name}: ledger_source must match date row semantics"
    )
    assert not _spec.close_check or _read.date_col is not None, (
        f"{_spec.name}: close_check requires a dated dataset"
    )
    assert not _spec.auto_backfill or _spec.backfillable, (
        f"{_spec.name}: auto_backfill requires backfillable"
    )
    if _write.has_fetched_at and _spec.row_scope == "snapshot_active":
        assert not _spec.ledger_source, "snapshot is not a dated ledger source"


def contract_payload() -> list[dict]:
    """Return contracts in canonical dataset order."""
    return [DATASET_CONTRACTS[name].as_dict() for name in DATASETS]
