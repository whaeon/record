"""Unit tests for the corporate-actions dataset (T-151)."""

from __future__ import annotations

import unittest
from unittest.mock import patch

import pandas as pd

from app.contract import DATASET_CONTRACTS
from app.provider.akshare_provider import AkshareProvider
from app.provider.base import ProviderError


def frame(rows):
    columns = [
        "报告期",
        "方案进度",
        "除权除息日",
        "送转股份-送股比例",
        "送转股份-转股比例",
        "现金分红-现金分红比例",
    ]
    if not rows:
        return pd.DataFrame(columns=columns)
    return pd.DataFrame(rows, columns=columns)


class CorporateActionsProviderTest(unittest.TestCase):
    def test_normalize_per_share_and_range_filters(self):
        provider = AkshareProvider(min_interval=0, jitter=0)
        df = frame([
            # 10派4.20元 -> 0.42 元/股
            ("2025-12-31", "实施分配", "2026-07-16", None, None, "4.20"),
            # 10送3转2派1 -> 0.3 送股 + 0.2 转增 + 0.1 现金
            ("2025-06-30", "实施分配", "2025-09-01", "3", "2", "1"),
            # 未实施/无除权日/范围外/全零都应丢弃
            ("2024-12-31", "董事会预案", "2025-05-01", "1", None, "1"),
            ("2024-06-30", "实施分配", "", "1", None, "1"),
            ("2023-12-31", "实施分配", "2024-06-01", "1", None, "1"),
            ("2022-12-31", "实施分配", "2023-06-01", "0", "0", "0"),
        ])
        rows = provider._normalize_corporate_actions("600000", df, "2025-01-01", "2026-12-31")
        self.assertEqual([r["date"] for r in rows], ["2025-09-01", "2026-07-16"])
        first = rows[0]
        self.assertEqual(first["code"], "600000")
        self.assertAlmostEqual(first["cash_dividend"], 0.1)
        self.assertAlmostEqual(first["bonus_shares"], 0.3)
        self.assertAlmostEqual(first["transfer_shares"], 0.2)
        self.assertEqual(first["report_period"], "2025-06-30")
        second = rows[1]
        self.assertAlmostEqual(second["cash_dividend"], 0.42)
        self.assertEqual(second["bonus_shares"], 0.0)
        self.assertEqual(second["schema_version"], 1)

    def test_normalize_merges_same_ex_date_and_ignores_empty(self):
        provider = AkshareProvider(min_interval=0, jitter=0)
        self.assertEqual(provider._normalize_corporate_actions("000001", frame([])), [])
        df = frame([
            ("2024-12-31", "实施分配", "2025-06-10", None, None, "2.00"),
            ("2025-06-30", "实施分配", "2025-06-10", "1", "1", "0.50"),
        ])
        rows = provider._normalize_corporate_actions("000001", df)
        self.assertEqual(len(rows), 1)
        self.assertAlmostEqual(rows[0]["cash_dividend"], 0.25)
        self.assertAlmostEqual(rows[0]["bonus_shares"], 0.1)
        self.assertAlmostEqual(rows[0]["transfer_shares"], 0.1)

    def test_fetch_batches_codes_and_filters_range(self):
        provider = AkshareProvider(min_interval=0, jitter=0)
        data = {
            "600000": frame([
                ("2025-12-31", "实施分配", "2026-07-16", None, None, "4.20"),
                ("2024-12-31", "实施分配", "2025-07-18", None, None, "4.10"),
            ]),
            "000001": frame([]),
        }
        with patch("akshare.stock_fhps_detail_em", side_effect=lambda symbol: data[symbol]):
            result = provider._fetch_corporate_actions({
                "codes": ["sh600000", "sz000001"],
                "start": "2026-01-01",
                "end": "2026-12-31",
            })
        self.assertEqual(result.dataset, "corporate_actions")
        self.assertEqual(result.schema_version, 1)
        self.assertEqual(len(result.rows), 1)
        self.assertEqual(result.rows[0]["date"], "2026-07-16")
        self.assertEqual(result.rows[0]["code"], "600000")
        self.assertAlmostEqual(result.rows[0]["cash_dividend"], 0.42)
        self.assertEqual(result.meta["codes_requested"], 2)
        self.assertEqual(result.meta["partial_errors"], [])

    def test_fetch_requires_explicit_codes(self):
        provider = AkshareProvider(min_interval=0, jitter=0)
        with self.assertRaises(ProviderError) as ctx:
            provider._fetch_corporate_actions({})
        self.assertEqual(ctx.exception.code, "invalid_params")

    def test_contract_declares_sparse_code_batch_collection(self):
        contract = DATASET_CONTRACTS["corporate_actions"]
        self.assertFalse(contract.default_scheduled)
        self.assertFalse(contract.auto_backfill)
        self.assertTrue(contract.empty_ok)
        self.assertTrue(contract.accept_empty_rows)
        self.assertTrue(contract.supports_range)
        self.assertEqual(contract.backfill_unit, "code_batch")
        self.assertEqual(contract.min_rows, 0)


if __name__ == "__main__":
    unittest.main()
