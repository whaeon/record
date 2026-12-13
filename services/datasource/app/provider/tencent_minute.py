"""Tencent 1-minute K-line adapter (``ifzq.gtimg.cn``).

Serves the ``minute_bars`` rescue path. Tencent exposes the last ~800 one-minute
bars (roughly three trading days) per symbol, independent of Eastmoney push2's
IP rate limiting. The response is true OHLCV, which is better than Eastmoney's
intraday series that has no real per-minute open.

The endpoint does not carry per-minute turnover amount, so ``amount`` is left
NULL for rows from this source; it is not estimated. Eastmoney remains the
fallback when amount is required. BSE symbols are not covered here; the router
falls through to akshare for those.

Raw upstream shapes never leave this module: rows are normalized to the
canonical ``minute_bars`` fields defined in ``docs/DATASETS.md``.
"""

from __future__ import annotations

import json
import threading
import time
import urllib.error
import urllib.request
from datetime import datetime
from typing import Any

from .akshare_provider import (
    MARKET_TZ,
    MINUTE_BARS_SCHEMA_VERSION,
    exchange_prefix,
    normalize_code,
)
from .base import FetchResult, OutOfRange, ParamSpec, ProviderError, UnsupportedDataset
from .tencent_batch import volume_to_shares

BASE_URL = "https://ifzq.gtimg.cn/appstock/app/kline/mkline"
# 800 is the largest window the endpoint serves without collapsing to ~320.
MAX_BARS = 800
CALL_TIMEOUT = 15.0
# Small gap between per-code calls inside one batch. The global router limiter
# only spaces whole fetch runs, so the adapter must protect its own loop.
MIN_INTERVAL = 0.25
HEADERS = {
    "User-Agent": (
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
        "(KHTML, like Gecko) Chrome/120.0 Safari/537.36"
    ),
    "Referer": "https://gu.qq.com/",
}

_throttle_lock = threading.Lock()
_last_call = 0.0


def _throttle() -> None:
    global _last_call
    with _throttle_lock:
        elapsed = time.monotonic() - _last_call
        if elapsed < MIN_INTERVAL:
            time.sleep(MIN_INTERVAL - elapsed)
        _last_call = time.monotonic()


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


def _parse_ts(raw: str) -> datetime | None:
    text = "".join(ch for ch in str(raw) if ch.isdigit())
    if len(text) < 12:
        return None
    try:
        return datetime.strptime(text[:12], "%Y%m%d%H%M").replace(tzinfo=MARKET_TZ)
    except ValueError:
        return None


def _http_json(url: str, timeout: float = CALL_TIMEOUT) -> dict[str, Any]:
    request = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(request, timeout=timeout) as resp:
            payload = resp.read()
    except urllib.error.HTTPError as exc:
        code = "rate_limited" if exc.code in (403, 429) else "upstream_error"
        raise ProviderError(code, f"tencent http {exc.code}", source="tencent_minute") from exc
    except urllib.error.URLError as exc:
        reason = getattr(exc, "reason", exc)
        if "timed out" in str(reason).lower():
            raise ProviderError(
                "upstream_timeout", str(reason)[:300], source="tencent_minute"
            ) from exc
        raise ProviderError(
            "upstream_error", str(reason)[:300], source="tencent_minute"
        ) from exc
    except TimeoutError as exc:
        raise ProviderError(
            "upstream_timeout", "tencent request timed out", source="tencent_minute"
        ) from exc
    try:
        return json.loads(payload.decode("utf-8", errors="replace"))
    except json.JSONDecodeError as exc:
        raise ProviderError(
            "upstream_error", f"tencent invalid json: {exc}", source="tencent_minute"
        ) from exc


