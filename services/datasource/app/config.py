import os
from dataclasses import dataclass

DEFAULT_DATABASE_URL = "postgres://record:record@127.0.0.1:5432/record?sslmode=disable"
DEFAULT_SCHEMA = "datasource"
DEFAULT_HOST = "0.0.0.0"
DEFAULT_PORT = 8090
DEFAULT_FREE_FLOAT_CSV_DIR = "data/free_float"


def _env_bool(name: str, default: bool = False) -> bool:
    raw = os.getenv(name)
    if raw is None:
        return default
    return raw.strip().lower() in ("1", "true", "yes", "on")


@dataclass(frozen=True)
class Settings:
    database_url: str
    datasource_schema: str
    host: str
    port: int
    free_float_csv_dir: str
    allow_pin_source: bool = False


def load_settings() -> Settings:
    return Settings(
        database_url=os.getenv("DATABASE_URL", DEFAULT_DATABASE_URL),
        datasource_schema=os.getenv("DATASOURCE_SCHEMA", DEFAULT_SCHEMA),
        host=os.getenv("DATASOURCE_HOST", DEFAULT_HOST),
        port=int(os.getenv("DATASOURCE_PORT", str(DEFAULT_PORT))),
        free_float_csv_dir=os.getenv("FREE_FLOAT_CSV_DIR", DEFAULT_FREE_FLOAT_CSV_DIR),
        allow_pin_source=_env_bool("DATASOURCE_ALLOW_PIN_SOURCE", False),
    )
