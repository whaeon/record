"""Tests for the single-source dataset display metadata (T-119)."""

from __future__ import annotations

import unittest

from app.catalog import DATASET_DISPLAY, FIELD_LABELS, SOURCE_LABELS, metadata_payload
from app.contract import contract_payload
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


if __name__ == "__main__":
    unittest.main()
