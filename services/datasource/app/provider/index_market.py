"""Core broad-market index dataset adapter (T-139).

Symbols carry their market prefix (``sh000001``, ``sz399001``, ``bj899050``)
and live in dedicated index datasets, never in the stock ``daily_bars`` /
``minute_bars`` tables whose 6-digit codes would collide with index codes.

Sources:
- index list: built-in core list snapshot dated by collection day;
- daily bars: akshare ``index_zh_daily_sina`` (true historical OHLCV, no amount);
- 1-minute bars: Sina ``CN_MarketDataService.getKLineData`` (recent ~1023
  bars, carries per-minute amount);
- latest quote snapshot: Tencent ``qt.gtimg.cn`` batch quote.
"""

from __future__ import annotations

import json
import re
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import date as _date
from datetime import datetime, timedelta
from typing import Any

from .akshare_provider import MARKET_TZ
from .base import FetchResult, OutOfRange, ParamSpec, ProviderError, UnsupportedDataset

INDICES_SCHEMA_VERSION = 1
INDEX_DAILY_SCHEMA_VERSION = 2
INDEX_MINUTE_SCHEMA_VERSION = 1
INDEX_QUOTES_SCHEMA_VERSION = 1

CORE_INDICES: tuple[tuple[str, str, str, int], ...] = (
    ("sh000001", "上证指数", "sh", 10),
    ("sz399001", "深证成指", "sz", 20),
    ("sz399006", "创业板指", "sz", 30),
    ("sh000300", "沪深300", "sh", 40),
    ("sh000905", "中证500", "sh", 50),
    ("sh000852", "中证1000", "sh", 60),
    ("sh000688", "科创50", "sh", 70),
    ("bj899050", "北证50", "bj", 80),
    ("sh000016", "上证50", "sh", 90),
)

SINA_MINUTE_URL = "https://quotes.sina.cn/cn/api/json_v2.php/CN_MarketDataService.getKLineData"
TENCENT_QUOTE_URL = "https://qt.gtimg.cn/q="
CALL_TIMEOUT = 20.0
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
        if isinstance(value, str):
            value = value.replace(",", "").strip()
            if value in ("", "-", "--"):
                return None
        return float(value)
    except (TypeError, ValueError):
        return None


def _norm_date(value: Any) -> str | None:
    if value is None or value == "":
        return None
    text = str(value).strip()
    if len(text) >= 10 and text[4] == "-" and text[7] == "-":
        try:
            datetime.strptime(text[:10], "%Y-%m-%d")
            return text[:10]
        except ValueError:
            return None
    digits = "".join(ch for ch in text if ch.isdigit())
    if len(digits) >= 8:
        try:
            return datetime.strptime(digits[:8], "%Y%m%d").date().isoformat()
        except ValueError:
            return None
    return None


def _date_text(value: Any) -> str | None:
    if value is None:
        return None
    if isinstance(value, datetime):
        return value.date().isoformat()
    if isinstance(value, _date):
        return value.isoformat()
    return _norm_date(value)


def _http_bytes(url: str, source: str = "index_market") -> bytes:
    request = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(request, timeout=CALL_TIMEOUT) as resp:
            return resp.read()
    except urllib.error.HTTPError as exc:
        code = "rate_limited" if exc.code in (403, 429) else "upstream_error"
        raise ProviderError(code, f"index upstream http {exc.code}", source=source) from exc
    except urllib.error.URLError as exc:
        reason = getattr(exc, "reason", exc)
        code = "upstream_timeout" if "timed out" in str(reason).lower() else "upstream_error"
        raise ProviderError(code, str(reason)[:300], source=source) from exc
    except TimeoutError as exc:
        raise ProviderError("upstream_timeout", "index upstream request timed out", source=source) from exc


