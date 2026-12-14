"""Unit tests for the TDX binary parsers (T-107).

Run from ``services/datasource``:
    python -m unittest discover -s tests -t .
"""

from __future__ import annotations

import unittest

from app.tdx_parse import (
    DAY_RECORD,
    MIN_RECORD,
    market_for_code,
    market_matches,
    parse_day_bytes,
    parse_filename,
    parse_minute_bytes,
)


def pack_day(date: int, o: int, h: int, l: int, c: int, amount: float, volume: int) -> bytes:
    return DAY_RECORD.pack(date, o, h, l, c, amount, volume, 0)


def pack_minute(date: int, minute: int, o: float, h: float, l: float, c: float, volume: int) -> bytes:
    return MIN_RECORD.pack(date, minute, o, h, l, c, 0.0, volume, 0)


class TdxParseTest(unittest.TestCase):
    def test_day_record(self) -> None:
        data = pack_day(20261211, 153868, 155000, 151060, 154200, 7.6e9, 4_968_500)
        result = parse_day_bytes(data)
        self.assertEqual(result.skipped, 0)
        self.assertEqual(len(result.rows), 1)
        row = result.rows[0]
        self.assertEqual(row.date, "2026-12-11")
        self.assertAlmostEqual(row.open, 1538.68)
        self.assertAlmostEqual(row.high, 1550.0)
        self.assertAlmostEqual(row.low, 1510.6)
        self.assertAlmostEqual(row.close, 1542.0)
        self.assertEqual(row.volume, 4_968_500)

    def test_day_invalid_and_duplicate(self) -> None:
        bad = pack_day(0, 0, 0, 0, 0, 0.0, 0)
        row = pack_day(20261211, 1000, 1100, 900, 1050, 1.0, 100)
        result = parse_day_bytes(bad + row + row)
        self.assertEqual(result.skipped, 1)
        self.assertEqual(result.duplicates, 1)
        self.assertEqual(len(result.rows), 1)

    def test_minute_record(self) -> None:
        raw_date = (2026 - 2004) * 2048 + 12 * 100 + 11
        data = pack_minute(raw_date, 9 * 60 + 30, 1538.68, 1538.68, 1538.68, 1538.68, 86_600)
        result = parse_minute_bytes(data)
        self.assertEqual(len(result.rows), 1)
        row = result.rows[0]
        self.assertEqual(row.date, "2026-12-11")
        self.assertEqual((row.ts.hour, row.ts.minute), (9, 30))
        self.assertEqual(row.volume, 86_600)

    def test_market_guard_rejects_index_codes(self) -> None:
        # sh000010/sh000016 are SSE indexes whose codes collide with SZ stocks.
        self.assertFalse(market_matches("sh", "000010"))
        self.assertFalse(market_matches("sh", "000016"))
        self.assertFalse(market_matches("sz", "600519"))
        self.assertTrue(market_matches("sh", "600519"))
        self.assertTrue(market_matches("sz", "000010"))
        self.assertTrue(market_matches("sz", "300750"))
        self.assertTrue(market_matches("bj", "430047"))
        self.assertEqual(market_for_code("688981"), "sh")
        self.assertIsNone(market_for_code("999999"))

    def test_minute_5_period_filename(self) -> None:
        self.assertEqual(parse_filename("sh600519.lc5"), ("sh", "600519", "lc5"))

    def test_day_partial_record_dropped(self) -> None:
        data = pack_day(20261211, 1000, 1100, 900, 1050, 1.0, 100) + b"\x00" * 5
        result = parse_day_bytes(data)
        self.assertEqual(len(result.rows), 1)
        self.assertEqual(result.skipped, 1)

    def test_minute_outside_session(self) -> None:
        raw_date = (2026 - 2004) * 2048 + 12 * 100 + 11
        data = pack_minute(raw_date, 8 * 60, 10.0, 10.0, 10.0, 10.0, 100)
        result = parse_minute_bytes(data)
        self.assertEqual(result.skipped, 1)
        self.assertEqual(result.rows, [])

    def test_filename(self) -> None:
        self.assertEqual(parse_filename("vipdoc/sh/lday/sh600519.day"), ("sh", "600519", "day"))
        self.assertEqual(parse_filename("sz000001.lc5"), ("sz", "000001", "lc5"))
        self.assertEqual(parse_filename("vipdoc\\bj\\lday\\BJ430047.DAY"), ("bj", "430047", "day"))
        self.assertIsNone(parse_filename("600519.day"))
        self.assertIsNone(parse_filename("sh600519.txt"))
        self.assertIsNone(parse_filename("sh60051.day"))


if __name__ == "__main__":
    unittest.main()
