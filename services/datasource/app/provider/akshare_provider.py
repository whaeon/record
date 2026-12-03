"""akshare adapter.

Implements the ``securities`` and ``daily_bars`` datasets. akshare's raw column
names must not leak past this module; everything is normalized to the canonical
rows defined in ``docs/DATASETS.md``.

Source strategy inside akshare (endpoint-level, not a Provider concern):
- securities: exchange listing endpoints (SH main/STAR, SZ, BJ) give code, name,
  list date and (for SZ) board. ST is judged from the name.
- daily_bars: per-symbol history. Eastmoney push2 is prone to IP rate limiting,
  so Sina history is tried first and Eastmoney is a fallback. pre_close and
  pct_chg are derived from the ordered series.
"""

from __future__ import annotations

import math
from concurrent.futures import ThreadPoolExecutor, TimeoutError as FutureTimeout
from typing import Any, Callable

from .base import (
    FetchResult,
    OutOfRange,
    ParamSpec,
    ProviderError,
)

SCHEMA_VERSION = 2
CALL_TIMEOUT = 30.0


def _run_with_timeout(fn: Callable[[], Any], timeout: float = CALL_TIMEOUT) -> Any:
    """Run a blocking akshare call with a hard timeout (akshare does not expose
    its own timeout cleanly). Retries once on any failure."""
    last_exc: Exception | None = None
    for attempt in range(2):
        with ThreadPoolExecutor(max_workers=1) as executor:
            future = executor.submit(fn)
            try:
                return future.result(timeout=timeout)
            except FutureTimeout:
                last_exc = ProviderError(
                    "upstream_timeout", f"upstream call timed out after {timeout}s"
                )
            except Exception as exc:  # noqa: BLE001 - normalize all upstream errors
                last_exc = exc
        if attempt == 0:
            continue
    raise last_exc if last_exc is not None else ProviderError("upstream_error", "unknown")


def _classify_exception(exc: Exception) -> ProviderError:
    if isinstance(exc, ProviderError):
        return exc
    name = type(exc).__name__
    text = str(exc)
    if "RateLimit" in name or "限流" in text:
        return ProviderError("rate_limited", text[:300])
    if "timeout" in name.lower():
        return ProviderError("upstream_timeout", text[:300])
    return ProviderError("upstream_error", f"{name}: {text[:300]}")


def normalize_code(raw: str) -> str:
    """Strip exchange prefix/suffix; keep the 6-digit numeric code."""
    s = str(raw).strip().lower()
    for prefix in ("sh", "sz", "bj"):
        if s.startswith(prefix):
            return s[len(prefix):]
    return s


def board_from_prefix(code: str) -> str:
    code = normalize_code(code)
    if code.startswith("68"):
        return "star"
    if code.startswith(("60", "601", "603", "605")):
        return "main"
    if code.startswith(("000", "001", "002", "003", "004")):
        return "main"
    if code.startswith(("300", "301")):
        return "gem"
    if code.startswith(("4", "8", "92")):
        return "bse"
    # Fallback by first digit.
    digits = code[:1]
    if digits == "6":
        return "main"
    if digits in ("0", "3"):
        return "main" if digits == "0" else "gem"
    return "bse"


def is_st_name(name: str) -> bool:
    upper = str(name).upper().replace(" ", "")
    return "ST" in upper


def exchange_prefix(code: str) -> str:
    code = normalize_code(code)
    if code.startswith(("6", "68")):
        return "sh"
    if code.startswith(("0", "3")):
        return "sz"
    return "bj"


def _to_float(value: Any) -> float | None:
    try:
        if value is None:
            return None
        f = float(str(value).replace(",", "").strip())
    except (TypeError, ValueError):
        return None
    if math.isnan(f) or math.isinf(f):
        return None
    return f


