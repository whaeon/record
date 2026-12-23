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
import random
import threading
import time
from dataclasses import dataclass
from datetime import datetime, timezone

from .config import Settings
from .provider import Provider, ProviderError
from .provider.registry import ProviderRegistry

# Built-in per-dataset source order. ``daily_bars`` prefers the low-overhead
# batch snapshots and keeps akshare (history-capable, heavier) as the final
# fallback. Any dataset not listed falls back to registry registration order,
# and ``DATASOURCE_SOURCE_PRIORITY`` still overrides these defaults.
DEFAULT_PRIORITY: dict[str, list[str]] = {
    "daily_bars": ["tencent_batch", "sina_batch", "akshare"],
    # Eastmoney keeps the primary limit_pool (it also has the failed pool and
    # industry); 同花顺 is the historical fallback when it is out_of_range.
    "limit_pool": ["akshare", "ths_limit"],
    # Sina's kline endpoint is not push2-limited, carries per-minute amount and
    # covers the Beijing exchange, so it leads the rescue path; Tencent is the
    # faster fallback (no amount, no BSE); Eastmoney is last (push2 limits).
    "minute_bars": ["sina_minute", "tencent_minute", "akshare"],
    "indices": ["index_market"],
    "index_daily_bars": ["index_market"],
    "index_minute_bars": ["index_market"],
    "index_quotes": ["index_market"],
}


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
    """Ensures a minimum interval (plus random jitter) between adjacent
    upstream calls. ``min_interval`` alone only throttles between whole fetch
    runs; the per-call ``wait()`` here throttles between individual requests
    inside a run (e.g. per-code daily-bar pulls)."""

    def __init__(self, min_interval: float, jitter: float = 0.0) -> None:
        self.min_interval = max(0.0, min_interval)
        self.jitter = max(0.0, jitter)
        self._last = 0.0
        self._lock = threading.Lock()

    def _next_interval(self) -> float:
        if self.jitter <= 0:
            return self.min_interval
        return self.min_interval + random.uniform(0.0, self.jitter)

    def wait(self) -> None:
        if self.min_interval <= 0 and self.jitter <= 0:
            return
        with self._lock:
            interval = self._next_interval()
            elapsed = time.monotonic() - self._last
            remaining = interval - elapsed
            if remaining > 0:
                time.sleep(remaining)
            self._last = time.monotonic()


class RateLimitGuard:
    """Tracks upstream rate-limit backoff state across runs.

    When a provider raises ``rate_limited`` the orchestrator calls
    :meth:`trip`; the current round aborts (no hard retry) and subsequent
    rounds are deferred until the exponential backoff window elapses. State is
    exposed via :meth:`snapshot` for the ``/routing`` diagnostics endpoint.
    """

    def __init__(self, base_seconds: float, max_seconds: float) -> None:
        self.base_seconds = max(0.0, base_seconds)
        self.max_seconds = max(0.0, max_seconds)
        self._lock = threading.Lock()
        self._consecutive = 0
        self._last_limited_at: float | None = None  # monotonic
        self._last_limited_wall: str | None = None  # ISO8601 for display
        self._backoff_until: float | None = None  # monotonic

    def _backoff_seconds(self) -> float:
        if self._consecutive <= 0:
            return 0.0
        window = self.base_seconds * (2 ** (self._consecutive - 1))
        return min(window, self.max_seconds) if self.max_seconds > 0 else window

    def trip(self) -> None:
        """Record an upstream rate-limit and enter/refresh backoff."""
        now = time.monotonic()
        with self._lock:
            self._consecutive += 1
            self._last_limited_at = now
            self._last_limited_wall = datetime.now(timezone.utc).isoformat()
            self._backoff_until = now + self._backoff_seconds()

    def record_success(self) -> None:
        """A clean round clears the backoff window."""
        with self._lock:
            self._consecutive = 0
            self._backoff_until = None

    def remaining_seconds(self) -> float:
        with self._lock:
            if self._backoff_until is None:
                return 0.0
            return max(0.0, self._backoff_until - time.monotonic())

    def is_backing_off(self) -> bool:
        return self.remaining_seconds() > 0

    def snapshot(self) -> dict:
        with self._lock:
            remaining = (
                max(0.0, self._backoff_until - time.monotonic())
                if self._backoff_until is not None
                else 0.0
            )
            return {
                "rate_limited": remaining > 0,
                "backing_off": remaining > 0,
                "consecutive_limits": self._consecutive,
                "last_limited_at": self._last_limited_wall,
                "backoff_remaining_seconds": round(remaining, 3),
                "backoff_seconds": round(self._backoff_seconds(), 3),
            }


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
        self.rate_limiter = RateLimiter(
            settings.upstream_min_interval_seconds,
            getattr(settings, "upstream_jitter_seconds", 0.0),
        )
        self.rate_limit_guard = RateLimitGuard(
            getattr(settings, "rate_limit_backoff_base_seconds", 30.0),
            getattr(settings, "rate_limit_backoff_max_seconds", 600.0),
        )
        self._priority_override = _load_priority_override(
            settings.source_priority_override
        )

    def ordered_sources(self, dataset: str) -> list[Provider]:
        available = self.registry.providers_for(dataset)
        by_name = {p.name: p for p in available}
        # Env override wins; otherwise use the built-in per-dataset order.
        order = self._priority_override.get(dataset) or DEFAULT_PRIORITY.get(dataset)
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
