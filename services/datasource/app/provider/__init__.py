"""Provider package: unified adapter port and capability registry."""

from .base import (
    DATASETS,
    FetchResult,
    OutOfRange,
    ParamSpec,
    Provider,
    ProviderError,
    UnsupportedDataset,
    require_dataset,
    validate_params,
)
from .registry import ProviderRegistry

__all__ = [
    "DATASETS",
    "FetchResult",
    "OutOfRange",
    "ParamSpec",
    "Provider",
    "ProviderError",
    "ProviderRegistry",
    "UnsupportedDataset",
    "require_dataset",
    "validate_params",
]
