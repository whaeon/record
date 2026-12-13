from __future__ import annotations

import re
import threading
from contextlib import contextmanager
from pathlib import Path
from typing import Iterator

import psycopg

from .config import Settings

_SCHEMA_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
_SCHEMA_SQL = (Path(__file__).parent / "schema.sql").read_text(encoding="utf-8")

# The service opens a connection per operation instead of pooling. Keep that
# simple but bounded: without a ceiling a request burst (the health page polls
# six endpoints, the scheduler fires collections) can exhaust the server's
# connection budget and make every other client fail with "too many clients".
# Re-entry on the same thread does not take a second slot, so nested helpers
# cannot deadlock.
MAX_CONNECTIONS = 8
_slots = threading.BoundedSemaphore(MAX_CONNECTIONS)
_local = threading.local()


def _safe_schema(name: str) -> str:
    if not _SCHEMA_RE.match(name):
        raise ValueError(f"invalid schema name: {name!r}")
    return name


@contextmanager
def connect(settings: Settings) -> Iterator[psycopg.Connection]:
    depth = getattr(_local, "depth", 0)
    if depth == 0:
        _slots.acquire()
    _local.depth = depth + 1
    try:
        with psycopg.connect(settings.database_url, autocommit=True) as conn:
            # Intraday timestamps are Shanghai wall-clock. Pin the session zone so
            # TIMESTAMPTZ values round-trip as +08:00 instead of UTC and date_trunc
            # / display stay consistent regardless of the server default.
            conn.execute("SET TIME ZONE 'Asia/Shanghai'")
            yield conn
    finally:
        _local.depth = depth
        if depth == 0:
            _slots.release()


def ensure_schema(settings: Settings) -> None:
    schema = _safe_schema(settings.datasource_schema)
    ddl = _SCHEMA_SQL.replace("__SCHEMA__", f'"{schema}"')
    with connect(settings) as conn:
        conn.execute(f'CREATE SCHEMA IF NOT EXISTS "{schema}"')
        conn.execute(ddl)
    # daily_bars is a yearly partitioned table; the DDL above creates it as a
    # plain table on a fresh database, so this converts/migrates it in place.
    from .partitions import ensure_daily_partitions

    ensure_daily_partitions(settings)


def check_database(settings: Settings) -> bool:
    try:
        with connect(settings) as conn:
            conn.execute("SELECT 1")
        return True
    except Exception:
        return False
