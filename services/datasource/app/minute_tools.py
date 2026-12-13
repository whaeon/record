"""Operator entry points for the intraday minute pipeline.

    python -m app.minute_tools status
    python -m app.minute_tools replay   --date 2026-12-11
    python -m app.minute_tools reconcile --date 2026-12-11 [--codes ...]
    python -m app.minute_tools simulate --code ZZ9001 --date 2026-12-11 --minutes 2

``replay`` rebuilds a day from the local spool without touching the upstream,
which is the recovery path when the aggregation was wrong but the raw snapshots
survived. ``reconcile`` is the post-close gap filler. ``simulate`` drives the
real aggregation and upsert path with synthetic samples, so the pipeline can be
verified outside trading hours.
"""

from __future__ import annotations

import argparse
import json
from datetime import datetime, timedelta

from .config import load_settings
from .minute_agg import MinuteAggregator, Sample
from .minute_collector import Spool, get_collector
from .minute_reconcile import reconcile_day
from .provider.akshare_provider import MARKET_TZ

settings = load_settings()


def cmd_status(_: argparse.Namespace) -> None:
    collector = get_collector(settings)
    if collector is None:
        print(json.dumps({"enabled": False}, indent=2))
        return
    print(json.dumps(collector.status(), ensure_ascii=False, indent=2))


def cmd_replay(args: argparse.Namespace) -> None:
    collector = get_collector(settings)
    if collector is None:
        raise SystemExit("intraday collection is disabled; enable DATASOURCE_INTRADAY_ENABLED")
    spool = Spool(args.spool, collector.spool.retain_days) if args.spool else collector.spool
    samples = collector.replay_day(args.date, spool)
    print(f"{args.date}: replayed {samples} samples from {spool.root}")


def cmd_reconcile(args: argparse.Namespace) -> None:
    codes = [c.strip() for c in args.codes.split(",") if c.strip()] or None
    summary = reconcile_day(
        settings,
        args.date,
        min_bars=args.min_bars,
        batch_size=args.batch_size,
        interval=args.interval,
        max_batches=args.max_batches,
        include_bse=args.bse,
        codes=codes,
        log=lambda message: print(message, flush=True),
    )
    print(json.dumps(summary, ensure_ascii=False, indent=2))


def cmd_simulate(args: argparse.Namespace) -> None:
    """Feed synthetic snapshots through the real spool -> aggregator -> upsert path."""
    from pathlib import Path

    from .ingestion import record_day_rows, write_rows
    from .minute_source import Snapshot

    day = args.date
    start = datetime.fromisoformat(f"{day}T{args.start}:00").replace(tzinfo=MARKET_TZ)
    spool = Spool(Path(args.spool) if args.spool else collector_dir() / "simulate", 1)
    aggregator = MinuteAggregator(day)
    price = 10.0
    cumulative = 0.0
    written = 0
    polls = 0
    step = max(1, args.interval)
    for second in range(0, args.minutes * 60, step):
        captured = start + timedelta(seconds=second)
        price = round(price + 0.01 * ((-1) ** (second // step)), 2)
        cumulative += 1000.0
        snapshot = Snapshot(
            source="simulate",
            captured_at=captured,
            samples={
                args.code: Sample(captured, price, cumulative, cumulative * price)
            },
        )
        spool.write(snapshot)
        polls += 1
        batch = aggregator.add(args.code, snapshot.samples[args.code])
        batch.extend(aggregator.close_before(captured))
        if batch:
            write_rows(settings, "minute_bars", batch)
            written += len(batch)
    tail = aggregator.flush_all()
    if tail:
        write_rows(settings, "minute_bars", tail)
        written += len(tail)
    record_day_rows(settings, "minute_bars", day)
    print(
        json.dumps(
            {
                "date": day,
                "code": args.code,
                "polls": polls,
                "written": written,
                "spool": str(spool.root),
                "note": "synthetic rows; delete them before trusting the day's coverage",
            },
            ensure_ascii=False,
            indent=2,
        )
    )


def collector_dir():
    from pathlib import Path

    return Path(settings.intraday_spool_dir)


def main() -> None:
    parser = argparse.ArgumentParser(description="Intraday minute pipeline tools")
    sub = parser.add_subparsers(dest="command", required=True)

    sub.add_parser("status", help="print collector status")

    replay = sub.add_parser("replay", help="rebuild a day from the snapshot spool")
    replay.add_argument("--date", required=True)
    replay.add_argument("--spool", default="", help="override spool directory")

    reconcile = sub.add_parser("reconcile", help="fill a day's minute gaps")
    reconcile.add_argument("--date", required=True)
    reconcile.add_argument("--codes", default="")
    reconcile.add_argument("--min-bars", type=int, default=200)
    reconcile.add_argument("--batch-size", type=int, default=30)
    reconcile.add_argument("--interval", type=float, default=0.2)
    reconcile.add_argument("--max-batches", type=int, default=0)
    reconcile.add_argument("--bse", action="store_true")

    simulate = sub.add_parser("simulate", help="drive the pipeline with synthetic samples")
    simulate.add_argument("--code", default="ZZ9001")
    simulate.add_argument("--date", required=True)
    simulate.add_argument("--start", default="09:30")
    simulate.add_argument("--minutes", type=int, default=2)
    simulate.add_argument("--interval", type=int, default=10)
    simulate.add_argument("--spool", default="")

    args = parser.parse_args()
    {"status": cmd_status, "replay": cmd_replay, "reconcile": cmd_reconcile, "simulate": cmd_simulate}[
        args.command
    ](args)


if __name__ == "__main__":
    main()
