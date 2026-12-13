"""Whole-market snapshot sources for the intraday minute collector.

The collector needs one thing from upstream every few seconds: for every code,
the latest price and the *cumulative* traded volume/amount of the session.
Eastmoney's spot list answers it in a single request, which is why it is the
primary source; Sina's list is the second choice; Tencent's quote endpoint is
the last resort because it needs the code universe batched into several calls.

Source selection reuses the shared :class:`SourceRouter` state, so a snapshot
failure trips the same circuit breaker and rate-limit backoff as any other
collection: the service must never open a second, independent budget for the
same upstream.
"""

from __future__ import annotations

import threading
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from datetime import datetime
from typing import Any, Callable

from .config import Settings
from .db import connect
from .minute_agg import Sample
from .provider import ProviderError
from .provider.akshare_provider import (
    MARKET_TZ,
    _classify_exception,
    normalize_code,
    exchange_prefix,
)
from .provider.tencent_batch import volume_to_shares
from .routing import SourceRouter

# Order matters: one request beats many, and Eastmoney is the cheapest whole
# market view. Names match registered providers so breaker/limiter state is
# shared with the rest of the service.
SNAPSHOT_ORDER: tuple[str, ...] = ("akshare", "sina_batch", "tencent_batch")

TENCENT_QUOTE_URL = "https://qt.gtimg.cn/q="
TENCENT_BATCH = 800
TENCENT_HEADERS = {
    "User-Agent": (
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
        "(KHTML, like Gecko) Chrome/120.0 Safari/537.36"
    ),
    "Referer": "https://gu.qq.com/",
}

_codes_lock = threading.Lock()
_codes_cache: tuple[str, list[str]] | None = None


@dataclass(frozen=True)
class Snapshot:
    """One whole-market sample set."""

    source: str
    captured_at: datetime
    samples: dict[str, Sample]
    upstream_time: str | None = None
    # Per-source outcome of this attempt chain, so the caller can back off from
    # a source that just rate-limited us even when a later source served data.
    attempts: tuple[dict[str, Any], ...] = ()

    @property
    def codes(self) -> int:
        return len(self.samples)


def _to_float(value: Any) -> float | None:
    try:
        if value is None or value == "":
            return None
        if isinstance(value, str):
            value = value.replace(",", "").strip()
            if value in ("", "-", "--"):
                return None
        return float(value)
    except (TypeError, ValueError):
        return None


def age_seconds(upstream_time: str | None, now: datetime) -> float | None:
    """Age of a ``HH:MM:SS`` upstream snapshot stamp, None when unparsable."""
    if not upstream_time:
        return None
    try:
        hours, minutes, seconds = (int(p) for p in upstream_time.split(":")[:3])
    except (ValueError, TypeError):
        return None
    stamp = now.replace(hour=hours, minute=minutes, second=seconds, microsecond=0)
    return max(0.0, (now - stamp).total_seconds())


# --- sources -------------------------------------------------------------


def _from_eastmoney(codes: set[str] | None) -> Snapshot:
    import akshare as ak

    try:
        df = ak.stock_zh_a_spot_em()
    except Exception as exc:  # noqa: BLE001 - normalized to ProviderError below
        raise _classify_exception(exc) from exc
    if df is None or getattr(df, "empty", True):
        raise ProviderError(
            "upstream_error", "eastmoney spot returned no rows", source="akshare"
        )
    captured = datetime.now(MARKET_TZ)
    samples: dict[str, Sample] = {}
    for _, row in df.iterrows():
        code = normalize_code(row.get("代码"))
        if not code or (codes is not None and code not in codes):
            continue
        price = _to_float(row.get("最新价"))
        volume_lots = _to_float(row.get("成交量"))
        amount = _to_float(row.get("成交额"))
        if price is None or volume_lots is None or price <= 0:
            continue
        samples[code] = Sample(
            ts=captured,
            price=price,
            cum_volume=volume_lots * 100,  # 手 -> 股
            cum_amount=amount,
        )
    return Snapshot("akshare", captured, samples)


def _from_sina(codes: set[str] | None) -> Snapshot:
    import akshare as ak

    try:
        df = ak.stock_zh_a_spot_sina()
    except Exception as exc:  # noqa: BLE001
        raise _classify_exception(exc) from exc
    if df is None or getattr(df, "empty", True):
        raise ProviderError(
            "upstream_error", "sina spot returned no rows", source="sina_batch"
        )
    captured = datetime.now(MARKET_TZ)
    samples: dict[str, Sample] = {}
    upstream_time: str | None = None
    for _, row in df.iterrows():
        code = normalize_code(row.get("代码"))
        if not code or (codes is not None and code not in codes):
            continue
        price = _to_float(row.get("最新价"))
        volume = _to_float(row.get("成交量"))  # Sina reports shares
        amount = _to_float(row.get("成交额"))
        stamp = row.get("时间戳")
        if stamp and upstream_time is None:
            upstream_time = str(stamp)
        if price is None or volume is None or price <= 0:
            continue
        samples[code] = Sample(captured, price, volume, amount)
    return Snapshot("sina_batch", captured, samples, upstream_time)


