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
import random
import threading
import time
from concurrent.futures import ThreadPoolExecutor, TimeoutError as FutureTimeout
from datetime import date as _date
from datetime import datetime, timedelta
from typing import Any, Callable
from zoneinfo import ZoneInfo

from .base import (
    FetchResult,
    OutOfRange,
    ParamSpec,
    ProviderError,
)

# Per-dataset schema versions (tracked independently in docs/DATASETS.md).
SECURITIES_SCHEMA_VERSION = 3
# Shared by every daily_bars source (akshare snapshot/history, tencent_batch,
# sina_batch) so mixed-source days never write inconsistent versions.
DAILY_BARS_SCHEMA_VERSION = 4
CORPORATE_ACTIONS_SCHEMA_VERSION = 1
MINUTE_BARS_SCHEMA_VERSION = 1
LIMIT_POOL_SCHEMA_VERSION = 6
SUSPENSION_SCHEMA_VERSION = 2
CALL_TIMEOUT = 30.0
# Canonical intraday timestamps are Shanghai local time.
MARKET_TZ = ZoneInfo("Asia/Shanghai")

# When most of the market is missing for the current day, one whole-market
# snapshot request beats hundreds of per-code calls. Below this many missing
# codes we top up per code (throttled) so a repeat run only touches the gaps.
SNAPSHOT_MIN_CODES = 500

# One backfill request must return before the main app's HTTP timeout. Stop
# starting new per-code calls once this budget is spent and return whatever was
# collected; the next job can continue from the remaining codes.
BATCH_TIME_BUDGET_SECONDS = 420.0
# BSE symbols are not reliably served by the Sina history endpoint. Keep their
# timeout short and do not fall back to Sina; a failed code should not hold a
# whole 25-code batch for the full 30s (x2 attempts) each.
BSE_HISTORY_TIMEOUT_SECONDS = 10.0


def _run_with_timeout(fn: Callable[[], Any], timeout: float = CALL_TIMEOUT) -> Any:
    """Run a blocking akshare call with a hard timeout (akshare does not expose
    its own timeout cleanly). Retries once on transient failures, but never
    retries a rate-limited call (retrying only extends the ban)."""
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
                break
            except Exception as exc:  # noqa: BLE001 - normalize all upstream errors
                last_exc = exc
                if _classify_exception(exc).code == "rate_limited":
                    raise _classify_exception(exc)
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


def limit_ratio(board: str) -> float:
    """Daily limit percentage by board: 20% for STAR/GEM, 30% for BSE, else 10%."""
    if board in ("star", "gem"):
        return 0.20
    if board == "bse":
        return 0.30
    return 0.10


def limit_price(pre_close: float, board: str) -> float:
    """Compute the limit-up price from previous close and board. Centralized so
    daily-bar derivation and the limit pool share one rule. Rounds to 2 decimals
    (exchange rounding is to the cent)."""
    if pre_close is None or pre_close <= 0:
        raise ValueError("pre_close must be positive")
    return round(pre_close * (1 + limit_ratio(board)), 2)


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


def _to_int(value: Any) -> int | None:
    f = _to_float(value)
    if f is None:
        return None
    return int(f)


def _parse_minute_ts(raw: str) -> datetime:
    """Parse an upstream minute label into a Shanghai-aware timestamp.

    The intraday series labels each point at its minute boundary; we keep the
    label as the canonical minute timestamp (no shifting).
    """
    text = str(raw).strip()
    for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M"):
        try:
            return datetime.strptime(text, fmt).replace(tzinfo=MARKET_TZ)
        except ValueError:
            continue
    # Last resort: pandas Timestamp string with fractional seconds.
    return datetime.fromisoformat(text).replace(tzinfo=MARKET_TZ)


