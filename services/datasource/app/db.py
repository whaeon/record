from __future__ import annotations

import re
from contextlib import contextmanager
from pathlib import Path
from typing import Iterator

import psycopg

from .config import Settings

_SCHEMA_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
_SCHEMA_SQL = (Path(__file__).parent / "schema.sql").read_text(encoding="utf-8")


def _safe_schema(name: str) -> str:
    if not _SCHEMA_RE.match(name):
        raise ValueError(f"invalid schema name: {name!r}")
    return name


@contextmanager
def connect(settings: Settings) -> Iterator[psycopg.Connection]:
    with psycopg.connect(settings.database_url, autocommit=True) as conn:
        # Intraday timestamps are Shanghai wall-clock. Pin the session zone so
        # TIMESTAMPTZ values round-trip as +08:00 instead of UTC and date_trunc
        # / display stay consistent regardless of the server default.
        conn.execute("SET TIME ZONE 'Asia/Shanghai'")
        yield conn


def ensure_schema(settings: Settings) -> None:
    schema = _safe_schema(settings.datasource_schema)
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
