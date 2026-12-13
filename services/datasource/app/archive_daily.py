"""Archive, verify and restore cold ``daily_bars`` years (T-94).

PostgreSQL keeps the current year and the two previous calendar years hot. Older
years are exported to ``archive/daily_bars/year=YYYY.parquet``, verified against
the table (row count, date range and a content checksum), recorded in
``archive_manifest``, and only then detached and dropped.

The parquet file is the durable copy: the archive directory is part of the backup
set, and ``--restore-year`` reads it back into a freshly created partition
without overwriting any row that is already hot (``ON CONFLICT DO NOTHING``).

Usage (inside the datasource container):
    python -m app.archive_daily --dry-run
    python -m app.archive_daily                       # archive everything cold
    python -m app.archive_daily --keep-years 2
    python -m app.archive_daily --restore-year 2023
    python -m app.archive_daily --list
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from psycopg import sql

from .config import load_settings
from .db import connect
from .partitions import (
    HOT_YEARS,
    TABLE,
    archive_candidates,
    create_partition,
    partition_years,
)

settings = load_settings()

COLUMNS = (
    "date",
    "code",
    "open",
    "high",
    "low",
    "close",
    "pre_close",
    "pct_chg",
    "volume",
    "amount",
    "turnover",
    "schema_version",
    "fetched_at",
)
FLOAT_COLUMNS = {
    "open", "high", "low", "close", "pre_close", "pct_chg", "volume", "amount", "turnover"
}
INT_COLUMNS = {"schema_version"}


def _table(schema: str, name: str) -> sql.Identifier:
    return sql.Identifier(schema, name)


def _canonical_checksum(rows: list[dict[str, Any]]) -> str:
    """Stable digest of the row content, independent of storage engine.

    Floats are written with ``repr`` so a value that survived PostgreSQL ->
    parquet -> PostgreSQL hashes identically; None is a fixed token.
    """
    digest = hashlib.sha256()
    for row in rows:
        parts = []
        for column in COLUMNS:
            value = row.get(column)
            if value is None:
                parts.append("\\x00")
            elif column in FLOAT_COLUMNS:
                parts.append(repr(float(value)))
            else:
                parts.append(str(value))
        digest.update("|".join(parts).encode("utf-8"))
        digest.update(b"\n")
    return digest.hexdigest()


def _year_range(year: int) -> tuple[str, str]:
    return f"{year:04d}-01-01", f"{year + 1:04d}-01-01"


def _fetch_year(conn: Any, schema: str, year: int) -> list[dict[str, Any]]:
    start, end = _year_range(year)
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL("SELECT {} FROM {}.{} WHERE date >= %s AND date < %s ORDER BY date, code").format(
                sql.SQL(", ").join(sql.Identifier(c) for c in COLUMNS),
                sql.Identifier(schema),
                sql.Identifier(TABLE),
            ),
            (start, end),
        )
        return [dict(zip(COLUMNS, row)) for row in cur.fetchall()]


def _write_parquet(path: Path, rows: list[dict[str, Any]]) -> int:
    import pyarrow as pa
    import pyarrow.parquet as pq

    schema = pa.schema(
        [
            ("date", pa.string()),
            ("code", pa.string()),
            ("open", pa.float64()),
            ("high", pa.float64()),
            ("low", pa.float64()),
            ("close", pa.float64()),
            ("pre_close", pa.float64()),
            ("pct_chg", pa.float64()),
            ("volume", pa.float64()),
            ("amount", pa.float64()),
            ("turnover", pa.float64()),
            ("schema_version", pa.int32()),
            ("fetched_at", pa.string()),
        ]
    )
    table = pa.Table.from_pylist(rows, schema=schema)
    path.parent.mkdir(parents=True, exist_ok=True)
    pq.write_table(table, path, compression="zstd")
    return path.stat().st_size


def _read_parquet(path: Path) -> list[dict[str, Any]]:
    import pyarrow.parquet as pq

    table = pq.read_table(path)
    return table.to_pylist()


def _manifest_row(conn: Any, schema: str, dataset: str, period: str) -> dict[str, Any] | None:
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "SELECT path, rows, min_date, max_date, checksum, size_bytes, created_at "
                "FROM {}.archive_manifest WHERE dataset = %s AND period = %s"
            ).format(sql.Identifier(schema)),
            (dataset, period),
        )
        row = cur.fetchone()
    if row is None:
        return None
    keys = ("path", "rows", "min_date", "max_date", "checksum", "size_bytes", "created_at")
    return dict(zip(keys, row))


def _upsert_manifest(
    conn: Any,
    schema: str,
    *,
    dataset: str,
    period: str,
    path: str,
    rows: int,
    min_date: str,
    max_date: str,
    checksum: str,
    size_bytes: int,
) -> None:
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "INSERT INTO {}.archive_manifest "
                "(dataset, period, path, rows, min_date, max_date, checksum, size_bytes, created_at) "
                "VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s) "
                "ON CONFLICT (dataset, period) DO UPDATE SET "
                "path = EXCLUDED.path, rows = EXCLUDED.rows, min_date = EXCLUDED.min_date, "
                "max_date = EXCLUDED.max_date, checksum = EXCLUDED.checksum, "
                "size_bytes = EXCLUDED.size_bytes, created_at = EXCLUDED.created_at"
            ).format(sql.Identifier(schema)),
            (
                dataset,
                period,
                path,
                rows,
                min_date,
                max_date,
                checksum,
                size_bytes,
                datetime.now(timezone.utc).isoformat(),
            ),
        )


def archive_year(conn: Any, year: int, archive_dir: Path, *, dry_run: bool = False) -> dict[str, Any]:
    """Export, verify, manifest, detach and drop one year. Returns a report."""
    schema = settings.datasource_schema
    rows = _fetch_year(conn, schema, year)
    if not rows:
        return {"year": year, "skipped": "empty"}
    checksum = _canonical_checksum(rows)
    min_date = min(str(r["date"]) for r in rows)
    max_date = max(str(r["date"]) for r in rows)
    path = archive_dir / "daily_bars" / f"year={year:04d}.parquet"
    report: dict[str, Any] = {
        "year": year,
        "rows": len(rows),
        "min_date": min_date,
        "max_date": max_date,
        "checksum": checksum,
        "path": str(path),
    }
    if dry_run:
        report["dry_run"] = True
        return report

    size = _write_parquet(path, rows)
    # Read the file back and prove it holds exactly what the table held before
    # anything is detached. A mismatch aborts with the partition intact.
    restored = _read_parquet(path)
    if len(restored) != len(rows) or _canonical_checksum(restored) != checksum:
        raise RuntimeError(
            f"archive verification failed for {year}: "
            f"{len(restored)} rows vs {len(rows)}, checksum "
            f"{_canonical_checksum(restored)[:12]} vs {checksum[:12]}"
        )
    report["size_bytes"] = size

    _upsert_manifest(
        conn,
        schema,
        dataset="daily_bars",
        period=f"{year:04d}",
        path=str(path),
        rows=len(rows),
        min_date=min_date,
        max_date=max_date,
        checksum=checksum,
        size_bytes=size,
    )
    with conn.transaction():
        with conn.cursor() as cur:
            # The partition must be schema-qualified: the session search_path
            # does not include the datasource schema.
            cur.execute(
                sql.SQL("ALTER TABLE {}.{} DETACH PARTITION {}.{}").format(
                    sql.Identifier(schema),
                    sql.Identifier(TABLE),
                    sql.Identifier(schema),
                    sql.Identifier(f"daily_bars_y{year:04d}"),
                )
            )
            cur.execute(
                sql.SQL("DROP TABLE {}.{}").format(
                    sql.Identifier(schema), sql.Identifier(f"daily_bars_y{year:04d}")
                )
            )
    report["archived"] = True
    return report


def restore_year(conn: Any, year: int, archive_dir: Path) -> dict[str, Any]:
    """Read a year back from parquet; never overwrites rows already present."""
    schema = settings.datasource_schema
    period = f"{year:04d}"
    manifest = _manifest_row(conn, schema, "daily_bars", period)
    path = Path(manifest["path"]) if manifest else archive_dir / "daily_bars" / f"year={period}.parquet"
    if not path.is_file():
        raise SystemExit(f"archive file not found: {path}")
    rows = _read_parquet(path)
    checksum = _canonical_checksum(rows)
    if manifest and checksum != manifest["checksum"]:
        raise SystemExit(
            f"checksum mismatch for {path}: {checksum[:12]} != {manifest['checksum'][:12]}"
        )
    with conn.transaction():
        create_partition(conn, schema, year)
        inserted = 0
        with conn.cursor() as cur:
            for row in rows:
                cur.execute(
                    sql.SQL(
                        "INSERT INTO {}.{} ({}) VALUES ({}) ON CONFLICT (date, code) DO NOTHING"
                    ).format(
                        sql.Identifier(schema),
                        sql.Identifier(TABLE),
                        sql.SQL(", ").join(sql.Identifier(c) for c in COLUMNS),
                        sql.SQL(", ").join(sql.Placeholder() for _ in COLUMNS),
                    ),
                    tuple(row[c] for c in COLUMNS),
                )
                inserted += cur.rowcount
    return {
        "year": year,
        "rows_in_file": len(rows),
        "inserted": inserted,
        "skipped_existing": len(rows) - inserted,
        "path": str(path),
        "checksum": checksum,
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Archive/restore cold daily_bars years")
    parser.add_argument(
        "--archive-dir",
        default=os.getenv("DATASOURCE_ARCHIVE_DIR", "archive"),
        help="archive root (default: $DATASOURCE_ARCHIVE_DIR or ./archive)",
    )
    parser.add_argument("--keep-years", type=int, default=HOT_YEARS)
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--list", action="store_true")
    parser.add_argument("--restore-year", type=int, default=0)
    args = parser.parse_args()

    archive_dir = Path(args.archive_dir)
    today_year = datetime.now().year
    with connect(settings) as conn:
        if args.list:
            schema = settings.datasource_schema
            with conn.cursor() as cur:
                cur.execute(
                    sql.SQL(
                        "SELECT dataset, period, path, rows, min_date, max_date, checksum, "
                        "size_bytes, created_at FROM {}.archive_manifest ORDER BY dataset, period"
                    ).format(sql.Identifier(schema))
                )
                keys = ("dataset", "period", "path", "rows", "min_date", "max_date", "checksum", "size_bytes", "created_at")
                print(json.dumps([dict(zip(keys, row)) for row in cur.fetchall()], ensure_ascii=False, indent=2))
            return
        if args.restore_year:
            print(json.dumps(restore_year(conn, args.restore_year, archive_dir), ensure_ascii=False, indent=2))
            return

        years = partition_years(conn, settings.datasource_schema)
        hot = {today_year - offset for offset in range(0, max(0, args.keep_years) + 1)}
        # Only the past: a future-year partition is a pre-created empty shell.
        candidates = sorted(y for y in years if y not in hot and y <= today_year)
        reports = []
        for year in candidates:
            reports.append(archive_year(conn, year, archive_dir, dry_run=args.dry_run))
        print(
            json.dumps(
                {
                    "partition_years": years,
                    "hot_years": sorted(hot),
                    "archived": reports,
                },
                ensure_ascii=False,
                indent=2,
            )
        )


if __name__ == "__main__":
    main()