class AkshareProvider:
    name = "akshare"

    def __init__(
        self,
        min_interval: float | None = None,
        jitter: float | None = None,
    ) -> None:
        # Per-code throttle (between adjacent per-symbol upstream requests).
        # Defaults are read from settings so env config applies; tests can pass
        # explicit values.
        if min_interval is None or jitter is None:
            from ..config import load_settings

            settings = load_settings()
            if min_interval is None:
                min_interval = settings.upstream_min_interval_seconds
            if jitter is None:
                jitter = settings.upstream_jitter_seconds
        self.min_interval = max(0.0, min_interval)
        self.jitter = max(0.0, jitter)
        self._throttle_lock = threading.Lock()
        self._last_call = 0.0

    def _throttle(self) -> None:
        """Enforce a minimum (jittered) interval between per-code requests."""
        if self.min_interval <= 0 and self.jitter <= 0:
            return
        with self._throttle_lock:
            interval = self.min_interval
            if self.jitter > 0:
                interval += random.uniform(0.0, self.jitter)
            elapsed = time.monotonic() - self._last_call
            remaining = interval - elapsed
            if remaining > 0:
                time.sleep(remaining)
            self._last_call = time.monotonic()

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
            "corporate_actions": [
                ParamSpec("codes", required=True, description="必填代码批次；按代码拉取分红送转历史"),
                ParamSpec("start", required=False, description="除权除息日起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="除权除息日结束日 YYYY-MM-DD"),
                ParamSpec("date", required=False, description="单个除权除息日 YYYY-MM-DD"),
            ],
            "minute_bars": [
                ParamSpec("date", required=False, description="单个交易日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
                ParamSpec(
                    "codes",
                    required=True,
                    description="必填代码批次；不支持无 codes 的全市场逐股请求",
                ),
            ],
            "limit_pool": [
                ParamSpec("date", required=True, description="交易日 YYYY-MM-DD（上游仅覆盖近期）"),
            ],
            "suspension": [
                ParamSpec("date", required=True, description="交易日 YYYY-MM-DD（停复牌信息）"),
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
                "schema_version": SECURITIES_SCHEMA_VERSION,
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
            schema_version=SECURITIES_SCHEMA_VERSION,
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

        raw_codes = params.get("codes")
        requested_codes: list[str] | None = None
        if raw_codes is not None:
            requested_codes = [normalize_code(c) for c in raw_codes if normalize_code(c)]

        # Snapshot-first: for the current trading day one whole-market snapshot
        # request covers every code, so we never fan out per-code on the common
        # path. Per-code history is the fallback for historical ranges and for
        # topping up a small set of codes the snapshot could not serve.
        single_day = start == end
        today = _date.today().isoformat()
        full_market = requested_codes is None or len(requested_codes) >= SNAPSHOT_MIN_CODES
        # One whole-market snapshot is the only safe live path. Never fall back
        # to per-code history for the full market: it serializes thousands of
        # upstream calls and makes the main app's HTTP request time out.
        if single_day and start == today and _date.today().weekday() < 5 and full_market:
            return self._fetch_daily_bars_snapshot(start, requested_codes)

        # Historical/range fetches must carry an explicit code batch (the
        # backfill planner always does). A full-market historical request would
        # run for hours, so reject it instead of hanging the request.
        if requested_codes is None:
            raise ProviderError(
                "invalid_params",
                "daily_bars historical/range fetch requires an explicit codes batch; use the backfill planner",
                dataset="daily_bars",
                source=self.name,
            )

        codes = requested_codes

        rows: list[dict[str, Any]] = []
        raw_parts: list[str] = []
        errors: list[str] = []
        started = time.monotonic()
        budget_exhausted = False
        for code in codes:
            if time.monotonic() - started > BATCH_TIME_BUDGET_SECONDS:
                budget_exhausted = True
                errors.append("batch time budget exhausted; remaining codes deferred")
                break
            self._throttle()
            try:
                series = self._history_for(code, start, end)
            except Exception as exc:  # noqa: BLE001
                err = _classify_exception(exc)
                if err.code == "rate_limited":
                    # Abort the round but keep rows already collected so the
                    # orchestrator can persist them and back off.
                    raise ProviderError(
                        "rate_limited",
                        err.message,
                        dataset="daily_bars",
                        source=self.name,
                        raw="\n".join(raw_parts),
                        partial_rows=rows,
                    )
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
            schema_version=DAILY_BARS_SCHEMA_VERSION,
            meta={
                "path": "per_code",
                "codes_requested": len(codes),
                "partial_errors": errors[:50],
                "time_budget_exhausted": budget_exhausted,
            },
        )

    def _fetch_daily_bars_snapshot(
        self, date: str, requested_codes: list[str] | None
    ) -> FetchResult:
        """Whole-market snapshot for the current trading day.

        ``stock_zh_a_spot_em`` returns open/high/low/latest/prev-close/pct/
        volume/amount/turnover for every A-share in one request, so it satisfies
        the daily_bars field set without per-code calls. Rows missing any
        required numeric field (e.g. suspended names with no latest price) are
        dropped; the caller tops them up per code if needed.
        """
        import akshare as ak

        try:
            df = _run_with_timeout(ak.stock_zh_a_spot_em)
        except Exception as exc:  # noqa: BLE001
            # Normalize upstream failures (incl. push2 rate limits) so the
            # orchestrator trips backoff instead of surfacing a raw 500.
            raise _classify_exception(exc)
        if df is None or getattr(df, "empty", True):
            raise ProviderError(
                "upstream_error",
                "spot snapshot returned no rows",
                dataset="daily_bars",
                source=self.name,
            )
        wanted = set(requested_codes) if requested_codes is not None else None
        rows: list[dict[str, Any]] = []
        for _, r in df.iterrows():
            code = normalize_code(r.get("代码"))
            if not code:
                continue
            if wanted is not None and code not in wanted:
                continue
            open_ = _to_float(r.get("今开"))
            high = _to_float(r.get("最高"))
            low = _to_float(r.get("最低"))
            close = _to_float(r.get("最新价"))
            pre_close = _to_float(r.get("昨收"))
            pct = _to_float(r.get("涨跌幅"))
            volume_lots = _to_float(r.get("成交量"))
            amount = _to_float(r.get("成交额"))
            # daily_bars requires these NOT NULL; skip suspended/incomplete rows.
            if None in (open_, high, low, close, pre_close, pct, volume_lots, amount):
                continue
            rows.append(
                {
                    "date": date,
                    "code": code,
                    "open": open_,
                    "high": high,
                    "low": low,
                    "close": close,
                    "pre_close": pre_close,
                    "pct_chg": pct,
                    "volume": volume_lots * 100,  # 手 -> 股
                    "amount": amount,
                    "turnover": _to_float(r.get("换手率")),
                    "schema_version": DAILY_BARS_SCHEMA_VERSION,
                }
            )
        if not rows:
            raise OutOfRange(
                "daily_bars",
                source=self.name,
                detail=f"snapshot has no complete rows for {date}",
            )
        return FetchResult(
            dataset="daily_bars",
            source=self.name,
            rows=rows,
            raw=f"snapshot: date={date} rows={len(rows)}",
            schema_version=DAILY_BARS_SCHEMA_VERSION,
            meta={
                "path": "snapshot",
                "codes_requested": len(requested_codes) if requested_codes is not None else len(rows),
            },
        )

    def _history_for(self, code: str, start: str, end: str) -> list[dict[str, Any]]:
        """Fetch a code's daily series for a bounded range.

        Sina returns the entire history regardless of the requested range, so a
        batch backfill of a few days can take many seconds per code. For ranges,
        try Eastmoney's ranged endpoint first (cheap), then fall back to Sina.
        A single-day top-up keeps Sina first for its deeper/uninterrupted
        history. A rate-limited source still aborts the round so the caller can
        back off instead of hammering it.
        """
        import akshare as ak

        board = board_from_prefix(code)
        timeout = BSE_HISTORY_TIMEOUT_SECONDS if board == "bse" else CALL_TIMEOUT
        symbol = exchange_prefix(code) + normalize_code(code)
        lookback = self._shift_days(start, -15)

        def from_sina() -> list[dict[str, Any]]:
            df = _run_with_timeout(
                lambda: ak.stock_zh_a_hist_sina(symbol=symbol), timeout=timeout
            )
            return self._rows_from_sina(df, start, end, lookback)

        def from_em() -> list[dict[str, Any]]:
            df = _run_with_timeout(
                lambda: ak.stock_zh_a_hist_em(
                    symbol=normalize_code(code),
                    period="daily",
                    start_date=lookback.replace("-", ""),
                    end_date=end.replace("-", ""),
                    adjust="",
                ),
                timeout=timeout,
            )
            return self._rows_from_em(df, start, end)

        # Sina does not reliably cover BSE symbols. Do not pay a second timeout
        # (and a futile fallback) for every BSE code in a batch.
        if board == "bse":
            sources = [from_em]
        else:
            sources = [from_em, from_sina] if start != end else [from_sina, from_em]
        errors: list[Exception] = []
        for idx, fn in enumerate(sources):
            try:
                return fn()
            except Exception as exc:  # noqa: BLE001
                err = _classify_exception(exc)
                # A rate-limited source is skipped in favor of the alternate
                # source (Sina/Eastmoney are independent). Only abort when no
                # source remains, so one provider's temporary limit does not
                # fail the whole batch.
                if err.code == "rate_limited" and idx + 1 < len(sources):
                    errors.append(exc)
                    continue
                if err.code == "rate_limited":
                    raise err
                errors.append(exc)
        if errors:
            raise _classify_exception(errors[-1])
        return []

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
        # Track the close of rows before `start` (the lookback window) so the
        # first row of a range still carries pre_close. Without this a range
        # backfill would leave the first day's pre_close NULL.
        prev_close: float | None = None
        for _, r in df.iterrows():
            d = self._norm_date(r.get("日期"))
            if not d or d > end:
                continue
            close = _to_float(r.get("收盘"))
            if d < start:
                if close is not None:
                    prev_close = close
                continue
            volume_lots = _to_float(r.get("成交量"))
            out.append(
                {
                    "date": d,
                    "open": _to_float(r.get("开盘")),
                    "high": _to_float(r.get("最高")),
                    "low": _to_float(r.get("最低")),
                    "close": close,
                    "volume": volume_lots * 100 if volume_lots is not None else None,  # 手→股
                    "amount": _to_float(r.get("成交额")),
                    "turnover": _to_float(r.get("换手率")),  # already %
                    "_pre_close": prev_close,
                    "_pct_chg": _to_float(r.get("涨跌幅")),
                    "_pre_close_direct": _to_float(r.get("昨收")) if "昨收" in df.columns else None,
                }
            )
            if close is not None:
                prev_close = close
        return out

    def _normalize_series(
        self, code: str, series: list[dict[str, Any]], start: str, end: str
    ) -> list[dict[str, Any]]:
        rows: list[dict[str, Any]] = []
        prev_close: float | None = None
        for item in series:
            close = item.get("close")
            # Prefer the upstream's explicit previous close (correct across
            # ex-dividend days); fall back to the chained close / lookback.
            pre_close = item.get("_pre_close_direct")
            if pre_close is None:
                pre_close = item.get("_pre_close")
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
                    "schema_version": DAILY_BARS_SCHEMA_VERSION,
                }
            )
        return rows

    # ---- limit_pool -------------------------------------------------------
    def _fetch_limit_pool(self, params: dict[str, Any]) -> FetchResult:
        import akshare as ak

        date = self._norm_date(params.get("date"))
        if not date:
            raise ProviderError(
                "invalid_params",
                "limit_pool requires date (YYYY-MM-DD)",
                dataset="limit_pool",
                source=self.name,
            )
        upstream_date = date.replace("-", "")

        raw_parts: list[str] = []
        rows: list[dict[str, Any]] = []
        errors: list[str] = []

        def add(df: Any, status: str, label: str) -> None:
            raw_parts.append(f"[{label}] cols={list(df.columns)} rows={len(df)}")
            count_col = "连续跌停" if status == "limit_down" else "连板数"
            for _, r in df.iterrows():
                code = normalize_code(r.get("代码"))
                if not code:
                    continue
                board = board_from_prefix(code)
                close = _to_float(r.get("最新价"))
                if status == "limit_down":
                    # The limit-down pool has no limit price column; a stock in
                    # this pool closed at its limit-down price.
                    lp = close
                else:
                    lp = _to_float(r.get("涨停价")) if "涨停价" in df.columns else None
                    if lp is None:
                        # Derive from pct where explicit limit price is absent.
                        pct = _to_float(r.get("涨跌幅"))
                        if close is not None and pct is not None:
                            pre_close = close / (1 + pct / 100) if pct != -100 else None
                            if pre_close:
                                try:
                                    lp = limit_price(pre_close, board)
                                except ValueError:
                                    lp = None
                consecutive = (
                    _to_int(r.get(count_col)) if count_col in df.columns else None
                )
                rows.append(
                    {
                        "date": date,
                        "code": code,
                        "status": status,
                        "limit_price": lp,
                        "close": close,
                        "pct": _to_float(r.get("涨跌幅")),
                        "consecutive_count": consecutive,
                        "industry": (str(r.get("所属行业")).strip() or None)
                        if r.get("所属行业") is not None
                        else None,
                        "schema_version": LIMIT_POOL_SCHEMA_VERSION,
                    }
                )

        for status, label, fn in (
            ("limit_up", "zt_pool", lambda: ak.stock_zt_pool_em(date=upstream_date)),
            ("failed", "zbgc_pool", lambda: ak.stock_zt_pool_zbgc_em(date=upstream_date)),
            ("limit_down", "dtgc_pool", lambda: ak.stock_zt_pool_dtgc_em(date=upstream_date)),
        ):
            try:
                df = _run_with_timeout(fn)
            except Exception as exc:  # noqa: BLE001
                err = _classify_exception(exc)
                if err.code == "rate_limited":
                    raise err
                errors.append(f"{label}: {err.code} {err.message}")
                continue
            if df is None or getattr(df, "empty", True):
                raw_parts.append(f"[{label}] empty")
                continue
            add(df, status, label)

        if not rows:
            # Upstream only keeps recent dates; empty means out of range or a
            # non-trading day. Never treat as valid empty data.
            raise OutOfRange(
                "limit_pool",
                source=self.name,
                detail=f"no limit pool for {date}; upstream only covers recent trading days",
            )

        # One row per code (PK is date+code). A stock can theoretically appear
        # in more than one pool (e.g. hit the board then close limit-down), so
        # keep the final-state status: limit_down > limit_up > failed.
        precedence = {"failed": 0, "limit_up": 1, "limit_down": 2}
        deduped: dict[str, dict[str, Any]] = {}
        for r in rows:
            prev = deduped.get(r["code"])
            if prev is None or precedence[r["status"]] >= precedence[prev["status"]]:
                deduped[r["code"]] = r
        return FetchResult(
            dataset="limit_pool",
            source=self.name,
            rows=list(deduped.values()),
            raw="\n".join(raw_parts),
            schema_version=LIMIT_POOL_SCHEMA_VERSION,
            meta={"partial_errors": errors} if errors else {},
        )

    # ---- suspension ------------------------------------------------------
    def _fetch_suspension(self, params: dict[str, Any]) -> FetchResult:
        """Suspension / resumption info for one trading day.

        ``stock_tfp_em`` returns every announced suspension around the date
        (including future starts and already-ended periods). We keep only the
        codes actually suspended on ``date``: ``suspend_start <= date`` and
        (``suspend_end`` is null or ``suspend_end >= date``). This makes the
        table a clean "suspended on this day" snapshot the main app can join.
        """
        import akshare as ak

        date = self._norm_date(params.get("date"))
        if not date:
            raise ProviderError(
                "invalid_params",
                "suspension requires date (YYYY-MM-DD)",
                dataset="suspension",
                source=self.name,
            )
        upstream_date = date.replace("-", "")

        try:
            df = _run_with_timeout(lambda: ak.stock_tfp_em(date=upstream_date))
        except Exception as exc:  # noqa: BLE001
            raise _classify_exception(exc)

        if df is None or getattr(df, "empty", True):
            # A valid but empty response means "no suspended stocks that day",
            # which is a legitimate state (unlike limit_pool). Return an empty
            # successful result so the scheduler does not treat it as missing.
            return FetchResult(
                dataset="suspension",
                source=self.name,
                rows=[],
                raw=f"suspension: date={date} empty",
                schema_version=SUSPENSION_SCHEMA_VERSION,
                meta={"path": "snapshot", "empty": True},
            )

        rows: list[dict[str, Any]] = []
        earliest_start: str | None = None
        for _, r in df.iterrows():
            code = normalize_code(r.get("代码"))
            if not code:
                continue
            start = self._norm_date(r.get("停牌时间"))
            end = self._norm_date(r.get("停牌截止时间"))
            # The upstream ignores the date filter and returns the current
            # announcement list, so the earliest start it still carries is the
            # front edge of the window it can answer for.
            if start and (earliest_start is None or start < earliest_start):
                earliest_start = start
            # Keep only names suspended on the requested day.
            if start is None or start > date:
                continue
            if end is not None and end < date:
                continue
            rows.append(
                {
                    "date": date,
                    "code": code,
                    "name": str(r.get("名称")).strip() if r.get("名称") is not None else None,
                    "suspend_start": start,
                    "suspend_end": end,
                    "suspend_duration": (
                        str(r.get("停牌期限")).strip()
                        if r.get("停牌期限") is not None
                        else None
                    ),
                    "reason": (
                        str(r.get("停牌原因")).strip()
                        if r.get("停牌原因") is not None
                        else None
                    ),
                    "market": (
                        str(r.get("所属市场")).strip()
                        if r.get("所属市场") is not None
                        else None
                    ),
                    "resume_date": self._norm_date(r.get("预计复牌时间")),
                    "schema_version": SUSPENSION_SCHEMA_VERSION,
                }
            )

        if earliest_start is not None and date < earliest_start:
            # The response cannot describe this day: every announcement it
            # carries starts after it. A historical backfill treats this as
            # "upstream has no data", not as a failure.
            raise OutOfRange(
                "suspension",
                source=self.name,
                detail=(
                    f"{date} predates the earliest suspension start "
                    f"({earliest_start}) still returned by the upstream"
                ),
            )

        return FetchResult(
            dataset="suspension",
            source=self.name,
            rows=rows,
            raw=f"suspension: date={date} rows={len(rows)}",
            schema_version=SUSPENSION_SCHEMA_VERSION,
            meta={"path": "snapshot"},
        )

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

    # ---- corporate_actions ------------------------------------------------
    def _normalize_corporate_actions(
        self, code: str, df: Any, start: str = "", end: str = ""
    ) -> list[dict[str, Any]]:
        """Normalize one code's 分红配股 history into per-share event rows.

        Eastmoney reports cash/bonus/transfer ratios per 10 shares; the
        canonical table stores per-share values. Only implemented plans with a
        valid ex-dividend date inside the requested range are kept.
        """
        if df is None or getattr(df, "empty", True):
            return []
        merged: dict[tuple[str, str], dict[str, Any]] = {}
        for _, r in df.iterrows():
            progress = str(r.get("方案进度") or "")
            if "实施" not in progress:
                continue
            ex_date = self._norm_date(r.get("除权除息日"))
            if not ex_date:
                continue
            if start and ex_date < start:
                continue
            if end and ex_date > end:
                continue
            cash = _to_float(r.get("现金分红-现金分红比例")) or 0.0
            bonus = _to_float(r.get("送转股份-送股比例")) or 0.0
            transfer = _to_float(r.get("送转股份-转股比例")) or 0.0
            cash = round(max(cash, 0.0) / 10.0, 6)
            bonus = round(max(bonus, 0.0) / 10.0, 6)
            transfer = round(max(transfer, 0.0) / 10.0, 6)
            if cash <= 0 and bonus <= 0 and transfer <= 0:
                continue
            key = (ex_date, code)
            row = merged.get(key)
            if row is None:
                row = {
                    "date": ex_date,
                    "code": code,
                    "report_period": self._norm_date(r.get("报告期")) or "",
                    "cash_dividend": 0.0,
                    "bonus_shares": 0.0,
                    "transfer_shares": 0.0,
                    "schema_version": CORPORATE_ACTIONS_SCHEMA_VERSION,
                }
                merged[key] = row
            row["cash_dividend"] = round(row["cash_dividend"] + cash, 6)
            row["bonus_shares"] = round(row["bonus_shares"] + bonus, 6)
            row["transfer_shares"] = round(row["transfer_shares"] + transfer, 6)
            report_period = self._norm_date(r.get("报告期"))
            if report_period and report_period > row["report_period"]:
                row["report_period"] = report_period
        return [merged[k] for k in sorted(merged)]

    def _fetch_corporate_actions(self, params: dict[str, Any]) -> FetchResult:
        import akshare as ak

        raw_codes = params.get("codes")
        if not raw_codes and params.get("code"):
            raw_codes = [params.get("code")]
        if not isinstance(raw_codes, (list, tuple)) or not raw_codes:
            raise ProviderError(
                "invalid_params",
                "corporate_actions requires an explicit codes batch",
                dataset="corporate_actions",
                source=self.name,
            )
        codes: list[str] = []
        seen: set[str] = set()
        for raw in raw_codes:
            code = normalize_code(raw)
            if code and code not in seen:
                seen.add(code)
                codes.append(code)
        if not codes:
            raise ProviderError(
                "invalid_params",
                "corporate_actions requires at least one valid code",
                dataset="corporate_actions",
                source=self.name,
            )
        start = self._norm_date(params.get("start") or params.get("date")) or ""
        end = self._norm_date(params.get("end") or params.get("date")) or ""
        if (params.get("start") or params.get("date")) and not start:
            raise ProviderError("invalid_params", "invalid start date", dataset="corporate_actions", source=self.name)
        if (params.get("end") or params.get("date")) and not end:
            raise ProviderError("invalid_params", "invalid end date", dataset="corporate_actions", source=self.name)
        if start and end and start > end:
            raise ProviderError("invalid_params", "start must be <= end", dataset="corporate_actions", source=self.name)

        rows: list[dict[str, Any]] = []
        raw_parts: list[str] = []
        errors: list[str] = []
        attempted = 0
        budget_exhausted = False
        started = time.monotonic()
        for code in codes:
            if time.monotonic() - started > BATCH_TIME_BUDGET_SECONDS:
                budget_exhausted = True
                errors.append("batch time budget exhausted; remaining codes deferred")
                break
            self._throttle()
            try:
                df = _run_with_timeout(lambda: ak.stock_fhps_detail_em(symbol=code))
            except Exception as exc:  # noqa: BLE001
                err = _classify_exception(exc)
                if err.code == "rate_limited":
                    raise ProviderError(
                        "rate_limited",
                        err.message,
                        dataset="corporate_actions",
                        source=self.name,
                        raw="\n".join(raw_parts + errors),
                        partial_rows=rows,
                    )
                errors.append(f"{code}: {err.code} {err.message}")
                continue
            attempted += 1
            part = self._normalize_corporate_actions(code, df, start, end)
            rows.extend(part)
            if len(raw_parts) < 10:
                raw_parts.append(f"{code}: rows={0 if df is None else len(df)} events={len(part)}")
        if not rows and errors:
            raise ProviderError(
                "upstream_error",
                "; ".join(errors[:20]),
                dataset="corporate_actions",
                source=self.name,
                raw="\n".join(raw_parts),
            )
        rows.sort(key=lambda r: (r.get("date", ""), r.get("code", "")))
        return FetchResult(
            dataset="corporate_actions",
            source=self.name,
            rows=rows,
            raw="\n".join(raw_parts + errors[:20]),
            schema_version=CORPORATE_ACTIONS_SCHEMA_VERSION,
            meta={
                "path": "per_code",
                "codes_requested": len(codes),
                "partial_errors": errors[:50],
                "time_budget_exhausted": budget_exhausted,
            },
        )

    # ---- minute_bars -----------------------------------------------------
    def _fetch_minute_bars(self, params: dict[str, Any]) -> FetchResult:
        """1-minute bars for an explicit code batch.

        The upstream 1-minute series only retains a few trading days, so this is
        the rescue path: it walks a caller-provided code batch (never the whole
        market in one request) and is throttled like the daily history loop.
        Each response carries one point per minute with the minute's close,
        high/low, volume (lots) and amount (yuan); the canonical ``open`` is
        derived from the previous point's close because the upstream intraday
        series does not expose a per-minute open.
        """
        import akshare as ak

        start = params.get("start") or params.get("date")
        end = params.get("end") or params.get("date")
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
        start = self._norm_date(start)
        end = self._norm_date(end)
        if not start or not end:
            raise ProviderError(
                "invalid_params", "invalid date format", dataset="minute_bars"
            )
        codes = [normalize_code(c) for c in raw_codes if normalize_code(c)]

        rows: list[dict[str, Any]] = []
        raw_parts: list[str] = []
        errors: list[str] = []
        for code in codes:
            self._throttle()
            try:
                df = _run_with_timeout(
                    lambda c=code: ak.stock_zh_a_hist_min_em(
                        symbol=c,
                        start_date=f"{start} 09:30:00",
                        end_date=f"{end} 15:00:00",
                        period="1",
                        adjust="",
                    ),
                    timeout=CALL_TIMEOUT,
                )
            except Exception as exc:  # noqa: BLE001
                err = _classify_exception(exc)
                if err.code == "rate_limited":
                    raise ProviderError(
                        "rate_limited",
                        err.message,
                        dataset="minute_bars",
                        source=self.name,
                        raw="\n".join(raw_parts),
                        partial_rows=rows,
                    )
                errors.append(f"{code}: {err.code} {err.message}")
                continue
            code_rows = self._rows_from_minute_df(code, df, start, end)
            if code_rows:
                rows.extend(code_rows)
                if len(raw_parts) < 20:
                    raw_parts.append(f"{code}: {len(code_rows)} pts")

        if not rows:
            raise OutOfRange(
                "minute_bars",
                source=self.name,
                detail=(
                    f"no minute bars for {start}..{end}; upstream 1-minute window "
                    "is short or the batch is outside it"
                ),
            )
        return FetchResult(
            dataset="minute_bars",
            source=self.name,
            rows=rows,
            raw="\n".join(raw_parts),
            schema_version=MINUTE_BARS_SCHEMA_VERSION,
            meta={
                "path": "per_code",
                "codes_requested": len(codes),
                "partial_errors": errors[:50],
            },
        )

    def _rows_from_minute_df(
        self, code: str, df: Any, start: str, end: str
    ) -> list[dict[str, Any]]:
        if df is None or getattr(df, "empty", True):
            return []
        out: list[dict[str, Any]] = []
        prev_close: float | None = None
        for _, r in df.iterrows():
            raw_ts = str(r.get("时间"))
            if len(raw_ts) < 16:
                continue
            date = raw_ts[:10]
            if date < start or date > end:
                continue
            close = _to_float(r.get("收盘"))
            if close is None or close <= 0:
                continue
            open_ = _to_float(r.get("开盘"))
            if open_ is None or open_ <= 0:
                open_ = prev_close if prev_close is not None else close
            high = _to_float(r.get("最高"))
            low = _to_float(r.get("最低"))
            volume_lots = _to_float(r.get("成交量")) or 0.0
            amount = _to_float(r.get("成交额")) or 0.0
            if high is None or high <= 0:
                high = close
            if low is None or low <= 0:
                low = close
            out.append(
                {
                    "date": date,
                    "ts": _parse_minute_ts(raw_ts),
                    "code": code,
                    "open": open_,
                    "high": high,
                    "low": low,
                    "close": close,
                    "volume": volume_lots * 100,  # 手 -> 股
                    "amount": amount,
                    "schema_version": MINUTE_BARS_SCHEMA_VERSION,
                }
            )
            prev_close = close
        return out

    # ---- dispatch ---------------------------------------------------------
    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "securities":
            return self._fetch_securities()
        if dataset == "daily_bars":
            return self._fetch_daily_bars(params)
        if dataset == "corporate_actions":
            return self._fetch_corporate_actions(params)
        if dataset == "minute_bars":
            return self._fetch_minute_bars(params)
        if dataset == "limit_pool":
            return self._fetch_limit_pool(params)
        if dataset == "suspension":
            return self._fetch_suspension(params)
        from .base import UnsupportedDataset

        raise UnsupportedDataset(dataset, source=self.name)
