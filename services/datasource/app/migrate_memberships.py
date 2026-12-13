"""Seed ``securities_memberships`` from the existing securities lifecycle columns.

The interval table is populated from the daily snapshot from go-live onward; this
one-off migration gives it history for the codes that already exist, using
``first_seen_date`` / ``last_seen_date`` / ``retired_date`` as the initial
interval. The current attributes are the only ones available, so the seeded
interval carries today's name/board/ST for the whole span — documented, not
guessed.

Usage (inside the datasource container):
    python -m app.migrate_memberships --dry-run
    python -m app.migrate_memberships            # backs up, then migrates
    python -m app.migrate_memberships --skip-backup

Idempotent: existing ``(code, valid_from)`` rows are left untouched, so running
it twice changes nothing.
"""

from __future__ import annotations

import argparse
import gzip
import json
import os
from datetime import datetime, timezone
from pathlib import Path

from psycopg import sql

from .config import load_settings
from .db import connect
from .memberships import MEMBERSHIP_SCHEMA_VERSION

settings = load_settings()
BASELINE = "1970-01-01"


def _table(name: str) -> sql.Identifier:
    return sql.Identifier(settings.datasource_schema, name)


def diagnose(conn) -> dict:
    """Everything worth knowing before writing the interval table."""
    report: dict = {}
    with conn.cursor() as cur:
        cur.execute(sql.SQL("SELECT count(*) FROM {}").format(_table("securities")))
        report["securities"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {} WHERE retired_date IS NOT NULL"
            ).format(_table("securities"))
        )
        report["retired"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {} WHERE first_seen_date IS NULL"
            ).format(_table("securities"))
        )
        report["missing_first_seen"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {} WHERE last_seen_date IS NOT NULL "
                "AND first_seen_date IS NOT NULL AND last_seen_date < first_seen_date"
            ).format(_table("securities"))
        )
        report["last_before_first"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {} WHERE retired_date IS NOT NULL "
                "AND first_seen_date IS NOT NULL AND retired_date <= first_seen_date"
            ).format(_table("securities"))
        )
        report["retired_not_after_first"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {} WHERE code IS NULL OR code = '' OR code <> btrim(code)"
            ).format(_table("securities"))
        )
        report["bad_codes"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL("SELECT count(*) FROM {}").format(_table("securities_memberships"))
        )
        report["memberships_before"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM (SELECT code FROM {} GROUP BY code HAVING count(*) > 1) t"
            ).format(_table("securities_memberships"))
        )
        report["codes_with_multiple_intervals"] = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {} WHERE valid_to IS NULL"
            ).format(_table("securities_memberships"))
        )
        report["open_intervals"] = int(cur.fetchone()[0])
    return report


def backup(conn, directory: str) -> Path:
    """Copy both affected tables to a gzipped JSON file before migrating."""
    target_dir = Path(directory)
    target_dir.mkdir(parents=True, exist_ok=True)
    stamp = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
    path = target_dir / f"memberships-backup-{stamp}.json.gz"
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "SELECT code, name, board, COALESCE(list_date,''), is_st, schema_version, "
                "fetched_at, COALESCE(first_seen_date,''), COALESCE(last_seen_date,''), "
                "COALESCE(retired_date,'') FROM {} ORDER BY code"
            ).format(_table("securities"))
        )
        securities = [list(row) for row in cur.fetchall()]
        cur.execute(
            sql.SQL(
                "SELECT code, valid_from, COALESCE(valid_to,''), name, board, "
                "COALESCE(list_date,''), is_st, schema_version, fetched_at "
                "FROM {} ORDER BY code, valid_from"
            ).format(_table("securities_memberships"))
        )
        memberships = [list(row) for row in cur.fetchall()]
    payload = {
        "taken_at": datetime.now(timezone.utc).isoformat(),
        "securities_cols": [
            "code", "name", "board", "list_date", "is_st", "schema_version",
            "fetched_at", "first_seen_date", "last_seen_date", "retired_date",
        ],
        "securities": securities,
        "memberships_cols": [
            "code", "valid_from", "valid_to", "name", "board", "list_date",
            "is_st", "schema_version", "fetched_at",
        ],
        "memberships": memberships,
    }
    with gzip.open(path, "wt", encoding="utf-8") as handle:
        json.dump(payload, handle, ensure_ascii=False)
    return path


