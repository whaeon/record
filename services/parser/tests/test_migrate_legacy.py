"""Tests for the one-time legacy parse-table migration helper (T-118)."""

from __future__ import annotations

import dataclasses
import json
import random
import unittest
import uuid

import psycopg
from psycopg import sql

import migrate_legacy
from app import service
from app.config import load_settings


class MigrateLegacyTest(unittest.TestCase):
    def setUp(self) -> None:
        base = load_settings()
        try:
            with psycopg.connect(base.database_url, connect_timeout=3):
                pass
        except Exception as exc:  # noqa: BLE001
            raise unittest.SkipTest(f"database unavailable: {exc}")
        self.parser_schema = f"parser_test_{uuid.uuid4().hex[:10]}"
        # user_<digits> keeps the migration's user-schema naming convention.
        self.user_schema = f"user_9{random.randint(10000000, 99999999)}"
        self.settings = dataclasses.replace(
            base,
            parser_schema=self.parser_schema,
            unknown_sample_max_chars=12,
            unknown_sample_limit=5,
        )
        with psycopg.connect(self.settings.database_url, autocommit=True) as conn:
            conn.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(self.user_schema)))
            conn.execute(
                sql.SQL(
                    """
                    CREATE TABLE {}.strategy_parse_unknowns (
                        normalized TEXT PRIMARY KEY,
                        fragment TEXT NOT NULL,
                        count INTEGER NOT NULL DEFAULT 1,
                        first_seen TEXT NOT NULL,
                        last_seen TEXT NOT NULL,
                        sample_detail TEXT NOT NULL DEFAULT '',
                        parser_version INTEGER NOT NULL DEFAULT 0,
                        status TEXT NOT NULL DEFAULT 'new'
                    )
                    """
                ).format(sql.Identifier(self.user_schema))
            )
            conn.execute(
                sql.SQL(
                    """
                    CREATE TABLE {}.strategy_parse_lexicon (
                        id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
                        phrase TEXT NOT NULL,
                        normalized TEXT NOT NULL,
                        kind TEXT NOT NULL,
                        mapping TEXT NOT NULL DEFAULT '{{}}',
                        enabled BOOLEAN NOT NULL DEFAULT TRUE,
                        source TEXT NOT NULL DEFAULT 'user',
                        created_at TEXT NOT NULL
                    )
                    """
                ).format(sql.Identifier(self.user_schema))
            )
            conn.execute(
                sql.SQL(
                    "INSERT INTO {}.strategy_parse_unknowns "
                    "(normalized, fragment, count, first_seen, last_seen, sample_detail, parser_version, status) "
                    "VALUES (%s, %s, 3, %s, %s, %s, 2, 'new'), "
                    "(%s, %s, 1, %s, %s, %s, 2, 'mapped'), "
                    "(%s, %s, 2, %s, %s, %s, 2, 'ignored')"
                ).format(sql.Identifier(self.user_schema)),
                (
                    "旧片段A",
                    "旧片段A",
                    "2026-12-12T09:00:00Z",
                    "2026-12-12T10:00:00Z",
                    "这是一个超过十二个字符的旧样本内容",
                    "旧片段B",
                    "旧片段B",
                    "2026-12-13T09:00:00Z",
                    "2026-12-13T10:00:00Z",
                    "",
                    "旧片段C",
                    "旧片段C",
                    "2026-12-14T09:00:00Z",
                    "2026-12-14T10:00:00Z",
                    "短样本",
                ),
            )
            conn.execute(
                sql.SQL(
                    "INSERT INTO {}.strategy_parse_lexicon "
                    "(phrase, normalized, kind, mapping, enabled, source, created_at) "
                    "VALUES (%s, %s, 'clause', %s, TRUE, 'user', %s)"
                ).format(sql.Identifier(self.user_schema)),
                (
                    "旧词条",
                    "旧词条",
                    json.dumps({"conditions": [{"field": "is_st", "op": "eq", "value": False}]}),
                    "2026-12-12T11:00:00Z",
                ),
            )
        service.ensure_schema(self.settings)

    def tearDown(self) -> None:
        with psycopg.connect(self.settings.database_url, autocommit=True) as conn:
            conn.execute(
                sql.SQL("DROP SCHEMA IF EXISTS {} CASCADE").format(
                    sql.Identifier(self.parser_schema)
                )
            )
            conn.execute(
                sql.SQL("DROP SCHEMA IF EXISTS {} CASCADE").format(
                    sql.Identifier(self.user_schema)
                )
            )

    def test_migrates_unknowns_samples_and_drops_legacy_tables(self) -> None:
        report = migrate_legacy.migrate_legacy(self.settings, schemas=[self.user_schema])
        self.assertEqual(report["totals"]["unknowns"], 3)
        self.assertEqual(report["totals"]["samples"], 2)
        self.assertEqual(report["totals"]["lexicon_entries"], 1)
        self.assertEqual(report["totals"]["tables_dropped"], 2)
        # Legacy lexicon is reported, never silently promoted into a grammar.
        entry = report["lexicon_entries"][0]
        self.assertEqual(entry["phrase"], "旧词条")
        self.assertEqual(entry["action"], "reported_only")
        self.assertIn("recognized_by_active_grammar", entry)
        self.assertEqual(len(report["schemas"]), 1)
        self.assertEqual(report["schemas"][0]["unknowns_migrated"], 3)

        with psycopg.connect(self.settings.database_url) as conn:
            rows = conn.execute(
                sql.SQL(
                    "SELECT normalized, count, status, first_grammar_version, last_grammar_version "
                    "FROM {}.parse_unknowns ORDER BY normalized"
                ).format(sql.Identifier(self.parser_schema))
            ).fetchall()
            self.assertEqual(
                rows,
                [
                    ("旧片段A", 3, "open", 0, 0),
                    ("旧片段B", 1, "resolved", 0, 0),
                    ("旧片段C", 2, "ignored", 0, 0),
                ],
            )
            samples = conn.execute(
                sql.SQL(
                    "SELECT normalized, length(sample_text), grammar_version, sample_text "
                    "FROM {}.parse_unknown_samples ORDER BY normalized"
                ).format(sql.Identifier(self.parser_schema))
            ).fetchall()
            self.assertEqual(len(samples), 2)
            self.assertEqual(samples[0][0], "旧片段A")
            self.assertEqual(samples[0][1], 12)
            self.assertEqual(samples[0][2], 0)
            self.assertEqual(samples[0][3], "这是一个超过十二个字符的")
            self.assertEqual(samples[1][0], "旧片段C")
            # Legacy tables are gone and a rerun is a no-op.
            for table in ("strategy_parse_unknowns", "strategy_parse_lexicon"):
                exists = conn.execute(
                    "SELECT 1 FROM information_schema.tables WHERE table_schema=%s AND table_name=%s",
                    (self.user_schema, table),
                ).fetchone()
                self.assertIsNone(exists)
        second = migrate_legacy.migrate_legacy(self.settings, schemas=[self.user_schema])
        self.assertEqual(second["schemas"], [])
        self.assertEqual(second["totals"]["tables_dropped"], 0)


if __name__ == "__main__":
    unittest.main()
