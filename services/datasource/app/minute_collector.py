"""Intraday collection loop: snapshot -> spool -> 1-minute bars.

The loop lives inside the datasource process and only runs while the market is
open (including the opening auction from 09:15 and the closing auction until
15:02). Every cycle it grabs one whole-market snapshot, appends it to the local
spool, and folds it into the open minute. Completed minutes are written to
``minute_bars`` immediately, so a crash loses at most the current minute, and
the spool lets the whole day be replayed offline if the aggregation itself was
wrong.

Outside the session the thread sleeps and makes no upstream request at all.
After the close it reconciles the day against the upstream minute K-line: codes
the session captured incompletely are topped up, and anything the upstream no
longer retains stays a visible gap rather than being invented.
"""

from __future__ import annotations

import gzip
import json
import logging
import threading
from dataclasses import dataclass
from datetime import date as _date
from datetime import datetime, time as _time, timedelta
from pathlib import Path
from typing import Any, Iterator

from .config import Settings
from .ingestion import fetch_active, record_day_rows, write_rows
from .minute_agg import MinuteAggregator, Sample
from .minute_reconcile import reconcile_day
from .minute_source import Snapshot, age_seconds, fetch_snapshot
from .provider.akshare_provider import MARKET_TZ
from .provider.base import ProviderError
from .routing import SourceRouter

log = logging.getLogger("datasource.intraday")

# Session windows in market time. The opening call auction runs 09:15-09:25 and
# the closing one 14:57-15:00; both are inside these windows. The extra minute
# after each close lets the final minute be flushed with its last sample.
MORNING = (_time(9, 15), _time(11, 32))
AFTERNOON = (_time(12, 58), _time(15, 2))
SESSION_WINDOWS = (MORNING, AFTERNOON)

# Ledger refresh cadence: recounting the day's rows costs a scan over a growing
# hypertable, so do it every few polls rather than every poll.
LEDGER_EVERY_POLLS = 20

_calendar_lock = threading.Lock()
_calendar_cache: tuple[str, set[str]] | None = None


# --- session clock -------------------------------------------------------


def in_session(now: datetime) -> bool:
    clock = now.timetz().replace(tzinfo=None)
    return any(start <= clock < end for start, end in SESSION_WINDOWS)


def session_phase(now: datetime) -> str:
    """``morning`` / ``lunch`` / ``afternoon`` / ``closed`` (market time)."""
    clock = now.timetz().replace(tzinfo=None)
    if MORNING[0] <= clock < MORNING[1]:
        return "morning"
    if AFTERNOON[0] <= clock < AFTERNOON[1]:
        return "afternoon"
    if MORNING[1] <= clock < AFTERNOON[0]:
        return "lunch"
    return "closed"


def trading_days(settings: Settings) -> set[str]:
    """Trading calendar for the year, cached per process per day.

    Uses the upstream calendar so holidays and make-up days are honoured. If it
    cannot be fetched, fall back to weekdays: polling on a holiday writes
    nothing (cumulative volume never moves), so the graceful degradation is
    safe, just noisier.
    """
    global _calendar_cache
    today = datetime.now(MARKET_TZ).date().isoformat()
    with _calendar_lock:
        if _calendar_cache and _calendar_cache[0] == today:
            return _calendar_cache[1]
    days: set[str] = set()
    try:
        import akshare as ak

        frame = ak.calendar_trade_date_hist_sina()
        for value in frame["trade_date"].tolist():
            days.add(str(value)[:10])
    except Exception as exc:  # noqa: BLE001 - calendar is a nicety, not a gate
        log.warning("intraday: trading calendar unavailable (%s); using weekdays", exc)
        days = set()
    with _calendar_lock:
        _calendar_cache = (today, days)
    return days


def is_trading_day(settings: Settings, day: _date) -> bool:
    if settings.intraday_force_session:
        return True
    if day.weekday() >= 5:
        return False
    calendar = trading_days(settings)
    if not calendar:
        return True  # weekday fallback
    return day.isoformat() in calendar


# --- spool ---------------------------------------------------------------


