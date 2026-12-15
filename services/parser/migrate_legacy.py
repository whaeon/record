#!/usr/bin/env python3
"""One-time migration helper for legacy user-schema parse tables (T-118).

Legacy versions of the main application wrote unrecognized fragments to
``<user_schema>.strategy_parse_unknowns`` and user-maintained lexicon rows to
``<user_schema>.strategy_parse_lexicon``. The parser service now owns
``parser.parse_unknowns`` / ``parser.parse_unknown_samples`` and grammar
versions. This helper:

* copies legacy unrecognized fragments into the parser schema (preserving
  count, first/last seen timestamps, mapped status semantics and a truncated
  sample);
* records legacy custom lexicon entries in the report (they are NOT carried
  into a grammar automatically; maintainers recreate them via /parse-admin);
* drops the legacy tables after a successful copy.

It is intentionally a standalone script outside the runtime ``app`` package so
the parser service itself never reads user business tables. It is idempotent:
once the legacy tables are gone a rerun is a no-op.
"""

from __future__ import annotations

import argparse
import json
import re
from pathlib import Path
from typing import Any

import psycopg
from psycopg import sql
from psycopg.rows import dict_row

from app import service
from app.config import Settings, load_settings

_USER_SCHEMA_RE = re.compile(r"^user_[0-9]+$")

_STATUS_MAP = {
    "new": "open",
    "mapped": "resolved",
    "ignored": "ignored",
}


def _table_exists(cur: psycopg.Cursor[Any], schema: str, table: str) -> bool:
    cur.execute(
        """
        SELECT 1
          FROM information_schema.tables
         WHERE table_schema = %s AND table_name = %s
        """,
        (schema, table),
    )
    return cur.fetchone() is not None


def _recognized_by_active(settings: Settings, phrase: str) -> bool:
    if not phrase.strip():
        return False
    try:
        active = service.get_active(settings)
        parsed = active.grammar.parse(phrase)
    except Exception:
        return False
    clauses = parsed.get("clauses") or []
    return bool(clauses) and all(c.get("status") == "recognized" for c in clauses)


