"""Fill missing minutes for one trading day from the upstream minute K-line.

Two callers share this logic:

- ``app.rescue_minute`` (T-90): one-off rescue of the days still inside the
  upstream retention window.
- the intraday collector (T-91): after the close, compare what the session
  actually captured against the day's traded codes and top up the gaps.

Both are best-effort and idempotent. A code is "complete" once it has
``min_bars`` bars; fetching a complete code is pointless, and a code whose
upstream window already rolled over stays a visible gap instead of being
invented.
"""

from __future__ import annotations

import time as _time
from typing import Any, Callable, Iterable

from .catalog import READ_SPECS
from .config import Settings
from .db import connect
from .ingestion import run_fetch
from .provider import ProviderError
from .provider.akshare_provider import exchange_prefix

DEFAULT_MIN_BARS = 200
DEFAULT_BATCH_SIZE = 30
DEFAULT_INTERVAL = 0.2


def _table(schema: str, name: str) -> str:
    return '"' + schema + '"."' + READ_SPECS[name].table + '"'


def bar_counts(settings: Settings, day: str) -> dict[str, int]:
    """Bars already stored per code for one day."""
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT code, count(*) FROM {} WHERE date = %s GROUP BY code".format(
                    _table(settings.datasource_schema, "minute_bars")
                ),
                (day,),
            )
            return {str(row[0]): int(row[1]) for row in cur.fetchall()}


def traded_codes(settings: Settings, day: str) -> list[str]:
    """Codes with a daily bar that day; suspended codes are not expected."""
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT code FROM {} WHERE date = %s ORDER BY code".format(
                    _table(settings.datasource_schema, "daily_bars")
                ),
                (day,),
            )
            return [str(row[0]) for row in cur.fetchall()]


def split_batches(items: Iterable[str], size: int) -> list[list[str]]:
    items = list(items)
    return [items[i : i + size] for i in range(0, len(items), size)]


def _universe_as_of(settings: Settings, day: str) -> list[str]:
    """Codes that were listed on ``day`` (empty when the interval table is empty)."""
    from .memberships import as_of

    try:
        rows = as_of(settings, day, limit=10000)
    except Exception:  # noqa: BLE001 - never block a rescue on this lookup
        return []
    return [str(row["code"]) for row in rows]


def _expected_bars(counts: dict[str, int]) -> int:
    """A normal full-session bar count for the day (95th percentile).

    A fixed 200-bar floor is too coarse for the post-close pass: a code with
    238 of 241 bars would be "complete" and its three missing minutes kept. The
    day's own distribution knows what complete looks like, and it adapts to
    shortened sessions and to days the collector only saw part of.
    """
    values = sorted(counts.values())
    if not values:
        return 0
    index = int(round(0.95 * (len(values) - 1)))
    return values[index]


def gap_report(
    settings: Settings,
    day: str,
    *,
    min_bars: int = DEFAULT_MIN_BARS,
    codes: list[str] | None = None,
    tolerance: int = 2,
) -> dict[str, Any]:
    """What is missing for ``day``, split by exchange coverage.

    ``min_bars`` is a floor for days with no usable distribution; otherwise the
    day's 95th-percentile bar count (minus ``tolerance`` edge minutes) decides.
    """
    counts = bar_counts(settings, day)
    expected = _expected_bars(counts)
    threshold = max(min_bars, expected - tolerance) if expected else min_bars
    if codes:
        target = list(dict.fromkeys(codes))
    else:
        target = traded_codes(settings, day)
        # A day whose daily bars were only partially collected (an old gap)
        # undercounts the universe badly: rescuing only those codes would leave
        # most of the market without minutes. Fall back to the as-of universe
        # from the membership intervals when the daily set is clearly short.
        as_of_codes = _universe_as_of(settings, day)
        if as_of_codes and len(target) < 0.9 * len(as_of_codes):
            target = as_of_codes
    missing = [code for code in target if counts.get(code, 0) < threshold]
    bse = [code for code in missing if exchange_prefix(code) == "bj"]
    main = [code for code in missing if exchange_prefix(code) != "bj"]
    total_bars = sum(counts.values())
    return {
        "date": day,
        "targets": len(target),
        "missing": len(missing),
        "missing_main": len(main),
        "missing_bse": len(bse),
        "bars": total_bars,
        "expected": expected,
        "threshold": threshold,
        "main": main,
        "bse": bse,
    }


def reconcile_day(
    settings: Settings,
    day: str,
    *,
    min_bars: int = DEFAULT_MIN_BARS,
    batch_size: int = DEFAULT_BATCH_SIZE,
    interval: float = DEFAULT_INTERVAL,
    max_batches: int = 0,
    include_bse: bool = False,
    codes: list[str] | None = None,
    log: Callable[[str], None] | None = None,
) -> dict[str, Any]:
    """Fetch the gaps for one day; returns a summary for the caller/status."""
    say = log or (lambda message: None)
    report = gap_report(settings, day, min_bars=min_bars, codes=codes)
    summary: dict[str, Any] = {
        "date": day,
        "targets": report["targets"],
        "expected": report["expected"],
        "missing": report["missing"],
        "missing_bse": report["missing_bse"],
        "batches": 0,
        "failed": 0,
        "rows": 0,
        "barred": False,
    }
    main: list[str] = report["main"]
    bse: list[str] = list(report["bse"]) if include_bse else []
    if report["missing_bse"] and not include_bse:
        say(
            f"{day}: {report['missing_bse']} BSE codes skipped "
            "(use --bse to include them; Sina covers them)"
        )
    targets = main + bse
    if not targets:
        say(f"{day}: nothing to reconcile ({report['targets']} codes)")
        return summary
    say(
        f"{day}: {len(targets)}/{report['targets']} codes below {report['threshold']} bars"
        f" (expected {report['expected']}) in {len(split_batches(targets, batch_size))} batches"
    )

    sent = 0
    for batch in split_batches(targets, batch_size):
        if max_batches and sent >= max_batches:
            summary["barred"] = True
            say(f"{day}: batch cap {max_batches} reached; remaining gaps stay visible")
            return summary
        sent += 1
        summary["batches"] += 1
        try:
            # No pinned source: the router prefers Sina (covers BSE, has amount),
            # then Tencent, then Eastmoney.
            result = run_fetch(settings, "minute_bars", {"date": day, "codes": batch})
            summary["rows"] += int(result.get("rows_written", 0))
        except ProviderError as exc:
            summary["failed"] += 1
            say(f"{day}: batch failed {exc.code}: {exc.message}")
        _time.sleep(max(0.0, interval))

    after = gap_report(settings, day, min_bars=min_bars, codes=codes)
    summary["remaining"] = after["missing"]
    summary["threshold"] = after["threshold"]
    say(
        f"{day}: reconciled, {summary['rows']} rows written, "
        f"{after['missing']} codes still below {after['threshold']} bars"
    )
    return summary
