"""Tencent batch quote adapter (``qt.gtimg.cn``).

Serves ``daily_bars`` for the current trading day by requesting a batch of
symbols per call (about 20 per batch). The endpoint returns a live snapshot;
after the close the "current price" field holds the day's close, so this source
is used as the first fallback for the post-market daily bar collection.

The batch endpoint only has a snapshot for "now" — it cannot serve historical
ranges. When the requested date is not the snapshot's trading day each batch is
skipped and the dataset is reported ``out_of_range`` so the router falls through
to a history-capable source.

Raw upstream field names never leave this module: rows are normalized to the
canonical ``daily_bars`` fields defined in ``docs/DATASETS.md``.
"""

from __future__ import annotations

import random
import threading
import time
import urllib.error
import urllib.request
from typing import Any, Iterable

from .akshare_provider import DAILY_BARS_SCHEMA_VERSION, exchange_prefix, normalize_code
from .base import FetchResult, OutOfRange, ParamSpec, ProviderError, UnsupportedDataset

BATCH_SIZE = 20
CALL_TIMEOUT = 15.0
# Abort a full-market batch walk after this many consecutive failures instead of
# spending one timeout per remaining batch (an explicit re-fetch would look hung).
MAX_CONSECUTIVE_BATCH_FAILURES = 3
BASE_URL = "https://qt.gtimg.cn/q="
HEADERS = {
    "User-Agent": (
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
        "(KHTML, like Gecko) Chrome/120.0 Safari/537.36"
    ),
    "Referer": "https://gu.qq.com/",
}


def _to_float(value: Any) -> float | None:
    try:
        if value is None or value == "":
            return None
        return float(str(value).replace(",", "").strip())
    except (TypeError, ValueError):
        return None


def _norm_date(value: Any) -> str | None:
    if value is None:
        return None
    digits = "".join(ch for ch in str(value) if ch.isdigit())
    if len(digits) >= 8:
        return f"{digits[0:4]}-{digits[4:6]}-{digits[6:8]}"
    return None


def _http_get(url: str, timeout: float = CALL_TIMEOUT) -> str:
    request = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(request, timeout=timeout) as resp:
            payload = resp.read()
    except urllib.error.HTTPError as exc:
        raise ProviderError(
            "upstream_error", f"tencent http {exc.code}", source="tencent_batch"
        ) from exc
    except urllib.error.URLError as exc:
        reason = getattr(exc, "reason", exc)
        if "timed out" in str(reason).lower():
            raise ProviderError("upstream_timeout", str(reason)[:300]) from exc
        raise ProviderError("upstream_error", str(reason)[:300]) from exc
    except TimeoutError as exc:
        raise ProviderError("upstream_timeout", "tencent request timed out") from exc
    return payload.decode("gbk", errors="replace")


def _chunks(items: list[str], size: int) -> Iterable[list[str]]:
    for i in range(0, len(items), size):
        yield items[i : i + size]


def _parse_line(line: str) -> tuple[str, list[str]] | None:
    """Parse ``v_sh600000="a~b~c";`` into (symbol, fields)."""
    start = line.find('="')
    if start < 0:
        return None
    symbol = line[:start].split("v_")[-1].strip()
    body = line[start + 2 :]
    end = body.rfind('"')
    if end >= 0:
        body = body[:end]
    return symbol, body.split("~")


def volume_to_shares(code: str, raw: float) -> float:
    """Tencent reports volume in lots (手) for SH/SZ/GEM but already in shares
    for STAR (科创板, 68xxxx). Normalize everything to shares.

    Shared with the minute adapter: ``ifzq.gtimg.cn`` mkline has the same
    per-board unit quirk, so the rule lives here once."""
    if code.startswith("68"):
        return raw
    return raw * 100


def _row_from_fields(code: str, fields: list[str], date: str) -> dict[str, Any] | None:
    if len(fields) < 39:
        return None
    upstream_date = _norm_date(fields[30]) if len(fields) > 30 else None
    # Never persist a previous session's snapshot under another day's date.
    if upstream_date != date:
        return None
    close = _to_float(fields[3])
    pre_close = _to_float(fields[4])
    open_ = _to_float(fields[5])
    high = _to_float(fields[33])
    low = _to_float(fields[34])
    pct = _to_float(fields[32])
    volume_lots = _to_float(fields[6])
    # Prefer the exact yuan amount from the composite field, fall back to 万元.
    amount = None
    composite = fields[35] if len(fields) > 35 else ""
    if "/" in composite:
        parts = composite.split("/")
        if len(parts) >= 3:
            amount = _to_float(parts[2])
    if amount is None and len(fields) > 37:
        wan = _to_float(fields[37])
        amount = wan * 10000 if wan is not None else None
    turnover = _to_float(fields[38])
    if None in (open_, high, low, close, pre_close, volume_lots, amount):
        return None
    # No trade / halted: Tencent fills the price and volume fields with zeros.
    if min(open_, high, low, close) <= 0 or volume_lots < 0:
        return None
    if pct is None and pre_close:
        pct = round((close - pre_close) / pre_close * 100, 4)
    if pct is None:
        return None
    return {
        "date": date,
        "code": code,
        "open": open_,
        "high": high,
        "low": low,
        "close": close,
        "pre_close": pre_close,
        "pct_chg": pct,
        "volume": volume_to_shares(code, volume_lots),
        "amount": amount,
        "turnover": turnover,
        "schema_version": DAILY_BARS_SCHEMA_VERSION,
    }


