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

# Small service: keep connections bounded like datasource (shared server budget).
MAX_CONNECTIONS = 4
_slots = threading.BoundedSemaphore(MAX_CONNECTIONS)
_local = threading.local()


def safe_schema(name: str) -> str:
    if not _SCHEMA_RE.match(name):
        raise ValueError(f"invalid schema name: {name!r}")
    return name


def table(settings: Settings, name: str) -> str:
    """Return a safely quoted schema-qualified identifier."""
    # Only internal constant names are passed here; still validate defensively.
    if not re.match(r"^[a-z_][a-z0-9_]*$", name):
        raise ValueError(f"invalid table name: {name!r}")
    return f'"{safe_schema(settings.parser_schema)}"."{name}"'


@contextmanager
def connect(settings: Settings) -> Iterator[psycopg.Connection]:
    depth = getattr(_local, "depth", 0)
    if depth == 0:
        _slots.acquire()
    _local.depth = depth + 1
    try:
        with psycopg.connect(settings.database_url, autocommit=True) as conn:
            yield conn
    finally:
        _local.depth = depth
        if depth == 0:
            _slots.release()


def ensure_schema(settings: Settings) -> None:
    schema = safe_schema(settings.parser_schema)
    ddl = _SCHEMA_SQL.replace("__SCHEMA__", f'"{schema}"')
    with connect(settings) as conn:
        conn.execute(f'CREATE SCHEMA IF NOT EXISTS "{schema}"')
        conn.execute(ddl)


def check_database(settings: Settings) -> bool:
    try:
        with connect(settings) as conn:
            conn.execute("SELECT 1")
        return True
    except Exception:
        return False
