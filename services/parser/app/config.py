from __future__ import annotations

import os
from dataclasses import dataclass

DEFAULT_DATABASE_URL = "postgres://record:record@127.0.0.1:5432/record?sslmode=disable"
DEFAULT_SCHEMA = "parser"
DEFAULT_HOST = "0.0.0.0"
DEFAULT_PORT = 8091


def _env_int(name: str, default: int) -> int:
    raw = os.getenv(name)
    if raw is None or raw.strip() == "":
        return default
    try:
        return int(raw)
    except ValueError:
        return default


@dataclass(frozen=True)
class Settings:
    database_url: str
    parser_schema: str
    host: str
    port: int
    # Unrecognized sample retention (see docs/SPEC.md parser schema).
    unknown_sample_max_chars: int = 500
    unknown_sample_limit: int = 20


def load_settings() -> Settings:
    return Settings(
        database_url=os.getenv("DATABASE_URL", DEFAULT_DATABASE_URL),
        parser_schema=os.getenv("PARSER_SCHEMA", DEFAULT_SCHEMA),
        host=os.getenv("PARSER_HOST", DEFAULT_HOST),
        port=_env_int("PARSER_PORT", DEFAULT_PORT),
        unknown_sample_max_chars=max(
            1, _env_int("PARSER_UNKNOWN_SAMPLE_MAX_CHARS", 500)
        ),
        unknown_sample_limit=max(1, _env_int("PARSER_UNKNOWN_SAMPLE_LIMIT", 20)),
    )