class Spool:
    """Raw snapshot spool: one gzipped JSONL file per poll, grouped by day.

    It exists so a wrong aggregation can be replayed without re-hitting the
    upstream, which only keeps a few days. Files are pruned after
    ``retain_days``; nothing here ever reaches PostgreSQL.
    """

    def __init__(self, root: Path, retain_days: int) -> None:
        self.root = Path(root)
        self.retain_days = max(1, retain_days)

    def day_dir(self, day: str) -> Path:
        return self.root / day

    def write(self, snapshot: Snapshot) -> Path:
        day = snapshot.captured_at.date().isoformat()
        directory = self.day_dir(day)
        directory.mkdir(parents=True, exist_ok=True)
        name = snapshot.captured_at.strftime("%H%M%S") + "-" + snapshot.source + ".jsonl.gz"
        header = {
            "captured_at": snapshot.captured_at.isoformat(),
            "source": snapshot.source,
            "upstream_time": snapshot.upstream_time,
            "cols": ["code", "price", "volume", "amount"],
        }
        rows = [
            [code, sample.price, sample.cum_volume, sample.cum_amount]
            for code, sample in snapshot.samples.items()
        ]
        target = directory / name
        with gzip.open(target, "wt", encoding="utf-8") as handle:
            handle.write(json.dumps(header, ensure_ascii=False) + "\n")
            for row in rows:
                handle.write(json.dumps(row, ensure_ascii=False) + "\n")
        return target

    def files(self, day: str) -> list[Path]:
        directory = self.day_dir(day)
        if not directory.is_dir():
            return []
        return sorted(directory.glob("*.jsonl.gz"))

    def iter_samples(self, day: str) -> Iterator[tuple[str, Sample]]:
        """Yield (code, sample) in capture order; used for offline rebuilds."""
        for path in self.files(day):
            try:
                with gzip.open(path, "rt", encoding="utf-8") as handle:
                    header_line = handle.readline()
                    header = json.loads(header_line) if header_line else {}
                    captured = datetime.fromisoformat(str(header.get("captured_at")))
                    for line in handle:
                        line = line.strip()
                        if not line:
                            continue
                        code, price, volume, amount = json.loads(line)
                        if not code or not price:
                            continue
                        yield str(code), Sample(
                            ts=captured,
                            price=float(price),
                            cum_volume=float(volume or 0.0),
                            cum_amount=None if amount is None else float(amount),
                        )
            except (OSError, ValueError, TypeError) as exc:
                log.warning("intraday: skipping unreadable spool file %s (%s)", path, exc)

    def prune(self, today: _date | None = None) -> int:
        today = today or datetime.now(MARKET_TZ).date()
        cutoff = today - timedelta(days=self.retain_days)
        removed = 0
        if not self.root.is_dir():
            return 0
        for directory in sorted(self.root.iterdir()):
            if not directory.is_dir():
                continue
            try:
                day = _date.fromisoformat(directory.name)
            except ValueError:
                continue
            if day >= cutoff:
                continue
            for path in directory.glob("*"):
                try:
                    path.unlink()
                    removed += 1
                except OSError:
                    pass
            try:
                directory.rmdir()
            except OSError:
                pass
        return removed


# --- collector -----------------------------------------------------------


@dataclass
class _DayState:
    day: str = ""
    aggregator: MinuteAggregator | None = None
    polls: int = 0
    bars: int = 0
    ledger_at: str = ""


