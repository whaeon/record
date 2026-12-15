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
    purpose: str
    default_scheduled: bool
    min_rows: int
    coverage_of: str | None = None
    coverage_ratio: float = 1.0
    empty_ok: bool = False
    supports_range: bool = False
    backfillable: bool = False
    snapshot: bool = False

    def as_dict(self) -> dict:
        return {
            "name": self.name,
            "purpose": self.purpose,
            "default_scheduled": self.default_scheduled,
            "min_rows": self.min_rows,
            "coverage_of": self.coverage_of,
            "coverage_ratio": self.coverage_ratio,
            "empty_ok": self.empty_ok,
            "supports_range": self.supports_range,
            "backfillable": self.backfillable,
            "snapshot": self.snapshot,
        }


DATASET_CONTRACTS: dict[str, DatasetContract] = {
    "securities": DatasetContract(
        name="securities",
        purpose="证券基础名单",
        default_scheduled=True,
        min_rows=500,
        snapshot=True,
    ),
    "daily_bars": DatasetContract(
        name="daily_bars",
        purpose="全市场日线行情",
        default_scheduled=True,
        min_rows=500,
        coverage_of="securities",
        coverage_ratio=0.9,
        supports_range=True,
        backfillable=True,
    ),
    "minute_bars": DatasetContract(
        name="minute_bars",
        purpose="全市场 1 分钟 K 线",
        # Collected by the datasource service's intraday loop, not the
        # post-close scheduler; coverage is still tracked in dataset_days.
        default_scheduled=False,
        min_rows=500,
        coverage_of="securities",
        coverage_ratio=0.9,
        supports_range=True,
        backfillable=True,
    ),
    "limit_pool": DatasetContract(
        name="limit_pool",
        purpose="涨停 / 炸板 / 跌停名单",
        default_scheduled=True,
        min_rows=1,
        backfillable=True,
    ),
    "limit_reason": DatasetContract(
        name="limit_reason",
        purpose="涨跌停原因（来自同花顺）",
        default_scheduled=True,
        min_rows=0,
        empty_ok=True,
        backfillable=True,
    ),
    "free_float": DatasetContract(
        name="free_float",
        purpose="自由流通股本与市值",
        default_scheduled=True,
        min_rows=500,
        backfillable=True,
    ),
    "suspension": DatasetContract(
        name="suspension",
        purpose="停复牌信息",
        default_scheduled=True,
        min_rows=0,
        empty_ok=True,
        backfillable=True,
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


def contract_payload() -> list[dict]:
    """Return contracts in canonical dataset order."""
    return [DATASET_CONTRACTS[name].as_dict() for name in DATASETS]
