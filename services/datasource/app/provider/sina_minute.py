"""Sina 1-minute K-line adapter (``quotes.sina.cn``).

Serves the ``minute_bars`` rescue/reconcile path. One request per code returns
the most recent ~1023 one-minute bars (about four trading days), with true OHLCV
**and** the per-minute turnover amount. Two things make it the preferred rescue
source:

- it covers the Beijing Stock Exchange (``bj`` codes), which Tencent's mkline
  does not;
- it carries ``amount``, which Tencent's mkline lacks.

The window is short, so it is a rescue source only: the intraday collector owns
data from go-live onward, and anything older than the window stays a visible gap.
"""

from __future__ import annotations

import json
import threading
import time
import urllib.error
import urllib.parse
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

BASE_URL = "https://quotes.sina.cn/cn/api/json_v2.php/CN_MarketDataService.getKLineData"
# The endpoint returns null above this size; 1023 is the largest working window.
MAX_BARS = 1023
CALL_TIMEOUT = 15.0
# Per-code spacing inside one batch. The router only spaces whole fetch runs.
MIN_INTERVAL = 0.25
HEADERS = {
    "User-Agent": (
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
        "(KHTML, like Gecko) Chrome/120.0 Safari/537.36"
    ),
    "Referer": "https://finance.sina.com.cn/",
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
    text = str(raw).strip().replace("T", " ")
    for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M"):
        try:
            return datetime.strptime(text, fmt).replace(tzinfo=MARKET_TZ)
        except ValueError:
            continue
    return None


def _http_json(url: str) -> Any:
    request = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(request, timeout=CALL_TIMEOUT) as resp:
            payload = resp.read()
    except urllib.error.HTTPError as exc:
        code = "rate_limited" if exc.code in (403, 429) else "upstream_error"
        raise ProviderError(code, f"sina http {exc.code}", source="sina_minute") from exc
    except urllib.error.URLError as exc:
        reason = getattr(exc, "reason", exc)
        if "timed out" in str(reason).lower():
            raise ProviderError("upstream_timeout", str(reason)[:300], source="sina_minute") from exc
        raise ProviderError("upstream_error", str(reason)[:300], source="sina_minute") from exc
    except TimeoutError as exc:
        raise ProviderError("upstream_timeout", "sina request timed out", source="sina_minute") from exc
    text = payload.decode("utf-8", errors="replace").strip()
    if not text or text == "null":
        return None
    try:
        return json.loads(text)
    except json.JSONDecodeError as exc:
        raise ProviderError(
            "upstream_error", f"sina invalid json: {exc}", source="sina_minute"
        ) from exc


class SinaMinuteProvider:
    name = "sina_minute"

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
        for raw in raw_codes:
            code = normalize_code(raw)
            if not code:
                continue
            symbol = exchange_prefix(code) + code
            url = f"{BASE_URL}?" + urllib.parse.urlencode(
                {"symbol": symbol, "scale": 1, "ma": "no", "datalen": MAX_BARS}
            )
            _throttle()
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
            if not isinstance(payload, list) or not payload:
                errors.append(f"{code}: empty series")
                continue
            code_rows = self._rows_from_series(code, payload, start, end)
            if code_rows:
                rows.extend(code_rows)
            else:
                errors.append(f"{code}: no bars in {start}..{end}")

        if not rows:
            detail = (
                f"no minute bars for {start}..{end}; the endpoint keeps roughly "
                f"{MAX_BARS} recent bars, so older dates are outside its window"
            )
            if errors:
                detail += f" ({'; '.join(errors[:5])})"
            raise OutOfRange("minute_bars", source=self.name, detail=detail)

        return FetchResult(
            dataset="minute_bars",
            source=self.name,
            rows=rows,
            raw="\n".join(
                [f"{len(rows)} rows {start}..{end}"] + errors[:20]
            ),
            schema_version=MINUTE_BARS_SCHEMA_VERSION,
            meta={
                "path": "sina_kline",
                "codes_requested": len(raw_codes),
                "codes_with_rows": len({r["code"] for r in rows}),
                "partial_errors": errors[:50],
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
            if not isinstance(item, dict):
                continue
            ts = _parse_ts(str(item.get("day") or ""))
            if ts is None:
                continue
            date = ts.date().isoformat()
            if date < start or date > end:
                continue
            open_ = _to_float(item.get("open"))
            high = _to_float(item.get("high"))
            low = _to_float(item.get("low"))
            close = _to_float(item.get("close"))
            volume = _to_float(item.get("volume"))
            amount = _to_float(item.get("amount"))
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
                    # Sina reports minute volume in shares, not lots.
                    "volume": volume if volume is not None else 0.0,
                    "amount": amount,
                    "schema_version": MINUTE_BARS_SCHEMA_VERSION,
                }
            )
        return out