class IntradayCollector:
    """Owns the intraday thread, its state and its diagnostics."""

    def __init__(self, settings: Settings, router: SourceRouter) -> None:
        self.settings = settings
        self.router = router
        self.spool = Spool(
            Path(settings.intraday_spool_dir) / "minute", settings.intraday_spool_retain_days
        )
        self._thread: threading.Thread | None = None
        self._stop = threading.Event()
        self._lock = threading.Lock()
        self._day = _DayState()
        self._interval = max(1.0, settings.intraday_poll_seconds)
        self._avoid: set[str] = set()
        self._last_error: dict[str, Any] | None = None
        self._last_poll_at: str = ""
        self._last_success_at: str = ""
        self._last_source: str = ""
        self._last_minute: str = ""
        self._last_codes = 0
        self._consecutive_success = 0
        self._rate_limited_at: str = ""
        self._pruned_at: str = ""
        self._reconcile: dict[str, Any] = {}
        self._started_at: str = ""
        self._pid_day: str = ""

    # -- lifecycle ------------------------------------------------------

    def start(self) -> None:
        if self._thread and self._thread.is_alive():
            return
        self._stop.clear()
        self._started_at = self._now_iso()
        self._thread = threading.Thread(target=self._loop, name="intraday-minute", daemon=True)
        self._thread.start()
        log.info(
            "intraday: collector started (poll=%ss fast=%ss backoff=%ss spool=%s)",
            self.settings.intraday_poll_seconds,
            self.settings.intraday_fast_seconds,
            self.settings.intraday_backoff_seconds,
            self.spool.root,
        )

    def stop(self, timeout: float = 5.0) -> None:
        self._stop.set()
        thread = self._thread
        if thread and thread.is_alive():
            thread.join(timeout=timeout)
        # Persist the trailing minute so a shutdown mid-session is not lost.
        self._flush_open_minute()

    @property
    def running(self) -> bool:
        return bool(self._thread and self._thread.is_alive())

    # -- main loop ------------------------------------------------------

    def _loop(self) -> None:
        while not self._stop.is_set():
            try:
                delay = self._tick()
            except Exception as exc:  # noqa: BLE001 - the loop must never die
                log.exception("intraday: tick failed")
                self._record_error("internal", str(exc))
                delay = max(1.0, self.settings.intraday_backoff_seconds)
            if self._stop.wait(delay):
                return

    def _tick(self) -> float:
        now = datetime.now(MARKET_TZ)
        today = now.date()
        # Roll the day first so the previous day's trailing minute is flushed
        # and the spool is pruned even when today is a holiday.
        self._roll_day(today.isoformat())
        if not is_trading_day(self.settings, today):
            return 300.0
        # Test hook: DATASOURCE_INTRADAY_FORCE_SESSION pretends the market is
        # open right now (and that today is a trading day), so the loop can be
        # exercised outside 09:15-15:02 without waiting for a session.
        phase = "morning" if self.settings.intraday_force_session else session_phase(now)
        if phase == "closed":
            self._maybe_reconcile(now)
            return 30.0
        if fetch_active():
            # A backfill/one-off fetch owns the upstream right now; the intraday
            # loop yields so the two never push on the same source at once.
            self._last_error = {
                "code": "skipped_busy",
                "message": "another fetch is running",
                "at": now.isoformat(),
            }
            return max(1.0, self._interval)
        self.poll(now)
        # Never poll faster than the upstream backoff window.
        return max(self._interval, self.router.rate_limit_guard.remaining_seconds())

    # -- one poll -------------------------------------------------------

    def poll(self, now: datetime | None = None) -> dict[str, Any]:
        """Sample once, spool it, and fold it into the current minute."""
        now = now or datetime.now(MARKET_TZ)
        with self._lock:
            self._last_poll_at = now.isoformat()
        try:
            snapshot = fetch_snapshot(self.settings, self.router, avoid=self._avoid)
        except ProviderError as exc:
            self._consecutive_success = 0
            self._interval = max(1.0, self.settings.intraday_backoff_seconds)
            self._record_error(exc.code, exc.message)
            if exc.code == "rate_limited":
                self._rate_limited_at = now.isoformat()
            return {"ok": False, "error": exc.code}

        # A whole-market payload that suddenly shrinks is an upstream glitch;
        # aggregating it would open a false gap for every missing code.
        if self._last_codes and snapshot.codes < self._last_codes * 0.5:
            self._record_error(
                "partial_snapshot",
                f"only {snapshot.codes} codes after {self._last_codes}; skipped",
            )
            return {"ok": False, "error": "partial_snapshot"}

        self.spool.write(snapshot)
        state = self._day
        if state.aggregator is None:
            state.aggregator = MinuteAggregator(state.day)
        bars: list[dict[str, Any]] = []
        for code, sample in snapshot.samples.items():
            bars.extend(state.aggregator.add(code, sample))
        bars.extend(state.aggregator.close_before(now))
        written = 0
        if bars:
            written = write_rows(self.settings, "minute_bars", bars)
        state.polls += 1
        state.bars += written
        self._last_codes = snapshot.codes
        self._last_source = snapshot.source
        self._last_success_at = now.isoformat()
        if bars:
            self._last_minute = bars[-1]["ts"].isoformat()
        self._consecutive_success += 1
        # A source that rate-limited us during this cycle is parked and the next
        # poll waits the full backoff, even though a fallback source served the
        # data. Without this, a permanently limited primary would be retried
        # every 10s forever.
        limited = [a["source"] for a in snapshot.attempts if a.get("code") == "rate_limited"]
        if limited:
            self._avoid = set(limited)
            self._rate_limited_at = now.isoformat()
            self._consecutive_success = 0
            self._interval = max(1.0, self.settings.intraday_backoff_seconds)
        else:
            self._avoid.clear()
            if self._consecutive_success >= 3:
                self._interval = max(1.0, self.settings.intraday_fast_seconds)
        self._last_error = None
        if state.polls % LEDGER_EVERY_POLLS == 0:
            self._refresh_ledger()
        age = age_seconds(snapshot.upstream_time, now)
        return {
            "ok": True,
            "source": snapshot.source,
            "codes": snapshot.codes,
            "bars": written,
            "snapshot_age_seconds": None if age is None else round(age, 1),
        }

    # -- helpers --------------------------------------------------------

    def _roll_day(self, day: str) -> None:
        with self._lock:
            if self._day.day == day:
                return
            previous = self._day
            self._day = _DayState(day=day, aggregator=MinuteAggregator(day))
            self._last_codes = 0
            self._interval = max(1.0, self.settings.intraday_poll_seconds)
            self._consecutive_success = 0
        if previous.aggregator is not None:
            self._flush_bars(previous.aggregator.flush_all())
        self.spool.prune()
        self._pruned_at = self._now_iso()

    def _flush_open_minute(self) -> None:
        state = self._day
        if state.aggregator is None:
            return
        bars = state.aggregator.flush_all()
        self._flush_bars(bars)

    def _flush_bars(self, bars: list[dict[str, Any]]) -> None:
        if not bars:
            return
        try:
            written = write_rows(self.settings, "minute_bars", bars)
            self._day.bars += written
        except Exception as exc:  # noqa: BLE001
            log.exception("intraday: flush failed")
            self._record_error("write_failed", str(exc))

    def _refresh_ledger(self) -> None:
        if not self._day.day:
            return
        try:
            record_day_rows(self.settings, "minute_bars", self._day.day)
            self._day.ledger_at = self._now_iso()
        except Exception as exc:  # noqa: BLE001
            log.warning("intraday: ledger refresh failed: %s", exc)

    def _maybe_reconcile(self, now: datetime) -> None:
        """After the close, top up the day from the upstream minute K-line once."""
        settings = self.settings
        day = now.date().isoformat()
        if self._reconcile.get("date") == day:
            return
        try:
            hour, minute = (int(p) for p in settings.intraday_reconcile_after.split(":")[:2])
        except ValueError:
            hour, minute = 15, 5
        if now.timetz().replace(tzinfo=None) < _time(hour, minute):
            return
        self._flush_open_minute()
        self._refresh_ledger()
        summary = reconcile_day(
            settings,
            day,
            min_bars=settings.intraday_reconcile_min_bars,
            batch_size=settings.intraday_reconcile_batch_size,
            interval=0.2,
            max_batches=settings.intraday_reconcile_max_batches,
            log=lambda message: log.info("intraday: %s", message),
        )
        summary["at"] = self._now_iso()
        self._reconcile = summary
        self._refresh_ledger()
        self.spool.prune()

    def _record_error(self, code: str, message: str) -> None:
        self._last_error = {
            "code": code,
            "message": str(message)[:300],
            "at": self._now_iso(),
        }

    @staticmethod
    def _now_iso() -> str:
        return datetime.now(MARKET_TZ).isoformat()

    # -- diagnostics ----------------------------------------------------

    def status(self) -> dict[str, Any]:
        now = datetime.now(MARKET_TZ)
        guard = self.router.rate_limit_guard
        with self._lock:
            day = self._day
            return {
                "enabled": self.settings.intraday_enabled,
                "running": self.running,
                "started_at": self._started_at,
                "phase": "forced" if self.settings.intraday_force_session else session_phase(now),
                "in_session": self.settings.intraday_force_session or in_session(now),
                "trading_day": is_trading_day(self.settings, now.date()),
                "interval_seconds": round(self._interval, 2),
                "poll_seconds": self.settings.intraday_poll_seconds,
                "fast_seconds": self.settings.intraday_fast_seconds,
                "backoff_seconds": self.settings.intraday_backoff_seconds,
                "consecutive_success": self._consecutive_success,
                "polls": day.polls,
                "bars": day.bars,
                "codes_last": self._last_codes,
                "last_poll_at": self._last_poll_at,
                "last_success_at": self._last_success_at,
                "last_source": self._last_source,
                "last_minute": self._last_minute,
                "last_error": self._last_error,
                "rate_limited_at": self._rate_limited_at,
                "rate_limit": guard.snapshot(),
                "breakers": self.router.breaker.snapshot(),
                "spool": {
                    "dir": str(self.spool.root),
                    "retain_days": self.spool.retain_days,
                    "files_today": len(self.spool.files(day.day or now.date().isoformat())),
                    "pruned_at": self._pruned_at,
                },
                "ledger_at": day.ledger_at,
                "reconcile": self._reconcile,
            }

    def snapshot(self) -> dict[str, Any]:
        """Current in-progress minute bars plus freshness/coverage metadata."""
        with self._lock:
            state = self._day
            aggregator = state.aggregator
            day = state.day
            source = self._last_source
            codes = self._last_codes
            last_success_at = self._last_success_at
            as_of = self._now_iso()
        if aggregator is None:
            return {
                "date": day or datetime.now(MARKET_TZ).date().isoformat(),
                "as_of": as_of,
                "last_success_at": last_success_at,
                "source": source,
                "codes": codes,
                "bars": [],
            }
        bars = []
        for bar in aggregator.open_bars():
            ts = bar.get("ts")
            bars.append({
                "code": bar["code"],
                "ts": ts.strftime("%H:%M") if hasattr(ts, "strftime") else str(ts),
                "open": bar["open"],
                "high": bar["high"],
                "low": bar["low"],
                "close": bar["close"],
                "volume": bar["volume"],
                "amount": bar.get("amount"),
            })
        return {
            "date": day,
            "as_of": as_of,
            "last_success_at": last_success_at,
            "source": source,
            "codes": codes,
            "bars": bars,
        }

    def replay_day(self, day: str, spool: Spool | None = None) -> int:
        """Rebuild one day from the spool (offline recompute)."""
        source = spool or self.spool
        aggregator = MinuteAggregator(day)
        bars: list[dict[str, Any]] = []
        count = 0
        for code, sample in source.iter_samples(day):
            bars.extend(aggregator.add(code, sample))
            count += 1
            if len(bars) >= 5000:
                write_rows(self.settings, "minute_bars", bars)
                bars = []
        bars.extend(aggregator.flush_all())
        if bars:
            write_rows(self.settings, "minute_bars", bars)
        record_day_rows(self.settings, "minute_bars", day)
        return count


_collector_lock = threading.Lock()
_collector: IntradayCollector | None = None


def get_collector(settings: Settings) -> IntradayCollector | None:
    """Process-wide collector, or None when disabled."""
    if not settings.intraday_enabled:
        return None
    global _collector
    with _collector_lock:
        if _collector is None:
            from .ingestion import get_router

            _collector = IntradayCollector(settings, get_router(settings))
        return _collector