def _http_json(url: str, source: str = "index_market") -> Any:
    payload = _http_bytes(url, source)
    text = payload.decode("utf-8", errors="replace").strip()
    if not text or text == "null":
        return None
    try:
        return json.loads(text)
    except json.JSONDecodeError as exc:
        raise ProviderError("upstream_error", f"invalid json: {exc}", source=source) from exc


def _load_daily_frame(symbol: str) -> Any:
    import akshare as ak

    return ak.index_zh_daily_sina(symbol=symbol)


def _parse_quote_text(text: str) -> dict[str, list[str]]:
    out: dict[str, list[str]] = {}
    for line in text.split(";"):
        line = line.strip()
        if not line.startswith("v_") or "=" not in line:
            continue
        key, body = line.split("=", 1)
        symbol = key[2:].strip()
        body = body.strip().strip('"')
        fields = body.split("~")
        if symbol and fields:
            out[symbol] = fields
    return out


def _market_today() -> str:
    return datetime.now(MARKET_TZ).date().isoformat()


def _parse_timestamp(raw: str) -> datetime | None:
    digits = "".join(ch for ch in str(raw) if ch.isdigit())
    if len(digits) < 14:
        return None
    try:
        return datetime.strptime(digits[:14], "%Y%m%d%H%M%S").replace(tzinfo=MARKET_TZ)
    except ValueError:
        return None


