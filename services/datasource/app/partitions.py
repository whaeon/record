"""Yearly partitioning for ``daily_bars`` (T-94).

Daily bars are append-only history: the current year is written constantly, older
years are read occasionally and eventually archived. Partitioning by year lets an
old year be detached and archived without touching the hot rows, and keeps
queries pruned by date.

The table is converted in place on startup (idempotent): the existing table is
renamed aside, the partitioned table is created with the same columns and
constraints, every year that holds data gets a partition, rows are copied, the
counts are compared, and only then is the old table dropped — all in one
transaction, so a failure leaves the original table untouched.

New years are created on demand: a write whose date falls in a year with no
partition creates it first (cached per process), so the first trading day of a
new year cannot fail with "no partition of relation found".
"""

from __future__ import annotations

import logging
import threading
from typing import Any, Iterable

from psycopg import sql

from .config import Settings
from .db import connect

log = logging.getLogger("datasource.partitions")

TABLE = "daily_bars"
PARTITION_PREFIX = "daily_bars_y"
LEGACY_TABLE = "daily_bars_legacy"
# The current year plus the two previous calendar years stay hot.
HOT_YEARS = 2

_ensured_years: set[int] = set()
_ensure_lock = threading.Lock()


def year_bounds(year: int) -> tuple[str, str]:
    return f"{year:04d}-01-01", f"{year + 1:04d}-01-01"


def _partition_name(year: int) -> str:
    return f"{PARTITION_PREFIX}{year:04d}"


def _relkind(conn: Any, schema: str, table: str) -> str | None:
    with conn.cursor() as cur:
        cur.execute(
            "SELECT c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace "
            "WHERE n.nspname = %s AND c.relname = %s",
            (schema, table),
        )
        row = cur.fetchone()
        return None if row is None else str(row[0])


def partition_years(conn: Any, schema: str) -> list[int]:
    """Years that currently have a partition (from the catalog, not relname)."""
    with conn.cursor() as cur:
        cur.execute(
            """
            SELECT DISTINCT substring(pg_get_expr(c.relpartbound, c.oid) from '(\\d{4})-01-01')::int
            FROM pg_inherits i
            JOIN pg_class c ON c.oid = i.inhrelid
            JOIN pg_class p ON p.oid = i.inhparent
            JOIN pg_namespace n ON n.oid = p.relnamespace
            WHERE n.nspname = %s AND p.relname = %s
            """,
            (schema, TABLE),
        )
        return sorted(int(row[0]) for row in cur.fetchall() if row[0] is not None)


def create_partition(conn: Any, schema: str, year: int) -> None:
    start, end = year_bounds(year)
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "CREATE TABLE IF NOT EXISTS {schema}.{name} "
                "PARTITION OF {schema}.{parent} "
                "FOR VALUES FROM ({start}) TO ({end})"
            ).format(
                schema=sql.Identifier(schema),
                name=sql.Identifier(_partition_name(year)),
                parent=sql.Identifier(TABLE),
                start=sql.Literal(start),
                end=sql.Literal(end),
            )
        )


def ensure_daily_partitions(settings: Settings) -> bool:
    """Create/migrate the partitioned ``daily_bars``. Returns True if migrated."""
    schema = settings.datasource_schema
    with connect(settings) as conn:
        kind = _relkind(conn, schema, TABLE)
        if kind == "p":
            _ensure_window(conn, schema)
            return False
        if kind is None:
            # Fresh database: create it partitioned directly.
            _create_partitioned(conn, schema)
            _ensure_window(conn, schema)
            return True
        _migrate(conn, schema)
        return True


def _create_partitioned(conn: Any, schema: str) -> None:
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                """
                CREATE TABLE IF NOT EXISTS {schema}.{table} (
                    date TEXT NOT NULL,
                    code TEXT NOT NULL,
                    open DOUBLE PRECISION NOT NULL,
                    high DOUBLE PRECISION NOT NULL,
                    low DOUBLE PRECISION NOT NULL,
                    close DOUBLE PRECISION NOT NULL,
                    pre_close DOUBLE PRECISION NOT NULL,
                    pct_chg DOUBLE PRECISION NOT NULL,
                    volume DOUBLE PRECISION NOT NULL,
                    amount DOUBLE PRECISION NOT NULL,
                    turnover DOUBLE PRECISION,
                    schema_version INTEGER NOT NULL,
                    fetched_at TEXT NOT NULL,
                    PRIMARY KEY (date, code)
                ) PARTITION BY RANGE (date)
                """
            ).format(schema=sql.Identifier(schema), table=sql.Identifier(TABLE))
        )
        cur.execute(
            sql.SQL("CREATE INDEX IF NOT EXISTS idx_daily_bars_code_date ON {schema}.{table} (code, date)").format(
                schema=sql.Identifier(schema), table=sql.Identifier(TABLE)
            )
        )


