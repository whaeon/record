"""Unit tests for the 同花顺 limit provider helpers."""

from __future__ import annotations

import unittest

from app.provider.ths_limit import ThsLimitProvider, _consecutive_from_high_days


class ThsLimitTest(unittest.TestCase):
    def test_consecutive_from_high_days(self) -> None:
        self.assertEqual(_consecutive_from_high_days("首板"), 1)
        self.assertEqual(_consecutive_from_high_days("2天2板"), 2)
        self.assertEqual(_consecutive_from_high_days("4天3板"), 3)
        self.assertIsNone(_consecutive_from_high_days(None))
        self.assertIsNone(_consecutive_from_high_days(""))

    def test_capabilities_include_limit_pool(self) -> None:
        caps = ThsLimitProvider().capabilities()
        self.assertIn("limit_reason", caps)
        self.assertIn("limit_pool", caps)


if __name__ == "__main__":
    unittest.main()
