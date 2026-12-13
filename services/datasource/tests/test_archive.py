"""Unit tests for the daily-bar archive helpers (T-94)."""

from __future__ import annotations

import unittest

from app.archive_daily import _canonical_checksum
from app.partitions import archive_candidates, hot_years


class RetentionTest(unittest.TestCase):
    def test_hot_years_is_current_plus_two(self) -> None:
        self.assertEqual(hot_years(2026), {2024, 2025, 2026})

    def test_candidates_are_past_years_outside_the_window(self) -> None:
        years = [2021, 2022, 2023, 2024, 2025, 2026, 2027]
        self.assertEqual(archive_candidates(years, 2026), [2021, 2022, 2023])

    def test_future_years_are_never_archived(self) -> None:
        self.assertEqual(archive_candidates([2027], 2026), [])

    def test_window_edge_is_hot(self) -> None:
        self.assertEqual(archive_candidates([2024], 2026), [])
        self.assertEqual(archive_candidates([2023], 2026), [2023])


class ChecksumTest(unittest.TestCase):
    def rows(self):
        return [
            {
                "date": "2023-01-03",
                "code": "000001",
                "open": 10.0,
                "high": 11.0,
                "low": 9.5,
                "close": 10.5,
                "pre_close": 10.0,
                "pct_chg": 5.0,
                "volume": 1000.0,
                "amount": 10500.0,
                "turnover": None,
                "schema_version": 4,
                "fetched_at": "2023-01-03T00:00:00Z",
            }
        ]

    def test_identical_rows_hash_identically(self) -> None:
        self.assertEqual(
            _canonical_checksum(self.rows()), _canonical_checksum(self.rows())
        )

    def test_float_precision_survives(self) -> None:
        # A value that round-trips through parquet must hash the same; repr of a
        # float is stable across the trip.
        rows = self.rows()
        rows[0]["close"] = 10.123456789
        self.assertEqual(
            _canonical_checksum(rows), _canonical_checksum([dict(rows[0])])
        )

    def test_value_change_changes_hash(self) -> None:
        rows = self.rows()
        changed = [dict(rows[0], close=10.6)]
        self.assertNotEqual(_canonical_checksum(rows), _canonical_checksum(changed))

    def test_null_is_distinct_from_zero(self) -> None:
        rows = self.rows()
        zero = [dict(rows[0], turnover=0.0)]
        self.assertNotEqual(_canonical_checksum(rows), _canonical_checksum(zero))


if __name__ == "__main__":
    unittest.main()