def migrate_legacy(
    settings: Settings | None = None,
    *,
    schemas: list[str] | None = None,
    report_path: str | Path | None = None,
) -> dict[str, Any]:
    """Migrate legacy user-schema parse tables into the parser schema."""
    settings = settings or load_settings()
    # Ensure the parser schema/tables and seed grammar exist before importing.
    service.ensure_schema(settings)

    report: dict[str, Any] = {
        "parser_schema": settings.parser_schema,
        "unknown_sample_max_chars": settings.unknown_sample_max_chars,
        "schemas": [],
        "unknowns": [],
        "lexicon_entries": [],
        "totals": {"unknowns": 0, "samples": 0, "lexicon_entries": 0, "tables_dropped": 0},
    }

    unknown_table = sql.Identifier(settings.parser_schema, "parse_unknowns")
    sample_table = sql.Identifier(settings.parser_schema, "parse_unknown_samples")

    with psycopg.connect(settings.database_url) as conn:
        with conn.transaction():
            with conn.cursor(row_factory=dict_row) as cur:
                if schemas is None:
                    cur.execute(
                        """
                        SELECT schema_name
                          FROM information_schema.schemata
                         WHERE schema_name ~ '^user_[0-9]+$'
                         ORDER BY schema_name
                        """
                    )
                    candidates = [str(r["schema_name"]) for r in cur.fetchall()]
                else:
                    candidates = sorted(
                        s for s in schemas if _USER_SCHEMA_RE.match(s)
                    )

                for schema in candidates:
                    has_unknowns = _table_exists(cur, schema, "strategy_parse_unknowns")
                    has_lexicon = _table_exists(cur, schema, "strategy_parse_lexicon")
                    if not has_unknowns and not has_lexicon:
                        continue

                    schema_entry: dict[str, Any] = {
                        "schema": schema,
                        "unknowns_found": 0,
                        "unknowns_migrated": 0,
                        "samples_migrated": 0,
                        "lexicon_entries_found": 0,
                        "dropped_tables": [],
                    }

                    if has_lexicon:
                        lex_table = sql.Identifier(schema, "strategy_parse_lexicon")
                        cur.execute(
                            sql.SQL(
                                "SELECT id, phrase, normalized, kind, mapping, enabled, source, created_at "
                                "FROM {} ORDER BY id"
                            ).format(lex_table)
                        )
                        lex_rows = cur.fetchall()
                        schema_entry["lexicon_entries_found"] = len(lex_rows)
                        for row in lex_rows:
                            phrase = str(row.get("normalized") or row.get("phrase") or "")
                            report["lexicon_entries"].append(
                                {
                                    "schema": schema,
                                    "id": int(row["id"]),
                                    "phrase": str(row["phrase"]),
                                    "normalized": str(row["normalized"]),
                                    "kind": str(row["kind"]),
                                    "mapping": str(row["mapping"]),
                                    "enabled": bool(row["enabled"]),
                                    "source": str(row["source"] or ""),
                                    "created_at": str(row["created_at"] or ""),
                                    "recognized_by_active_grammar": _recognized_by_active(
                                        settings, phrase
                                    ),
                                    "action": "reported_only",
                                }
                            )
                            report["totals"]["lexicon_entries"] += 1

                    if has_unknowns:
                        old_table = sql.Identifier(schema, "strategy_parse_unknowns")
                        cur.execute(
                            sql.SQL(
                                "SELECT normalized, fragment, count, first_seen, last_seen, "
                                "sample_detail, parser_version, status "
                                "FROM {} ORDER BY count DESC, normalized"
                            ).format(old_table)
                        )
                        old_rows = cur.fetchall()
                        schema_entry["unknowns_found"] = len(old_rows)
                        for row in old_rows:
                            normalized = str(row.get("normalized") or "").strip()
                            if not normalized:
                                continue
                            fragment = str(row.get("fragment") or normalized).strip() or normalized
                            status = _STATUS_MAP.get(
                                str(row.get("status") or "new").strip(), "open"
                            )
                            count = max(1, int(row.get("count") or 1))
                            first_seen = str(row.get("first_seen") or "")
                            last_seen = str(row.get("last_seen") or first_seen)
                            raw_sample = str(row.get("sample_detail") or "")
                            sample = raw_sample[: settings.unknown_sample_max_chars]

                            cur.execute(
                                sql.SQL(
                                    "INSERT INTO {u} AS u "
                                    "(normalized, fragment, count, first_seen, last_seen, "
                                    " first_grammar_version, last_grammar_version, status, resolved_version) "
                                    "VALUES (%s, %s, %s, %s, %s, 0, 0, %s, NULL) "
                                    "ON CONFLICT (normalized) DO UPDATE SET "
                                    " fragment = EXCLUDED.fragment, "
                                    " count = u.count + EXCLUDED.count, "
                                    " first_seen = LEAST(u.first_seen, EXCLUDED.first_seen), "
                                    " last_seen = GREATEST(u.last_seen, EXCLUDED.last_seen), "
                                    " status = CASE WHEN u.status = 'ignored' THEN 'ignored' ELSE EXCLUDED.status END"
                                ).format(u=unknown_table),
                                (normalized, fragment, count, first_seen, last_seen, status),
                            )
                            sample_migrated = False
                            if sample:
                                cur.execute(
                                    sql.SQL(
                                        "INSERT INTO {s} (normalized, sample_text, grammar_version, seen_at) "
                                        "SELECT %s, %s, 0, %s "
                                        "WHERE NOT EXISTS ("
                                        "  SELECT 1 FROM {s} "
                                        "  WHERE normalized = %s AND sample_text = %s "
                                        "    AND grammar_version = 0 AND seen_at = %s"
                                        ")"
                                    ).format(s=sample_table),
                                    (
                                        normalized,
                                        sample,
                                        last_seen,
                                        normalized,
                                        sample,
                                        last_seen,
                                    ),
                                )
                                sample_migrated = cur.rowcount > 0

                            schema_entry["unknowns_migrated"] += 1
                            if sample_migrated:
                                schema_entry["samples_migrated"] += 1
                            report["unknowns"].append(
                                {
                                    "schema": schema,
                                    "normalized": normalized,
                                    "status": status,
                                    "count": count,
                                    "sample_chars": len(sample),
                                    "sample_migrated": sample_migrated,
                                }
                            )
                            report["totals"]["unknowns"] += 1
                            if sample_migrated:
                                report["totals"]["samples"] += 1

                    if has_lexicon:
                        cur.execute(
                            sql.SQL("DROP TABLE IF EXISTS {}").format(
                                sql.Identifier(schema, "strategy_parse_lexicon")
                            )
                        )
                        schema_entry["dropped_tables"].append("strategy_parse_lexicon")
                        report["totals"]["tables_dropped"] += 1
                    if has_unknowns:
                        cur.execute(
                            sql.SQL("DROP TABLE IF EXISTS {}").format(
                                sql.Identifier(schema, "strategy_parse_unknowns")
                            )
                        )
                        schema_entry["dropped_tables"].append("strategy_parse_unknowns")
                        report["totals"]["tables_dropped"] += 1
                    report["schemas"].append(schema_entry)

    if report_path is not None:
        path = Path(report_path)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(
            json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
        )
    return report


def main() -> None:
    parser = argparse.ArgumentParser(
        description="Migrate legacy user-schema parse unknown/lexicon tables into the parser schema."
    )
    parser.add_argument(
        "--report",
        help="Optional path to write the JSON migration report.",
    )
    args = parser.parse_args()
    report = migrate_legacy(report_path=args.report)
    print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
