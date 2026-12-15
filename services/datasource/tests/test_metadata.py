"""Tests for the single-source dataset display metadata (T-119)."""

from __future__ import annotations

import unittest

from app import ingestion
from app import api_datasets, main
from app.catalog import (
    DATASET_DISPLAY,
    FIELD_LABELS,
    READ_SPECS,
    SOURCE_LABELS,
    WRITE_SPECS,
    metadata_payload,
)
from app.contract import DATASET_CONTRACTS, contract_payload
from app.provider.base import DATASETS
from app.providers import registry


class DatasetMetadataTest(unittest.TestCase):
    def test_every_dataset_has_display_and_contract_metadata(self) -> None:
        self.assertEqual(set(DATASET_DISPLAY), set(DATASETS))
        payload = metadata_payload()
        self.assertEqual(set(payload["datasets"]), set(DATASETS))
        contracts = {item["name"]: item for item in contract_payload()}
        for name in DATASETS:
            meta = payload["datasets"][name]
            self.assertTrue(meta["label"])
            self.assertTrue(meta["purpose"])
            self.assertEqual(contracts[name]["purpose"], meta["purpose"])

    def test_every_provider_has_a_diagnostic_label(self) -> None:
        self.assertEqual(set(registry.names()), set(SOURCE_LABELS))
        for name in registry.names():
            self.assertTrue(SOURCE_LABELS[name])

    def test_date_column_label_is_available(self) -> None:
        self.assertIn("date", FIELD_LABELS)
        self.assertTrue(FIELD_LABELS["date"])

    def test_contract_exposes_collection_shape_for_go(self) -> None:
        contracts = {item["name"]: item for item in contract_payload()}
        self.assertTrue(contracts["daily_bars"]["close_check"])
        self.assertTrue(contracts["daily_bars"]["backfill_unit"] == "code_batch")
        self.assertTrue(contracts["limit_pool"]["no_data_on_out_of_range"])
        self.assertEqual(contracts["limit_pool"]["min_schema_version"], 3)
        self.assertEqual(contracts["free_float"]["row_scope"], "as_of")
        self.assertFalse(contracts["free_float"]["ledger_source"])
        self.assertFalse(contracts["securities"]["ledger_source"])
        self.assertTrue(contracts["limit_reason"]["ledger_source"])
        self.assertEqual(contracts["minute_bars"]["coverage_unit"], "codes")
        self.assertFalse(contracts["minute_bars"]["auto_backfill"])
        self.assertEqual(contracts["suspension"]["backfill_unit"], "trading_day")
        self.assertEqual(contracts["securities"]["table"], "securities")
        self.assertIsNone(contracts["securities"]["date_col"])
        self.assertFalse(contracts["minute_bars"]["has_fetched_at"])
        for name in DATASETS:
            c = contracts[name]
            self.assertIn("row_scope", c)
            self.assertIn("backfill_unit", c)
            self.assertIn("auto_backfill", c)

    def test_parallel_dataset_constants_removed(self) -> None:
        self.assertFalse(hasattr(ingestion, "NO_DATA_DATASETS"))
        self.assertFalse(hasattr(ingestion, "CLOSE_CHECK_DATASETS"))

    def test_all_dataset_declarations_are_complete(self) -> None:
        required_contract_keys = {
            "name", "purpose", "default_scheduled", "min_rows", "coverage_of",
            "coverage_ratio", "empty_ok", "supports_range", "backfillable",
            "snapshot", "table", "date_col", "has_fetched_at", "row_scope",
            "coverage_unit", "close_check", "no_data_on_out_of_range",
            "accept_empty_rows", "backfill_unit", "ledger_source",
            "min_schema_version", "auto_backfill",
        }
        for name in DATASETS:
            self.assertIn(name, DATASET_CONTRACTS)
            self.assertIn(name, READ_SPECS)
            self.assertIn(name, WRITE_SPECS)
            self.assertIn(name, DATASET_DISPLAY)
            self.assertTrue(DATASET_DISPLAY[name].label)
            self.assertTrue(DATASET_DISPLAY[name].purpose)
            self.assertTrue(set(READ_SPECS[name].columns) <= set(FIELD_LABELS))
            payload = DATASET_CONTRACTS[name].as_dict()
            self.assertEqual(set(payload), required_contract_keys)
            self.assertEqual(payload["table"], READ_SPECS[name].table)
            self.assertEqual(payload["date_col"], READ_SPECS[name].date_col)
            self.assertEqual(payload["has_fetched_at"], WRITE_SPECS[name].has_fetched_at)

    def test_http_payload_builders_match_declarations(self) -> None:
        self.assertEqual(main.contract(), {"datasets": contract_payload()})
        self.assertEqual(main.metadata(), metadata_payload())
        listed = api_datasets.list_datasets()["datasets"]
        self.assertEqual([item["name"] for item in listed], list(DATASETS))
        contracts = {item["name"]: item for item in contract_payload()}
        for item in listed:
            self.assertEqual(item["contract"], contracts[item["name"]])
            self.assertTrue(item["supported"])


if __name__ == "__main__":
    unittest.main()
