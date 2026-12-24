"""Aggregate whole-market snapshot samples into canonical 1-minute bars.

The intraday loop polls a whole-market snapshot every few seconds. Upstream
gives a *cumulative* traded volume/amount per code plus the latest price; the
canonical ``minute_bars`` row needs per-minute OHLC and a volume/amount delta.
This module owns that arithmetic and nothing else, so it can be unit tested
and replayed offline from the spool.

Conventions (see ``docs/DATASETS.md``):

- A bar is stamped with the *start* of its minute in ``Asia/Shanghai``.
- ``open``/``close`` come from the first/last sample inside the minute, because
  nothing better exists at a 10-15s cadence; ``high``/``low`` are the extremes
  of the sampled prices. They are approximations of the true minute range and
  are stored as-is, not widened or smoothed.
- ``volume``/``amount`` are differences of the upstream cumulative counters
  against the previous minute's last sample.
- A minute with no traded volume is skipped: a suspended or untraded code
  produces no bar instead of a zero-volume one.
- If a poll gap spans whole minutes, the next bar restarts its baseline at its
  own first sample. That understates that one bar instead of double counting
  the gap minute; the gap minutes are filled later from the upstream per-minute
  K-line during reconciliation.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime, timedelta
from typing import Any

from .provider.akshare_provider import MARKET_TZ, MINUTE_BARS_SCHEMA_VERSION

ONE_MINUTE = timedelta(minutes=1)


@dataclass(frozen=True)
class Sample:
    """One code's state at one snapshot moment."""

    ts: datetime
    price: float
    cum_volume: float
    cum_amount: float | None = None


@dataclass
class _Window:
    """Open minute for one code."""

    minute: datetime
    samples: list[Sample] = field(default_factory=list)
    base_volume: float = 0.0
    base_amount: float | None = None
    closed: bool = False
    last_volume: float = 0.0
    last_amount: float | None = None


def minute_start(ts: datetime) -> datetime:
    """Floor an aware timestamp to its minute boundary in market time."""
    return ts.astimezone(MARKET_TZ).replace(second=0, microsecond=0)


class MinuteAggregator:
    """Per-code minute accumulator.

    ``add`` returns bars that became complete because a newer minute arrived;
    ``close_before``/``flush_all`` release the trailing minutes when no further
    sample is expected (poll cycle end or session end).
    """

    def __init__(self, date: str, schema_version: int = MINUTE_BARS_SCHEMA_VERSION) -> None:
        self.date = date
        self.schema_version = schema_version
        self._windows: dict[str, _Window] = {}
        # Number of sampled minutes dropped because the code did not trade.
        self.skipped = 0

    def add(self, code: str, sample: Sample) -> list[dict[str, Any]]:
        area = minute_start(sample.ts)
        window = self._windows.get(code)
        if window is None:
            # First sample of the day: the baseline is zero, so the opening
            # minute also carries the call-auction volume the upstream already
            # counted into the cumulative figure.
            self._windows[code] = _Window(
                area, [sample], 0.0, 0.0 if sample.cum_amount is not None else None
            )
            return []
        if area < window.minute:
            return []  # out-of-order sample; ignore rather than corrupt a bar
        if area == window.minute:
            window.samples.append(sample)
            return []

        bar = self._bar(code, window)
        bars = [bar] if bar else []
        # Chain from the previous minute's last counter, unless whole minutes
        # were missed, in which case restart at this sample (see module docs).
        gap = (area - window.minute) > ONE_MINUTE
        if gap:
            base_volume, base_amount = sample.cum_volume, sample.cum_amount
        else:
            base_volume = window.samples[-1].cum_volume if window.samples else window.last_volume
            base_amount = window.samples[-1].cum_amount if window.samples else window.last_amount
        self._windows[code] = _Window(area, [sample], base_volume, base_amount)
        return bars

    def close_before(self, cutoff: datetime) -> list[dict[str, Any]]:
        """Emit bars for every minute that ended at or before ``cutoff``."""
        bars: list[dict[str, Any]] = []
        for code, window in self._windows.items():
            if window.closed or not window.samples:
                continue
            if window.minute + ONE_MINUTE > cutoff:
                continue
            bar = self._bar(code, window)
            if bar:
                bars.append(bar)
            else:
                self.skipped += 1
            window.closed = True
            window.last_volume = window.samples[-1].cum_volume
            window.last_amount = window.samples[-1].cum_amount
            window.samples = []
        return bars

    def flush_all(self) -> list[dict[str, Any]]:
        """Emit every remaining open minute (session end / collector stop)."""
        far_future = datetime.now(MARKET_TZ) + timedelta(days=1)
        return self.close_before(far_future)

    def open_bars(self) -> list[dict[str, Any]]:
        """Return current *unclosed* minute bars without mutating state.

        The live execution engine polls this to see the in-progress minute;
        completed minutes are persisted by the collector and read from the DB.
        """
        out: list[dict[str, Any]] = []
        for code, window in self._windows.items():
            if window.closed or not window.samples:
                continue
            bar = self._bar(code, window)
            if bar:
                out.append(bar)
        return out

    def _bar(self, code: str, window: _Window) -> dict[str, Any] | None:
        priced = [s for s in window.samples if s.price and s.price > 0]
        if not priced:
            return None
        last = window.samples[-1]
        volume = last.cum_volume - window.base_volume
        if volume <= 0:
            # No trade in this minute (halted, suspended, or an empty tape).
            return None
        amount: float | None = None
        if last.cum_amount is not None and window.base_amount is not None:
            delta = last.cum_amount - window.base_amount
            amount = delta if delta >= 0 else None
        return {
            "date": window.minute.date().isoformat(),
            "ts": window.minute,
            "code": code,
            "open": priced[0].price,
            "high": max(s.price for s in priced),
            "low": min(s.price for s in priced),
            "close": priced[-1].price,
            "volume": volume,
            "amount": amount,
            "schema_version": self.schema_version,
        }
