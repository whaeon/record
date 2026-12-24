"""Unit tests for the core index market adapter (T-139)."""

from __future__ import annotations

import unittest
from unittest.mock import patch

from app.catalog import READ_SPECS
from app.contract import DATASET_CONTRACTS
from app.provider.index_market import CORE_INDICES, IndexMarketProvider
from app.provider.base import OutOfRange, ProviderError


class IndexMarketProviderTest(unittest.TestCase):
    def setUp(self) -> None:
        self.provider = IndexMarketProvider()

    def test_core_indices_are_market_prefixed_and_declared(self) -> None:
        self.assertEqual(len(CORE_INDICES), 9)
        for symbol, name, market, _order in CORE_INDICES:
            self.assertIn(symbol[:2], ("sh", "sz", "bj"))
            self.assertEqual(symbol[:2], market)
            self.assertTrue(name)
        self.assertEqual(len({row[0] for row in CORE_INDICES}), 9)
        result = self.provider.fetch("indices", {"date": "2026-12-23"})
        self.assertEqual(len(result.rows), 9)
        self.assertTrue(all(row["date"] == "2026-12-23" for row in result.rows))
        self.assertEqual(result.schema_version, 1)

    def test_dataset_contracts_and_symbol_filter_column(self) -> None:
        for name in ("indices", "index_daily_bars", "index_minute_bars", "index_quotes"):
            self.assertIn(name, DATASET_CONTRACTS)
        self.assertEqual(READ_SPECS["index_daily_bars"].code_col, "symbol")
        self.assertEqual(READ_SPECS["index_minute_bars"].code_col, "symbol")
        self.assertEqual(READ_SPECS["index_quotes"].code_col, "symbol")

    def test_daily_bars_derive_pre_close_pct_and_filter_range(self) -> None:
        frame = [
            {"date": "2026-12-18", "open": 100, "high": 104, "low": 99, "close": 102, "volume": 1000},
            {"date": "2026-12-21", "open": 102, "high": 108, "low": 101, "close": 105, "volume": 1200},
            {"date": "2026-12-22", "open": 105, "high": 109, "low": 103, "close": 107.1, "volume": 1500},
        ]
        with patch("app.provider.index_market._load_daily_frame", return_value=frame), \
                patch("app.provider.index_market.time.sleep", return_value=None):
            result = self.provider.fetch("index_daily_bars", {"start": "2026-12-21", "end": "2026-12-22"})
        self.assertEqual(len(result.rows), len(CORE_INDICES) * 2)
        first = [r for r in result.rows if r["symbol"] == "sh000300" and r["date"] == "2026-12-21"][0]
        second = [r for r in result.rows if r["symbol"] == "sh000300" and r["date"] == "2026-12-22"][0]
        self.assertAlmostEqual(first["pre_close"], 102.0)
        self.assertAlmostEqual(first["pct_chg"], (105 - 102) / 102 * 100)
        self.assertAlmostEqual(second["pre_close"], 105.0)
        self.assertAlmostEqual(second["pct_chg"], 2.0)
        self.assertIsNone(first["amount"])

    def test_minute_bars_filter_dates_and_parse_amount(self) -> None:
        payload = [
            {"day": "2026-12-22 15:00:00", "open": "10", "high": "10.2", "low": "9.9", "close": "10.1", "volume": "1000", "amount": "10100"},
            {"day": "2026-12-23 09:31:00", "open": "10.1", "high": "10.3", "low": "10.0", "close": "10.2", "volume": "2000", "amount": "20400"},
        ]
        with patch("app.provider.index_market._http_json", return_value=payload):
            result = self.provider.fetch("index_minute_bars", {"date": "2026-12-23"})
        self.assertEqual(len(result.rows), len(CORE_INDICES))
        row = result.rows[0]
        self.assertEqual(row["date"], "2026-12-23")
        self.assertEqual(row["ts"].isoformat(), "2026-12-23T09:31:00+08:00")
        self.assertAlmostEqual(row["amount"], 20400.0)
        self.assertEqual(row["schema_version"], 1)

    def test_minute_out_of_range_when_window_has_no_rows(self) -> None:
        with patch("app.provider.index_market._http_json", return_value=[]):
            with self.assertRaises(OutOfRange):
                self.provider.fetch("index_minute_bars", {"date": "2020-01-02"})

    def test_quotes_parse_tencent_fields(self) -> None:
        fields = [""] * 40
        fields[0] = "1"
        fields[1] = "上证指数"
        fields[2] = "000001"
        fields[3] = "3578.77"
        fields[4] = "3603.06"
        fields[5] = "3592.74"
        fields[6] = "374649945"
        fields[30] = "20261223145048"
        fields[32] = "-0.67"
        fields[33] = "3606.91"
        fields[34] = "3568.37"
        fields[37] = "56247761"
        text = 'v_sh000001="' + "~".join(fields) + '";'
        with patch("app.provider.index_market._http_bytes", return_value=text.encode("gbk")):
            result = self.provider.fetch("index_quotes", {"date": "2026-12-23"})
        self.assertEqual(len(result.rows), 1)
        row = result.rows[0]
        self.assertEqual(row["symbol"], "sh000001")
        self.assertEqual(row["price"], 3578.77)
        self.assertAlmostEqual(row["volume"], 37464994500.0)
        self.assertAlmostEqual(row["amount"], 562477610000.0)
        self.assertEqual(row["quote_time"], "2026-12-23T14:50:48+08:00")

    def test_quotes_out_of_range_for_other_day(self) -> None:
        text = 'v_sh000001="' + "~".join(["1", "上证指数", "000001", "1", "1", "1", "1"] + ["0"] * 23 + ["20261223145048", "0", "0", "1", "1", "0", "0", "0", "1"]) + '";'
        with patch("app.provider.index_market._http_bytes", return_value=text.encode("gbk")):
            with self.assertRaises(OutOfRange):
                self.provider.fetch("index_quotes", {"date": "2026-12-22"})


    def test_daily_bars_fill_lagging_symbols_from_minute_aggregation(self) -> None:
        # Simulate two indices whose Sina daily endpoint still stops at 12-23
        # while the requested 12-24 single-day fetch is due.
        def load(symbol: str):
            rows = [
                {"date": "2026-12-23", "open": 100, "high": 104, "low": 99, "close": 102, "volume": 1000},
            ]
            if symbol not in ("sz399001", "sz399006"):
                rows.append({"date": "2026-12-24", "open": 102, "high": 106, "low": 101, "close": 105, "volume": 1100})
            return rows

        def minute(symbol: str, start: str, end: str):
            if symbol in ("sz399001", "sz399006") and start <= "2026-12-24" <= end:
                return {
                    "2026-12-24": {
                        "open": 102.0, "high": 105.5, "low": 101.5, "close": 104.0, "volume": 1200.0,
                    }
                }
            return {}

        with patch("app.provider.index_market._market_today", return_value="2026-12-24"), \
                patch("app.provider.index_market._load_daily_frame", side_effect=load), \
                patch.object(self.provider, "_minute_daily_bars", side_effect=minute), \
                patch("app.provider.index_market.time.sleep", return_value=None):
            result = self.provider.fetch("index_daily_bars", {"date": "2026-12-24"})
        self.assertEqual(result.schema_version, 2)
        self.assertEqual(len(result.rows), 9)
        self.assertEqual({r["symbol"] for r in result.rows}, {row[0] for row in CORE_INDICES})
        fallback = [r for r in result.rows if r["symbol"] == "sz399001"][0]
        self.assertEqual(fallback["date"], "2026-12-24")
        self.assertAlmostEqual(fallback["open"], 102.0)
        self.assertAlmostEqual(fallback["high"], 105.5)
        self.assertAlmostEqual(fallback["low"], 101.5)
        self.assertAlmostEqual(fallback["close"], 104.0)
        self.assertAlmostEqual(fallback["pre_close"], 102.0)
        self.assertAlmostEqual(fallback["pct_chg"], (104.0 - 102.0) / 102.0 * 100.0)
        self.assertEqual(fallback["volume"], 1200.0)
        self.assertIsNone(fallback["amount"])
        self.assertEqual(fallback["schema_version"], 2)
        self.assertIn("minute fallback", result.raw)

    def test_daily_bars_single_date_rejects_incomplete_symbols(self) -> None:
        def load(symbol: str):
            if symbol == "sh000001":
                return [
                    {"date": "2026-12-23", "open": 100, "high": 104, "low": 99, "close": 102, "volume": 1000},
                    {"date": "2026-12-24", "open": 102, "high": 106, "low": 101, "close": 105, "volume": 1100},
                ]
            return [
                {"date": "2026-12-23", "open": 100, "high": 104, "low": 99, "close": 102, "volume": 1000},
            ]

        with patch("app.provider.index_market._market_today", return_value="2026-12-24"), \
                patch("app.provider.index_market._load_daily_frame", side_effect=load), \
                patch.object(self.provider, "_minute_daily_bars", return_value={}), \
                patch("app.provider.index_market.time.sleep", return_value=None):
            with self.assertRaises(OutOfRange) as ctx:
                self.provider.fetch("index_daily_bars", {"date": "2026-12-24"})
        self.assertIn("incomplete index daily bars", ctx.exception.message)
        self.assertIn("sh000300", ctx.exception.message)

    def test_minute_fallback_ignores_partial_day_bars(self) -> None:
        payload = [
            {
                "day": f"2026-12-24 09:{30 + i:02d}:00",
                "open": "10", "high": "10.2", "low": "9.9", "close": "10.1", "volume": "100",
            }
            for i in range(10)
        ]
        payload.append({
            "day": "2026-12-23 15:00:00",
            "open": "10", "high": "10.2", "low": "9.9", "close": "10.1", "volume": "100",
        })
        with patch("app.provider.index_market._http_json", return_value=payload):
            got = self.provider._minute_daily_bars("sh000300", "2026-12-23", "2026-12-24")
        self.assertEqual(got, {})


if __name__ == "__main__":
    unittest.main()