class AkshareProvider:
    name = "akshare"

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "securities": [
                ParamSpec("as_of", required=False, description="参考日期 YYYY-MM-DD（可选）"),
            ],
            "daily_bars": [
                ParamSpec("date", required=False, description="单个交易日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
                ParamSpec("codes", required=False, description="限定代码列表；缺省为全市场"),
            ],
        }

    # ---- securities -------------------------------------------------------
    def _fetch_securities(self) -> FetchResult:
        import akshare as ak

        rows: dict[str, dict[str, Any]] = {}

        def add(code: Any, name: Any, list_date: Any, board: str) -> None:
            c = normalize_code(code)
            if not c:
                return
            rows[c] = {
                "code": c,
                "name": str(name).strip(),
                "board": board,
                "list_date": self._norm_date(list_date),
                "is_st": is_st_name(name),
                "schema_version": SCHEMA_VERSION,
            }

        collectors = [
            ("sh-main", lambda: ak.stock_info_sh_name_code(symbol="主板A股"), "main"),
            ("sh-star", lambda: ak.stock_info_sh_name_code(symbol="科创板"), "star"),
            ("sz", lambda: ak.stock_info_sz_name_code(symbol="A股列表"), "sz"),
            ("bj", lambda: ak.stock_info_bj_name_code(), "bse"),
        ]
        raw_parts: list[str] = []
        errors: list[str] = []
        for label, fn, kind in collectors:
            try:
                df = _run_with_timeout(fn)
            except Exception as exc:  # noqa: BLE001
                errors.append(f"{label}: {_classify_exception(exc).message}")
                continue
            raw_parts.append(f"[{label}] cols={list(df.columns)} rows={len(df)}")
            if kind == "sz":
                for _, r in df.iterrows():
                    board = "gem" if str(r.get("板块", "")).strip() == "创业板" else "main"
                    add(r.get("A股代码"), r.get("A股简称"), r.get("A股上市日期"), board)
            else:
                for _, r in df.iterrows():
                    add(r.get("证券代码"), r.get("证券简称"), r.get("上市日期"), kind)

        if not rows:
            raise ProviderError(
                "upstream_error",
                "; ".join(errors) or "securities: empty result",
                dataset="securities",
                source=self.name,
                raw="\n".join(errors),
            )
        return FetchResult(
            dataset="securities",
            source=self.name,
            rows=list(rows.values()),
            raw="\n".join(raw_parts),
            schema_version=SCHEMA_VERSION,
            meta={"partial_errors": errors} if errors else {},
        )

    # ---- daily_bars -------------------------------------------------------
    def _fetch_daily_bars(self, params: dict[str, Any]) -> FetchResult:
        date = params.get("date")
        start = params.get("start") or date
        end = params.get("end") or date
        if not start or not end:
            raise ProviderError(
                "invalid_params",
                "daily_bars requires date or start/end",
                dataset="daily_bars",
                source=self.name,
            )
        start = self._norm_date(start)
        end = self._norm_date(end)
        if not start or not end:
            raise ProviderError("invalid_params", "invalid date format", dataset="daily_bars")

        codes = params.get("codes")
        if codes is None:
            securities = self._fetch_securities()
            codes = [row["code"] for row in securities.rows]
        else:
            codes = [normalize_code(c) for c in codes if normalize_code(c)]

        rows: list[dict[str, Any]] = []
        raw_parts: list[str] = []
        errors: list[str] = []
        for code in codes:
            try:
                series = self._history_for(code, start, end)
            except Exception as exc:  # noqa: BLE001
                err = _classify_exception(exc)
                if err.code == "rate_limited":
                    raise err
                errors.append(f"{code}: {err.code} {err.message}")
                continue
            if not series:
                continue
            rows.extend(self._normalize_series(code, series, start, end))
            if len(raw_parts) < 5:
                raw_parts.append(f"{code}: {len(series)} pts")

        if not rows:
            # Distinguish hard range issues from transient empties.
            raise OutOfRange(
                "daily_bars",
                source=self.name,
                detail=f"no daily bars for {start}..{end}; upstream may not cover this range",
            )
        return FetchResult(
            dataset="daily_bars",
            source=self.name,
            rows=rows,
            raw="\n".join(raw_parts),
            schema_version=SCHEMA_VERSION,
            meta={"codes_requested": len(codes), "partial_errors": errors[:50]},
        )

    def _history_for(self, code: str, start: str, end: str) -> list[dict[str, Any]]:
        """Fetch raw daily series for one code across the range (with lookback for
        pre_close). Tries Sina first (robust), then Eastmoney (rate-limit prone)."""
        import akshare as ak

        symbol = exchange_prefix(code) + normalize_code(code)
        # Look back ~15 calendar days so pre_close is available on the start day.
        lookback = self._shift_days(start, -15)
        sina_err: Exception | None = None
        try:
            df = _run_with_timeout(lambda: ak.stock_zh_a_hist_sina(symbol=symbol))
            return self._rows_from_sina(df, start, end, lookback)
        except Exception as exc:  # noqa: BLE001
            sina_err = exc

        try:
            df = _run_with_timeout(
                lambda: ak.stock_zh_a_hist_em(
                    symbol=normalize_code(code),
                    period="daily",
                    start_date=lookback.replace("-", ""),
                    end_date=end.replace("-", ""),
                    adjust="",
                )
            )
            return self._rows_from_em(df, start, end)
        except Exception as exc:  # noqa: BLE001
            # Prefer reporting the more descriptive error (rate limit beats others).
            em_err = _classify_exception(exc)
            if em_err.code == "rate_limited":
                raise em_err
            raise _classify_exception(sina_err) if sina_err else em_err

    def _rows_from_sina(self, df: Any, start: str, end: str, lookback: str) -> list[dict[str, Any]]:
        out: list[dict[str, Any]] = []
        prev_close: float | None = None
        for _, r in df.iterrows():
            d = self._norm_date(r.get("date"))
            if not d or d < lookback or d > end:
                continue
            close = _to_float(r.get("close"))
            if d < start:
                if close is not None:
                    prev_close = close
                continue
            item = {
                "date": d,
                "open": _to_float(r.get("open")),
                "high": _to_float(r.get("high")),
                "low": _to_float(r.get("low")),
                "close": close,
                "volume": _to_float(r.get("volume")),  # Sina: shares
                "amount": _to_float(r.get("amount")),  # yuan
                "turnover": self._ratio_to_pct(r.get("turnover")),
                "_pre_close": prev_close,
            }
            out.append(item)
            if close is not None:
                prev_close = close
        return out

    def _rows_from_em(self, df: Any, start: str, end: str) -> list[dict[str, Any]]:
        out: list[dict[str, Any]] = []
        for _, r in df.iterrows():
            d = self._norm_date(r.get("日期"))
            if not d or d < start or d > end:
                continue
            volume_lots = _to_float(r.get("成交量"))
            out.append(
                {
                    "date": d,
                    "open": _to_float(r.get("开盘")),
                    "high": _to_float(r.get("最高")),
                    "low": _to_float(r.get("最低")),
                    "close": _to_float(r.get("收盘")),
                    "volume": volume_lots * 100 if volume_lots is not None else None,  # 手→股
                    "amount": _to_float(r.get("成交额")),
                    "turnover": _to_float(r.get("换手率")),  # already %
                    "_pre_close": None,
                    "_pct_chg": _to_float(r.get("涨跌幅")),
                    "_pre_close_direct": _to_float(r.get("昨收")) if "昨收" in df.columns else None,
                }
            )
        return out

    def _normalize_series(
        self, code: str, series: list[dict[str, Any]], start: str, end: str
    ) -> list[dict[str, Any]]:
        rows: list[dict[str, Any]] = []
        prev_close: float | None = None
        for item in series:
            close = item.get("close")
            pre_close = item.get("_pre_close")
            if pre_close is None:
                pre_close = item.get("_pre_close_direct")
            if pre_close is None:
                pre_close = prev_close
            pct = item.get("_pct_chg")
            if pct is None and pre_close and close is not None and pre_close != 0:
                pct = round((close - pre_close) / pre_close * 100, 4)
            if close is not None:
                prev_close = close
            rows.append(
                {
                    "date": item["date"],
                    "code": code,
                    "open": item.get("open"),
                    "high": item.get("high"),
                    "low": item.get("low"),
                    "close": close,
                    "pre_close": pre_close,
                    "pct_chg": pct,
                    "volume": item.get("volume"),
                    "amount": item.get("amount"),
                    "turnover": item.get("turnover"),
                    "schema_version": SCHEMA_VERSION,
                }
            )
        return rows

    # ---- helpers ----------------------------------------------------------
    @staticmethod
    def _ratio_to_pct(value: Any) -> float | None:
        f = _to_float(value)
        if f is None:
            return None
        # Sina turnover is a fraction (0.0022 == 0.22%).
        return round(f * 100, 4)

    @staticmethod
    def _norm_date(value: Any) -> str | None:
        if value is None:
            return None
        s = str(value).strip()
        if not s:
            return None
        digits = "".join(ch for ch in s if ch.isdigit())
        if len(digits) >= 8:
            return f"{digits[0:4]}-{digits[4:6]}-{digits[6:8]}"
        return None

    @staticmethod
    def _shift_days(date: str, days: int) -> str:
        from datetime import date as _date
        from datetime import timedelta

        y, m, d = (int(p) for p in date.split("-"))
        return (_date(y, m, d) + timedelta(days=days)).isoformat()

    # ---- dispatch ---------------------------------------------------------
    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "securities":
            return self._fetch_securities()
        if dataset == "daily_bars":
            return self._fetch_daily_bars(params)
        from .base import UnsupportedDataset

        raise UnsupportedDataset(dataset, source=self.name)
