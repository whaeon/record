"""Best-effort rescue of 1-minute history that the upstream still retains.

The upstream 1-minute window is only a few trading days, so once it rolls over
those minutes are gone forever. This script walks the trading days that already
exist in ``daily_bars`` and fills every code that traded that day but is not
yet complete in ``minute_bars``, in throttled batches. It is resumable:
re-running it skips days/codes that already have enough bars.

Usage (inside the datasource container):
    python -m app.rescue_minute --days 5 --batch-size 20 --interval 2
    python -m app.rescue_minute --codes 000001,600000 --days 5

It is intentionally not wired into startup: the intraday collector owns data
from go-live onward, and replaying history on every restart would hammer the
upstream.
"""

from __future__ import annotations

import argparse
from datetime import datetime, timedelta

from .catalog import READ_SPECS
from .config import load_settings
from .db import connect
from .minute_reconcile import (
    DEFAULT_BATCH_SIZE,
    DEFAULT_INTERVAL,
    DEFAULT_MIN_BARS,
    reconcile_day,
)

settings = load_settings()


def _table(name: str) -> str:
    return '"' + settings.datasource_schema + '"."' + READ_SPECS[name].table + '"'


def _recent_trading_days(days: int) -> list[str]:
    """Trading days present in daily_bars within a short calendar lookback."""
    lookback = (datetime.now() - timedelta(days=days * 2 + 5)).date().isoformat()
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT DISTINCT date FROM {} "
                "WHERE date >= %s ORDER BY date DESC LIMIT %s".format(
                    _table("daily_bars")
                ),
                (lookback, days),
            )
            return sorted(str(r[0]) for r in cur.fetchall())


def rescue(
    days: int,
    batch_size: int,
    interval: float,
    *,
    codes: list[str] | None = None,
    min_bars: int = DEFAULT_MIN_BARS,
    max_batches: int = 0,
    include_bse: bool = False,
) -> None:
    trading_days = _recent_trading_days(days)
    if not trading_days:
        print("no recent trading days in daily_bars; nothing to rescue", flush=True)
        return
    print(
        f"trading days: {trading_days[0]}..{trading_days[-1]} "
        f"(newest {len(trading_days)})",
        flush=True,
    )
    for day in trading_days:
        reconcile_day(
            settings,
            day,
            min_bars=min_bars,
            batch_size=batch_size,
            interval=interval,
            max_batches=max_batches,
            include_bse=include_bse,
            codes=codes,
            log=lambda message: print(message, flush=True),
        )


def main() -> None:
    parser = argparse.ArgumentParser(description="Rescue retained 1-minute history")
    parser.add_argument("--days", type=int, default=5, help="recent trading days to cover")
    parser.add_argument(
        "--batch-size", type=int, default=DEFAULT_BATCH_SIZE, help="codes per fetch"
    )
    parser.add_argument(
        "--interval",
        type=float,
        default=DEFAULT_INTERVAL,
        help="seconds between batches",
    )
    parser.add_argument(
        "--codes", default="", help="comma separated code subset (drill/rescue specific codes)"
    )
    parser.add_argument(
        "--min-bars",
        type=int,
        default=DEFAULT_MIN_BARS,
        help="treat a code/day below this many bars as missing",
    )
    parser.add_argument(
        "--max-batches", type=int, default=0, help="stop after N batches (0 = all)"
    )
    parser.add_argument(
        "--bse",
        action="store_true",
        help="also try BSE codes through the Eastmoney fallback (push2 rate limits)",
    )
    args = parser.parse_args()
    codes = [c.strip() for c in args.codes.split(",") if c.strip()] or None
    rescue(
        args.days,
        args.batch_size,
        args.interval,
        codes=codes,
        min_bars=args.min_bars,
        max_batches=args.max_batches,
        include_bse=args.bse,
    )


if __name__ == "__main__":
    main()