class IndexMarketProvider:
    name = "index_market"

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "indices": [ParamSpec("date", required=False, description="采集日期 YYYY-MM-DD")],
            "index_daily_bars": [
                ParamSpec("date", required=False, description="单个交易日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
            ],
            "index_minute_bars": [
                ParamSpec("date", required=False, description="单个交易日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
            ],
            "index_quotes": [ParamSpec("date", required=False, description="快照日期 YYYY-MM-DD")],
        }

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "indices":
            return self._fetch_indices(params)
        if dataset == "index_daily_bars":
            return self._fetch_daily(params)
        if dataset == "index_minute_bars":
            return self._fetch_minute(params)
        if dataset == "index_quotes":
            return self._fetch_quotes(params)
        raise UnsupportedDataset(dataset, source=self.name)

    def _fetch_indices(self, params: dict[str, Any]) -> FetchResult:
        date = _norm_date(params.get("date")) or datetime.now(MARKET_TZ).date().isoformat()
        rows = [
            {
                "date": date,
                "symbol": symbol,
                "name": name,
                "market": market,
                "sort_order": sort_order,
                "schema_version": INDICES_SCHEMA_VERSION,
            }
            for symbol, name, market, sort_order in CORE_INDICES
        ]
        return FetchResult(
            dataset="indices",
            source=self.name,
            rows=rows,
            raw=json.dumps(rows, ensure_ascii=False),
            schema_version=INDICES_SCHEMA_VERSION,
        )

    def _minute_daily_bars(
        self, symbol: str, start: str, end: str
    ) -> dict[str, dict[str, Any]]:
        """Aggregate complete same-day minute bars into daily index bars.

        Sina's daily endpoint can lag individual indices by a session or more
        after the close. The minute endpoint already carries the full current
        session (~239 one-minute bars) and is used only as a fallback for
        missing recent days; partial windows (less than 200 bars) are ignored
        instead of fabricating an incomplete daily bar.
        """
        url = SINA_MINUTE_URL + "?" + urllib.parse.urlencode(
            {"symbol": symbol, "scale": 1, "ma": "no", "datalen": 1023}
        )
        payload = _http_json(url, source="index_market")
        if not isinstance(payload, list):
            return {}
        buckets: dict[str, dict[str, Any]] = {}
        for item in payload:
            if not isinstance(item, dict):
                continue
            raw_ts = str(item.get("day") or "").strip()
            ts = None
            for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M"):
                try:
                    ts = datetime.strptime(raw_ts, fmt).replace(tzinfo=MARKET_TZ)
                    break
                except ValueError:
                    continue
            if ts is None:
                continue
            day = ts.date().isoformat()
            if day < start or day > end:
                continue
            o = _to_float(item.get("open"))
            h = _to_float(item.get("high"))
            l = _to_float(item.get("low"))
            c = _to_float(item.get("close"))
            v = _to_float(item.get("volume"))
            if o is None or h is None or l is None or c is None or v is None:
                continue
            if c <= 0 or l <= 0:
                continue
            bucket = buckets.get(day)
            if bucket is None:
                buckets[day] = {
                    "open": o, "high": h, "low": l, "close": c, "volume": v,
                    "count": 1, "open_ts": ts, "close_ts": ts,
                }
                continue
            bucket["count"] += 1
            if ts < bucket["open_ts"]:
                bucket["open_ts"] = ts
                bucket["open"] = o
            if ts >= bucket["close_ts"]:
                bucket["close_ts"] = ts
                bucket["close"] = c
            if h > bucket["high"]:
                bucket["high"] = h
            if l < bucket["low"]:
                bucket["low"] = l
            bucket["volume"] += v
        out: dict[str, dict[str, Any]] = {}
        for day, bucket in buckets.items():
            if bucket["count"] < 200:
                continue
            out[day] = {
                "open": bucket["open"],
                "high": bucket["high"],
                "low": bucket["low"],
                "close": bucket["close"],
                "volume": bucket["volume"],
            }
        return out

    def _fetch_daily(self, params: dict[str, Any]) -> FetchResult:
        start = _norm_date(params.get("start") or params.get("date"))
        end = _norm_date(params.get("end") or params.get("date"))
        if not start or not end:
            raise ProviderError(
                "invalid_params",
                "index_daily_bars requires date or start/end",
                dataset="index_daily_bars",
                source=self.name,
            )
        if start > end:
            start, end = end, start
        single_target = _norm_date(params.get("date"))
        if not single_target and start == end:
            single_target = start
        today = _market_today()
        recent_start = (datetime.strptime(today, "%Y-%m-%d").date() - timedelta(days=7)).isoformat()
        rows: list[dict[str, Any]] = []
        errors: list[str] = []
        raw_parts: list[str] = []
        first_day: dict[str, str] = {}
        fetch_failed: dict[str, bool] = {}
        minute_added: dict[str, int] = {}
        for symbol, _name, _market, _sort in CORE_INDICES:
            try:
                df = _load_daily_frame(symbol)
            except Exception as exc:  # noqa: BLE001 - normalized below
                errors.append(f"{symbol}: {type(exc).__name__} {str(exc)[:120]}")
                fetch_failed[symbol] = True
                continue
            if df is None:
                errors.append(f"{symbol}: empty daily series")
                fetch_failed[symbol] = True
                continue
            if hasattr(df, "to_dict"):
                if getattr(df, "empty", False):
                    errors.append(f"{symbol}: empty daily series")
                    fetch_failed[symbol] = True
                    continue
                records = df.to_dict("records")
            else:
                records = list(df)
                if not records:
                    errors.append(f"{symbol}: empty daily series")
                    fetch_failed[symbol] = True
                    continue
            by_day: dict[str, dict[str, Any]] = {}
            for rec in records:
                day = _date_text(rec.get("date"))
                if not day:
                    continue
                o = _to_float(rec.get("open"))
                h = _to_float(rec.get("high"))
                l = _to_float(rec.get("low"))
                c = _to_float(rec.get("close"))
                v = _to_float(rec.get("volume"))
                if o is None or h is None or l is None or c is None or v is None:
                    continue
                if c <= 0 or l <= 0:
                    continue
                by_day[day] = {"open": o, "high": h, "low": l, "close": c, "volume": v}
            if by_day:
                first_day[symbol] = min(by_day)
            # Recent daily endpoint lag: fall back to complete same-day minute
            # aggregation for the missing requested day (or a missing recent
            # range endpoint).
            need_fallback = False
            if single_target and recent_start <= single_target <= today and single_target not in by_day:
                need_fallback = True
            elif not single_target and end >= recent_start and start <= today:
                latest_target = min(end, today)
                if latest_target >= recent_start and latest_target not in by_day:
                    need_fallback = True
            if need_fallback:
                try:
                    fb_start = max(start, recent_start)
                    fb_end = min(end, today)
                    minute_days = self._minute_daily_bars(symbol, fb_start, fb_end)
                    added = 0
                    for day, values in minute_days.items():
                        if day not in by_day:
                            by_day[day] = values
                            added += 1
                    if added:
                        minute_added[symbol] = added
                        if not first_day.get(symbol):
                            first_day[symbol] = min(by_day)
                except ProviderError as exc:
                    errors.append(f"{symbol}: minute fallback {exc.code} {exc.message[:100]}")
            prev_close: float | None = None
            for day in sorted(by_day):
                values = by_day[day]
                close = values["close"]
                pre_close = prev_close if prev_close is not None else close
                pct_chg = ((close - pre_close) / pre_close * 100.0) if pre_close else 0.0
                prev_close = close
                if day < start or day > end:
                    continue
                rows.append(
                    {
                        "date": day,
                        "symbol": symbol,
                        "open": values["open"],
                        "high": values["high"],
                        "low": values["low"],
                        "close": close,
                        "pre_close": pre_close,
                        "pct_chg": pct_chg,
                        "volume": values["volume"],
                        "amount": None,
                        "schema_version": INDEX_DAILY_SCHEMA_VERSION,
                    }
                )
            raw_parts.append(
                f"{symbol}: {len(by_day)} history rows"
                + (f", minute fallback added={minute_added[symbol]}" if minute_added.get(symbol) else "")
            )
            time.sleep(0.05)
        if not rows:
            detail = f"no index daily bars in {start}..{end}"
            if errors:
                detail += f" ({'; '.join(errors[:3])})"
            raise OutOfRange("index_daily_bars", source=self.name, detail=detail)
        if single_target:
            seen = {row["symbol"] for row in rows if row["date"] == single_target}
            missing = []
            for symbol, _name, _market, _sort in CORE_INDICES:
                if fetch_failed.get(symbol) or not first_day.get(symbol) or first_day[symbol] <= single_target:
                    if symbol not in seen:
                        missing.append(symbol)
            if missing:
                detail = f"incomplete index daily bars for {single_target}: missing {','.join(missing)}"
                if errors:
                    detail += f" ({'; '.join(errors[:3])})"
                raise OutOfRange("index_daily_bars", source=self.name, detail=detail)
        return FetchResult(
            dataset="index_daily_bars",
            source=self.name,
            rows=rows,
            raw="; ".join(raw_parts) + (f"; errors: {'; '.join(errors[:3])}" if errors else ""),
            schema_version=INDEX_DAILY_SCHEMA_VERSION,
        )

    def _fetch_minute(self, params: dict[str, Any]) -> FetchResult:
        start = _norm_date(params.get("start") or params.get("date"))
        end = _norm_date(params.get("end") or params.get("date"))
        if not start or not end:
            raise ProviderError(
                "invalid_params",
                "index_minute_bars requires date or start/end",
                dataset="index_minute_bars",
                source=self.name,
            )
        if start > end:
            start, end = end, start
        rows: list[dict[str, Any]] = []
        errors: list[str] = []
        for symbol, _name, _market, _sort in CORE_INDICES:
            url = SINA_MINUTE_URL + "?" + urllib.parse.urlencode(
                {"symbol": symbol, "scale": 1, "ma": "no", "datalen": 1023}
            )
            try:
                payload = _http_json(url)
            except ProviderError as exc:
                if exc.code == "rate_limited":
                    raise ProviderError(
                        "rate_limited", exc.message, dataset="index_minute_bars",
                        source=self.name, partial_rows=rows,
                    ) from exc
                errors.append(f"{symbol}: {exc.code}")
                continue
            if not isinstance(payload, list) or not payload:
                errors.append(f"{symbol}: empty minute series")
                continue
            symbol_rows = 0
            for item in payload:
                if not isinstance(item, dict):
                    continue
                ts_raw = str(item.get("day") or "")
                ts = None
                for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M"):
                    try:
                        ts = datetime.strptime(ts_raw, fmt).replace(tzinfo=MARKET_TZ)
                        break
                    except ValueError:
                        continue
                if ts is None:
                    continue
                day = ts.date().isoformat()
                if day < start or day > end:
                    continue
                o = _to_float(item.get("open"))
                h = _to_float(item.get("high"))
                l = _to_float(item.get("low"))
                c = _to_float(item.get("close"))
                v = _to_float(item.get("volume"))
                amount = _to_float(item.get("amount"))
                if o is None or h is None or l is None or c is None or v is None:
                    continue
                rows.append(
                    {
                        "date": day,
                        "ts": ts,
                        "symbol": symbol,
                        "open": o,
                        "high": h,
                        "low": l,
                        "close": c,
                        "volume": v,
                        "amount": amount,
                        "schema_version": INDEX_MINUTE_SCHEMA_VERSION,
                    }
                )
                symbol_rows += 1
            if symbol_rows == 0:
                errors.append(f"{symbol}: no minute bars in range")
        if not rows:
            detail = f"no index minute bars in {start}..{end}; upstream keeps roughly 1023 recent bars"
            if errors:
                detail += f" ({'; '.join(errors[:3])})"
            raise OutOfRange("index_minute_bars", source=self.name, detail=detail)
        return FetchResult(
            dataset="index_minute_bars",
            source=self.name,
            rows=rows,
            raw=f"index minute bars {start}..{end}: {len(rows)} rows; errors={errors[:3]}",
            schema_version=INDEX_MINUTE_SCHEMA_VERSION,
        )

    def _fetch_quotes(self, params: dict[str, Any]) -> FetchResult:
        requested_date = _norm_date(params.get("date"))
        symbols = ",".join(symbol for symbol, _n, _m, _s in CORE_INDICES)
        text = _http_bytes(TENCENT_QUOTE_URL + symbols).decode("gbk", errors="replace")
        parsed = _parse_quote_text(text)
        rows: list[dict[str, Any]] = []
        for symbol, fallback_name, _market, _sort in CORE_INDICES:
            fields = parsed.get(symbol)
            if not fields or len(fields) < 38:
                continue
            name = fields[1].strip() or fallback_name
            price = _to_float(fields[3])
            pre_close = _to_float(fields[4])
            open_ = _to_float(fields[5])
            volume_lots = _to_float(fields[6])
            pct_chg = _to_float(fields[32])
            high = _to_float(fields[33])
            low = _to_float(fields[34])
            amount_wan = _to_float(fields[37])
            quote_dt = _parse_timestamp(fields[30] if len(fields) > 30 else "")
            if (price is None or pre_close is None or open_ is None or high is None or low is None
                    or pct_chg is None or volume_lots is None or amount_wan is None or quote_dt is None):
                continue
            day = quote_dt.date().isoformat()
            if requested_date and day != requested_date:
                continue
            rows.append(
                {
                    "date": day,
                    "symbol": symbol,
                    "name": name,
                    "price": price,
                    "pre_close": pre_close,
                    "open": open_,
                    "high": high,
                    "low": low,
                    "pct_chg": pct_chg,
                    "volume": volume_lots * 100.0,
                    "amount": amount_wan * 10000.0,
                    "quote_time": quote_dt.isoformat(),
                    "schema_version": INDEX_QUOTES_SCHEMA_VERSION,
                }
            )
        if not rows:
            raise OutOfRange(
                "index_quotes",
                source=self.name,
                detail="no live index quotes for requested date",
            )
        return FetchResult(
            dataset="index_quotes",
            source=self.name,
            rows=rows,
            raw=f"index quotes: {len(rows)} symbols",
            schema_version=INDEX_QUOTES_SCHEMA_VERSION,
        )