def _migrate(conn: Any, schema: str) -> None:
    log.info("partitions: converting daily_bars to a yearly partitioned table")
    with conn.transaction():
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL("ALTER TABLE {schema}.{table} RENAME TO {legacy}").format(
                    schema=sql.Identifier(schema),
                    table=sql.Identifier(TABLE),
                    legacy=sql.Identifier(LEGACY_TABLE),
                )
            )
            # Constraint/index names stay attached to the renamed table; rename
            # them so the new table can use the canonical names.
            cur.execute(
                "SELECT conname FROM pg_constraint WHERE conrelid = %s::regclass",
                (f"{schema}.{LEGACY_TABLE}",),
            )
            for (name,) in cur.fetchall():
                if name.endswith("_pkey"):
                    cur.execute(
                        sql.SQL("ALTER TABLE {schema}.{legacy} RENAME CONSTRAINT {old} TO {new}").format(
                            schema=sql.Identifier(schema),
                            legacy=sql.Identifier(LEGACY_TABLE),
                            old=sql.Identifier(name),
                            new=sql.Identifier(f"{LEGACY_TABLE}_{name}"),
                        )
                    )
            cur.execute(
                "SELECT indexname FROM pg_indexes WHERE schemaname = %s AND tablename = %s",
                (schema, LEGACY_TABLE),
            )
            for (name,) in cur.fetchall():
                if name.endswith("_pkey"):
                    continue
                cur.execute(
                    sql.SQL("ALTER INDEX {schema}.{old} RENAME TO {new}").format(
                        schema=sql.Identifier(schema),
                        old=sql.Identifier(name),
                        new=sql.Identifier(f"{LEGACY_TABLE}_{name}"),
                    )
                )

            _create_partitioned(conn, schema)
            cur.execute(
                sql.SQL("SELECT DISTINCT left(date, 4) FROM {schema}.{legacy} WHERE date <> ''").format(
                    schema=sql.Identifier(schema), legacy=sql.Identifier(LEGACY_TABLE)
                )
            )
            years = sorted({int(row[0]) for row in cur.fetchall() if str(row[0]).isdigit()})
            for year in years:
                create_partition(conn, schema, year)
            _ensure_window(conn, schema)

            cur.execute(
                sql.SQL("INSERT INTO {schema}.{table} SELECT * FROM {schema}.{legacy}").format(
                    schema=sql.Identifier(schema),
                    table=sql.Identifier(TABLE),
                    legacy=sql.Identifier(LEGACY_TABLE),
                )
            )
            cur.execute(sql.SQL("SELECT count(*) FROM {schema}.{table}").format(schema=sql.Identifier(schema), table=sql.Identifier(TABLE)))
            migrated = int(cur.fetchone()[0])
            cur.execute(sql.SQL("SELECT count(*) FROM {schema}.{legacy}").format(schema=sql.Identifier(schema), legacy=sql.Identifier(LEGACY_TABLE)))
            original = int(cur.fetchone()[0])
            if migrated != original:
                raise RuntimeError(
                    f"daily_bars partition migration copied {migrated} of {original} rows; rolled back"
                )
            cur.execute(
                sql.SQL("DROP TABLE {schema}.{legacy}").format(
                    schema=sql.Identifier(schema), legacy=sql.Identifier(LEGACY_TABLE)
                )
            )
    with _ensure_lock:
        _ensured_years.clear()
    log.info("partitions: daily_bars converted, %d rows, years=%s", migrated, years)


def _ensure_window(conn: Any, schema: str) -> None:
    from datetime import datetime

    current = datetime.now().year
    for year in range(current - HOT_YEARS, current + 2):
        create_partition(conn, schema, year)
    with _ensure_lock:
        _ensured_years.update(range(current - HOT_YEARS, current + 2))


def ensure_partition_for_date(settings: Settings, date: str) -> None:
    """Make sure the partition for ``date``'s year exists (cheap after the first)."""
    if len(date) < 4 or not date[:4].isdigit():
        return
    year = int(date[:4])
    with _ensure_lock:
        if year in _ensured_years:
            return
    with connect(settings) as conn:
        create_partition(conn, settings.datasource_schema, year)
    with _ensure_lock:
        _ensured_years.add(year)


def hot_years(today_year: int) -> set[int]:
    """Years that stay in PostgreSQL: current and the previous HOT_YEARS."""
    return {today_year - offset for offset in range(0, HOT_YEARS + 1)}


def archive_candidates(years: Iterable[int], today_year: int) -> list[int]:
    """Partition years older than the hot window, oldest first (never future)."""
    hot = hot_years(today_year)
    return sorted(y for y in years if y not in hot and y <= today_year)
