"""Provider port: the only contract between adapters and the service.

Adapters normalize upstream data into the canonical dataset rows defined in
``docs/DATASETS.md``. Upstream field names must never cross this boundary.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Protocol, runtime_checkable

# Canonical datasets. Keep in sync with docs/DATASETS.md.
DATASETS: tuple[str, ...] = (
    "securities",
    "daily_bars",
    "corporate_actions",
    "minute_bars",
    "limit_pool",
    "limit_reason",
    "free_float",
    "suspension",
    "indices",
    "index_daily_bars",
    "index_minute_bars",
    "index_quotes",
)


class ProviderError(Exception):
    """Structured provider failure carried up to the service layer."""

    def __init__(
        self,
        code: str,
        message: str,
        *,
        dataset: str | None = None,
        source: str | None = None,
        raw: str | None = None,
        partial_rows: list[dict[str, Any]] | None = None,
    ) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.dataset = dataset
        self.source = source
        self.raw = raw
        # Rows collected before the failure (e.g. a rate limit mid per-code
        # loop). The orchestrator persists these so a partial round is not lost;
        # the next round continues from the remaining codes.
        self.partial_rows = partial_rows or []

    def to_dict(self) -> dict[str, Any]:
        return {
            "code": self.code,
            "message": self.message,
            "dataset": self.dataset,
            "source": self.source,
        }


class UnsupportedDataset(ProviderError):
    def __init__(self, dataset: str, *, source: str | None = None) -> None:
        super().__init__(
            "unsupported_dataset",
            f"dataset {dataset!r} is not supported by source {source!r}",
            dataset=dataset,
            source=source,
        )


class OutOfRange(ProviderError):
    def __init__(self, dataset: str, *, source: str | None = None, detail: str = "") -> None:
        super().__init__(
            "out_of_range",
            detail or f"dataset {dataset!r} is out of the upstream range",
            dataset=dataset,
            source=source,
        )


@dataclass(frozen=True)
class ParamSpec:
    """Declares one accepted fetch parameter for a dataset."""

    name: str
    required: bool = False
    description: str = ""
    example: Any = None


@dataclass(frozen=True)
class FetchResult:
    """Normalized rows plus the raw upstream payload (for archival/audit)."""

    dataset: str
    source: str
    rows: list[dict[str, Any]]
    raw: str = ""
    schema_version: int = 1
    meta: dict[str, Any] = field(default_factory=dict)


@runtime_checkable
class Provider(Protocol):
    """Unified adapter port.

    ``name`` is the internal source identifier (e.g. ``akshare``); it is used
    for routing and run records but must not appear in the external dataset API.
    """

    name: str

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        """Map dataset name -> accepted params. Only datasets this source
        actually serves are listed; everything else is implicitly unsupported."""

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        """Fetch and normalize one dataset. Must raise ProviderError subclasses
        (never panic) on upstream failure."""


def require_dataset(dataset: str) -> str:
    if dataset not in DATASETS:
        raise ProviderError(
            "unknown_dataset",
            f"unknown dataset {dataset!r}; expected one of {', '.join(DATASETS)}",
            dataset=dataset,
        )
    return dataset


def validate_params(specs: list[ParamSpec], params: dict[str, Any]) -> None:
    """Reject unknown keys and missing required params with a structured error."""
    allowed = {spec.name for spec in specs}
    unknown = set(params) - allowed
    if unknown:
        raise ProviderError(
            "invalid_params",
            f"unknown params: {', '.join(sorted(unknown))}",
        )
    missing = [spec.name for spec in specs if spec.required and spec.name not in params]
    if missing:
        raise ProviderError(
            "invalid_params",
            f"missing required params: {', '.join(missing)}",
        )