class TencentBatchProvider:
    name = "tencent_batch"

    def __init__(
        self,
        min_interval: float | None = None,
        jitter: float | None = None,
    ) -> None:
        if min_interval is None or jitter is None:
            from ..config import load_settings

            settings = load_settings()
            if min_interval is None:
                min_interval = settings.upstream_min_interval_seconds
            if jitter is None:
                jitter = settings.upstream_jitter_seconds
        self.min_interval = max(0.0, min_interval)
        self.jitter = max(0.0, jitter)
        self._lock = threading.Lock()
        self._last_call = 0.0

    def _throttle(self) -> None:
        if self.min_interval <= 0 and self.jitter <= 0:
            return
        with self._lock:
            interval = self.min_interval
            if self.jitter > 0:
                interval += random.uniform(0.0, self.jitter)
            remaining = interval - (time.monotonic() - self._last_call)
            if remaining > 0:
                time.sleep(remaining)
            self._last_call = time.monotonic()

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "daily_bars": [
                ParamSpec("date", required=False, description="单个交易日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
                ParamSpec("codes", required=False, description="限定代码列表；缺省为全市场"),
            ],
        }

    def _universe(self) -> list[str]:
        # Reuse the existing securities adapter instead of adding a new source.
        from .akshare_provider import AkshareProvider

        result = AkshareProvider().fetch("securities", {})
        return [str(row["code"]) for row in result.rows if row.get("code")]

    def _fetch_batch(self, codes: list[str], date: str) -> tuple[list[dict[str, Any]], str]:
        symbols = ",".join(exchange_prefix(c) + normalize_code(c) for c in codes)
        text = _http_get(BASE_URL + symbols)
        rows: list[dict[str, Any]] = []
        ok = 0
        for line in text.splitlines():
            line = line.strip()
            if not line:
                continue
            parsed = _parse_line(line)
            if not parsed:
                continue
            _symbol, fields = parsed
            code = normalize_code(fields[2]) if len(fields) > 2 else ""
            if not code:
                continue
            row = _row_from_fields(code, fields, date)
            if row is not None:
                rows.append(row)
            ok += 1
        if ok == 0:
            raise ProviderError(
                "upstream_error", "tencent batch returned no parsable quotes"
            )
        return rows, f"{len(codes)} codes -> {len(rows)} rows"

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset != "daily_bars":
            raise UnsupportedDataset(dataset, source=self.name)

        date = _norm_date(params.get("date") or params.get("start"))
        end = _norm_date(params.get("end") or date)
        if not date or date != end:
            raise OutOfRange(
                "daily_bars",
                source=self.name,
                detail="tencent batch only serves the current trading day snapshot",
            )

        raw_codes = params.get("codes")
        if raw_codes is not None:
            codes = [normalize_code(c) for c in raw_codes if normalize_code(c)]
        else:
            codes = self._universe()
        if not codes:
            raise OutOfRange(
                "daily_bars", source=self.name, detail="no codes available to fetch"
            )

        rows: list[dict[str, Any]] = []
        errors: list[str] = []
        raw_parts: list[str] = []
        ok_batches = 0
        failed_streak = 0
        for batch in _chunks(codes, BATCH_SIZE):
            self._throttle()
            try:
                batch_rows, summary = self._fetch_batch(batch, date)
            except ProviderError as exc:
                errors.append(f"batch[{batch[0]}..{batch[-1]}]: {exc.code} {exc.message}")
                failed_streak += 1
                # The upstream is down or throttling: walking all ~18 batches
                # would burn minutes of timeouts before the router could fall
                # back, which makes an explicit re-fetch look hung.
                if failed_streak >= MAX_CONSECUTIVE_BATCH_FAILURES:
                    raise ProviderError(
                        "upstream_error",
                        f"{failed_streak} consecutive tencent batch failures; "
                        f"giving up early: {exc.message[:120]}",
                        dataset="daily_bars",
                        source=self.name,
                        raw="\n".join(errors[:20]),
                    ) from exc
                continue
            ok_batches += 1
            failed_streak = 0
            rows.extend(batch_rows)
            if len(raw_parts) < 5:
                raw_parts.append(summary)

        if ok_batches == 0:
            raise ProviderError(
                "upstream_error",
                f"all tencent batches failed: {'; '.join(errors[:5])}",
                dataset="daily_bars",
                source=self.name,
                raw="\n".join(errors[:20]),
            )
        if not rows:
            raise OutOfRange(
                "daily_bars",
                source=self.name,
                detail=f"tencent snapshot has no rows for {date}",
            )

        return FetchResult(
            dataset="daily_bars",
            source=self.name,
            rows=rows,
            raw="\n".join(raw_parts),
            schema_version=DAILY_BARS_SCHEMA_VERSION,
            meta={
                "path": "batch",
                "batch_size": BATCH_SIZE,
                "codes_requested": len(codes),
                "partial_errors": errors[:50],
            },
        )
