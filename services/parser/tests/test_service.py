"""Integration tests against a real PostgreSQL (skipped when DB is unreachable).

Run inside the parser container/compose network:
    python -m unittest discover -s tests -t .
Each test creates an isolated temporary parser schema and drops it afterwards.
"""

from __future__ import annotations

import dataclasses
import json
import unittest
import uuid

import psycopg

from app import service
from app.config import load_settings


class ServiceIntegrationTest(unittest.TestCase):
    settings = None

    @classmethod
    def setUpClass(cls) -> None:
        base = load_settings()
        try:
            with psycopg.connect(base.database_url, connect_timeout=3):
                pass
        except Exception as exc:  # noqa: BLE001
            raise unittest.SkipTest(f"database unavailable: {exc}")
        cls.base_settings = base

    def setUp(self) -> None:
        self.settings = dataclasses.replace(
            self.base_settings,
            parser_schema=f"parser_test_{uuid.uuid4().hex[:10]}",
            unknown_sample_max_chars=20,
            unknown_sample_limit=2,
        )
        service.ensure_schema(self.settings)

    def tearDown(self) -> None:
        try:
            with psycopg.connect(self.settings.database_url, autocommit=True) as conn:
                conn.execute(f'DROP SCHEMA IF EXISTS "{self.settings.parser_schema}" CASCADE')
        except Exception:
            pass

    def test_seed_parse_unknowns_samples_and_limit(self) -> None:
        s = self.settings
        # Preview (record=false) never creates unknowns.
        preview = service.parse_text(s, "资金流入")
        self.assertEqual(preview["grammar_version"], 1)
        self.assertEqual(preview["warnings"], ["未识别：资金流入"])
        self.assertEqual(service.list_unknowns(s)["total"], 0)

        long_text = "资金流入,非ST" + "x" * 60
        for _ in range(3):
            service.parse_text(s, long_text, record=True)
        listing = service.list_unknowns(s)
        self.assertEqual(listing["total"], 1)
        item = listing["items"][0]
        self.assertEqual(item["normalized"], "资金流入")
        self.assertEqual(item["count"], 3)
        self.assertEqual(item["sample_count"], 2)
        samples = service.unknown_samples(s, "资金流入")
        self.assertEqual(len(samples["samples"]), 2)
        self.assertLessEqual(len(samples["samples"][0]["sample_text"]), 20)

        # Status operations and recheck no-op behavior.
        service.set_unknown_status(s, "资金流入", "ignored")
        self.assertEqual(service.list_unknowns(s, status="ignored")["total"], 1)
        with self.assertRaises(service.ParserServiceError):
            service.set_unknown_status(s, "资金流入", "bogus")
        # Another record re-opens (unless ignored stays ignored).
        service.parse_text(s, "资金流入", record=True)
        self.assertEqual(service.list_unknowns(s, status="ignored")["total"], 1)
        self.assertEqual(service.list_unknowns(s, status="open")["total"], 0)

    def test_grammar_publish_hot_reload_rollback_and_recheck(self) -> None:
        s = self.settings
        # Reset an isolated unknown sample for recheck.
        service.parse_text(s, "资金流入", record=True)
        before = service.parse_text(s, "资金流入")
        self.assertEqual(before["warnings"], ["未识别：资金流入"])

        active = service.get_active(s)
        draft = service.create_draft(s, note="hot reload", definition=None)
        definition = json.loads(json.dumps(draft["definition"]))
        definition["synonyms"].append({"from": "资金流入", "to": "昨日未涨停"})
        updated = service.update_draft(s, draft["id"], definition, "add 资金流入")
        self.assertEqual(updated["status"], "draft")
        # Draft isn't active yet.
        self.assertEqual(service.parse_text(s, "资金流入")["warnings"], ["未识别：资金流入"])
        # Direct publish without contract succeeds structurally and reloads.
        published = service.publish_grammar(s, draft["id"])
        self.assertEqual(published["status"], "active")
        after = service.parse_text(s, "资金流入")
        self.assertEqual(after["grammar_version"], published["version"])
        self.assertEqual(after["warnings"], [])
        self.assertEqual(after["ir"]["conditions"], [
            {"field": "prev_limit_up", "op": "eq", "value": False}
        ])
        # Recheck reports the historical sample now resolves.
        check = service.recheck_unknowns(s)
        self.assertIn("资金流入", check["resolved"])
        service.recheck_unknowns(s, apply=True)
        self.assertEqual(service.list_unknowns(s, status="resolved")["total"], 1)
        # Rollback to the archived original version.
        rolled = service.activate_grammar(s, active.id)
        self.assertEqual(rolled["status"], "active")
        back = service.parse_text(s, "资金流入")
        self.assertEqual(back["grammar_version"], active.version)
        self.assertEqual(back["warnings"], ["未识别：资金流入"])
        # Editing an active/non-draft is rejected.
        with self.assertRaises(service.ParserServiceError) as ctx:
            service.update_draft(s, active.id, definition)
        self.assertEqual(ctx.exception.status, 409)
        # Test endpoint with baseline comparison.
        test = service.test_grammar(s, draft["id"], ["资金流入", "非ST"], compare_active=True)
        self.assertEqual(len(test["results"]), 2)
        self.assertIn("summary", test)
        self.assertEqual(test["results"][0]["warnings"], [])
        self.assertTrue(test["results"][0]["baseline"]["warnings"])

    def test_delete_draft_only(self) -> None:
        s = self.settings
        active = service.get_active(s)
        draft = service.create_draft(s, note="delete me")
        self.assertEqual(draft["status"], "draft")
        service.delete_draft(s, draft["id"])
        with self.assertRaises(service.ParserServiceError) as ctx:
            service.get_grammar(s, draft["id"])
        self.assertEqual(ctx.exception.status, 404)
        # Active and archived snapshots are immutable history: never deletable.
        with self.assertRaises(service.ParserServiceError) as active_ctx:
            service.delete_draft(s, active.id)
        self.assertEqual(active_ctx.exception.status, 409)
        published = service.publish_grammar(s, service.create_draft(s, note="archive me")["id"])
        with self.assertRaises(service.ParserServiceError) as archived_ctx:
            service.delete_draft(s, active.id)
        self.assertEqual(archived_ctx.exception.status, 409)
        with self.assertRaises(service.ParserServiceError) as current_ctx:
            service.delete_draft(s, published["id"])
        self.assertEqual(current_ctx.exception.status, 409)

    def test_contract_required_validation_and_cardinality(self) -> None:
        s = self.settings
        draft = service.create_draft(s, definition=None)
        contract = {
            "version": 1,
            "fields": [
                {
                    "id": "is_st",
                    "value_type": "bool",
                    "ops": ["eq", "neq"],
                    "domains": ["screening"],
                    "window": False,
                }
            ],
        }
        # The full v1 grammar references many fields, so validating it against a
        # one-field contract must fail clearly.
        report = service.validate_grammar(s, draft["id"], contract)
        self.assertFalse(report["valid"])
        self.assertTrue(any("unknown field" in e for e in report["errors"]))
        self.assertFalse(report["warnings"])
        # Empty/no contract only warns.
        report2 = service.validate_grammar(s, draft["id"], None)
        self.assertTrue(report2["valid"])
        self.assertTrue(report2["warnings"])


if __name__ == "__main__":
    unittest.main()
