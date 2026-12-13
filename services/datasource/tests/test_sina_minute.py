"""Unit tests for the Sina minute adapter (T-96)."""

from __future__ import annotations

import unittest

from app.provider.sina_minute import SinaMinuteProvider


def bar(day: str, **kwargs) -> dict:
    base = {
        "day": day,
        "open": "9.330",
        "high": "9.340",
        "low": "9.300",
        "close": "9.320",
        "volume": "5539",
        "amount": "51711.0000",
    }
    base.update(kwargs)
    return base


class SinaMinuteTest(unittest.TestCase):
    def test_parses_ohlcv_and_amount(self) -> None:
        provider = SinaMinuteProvider()
        rows = provider._rows_from_series(
            "920001", [bar("2026-12-11 09:31:00")], "2026-12-11", "2026-12-11"
        )
        self.assertEqual(len(rows), 1)
        row = rows[0]
        self.assertEqual(row["code"], "920001")
        self.assertEqual(row["date"], "2026-12-11")
        self.assertEqual(row["ts"].isoformat(), "2026-12-11T09:31:00+08:00")
        self.assertEqual(row["open"], 9.33)
        self.assertEqual(row["close"], 9.32)
        self.assertEqual(row["volume"], 5539.0)  # shares, no unit conversion
        self.assertEqual(row["amount"], 51711.0)

    def test_filters_dates_outside_the_range(self) -> None:
        provider = SinaMinuteProvider()
        rows = provider._rows_from_series(
            "600000",
            [bar("2026-12-10 14:59:00"), bar("2026-12-11 09:31:00")],
            "2026-12-11",
            "2026-12-11",
        )
        self.assertEqual([r["date"] for r in rows], ["2026-12-11"])

    def test_skips_non_positive_close(self) -> None:
        provider = SinaMinuteProvider()
        rows = provider._rows_from_series(
            "600000", [bar("2026-12-11 09:31:00", close="0")], "2026-12-11", "2026-12-11"
        )
        self.assertEqual(rows, [])

    def test_missing_open_falls_back_to_close(self) -> None:
        provider = SinaMinuteProvider()
        rows = provider._rows_from_series(
            "600000", [bar("2026-12-11 09:31:00", open="")], "2026-12-11", "2026-12-11"
        )
        self.assertEqual(rows[0]["open"], 9.32)

    def test_ignores_garbage_entries(self) -> None:
        provider = SinaMinuteProvider()
        rows = provider._rows_from_series(
            "600000", ["nope", {"day": ""}, bar("2026-12-11 09:31:00")], "2026-12-11", "2026-12-11"
        )
        self.assertEqual(len(rows), 1)


if __name__ == "__main__":
    unittest.main()
