"""Source selection: priority ordering, circuit breaker and rate limiting.

The router sits between the ingestion orchestrator and the provider registry.
It answers "which sources can serve this dataset, in what order, and which are
currently allowed to be called", then the orchestrator walks the ordered chain.

Rules:
- Sources are tried by priority order. Priority comes from a per-dataset
  override (config JSON) or the registration order in the registry.
- A provider that fails or returns invalid data counts as a failure for the
  circuit breaker. After ``failure_threshold`` consecutive failures a source is
  opened and skipped until ``cooldown`` elapses, after which it is half-open
  (one attempt allowed to probe).
- A successful run resets the source's failure count.
- Rate limiting enforces a minimum interval between two upstream calls so a
  burst cannot hammer any source.
"""

from __future__ import annotations

import json
import threading
import time
from dataclasses import dataclass

from .config import Settings
from .provider import Provider, ProviderError
from .provider.registry import ProviderRegistry


@dataclass
class BreakerState:
    failures: int = 0
    opened_at: float | None = None
    half_open: bool = False


class CircuitBreaker:
    def __init__(self, failure_threshold: int, cooldown: float) -> None:
        self.failure_threshold = max(1, failure_threshold)
        self.cooldown = max(0.0, cooldown)
        self._states: dict[str, BreakerState] = {}
        self._lock = threading.Lock()

    def _state(self, source: str) -> BreakerState:
        return self._states.setdefault(source, BreakerState())

    def is_open(self, source: str) -> bool:
        """True if the source should be skipped (open and still cooling)."""
        now = time.monotonic()
        with self._lock:
            state = self._state(source)
            if state.opened_at is None:
                return False
            if now - state.opened_at >= self.cooldown:
                # Cooldown elapsed: allow a single probe (half-open).
                state.half_open = True
                state.opened_at = None
                return False
            return True

    def record_success(self, source: str) -> None:
        with self._lock:
            state = self._state(source)
            state.failures = 0
            state.opened_at = None
            state.half_open = False

    def record_failure(self, source: str) -> None:
        now = time.monotonic()
        with self._lock:
            state = self._state(source)
            # A failed half-open probe re-opens immediately.
            if state.half_open:
                state.failures = self.failure_threshold
                state.opened_at = now
                state.half_open = False
                return
            state.failures += 1
            if state.failures >= self.failure_threshold:
                state.opened_at = now
                state.failures = 0

    def reset(self) -> None:
        with self._lock:
            self._states.clear()

    def snapshot(self) -> dict[str, dict]:
        with self._lock:
            return {
                name: {
                    "failures": st.failures,
                    "open": st.opened_at is not None,
                    "half_open": st.half_open,
                }
                for name, st in self._states.items()
            }


class RateLimiter:
    """Ensures a minimum interval between successive upstream calls."""

    def __init__(self, min_interval: float) -> None:
        self.min_interval = max(0.0, min_interval)
        self._last = 0.0
        self._lock = threading.Lock()

    def wait(self) -> None:
        if self.min_interval <= 0:
            return
        with self._lock:
            elapsed = time.monotonic() - self._last
            remaining = self.min_interval - elapsed
            if remaining > 0:
                time.sleep(remaining)
            self._last = time.monotonic()


def _load_priority_override(raw: str) -> dict[str, list[str]]:
    if not raw.strip():
        return {}
    try:
        data = json.loads(raw)
    except json.JSONDecodeError:
        return {}
    if not isinstance(data, dict):
        return {}
    result: dict[str, list[str]] = {}
    for dataset, order in data.items():
        if isinstance(order, list) and all(isinstance(s, str) for s in order):
            result[str(dataset)] = list(order)
    return result


class SourceRouter:
    def __init__(self, registry: ProviderRegistry, settings: Settings) -> None:
        self.registry = registry
        self.settings = settings
        self.breaker = CircuitBreaker(
            settings.breaker_failure_threshold, settings.breaker_cooldown_seconds
        )
        self.rate_limiter = RateLimiter(settings.upstream_min_interval_seconds)
        self._priority_override = _load_priority_override(
            settings.source_priority_override
        )

    def ordered_sources(self, dataset: str) -> list[Provider]:
        available = self.registry.providers_for(dataset)
        by_name = {p.name: p for p in available}
        order = self._priority_override.get(dataset)
        if order:
            ordered = [by_name[n] for n in order if n in by_name]
            # Append any registered-but-unlisted sources after the override.
            ordered += [p for p in available if p.name not in order]
            return ordered
        # Default: registry registration order.
        return available

    def candidates(self, dataset: str) -> list[Provider]:
        """Sources eligible to be called now (not circuit-open)."""
        return [p for p in self.ordered_sources(dataset) if not self.breaker.is_open(p.name)]


class AllSourcesFailed(ProviderError):
    def __init__(self, dataset: str, attempts: list[dict]) -> None:
        detail = "; ".join(
            f"{a['source']}:{a['code']}" for a in attempts
        ) or "no sources available"
        super().__init__(
            "all_sources_failed",
            f"all sources failed for {dataset!r}: {detail}",
            dataset=dataset,
        )
        self.attempts = attempts
