"""Sina batch quote adapter (``hq.sinajs.cn``).

Serves ``daily_bars`` for the current trading day by requesting a batch of
symbols per call (about 20 per batch). Sina requires a ``Referer`` pointing at
``finance.sina.com.cn``; without it the endpoint answers 403. After the close
the "current price" field holds the day's close, so this source is the second
fallback for the post-market daily bar collection.

The snapshot cannot serve historical ranges; when the requested date does not
match the snapshot's trading day the dataset is reported ``out_of_range`` so the
router falls through to a history-capable source.

Sina exposes no turnover column (``turnover`` stays null) and no pct change
(derived from close / pre_close). Rows are normalized to the canonical
``daily_bars`` fields defined in ``docs/DATASETS.md``.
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
BASE_URL = "https://hq.sinajs.cn/list="
HEADERS = {
    "User-Agent": (
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
        "(KHTML, like Gecko) Chrome/120.0 Safari/537.36"
    ),
    "Referer": "https://finance.sina.com.cn/",
    "Accept": "*/*",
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
            "upstream_error", f"sina http {exc.code}", source="sina_batch"
        ) from exc
    except urllib.error.URLError as exc:
        reason = getattr(exc, "reason", exc)
        if "timed out" in str(reason).lower():
            raise ProviderError("upstream_timeout", str(reason)[:300]) from exc
        raise ProviderError("upstream_error", str(reason)[:300]) from exc
    except TimeoutError as exc:
        raise ProviderError("upstream_timeout", "sina request timed out") from exc
    return payload.decode("gbk", errors="replace")


def _chunks(items: list[str], size: int) -> Iterable[list[str]]:
    for i in range(0, len(items), size):
        yield items[i : i + size]


def _parse_line(line: str) -> tuple[str, list[str]] | None:
    """Parse ``var hq_str_sh600000="a,b,c,...";`` into (symbol, fields)."""
    start = line.find('="')
    if start < 0:
        return None
    symbol = line[:start].split("hq_str_")[-1].strip()
    body = line[start + 2 :]
    end = body.rfind('"')
    if end >= 0:
        body = body[:end]
    if not body:
        return None
    return symbol, body.split(",")


def _row_from_fields(code: str, fields: list[str], date: str) -> dict[str, Any] | None:
    if len(fields) < 32:
        return None
    upstream_date = _norm_date(fields[30])
    if upstream_date != date:
        return None
    open_ = _to_float(fields[1])
    pre_close = _to_float(fields[2])
    close = _to_float(fields[3])
    high = _to_float(fields[4])
    low = _to_float(fields[5])
    volume = _to_float(fields[8])  # shares
    amount = _to_float(fields[9])  # yuan
    if None in (open_, high, low, close, pre_close, volume, amount):
        return None
    # No trade / halted: prices and volume come back as zeros.
    if min(open_, high, low, close) <= 0 or volume < 0:
        return None
    pct = None
    if pre_close:
        pct = round((close - pre_close) / pre_close * 100, 4)
    return {
        "date": date,
        "code": code,
        "open": open_,
        "high": high,
        "low": low,
        "close": close,
        "pre_close": pre_close,
        "pct_chg": pct,
        "volume": volume,
        "amount": amount,
        "turnover": None,
        "schema_version": DAILY_BARS_SCHEMA_VERSION,
    }


class SinaBatchProvider:
    name = "sina_batch"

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
            if len(fields) < 32:
                continue
            code = normalize_code(_symbol)
            if not code:
                continue
            row = _row_from_fields(code, fields, date)
            if row is not None:
                rows.append(row)
            ok += 1
        if ok == 0:
            raise ProviderError(
                "upstream_error", "sina batch returned no parsable quotes"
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
                detail="sina batch only serves the current trading day snapshot",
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
        for batch in _chunks(codes, BATCH_SIZE):
            self._throttle()
            try:
                batch_rows, summary = self._fetch_batch(batch, date)
            except ProviderError as exc:
                errors.append(f"batch[{batch[0]}..{batch[-1]}]: {exc.code} {exc.message}")
                continue
            ok_batches += 1
            rows.extend(batch_rows)
            if len(raw_parts) < 5:
                raw_parts.append(summary)

        if ok_batches == 0:
            raise ProviderError(
                "upstream_error",
                f"all sina batches failed: {'; '.join(errors[:5])}",
                dataset="daily_bars",
                source=self.name,
                raw="\n".join(errors[:20]),
            )
        if not rows:
            raise OutOfRange(
                "daily_bars",
                source=self.name,
                detail=f"sina snapshot has no rows for {date}",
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
