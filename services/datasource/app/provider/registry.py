"""Provider registry and routing.

The registry aggregates which providers serve which datasets. Selection and
fallback live in a separate router component so the port itself stays free of
priority logic.
"""

from __future__ import annotations

from typing import Any

from .base import (
    DATASETS,
    FetchResult,
    Provider,
    ProviderError,
    UnsupportedDataset,
    require_dataset,
    validate_params,
)


class ProviderRegistry:
    """Holds providers and answers capability queries by dataset."""

    def __init__(self) -> None:
        self._providers: dict[str, Provider] = {}

    def register(self, provider: Provider) -> None:
        self._providers[provider.name] = provider

    def names(self) -> list[str]:
        return sorted(self._providers)

    def get(self, name: str) -> Provider | None:
        return self._providers.get(name)

    def providers_for(self, dataset: str) -> list[Provider]:
        require_dataset(dataset)
        return [p for p in self._providers.values() if dataset in p.capabilities()]

    def capability_matrix(self) -> dict[str, list[dict[str, Any]]]:
        """dataset -> [{source, params} or {source, missing}], covering every
        canonical dataset so gaps are visible."""
        matrix: dict[str, list[dict[str, Any]]] = {}
        for dataset in DATASETS:
            entries: list[dict[str, Any]] = []
            for provider in self._providers.values():
                caps = provider.capabilities()
                if dataset in caps:
                    entries.append(
                        {
                            "source": provider.name,
                            "params": [spec.name for spec in caps[dataset]],
                            "supported": True,
                        }
                    )
                else:
                    entries.append(
                        {"source": provider.name, "supported": False}
                    )
            matrix[dataset] = entries
        return matrix

    def fetch(
        self,
        dataset: str,
        params: dict[str, Any],
        *,
        source: str | None = None,
    ) -> FetchResult:
        """Route a fetch to a provider. Without ``source`` the first registered
        provider that serves the dataset is used (no priority logic here)."""
        require_dataset(dataset)
        candidates = self.providers_for(dataset)
        if not candidates:
            raise UnsupportedDataset(dataset)
        if source is not None:
            if source not in self._providers:
                raise ProviderError(
                    "unknown_source",
                    f"unknown source {source!r}",
                    dataset=dataset,
                    source=source,
                )
            provider = self._providers[source]
            if dataset not in provider.capabilities():
                raise UnsupportedDataset(dataset, source=source)
        else:
            provider = candidates[0]
        specs = provider.capabilities()[dataset]
        validate_params(specs, params)
        return provider.fetch(dataset, params)
