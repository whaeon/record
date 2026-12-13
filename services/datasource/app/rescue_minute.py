"""Best-effort rescue of 1-minute history that the upstream still retains.

The upstream 1-minute window is only a few trading days, so once it rolls over
those minutes are gone forever. This script walks the trading days that already
exist in ``daily_bars`` and fetches every code that traded that day but is not
yet fully present in ``minute_bars``, in throttled batches. It is resumable:
re-running it skips days/codes that already have enough bars.

Usage (inside the datasource container):
    python -m app.rescue_minute --days 5 --batch-size 20 --interval 2
    python -m app.rescue_minute --codes 000001,600000 --days 5

It is intentionally not wired into startup: running it on every restart would
hammer the upstream. T-91's intraday loop owns data from go-live onward.
"""

from __future__ import annotations

import argparse
import time
from datetime import datetime, timedelta

from .catalog import READ_SPECS
from .config import load_settings
from .db import connect
from .ingestion import run_fetch
from .provider import ProviderError
from .provider.akshare_provider import exchange_prefix

settings = load_settings()

# A normal A-share session has 240-ish one-minute bars (09:30-11:30,
# 13:00-15:00). Anything materially below that is treated as a gap worth
# re-fetching.
DEFAULT_MIN_BARS = 200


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


def _traded_codes(day: str) -> list[str]:
    """Codes with a daily bar on ``day`` (suspended/no-trade codes are skipped)."""
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT code FROM {} WHERE date = %s ORDER BY code".format(
                    _table("daily_bars")
                ),
                (day,),
            )
            return [str(r[0]) for r in cur.fetchall()]


def _bar_counts(day: str) -> dict[str, int]:
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                "SELECT code, count(*) FROM {} WHERE date = %s GROUP BY code".format(
                    _table("minute_bars")
                ),
                (day,),
            )
            return {str(r[0]): int(r[1]) for r in cur.fetchall()}


def _batches(items: list[str], size: int) -> list[list[str]]:
    return [items[i : i + size] for i in range(0, len(items), size)]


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

    sent = 0
    for day in trading_days:
        counts = _bar_counts(day)
        if codes:
            target = list(dict.fromkeys(codes))
        else:
            target = _traded_codes(day)
        missing = [c for c in target if counts.get(c, 0) < min_bars]
        if not missing:
            print(f"{day}: complete ({len(target)} codes)", flush=True)
            continue
        # Tencent mkline covers SH/SZ only. BSE codes are skipped unless the
        # caller explicitly asks for the Eastmoney fallback, which is prone to
        # push2 rate limiting.
        bse = [c for c in missing if exchange_prefix(c) == "bj"]
        main = [c for c in missing if exchange_prefix(c) != "bj"]
        if bse and not include_bse:
            print(f"{day}: skipping {len(bse)} BSE codes (use --bse to try Eastmoney)", flush=True)
        batches = _batches(main, batch_size)
        print(
            f"{day}: {len(main)}/{len(target)} SH/SZ codes below {min_bars} bars "
            f"in {len(batches)} batches",
            flush=True,
        )
        for idx, batch in enumerate(batches, 1):
            if max_batches and sent >= max_batches:
                print(f"batch cap {max_batches} reached; stop", flush=True)
                return
            try:
                res = run_fetch(
                    settings,
                    "minute_bars",
                    {"date": day, "codes": batch},
                    source="tencent_minute",
                )
                print(
                    f"  [{idx}/{len(batches)}] {day} {len(batch)} codes -> "
                    f"{res.get('rows_written', 0)} rows",
                    flush=True,
                )
            except ProviderError as exc:
                print(
                    f"  [{idx}/{len(batches)}] {day} failed: {exc.code}: {exc.message}",
                    flush=True,
                )
                if exc.code in ("rate_limited", "all_sources_failed", "upstream_timeout"):
                    print("  upstream busy; backing off 120s before continuing", flush=True)
                    time.sleep(120)
            sent += 1
            time.sleep(interval)

        if include_bse and bse:
            bse_batches = _batches(bse, batch_size)
            print(f"{day}: {len(bse)} BSE codes in {len(bse_batches)} batches", flush=True)
            for idx, batch in enumerate(bse_batches, 1):
                if max_batches and sent >= max_batches:
                    print(f"batch cap {max_batches} reached; stop", flush=True)
                    return
                try:
                    res = run_fetch(
                        settings,
                        "minute_bars",
                        {"date": day, "codes": batch},
                        source="akshare",
                    )
                    print(
                        f"  [bse {idx}/{len(bse_batches)}] {day} {len(batch)} codes -> "
                        f"{res.get('rows_written', 0)} rows",
                        flush=True,
                    )
                except ProviderError as exc:
                    print(
                        f"  [bse {idx}/{len(bse_batches)}] {day} failed: "
                        f"{exc.code}: {exc.message}",
                        flush=True,
                    )
                    if exc.code in ("rate_limited", "all_sources_failed", "upstream_timeout"):
                        print("  upstream busy; backing off 180s before continuing", flush=True)
                        time.sleep(180)
                sent += 1
                time.sleep(interval)


def main() -> None:
    parser = argparse.ArgumentParser(description="Rescue retained 1-minute history")
    parser.add_argument("--days", type=int, default=5, help="recent trading days to cover")
    parser.add_argument("--batch-size", type=int, default=20, help="codes per fetch")
    parser.add_argument(
        "--interval", type=float, default=2.0, help="seconds between batches"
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