def _tencent_batch(codes: list[str]) -> list[tuple[str, float, float, float | None]]:
    """Return (code, price, cum_volume_shares, cum_amount) from Tencent quotes."""
    out: list[tuple[str, float, float, float | None]] = []
    for start in range(0, len(codes), TENCENT_BATCH):
        chunk = codes[start : start + TENCENT_BATCH]
        symbols = ",".join(f"{exchange_prefix(c)}{c}" for c in chunk)
        url = TENCENT_QUOTE_URL + urllib.parse.quote(symbols, safe=",")
        request = urllib.request.Request(url, headers=TENCENT_HEADERS)
        try:
            with urllib.request.urlopen(request, timeout=15) as resp:
                text = resp.read().decode("gbk", errors="replace")
        except urllib.error.HTTPError as exc:
            code = "rate_limited" if exc.code in (403, 429) else "upstream_error"
            raise ProviderError(
                code, f"tencent quote http {exc.code}", source="tencent_batch"
            ) from exc
        except (urllib.error.URLError, TimeoutError) as exc:
            raise ProviderError(
                "upstream_timeout" if "timed out" in str(exc).lower() else "upstream_error",
                str(exc)[:200],
                source="tencent_batch",
            ) from exc
        for line in text.split(";"):
            line = line.strip()
            if not line.startswith("v_") or "=" not in line:
                continue
            body = line.split("=", 1)[1].strip().strip('"')
            fields = body.split("~")
            if len(fields) < 39:
                continue
            code = normalize_code(fields[2])
            price = _to_float(fields[3])
            volume_lots = _to_float(fields[6])
            amount_wan = _to_float(fields[37]) if len(fields) > 37 else None
            if not code or price is None or volume_lots is None or price <= 0:
                continue
            # qt.gtimg.cn reports amount in 万元.
            amount = amount_wan * 10000 if amount_wan is not None else None
            out.append((code, price, volume_to_shares(code, volume_lots), amount))
    return out


def _from_tencent(codes: set[str] | None) -> Snapshot:
    universe = sorted(codes) if codes else active_codes()
    if not universe:
        raise ProviderError(
            "upstream_error", "no code universe for tencent snapshot", source="tencent_batch"
        )
    captured = datetime.now(MARKET_TZ)
    samples = {
        code: Sample(captured, price, volume, amount)
        for code, price, volume, amount in _tencent_batch(universe)
    }
    if not samples:
        raise ProviderError(
            "upstream_error", "tencent quotes returned no rows", source="tencent_batch"
        )
    return Snapshot("tencent_batch", captured, samples)


SOURCES: dict[str, Callable[[set[str] | None], Snapshot]] = {
    "akshare": _from_eastmoney,
    "sina_batch": _from_sina,
    "tencent_batch": _from_tencent,
}


# --- code universe -------------------------------------------------------


def active_codes(settings: Settings | None = None) -> list[str]:
    """Active security codes, cached for the process (the universe moves daily).

    Only the Tencent fallback needs it; the other two sources are whole-market.
    """
    global _codes_cache
    today = datetime.now(MARKET_TZ).date().isoformat()
    with _codes_lock:
        if _codes_cache and _codes_cache[0] == today:
            return _codes_cache[1]
    if settings is None:
        from .config import load_settings

        settings = load_settings()
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(
                'SELECT code FROM "{}".securities WHERE retired_date IS NULL ORDER BY code'.format(
                    settings.datasource_schema
                )
            )
            codes = [str(row[0]) for row in cur.fetchall()]
    with _codes_lock:
        _codes_cache = (today, codes)
    return codes


# --- router-aware fetch ---------------------------------------------------


def fetch_snapshot(
    settings: Settings,
    router: SourceRouter,
    *,
    codes: set[str] | None = None,
    avoid: set[str] | None = None,
) -> Snapshot:
    """Return the first healthy whole-market snapshot.

    Honours the shared circuit breaker and rate-limit backoff, and records
    every attempt so ``/routing`` shows what happened.
    """
    guard = router.rate_limit_guard
    if guard.is_backing_off():
        # Still inside the shared backoff window: do not touch upstream.
        raise ProviderError(
            "rate_limited",
            "upstream backoff in effect",
            source="snapshot",
        )
    attempts: list[dict[str, Any]] = []
    # Sources the caller asked to avoid go last, but stay in the chain: if the
    # whole market is unavailable we still prefer a rate-limited source over no
    # data at all.
    avoid = avoid or set()
    order = [name for name in SNAPSHOT_ORDER if name not in avoid]
    order += [name for name in SNAPSHOT_ORDER if name in avoid]
    for name in order:
        if router.breaker.is_open(name):
            attempts.append({"source": name, "outcome": "skipped", "code": "breaker_open"})
            continue
        router.rate_limiter.wait()
        try:
            snapshot = SOURCES[name](codes)
        except ProviderError as exc:
            router.breaker.record_failure(name)
            if exc.code == "rate_limited":
                guard.trip()
            attempts.append({"source": name, "outcome": "failed", "code": exc.code})
            continue
        if not snapshot.samples:
            # An empty payload is an upstream failure, not a quiet market.
            router.breaker.record_failure(name)
            attempts.append({"source": name, "outcome": "failed", "code": "empty"})
            continue
        router.breaker.record_success(name)
        guard.record_success()
        return Snapshot(
            source=snapshot.source,
            captured_at=snapshot.captured_at,
            samples=snapshot.samples,
            upstream_time=snapshot.upstream_time,
            attempts=tuple(attempts),
        )
    raise ProviderError(
        "all_sources_failed",
        "no snapshot source could serve the market: "
        + "; ".join(f"{a['source']}:{a['code']}" for a in attempts),
        source="snapshot",
    )