class TencentMinuteProvider:
    name = "tencent_minute"

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "minute_bars": [
                ParamSpec("date", required=False, description="单个交易日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
                ParamSpec(
                    "codes",
                    required=True,
                    description="必填代码批次；不支持无 codes 的全市场请求",
                ),
            ]
        }

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset != "minute_bars":
            raise UnsupportedDataset(dataset, source=self.name)

        start = _norm_date(params.get("start") or params.get("date"))
        end = _norm_date(params.get("end") or params.get("date"))
        raw_codes = params.get("codes")
        if not start or not end:
            raise ProviderError(
                "invalid_params",
                "minute_bars requires date or start/end",
                dataset="minute_bars",
                source=self.name,
            )
        if not raw_codes:
            raise ProviderError(
                "invalid_params",
                "minute_bars requires an explicit codes batch",
                dataset="minute_bars",
                source=self.name,
            )
        if start > end:
            start, end = end, start

        rows: list[dict[str, Any]] = []
        errors: list[str] = []
        skipped: list[str] = []
        for raw in raw_codes:
            code = normalize_code(raw)
            if not code:
                continue
            prefix = exchange_prefix(code)
            if prefix == "bj":
                # Tencent's minute endpoint has no BSE series; let akshare serve
                # those codes instead of spending a doomed request.
                skipped.append(code)
                continue
            _throttle()
            url = f"{BASE_URL}?param={prefix}{code},m1,,{MAX_BARS}"
            try:
                payload = _http_json(url)
            except ProviderError as exc:
                if exc.code == "rate_limited":
                    raise ProviderError(
                        "rate_limited",
                        exc.message,
                        dataset="minute_bars",
                        source=self.name,
                        partial_rows=rows,
                    ) from exc
                errors.append(f"{code}: {exc.code} {exc.message}")
                continue

            node = (payload.get("data") or {}).get(f"{prefix}{code}") or {}
            series = node.get("m1") or []
            code_rows = self._rows_from_series(code, series, start, end)
            if code_rows:
                rows.extend(code_rows)
            else:
                errors.append(f"{code}: no minute bars in {start}..{end}")

        if not rows:
            detail = (
                f"no minute bars for {start}..{end}; upstream window is short, "
                f"null series for BSE or dates are outside it"
            )
            if errors:
                detail += f" ({'; '.join(errors[:5])})"
            raise OutOfRange("minute_bars", source=self.name, detail=detail)

        return FetchResult(
            dataset="minute_bars",
            source=self.name,
            rows=rows,
            raw="\n".join(
                [f"{len(rows)} rows {start}..{end}"]
                + errors[:20]
                + ([f"skipped_bse: {len(skipped)}"] if skipped else [])
            ),
            schema_version=MINUTE_BARS_SCHEMA_VERSION,
            meta={
                "path": "tencent_mkline",
                "codes_requested": len(raw_codes),
                "codes_with_rows": len({r["code"] for r in rows}),
                "skipped_bse": len(skipped),
                "partial_errors": errors[:50],
                "amount": "null (tencent mkline has no per-minute amount)",
            },
        )

    def _rows_from_series(
        self,
        code: str,
        series: list[Any],
        start: str,
        end: str,
    ) -> list[dict[str, Any]]:
        out: list[dict[str, Any]] = []
        for item in series:
            if not isinstance(item, list) or len(item) < 6:
                continue
            ts = _parse_ts(str(item[0]))
            if ts is None:
                continue
            date = ts.date().isoformat()
            if date < start or date > end:
                continue
            open_ = _to_float(item[1])
            close = _to_float(item[2])
            high = _to_float(item[3])
            low = _to_float(item[4])
            volume_lots = _to_float(item[5])
            if close is None or close <= 0:
                continue
            if open_ is None or open_ <= 0:
                open_ = close
            if high is None or high <= 0:
                high = close
            if low is None or low <= 0:
                low = close
            out.append(
                {
                    "date": date,
                    "ts": ts,
                    "code": code,
                    "open": open_,
                    "high": high,
                    "low": low,
                    "close": close,
                    # Same per-board unit quirk as the daily adapter: STAR
                    # (68xxxx) comes in shares, everything else in lots.
                    "volume": volume_to_shares(code, volume_lots or 0.0),
                    # Tencent mkline has no per-minute amount. Keep it honest
                    # (NULL) instead of estimating from price × volume.
                    "amount": None,
                    "schema_version": MINUTE_BARS_SCHEMA_VERSION,
                }
            )
        return out
