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


def _env_float(name: str, default: float) -> float:
    raw = os.getenv(name)
    if raw is None or raw.strip() == "":
        return default
    try:
        return float(raw)
    except ValueError:
        return default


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
    datasource_schema: str
    host: str
    port: int
    free_float_csv_dir: str
    allow_pin_source: bool = False
    # Source selection / stability knobs.
    # Minimum interval between two adjacent upstream calls. Default is well above
    # the old 0.5s so a full per-code round does not trip common upstream limits.
    upstream_min_interval_seconds: float = 1.0
    # Random jitter (0..N seconds) added on top of the minimum interval so bursts
    # are not perfectly periodic.
    upstream_jitter_seconds: float = 0.5
    max_concurrent_fetches: int = 1
    breaker_failure_threshold: int = 3
    breaker_cooldown_seconds: float = 60.0
    # Rate-limit backoff: after a ``rate_limited`` the round aborts and the next
    # attempts are deferred by an exponential window (base * 2^n, capped).
    rate_limit_backoff_base_seconds: float = 30.0
    rate_limit_backoff_max_seconds: float = 600.0
    # Optional JSON string: {"dataset": ["sourceA", "sourceB"]} priority override.
    source_priority_override: str = ""
    # Intraday 1-minute collection (T-91). The loop samples a whole-market
    # snapshot during the session and aggregates it into minute_bars.
    intraday_enabled: bool = True
    intraday_poll_seconds: float = 15.0
    intraday_fast_seconds: float = 10.0
    intraday_backoff_seconds: float = 30.0
    intraday_spool_dir: str = "spool"
    intraday_spool_retain_days: int = 30
    # A code/day below this many bars is treated as a gap by the post-close
    # reconciliation (a full session has ~240).
    intraday_reconcile_min_bars: int = 200
    # Reconciliation runs after the closing call auction has settled.
    intraday_reconcile_after: str = "15:05"
    intraday_reconcile_batch_size: int = 30
    # Bound one reconciliation pass so a bad day cannot occupy the service for
    # hours; leftovers stay visible in the status endpoint.
    intraday_reconcile_max_batches: int = 20
    # Test hook: treat "now" as inside the session even on a non-trading day.
    intraday_force_session: bool = False


def load_settings() -> Settings:
    return Settings(
        database_url=os.getenv("DATABASE_URL", DEFAULT_DATABASE_URL),
        datasource_schema=os.getenv("DATASOURCE_SCHEMA", DEFAULT_SCHEMA),
        host=os.getenv("DATASOURCE_HOST", DEFAULT_HOST),
        port=int(os.getenv("DATASOURCE_PORT", str(DEFAULT_PORT))),
        free_float_csv_dir=os.getenv("FREE_FLOAT_CSV_DIR", DEFAULT_FREE_FLOAT_CSV_DIR),
        allow_pin_source=_env_bool("DATASOURCE_ALLOW_PIN_SOURCE", False),
        upstream_min_interval_seconds=_env_float(
            "DATASOURCE_MIN_INTERVAL_SECONDS", 1.0
        ),
        upstream_jitter_seconds=max(
            0.0, _env_float("DATASOURCE_JITTER_SECONDS", 0.5)
        ),
        max_concurrent_fetches=max(1, _env_int("DATASOURCE_MAX_CONCURRENT", 1)),
        breaker_failure_threshold=max(1, _env_int("DATASOURCE_BREAKER_THRESHOLD", 3)),
        breaker_cooldown_seconds=_env_float(
            "DATASOURCE_BREAKER_COOLDOWN_SECONDS", 60.0
        ),
        rate_limit_backoff_base_seconds=max(
            0.0, _env_float("DATASOURCE_RATE_LIMIT_BACKOFF_BASE_SECONDS", 30.0)
        ),
        rate_limit_backoff_max_seconds=max(
            0.0, _env_float("DATASOURCE_RATE_LIMIT_BACKOFF_MAX_SECONDS", 600.0)
        ),
        source_priority_override=os.getenv("DATASOURCE_SOURCE_PRIORITY", ""),
        intraday_enabled=_env_bool("DATASOURCE_INTRADAY_ENABLED", True),
        intraday_poll_seconds=max(
            1.0, _env_float("DATASOURCE_INTRADAY_POLL_SECONDS", 15.0)
        ),
        intraday_fast_seconds=max(
            1.0, _env_float("DATASOURCE_INTRADAY_FAST_SECONDS", 10.0)
        ),
        intraday_backoff_seconds=max(
            1.0, _env_float("DATASOURCE_INTRADAY_BACKOFF_SECONDS", 30.0)
        ),
        intraday_spool_dir=os.getenv("DATASOURCE_INTRADAY_SPOOL_DIR", "spool"),
        intraday_spool_retain_days=max(
            1, _env_int("DATASOURCE_INTRADAY_SPOOL_RETAIN_DAYS", 30)
        ),
        intraday_reconcile_min_bars=max(
            1, _env_int("DATASOURCE_INTRADAY_RECONCILE_MIN_BARS", 200)
        ),
        intraday_reconcile_after=os.getenv(
            "DATASOURCE_INTRADAY_RECONCILE_AFTER", "15:05"
        ),
        intraday_reconcile_batch_size=max(
            1, _env_int("DATASOURCE_INTRADAY_RECONCILE_BATCH_SIZE", 30)
        ),
        intraday_reconcile_max_batches=max(
            0, _env_int("DATASOURCE_INTRADAY_RECONCILE_MAX_BATCHES", 20)
        ),
        intraday_force_session=_env_bool("DATASOURCE_INTRADAY_FORCE_SESSION", False),
    )