def migrate(conn) -> int:
    """Insert one interval per existing code; never overwrite an interval."""
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                """
                INSERT INTO {target}
                  (code, valid_from, valid_to, name, board, list_date, is_st,
                   schema_version, fetched_at)
                SELECT code,
                       -- The observation window is the best lower bound we have,
                       -- but a code cannot be a member before it listed. Every
                       -- pre-T-77 row carries the 1970 baseline, so without this
                       -- every "as of 2015" query would claim the whole current
                       -- market.
                       GREATEST(
                         COALESCE(first_seen_date, %s),
                         COALESCE(list_date, first_seen_date, %s)
                       ),
                       CASE WHEN retired_date IS NOT NULL
                                 AND retired_date > COALESCE(first_seen_date, %s)
                            THEN retired_date END,
                       name, board, list_date, is_st, %s,
                       COALESCE(fetched_at, %s)
                FROM {source}
                WHERE code IS NOT NULL AND code <> ''
                ON CONFLICT (code, valid_from) DO NOTHING
                """
            ).format(target=_table("securities_memberships"), source=_table("securities")),
            (
                BASELINE,
                BASELINE,
                BASELINE,
                MEMBERSHIP_SCHEMA_VERSION,
                datetime.now(timezone.utc).isoformat(),
            ),
        )
        return cur.rowcount


def verify(conn, before: dict) -> dict:
    after = diagnose(conn)
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {sec} s WHERE s.retired_date IS NOT NULL "
                "AND NOT EXISTS (SELECT 1 FROM {mem} m WHERE m.code = s.code "
                "                AND m.valid_to IS NOT NULL)"
            ).format(
                sec=_table("securities"), mem=_table("securities_memberships")
            )
        )
        retired_without_close = int(cur.fetchone()[0])
        cur.execute(
            sql.SQL(
                "SELECT count(*) FROM {sec} s WHERE s.retired_date IS NULL "
                "AND NOT EXISTS (SELECT 1 FROM {mem} m WHERE m.code = s.code "
                "                AND m.valid_to IS NULL)"
            ).format(
                sec=_table("securities"), mem=_table("securities_memberships")
            )
        )
        active_without_open = int(cur.fetchone()[0])
    return {
        "intervals_added": after["memberships_before"] - before["memberships_before"],
        "memberships_total": after["memberships_before"],
        "open_intervals": after["open_intervals"],
        "securities": after["securities"],
        "codes_with_multiple_intervals": after["codes_with_multiple_intervals"],
        "retired_without_close": retired_without_close,
        "active_without_open": active_without_open,
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Seed securities_memberships")
    parser.add_argument("--dry-run", action="store_true", help="diagnose only")
    parser.add_argument(
        "--backup-dir",
        default=os.getenv("BACKUP_DIR", "backups"),
        help="where the pre-migration backup is written",
    )
    parser.add_argument("--skip-backup", action="store_true")
    args = parser.parse_args()

    with connect(settings) as conn:
        before = diagnose(conn)
        print(json.dumps({"diagnose": before}, ensure_ascii=False, indent=2), flush=True)
        if args.dry_run:
            print("dry run: nothing written", flush=True)
            return
        if before["bad_codes"] > 0:
            print(
                f"refusing to migrate: {before['bad_codes']} securities rows have an "
                "empty or padded code; fix them first",
                flush=True,
            )
            raise SystemExit(1)
        if not args.skip_backup:
            path = backup(conn, args.backup_dir)
            print(f"backup written: {path}", flush=True)
        added = migrate(conn)
        print(f"intervals inserted: {added}", flush=True)
        print(
            json.dumps({"verify": verify(conn, before)}, ensure_ascii=False, indent=2),
            flush=True,
        )


if __name__ == "__main__":
    main()
