"""Unit tests for the intraday minute aggregation rules.

Run from ``services/datasource``:
    python -m unittest discover -s tests -t .
"""

from __future__ import annotations

import unittest
from datetime import datetime, timedelta

from app.minute_agg import MinuteAggregator, Sample, minute_start
from app.minute_collector import in_session, session_phase
from app.minute_source import age_seconds
from app.provider.akshare_provider import MARKET_TZ


def at(day: str, clock: str) -> datetime:
    if len(clock) == 5:
        clock = clock + ":00"
    return datetime.fromisoformat(f"{day}T{clock}").replace(tzinfo=MARKET_TZ)


class AggregatorTest(unittest.TestCase):
    def test_single_minute_ohlc_and_volume_delta(self) -> None:
        agg = MinuteAggregator("2026-12-11")
        base = at("2026-12-11", "09:30")
        # First sample carries the opening auction volume, so its baseline is 0.
        agg.add("000001", Sample(base + timedelta(seconds=5), 10.0, 1000.0, 10_000.0))
        agg.add("000001", Sample(base + timedelta(seconds=20), 10.2, 1600.0, 16_200.0))
        agg.add("000001", Sample(base + timedelta(seconds=45), 9.9, 2000.0, 20_100.0))
        bars = agg.add("000001", Sample(base + timedelta(seconds=65), 10.1, 2300.0, 23_100.0))
        self.assertEqual(len(bars), 1)
        bar = bars[0]
        self.assertEqual(bar["ts"], base)
        self.assertEqual(bar["open"], 10.0)
        self.assertEqual(bar["close"], 9.9)
        self.assertEqual(bar["high"], 10.2)
        self.assertEqual(bar["low"], 9.9)
        self.assertEqual(bar["volume"], 2000.0)  # cumulative from the session start
        self.assertEqual(bar["amount"], 20_100.0)

    def test_second_minute_uses_previous_minute_baseline(self) -> None:
        agg = MinuteAggregator("2026-12-11")
        base = at("2026-12-11", "10:00")
        for offset, price, volume in ((5, 10.0, 1000.0), (30, 10.1, 1500.0)):
            agg.add("600000", Sample(base + timedelta(seconds=offset), price, volume, volume))
        bars = agg.add("600000", Sample(base + timedelta(seconds=70), 10.2, 1800.0, 1800.0))
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["volume"], 1500.0)
        bars = agg.add("600000", Sample(base + timedelta(seconds=100), 10.3, 2100.0, 2100.0))
        self.assertEqual(bars, [])
        bars = agg.flush_all()
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["volume"], 600.0)  # 2100 - 1500
        self.assertEqual(bars[0]["ts"], base + timedelta(minutes=1))

    def test_untraded_minute_is_skipped(self) -> None:
        agg = MinuteAggregator("2026-12-11")
        base = at("2026-12-11", "13:00")
        agg.add("000002", Sample(base + timedelta(seconds=5), 8.0, 500.0, None))
        # The first minute traded 500 shares.
        bars = agg.add("000002", Sample(base + timedelta(seconds=65), 8.0, 500.0, None))
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["volume"], 500.0)
        # The second minute kept the same cumulative volume: no trade, no bar.
        bars = agg.add("000002", Sample(base + timedelta(seconds=125), 8.1, 700.0, None))
        self.assertEqual(bars, [])

    def test_gap_restarts_baseline(self) -> None:
        agg = MinuteAggregator("2026-12-11")
        base = at("2026-12-11", "14:00")
        agg.add("000004", Sample(base + timedelta(seconds=5), 5.0, 100.0, 100.0))
        # Poll gap: the next sample belongs to 14:03, so 14:00 is closed from
        # its own last sample and 14:03 starts from its own baseline.
        bars = agg.add("000004", Sample(base + timedelta(minutes=3, seconds=5), 5.1, 400.0, 400.0))
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["ts"], base)
        self.assertEqual(bars[0]["volume"], 100.0)
        bars = agg.add("000004", Sample(base + timedelta(minutes=3, seconds=40), 5.2, 500.0, 500.0))
        self.assertEqual(bars, [])

    def test_close_before_and_flush_all(self) -> None:
        agg = MinuteAggregator("2026-12-11")
        base = at("2026-12-11", "14:55")
        agg.add("000006", Sample(base + timedelta(seconds=5), 6.0, 100.0, None))
        self.assertEqual(agg.close_before(base + timedelta(seconds=30)), [])
        bars = agg.close_before(base + timedelta(seconds=61))
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["volume"], 100.0)
        # Already closed: a repeat call must not emit the same bar twice.
        self.assertEqual(agg.close_before(base + timedelta(seconds=61)), [])
        # A later sample continues the chain from the closed minute.
        agg.add("000006", Sample(base + timedelta(minutes=1, seconds=5), 6.1, 300.0, None))
        bars = agg.flush_all()
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["volume"], 200.0)

    def test_missing_amount_stays_null(self) -> None:
        agg = MinuteAggregator("2026-12-11")
        base = at("2026-12-11", "09:30")
        agg.add("688981", Sample(base + timedelta(seconds=5), 60.0, 1000.0, None))
        bars = agg.add("688981", Sample(base + timedelta(seconds=70), 61.0, 2000.0, None))
        self.assertIsNone(bars[0]["amount"])

    def test_minute_start_is_market_time(self) -> None:
        utc = datetime.fromisoformat("2026-12-11T01:30:45").replace(tzinfo=MARKET_TZ)
        self.assertEqual(minute_start(utc).isoformat(), "2026-12-11T01:30:00+08:00")


class SessionClockTest(unittest.TestCase):
    def test_windows(self) -> None:
        self.assertTrue(in_session(at("2026-12-11", "09:15")))
        self.assertTrue(in_session(at("2026-12-11", "11:31")))
        self.assertFalse(in_session(at("2026-12-11", "11:45")))
        self.assertTrue(in_session(at("2026-12-11", "14:59")))
        self.assertFalse(in_session(at("2026-12-11", "15:10")))

    def test_phase(self) -> None:
        self.assertEqual(session_phase(at("2026-12-11", "10:00")), "morning")
        self.assertEqual(session_phase(at("2026-12-11", "12:00")), "lunch")
        self.assertEqual(session_phase(at("2026-12-11", "13:30")), "afternoon")
        self.assertEqual(session_phase(at("2026-12-11", "16:00")), "closed")

    def test_snapshot_age(self) -> None:
        now = at("2026-12-11", "10:00:30")
        self.assertEqual(age_seconds("10:00:00", now), 30.0)
        self.assertIsNone(age_seconds(None, now))


if __name__ == "__main__":
    unittest.main()
