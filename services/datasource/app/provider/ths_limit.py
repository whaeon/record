"""同花顺涨跌停原因适配（``data.10jqka.com.cn``）。

东财的涨停/炸板/跌停池没有「原因」字段；同花顺的数据中心提供涨停原因
（``reason_type``，如「可转债上会+家居五金+存量翻新」）与涨停类型（换手板/一字板）。
跌停池没有原因字段，只记录代码与状态，原因留空——不猜、不生成。

接口按日期查询，支持历史回补（实测 2026-12-09 仍可取）。一次请求可取回
当日全部涨停（``limit=200``），所以整个数据集一天两次请求即可。
"""

from __future__ import annotations

import json
import re
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime
from typing import Any

from .akshare_provider import (
    LIMIT_POOL_SCHEMA_VERSION,
    MARKET_TZ,
    normalize_code,
)
from .base import FetchResult, ParamSpec, ProviderError, UnsupportedDataset

LIMIT_REASON_SCHEMA_VERSION = 1
PAGE_SIZE = 200
MAX_PAGES = 50

UP_URL = "https://data.10jqka.com.cn/dataapi/limit_up/limit_up_pool"
DOWN_URL = "https://data.10jqka.com.cn/dataapi/limit_up/lower_limit_pool"
FIELD = (
    "199112,10,9001,330323,330324,330325,9002,330329,133971,133970,1968584,3475914,9003,9004"
)
CALL_TIMEOUT = 15.0
HEADERS = {
    "User-Agent": (
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
        "(KHTML, like Gecko) Chrome/120.0 Safari/537.36"
    ),
    "Referer": "https://data.10jqka.com.cn/datacenterph/limitup/limtupInfo.html",
}


def _norm_date(value: Any) -> str | None:
    if value is None:
        return None
    digits = "".join(ch for ch in str(value) if ch.isdigit())
    if len(digits) >= 8:
        return f"{digits[0:4]}-{digits[4:6]}-{digits[6:8]}"
    return None


def _get(url: str) -> Any:
    request = urllib.request.Request(url, headers=HEADERS)
    try:
        with urllib.request.urlopen(request, timeout=CALL_TIMEOUT) as resp:
            payload = resp.read()
    except urllib.error.HTTPError as exc:
        code = "rate_limited" if exc.code in (403, 429) else "upstream_error"
        raise ProviderError(code, f"ths http {exc.code}", source="ths_limit") from exc
    except urllib.error.URLError as exc:
        reason = getattr(exc, "reason", exc)
        if "timed out" in str(reason).lower():
            raise ProviderError("upstream_timeout", str(reason)[:300], source="ths_limit") from exc
        raise ProviderError("upstream_error", str(reason)[:300], source="ths_limit") from exc
    except TimeoutError as exc:
        raise ProviderError("upstream_timeout", "ths request timed out", source="ths_limit") from exc
    try:
        return json.loads(payload.decode("utf-8", errors="replace"))
    except json.JSONDecodeError as exc:
        raise ProviderError(
            "upstream_error", f"ths invalid json: {exc}", source="ths_limit"
        ) from exc


def _pool(url: str, day: str, extra: dict[str, str]) -> list[dict[str, Any]]:
    rows: list[dict[str, Any]] = []
    for page in range(1, MAX_PAGES + 1):
        query = {
            "page": str(page),
            "limit": str(PAGE_SIZE),
            "filter": "HS,GEM2STAR",
            "date": day.replace("-", ""),
        }
        query.update(extra)
        payload = _get(url + "?" + urllib.parse.urlencode(query))
        status = int(payload.get("status_code") or 0)
        if status != 0:
            raise ProviderError(
                "upstream_error", f"ths status_code {status}", source="ths_limit"
            )
        data = payload.get("data") or {}
        info = data.get("info")
        if info is None:
            break
        if not isinstance(info, list):
            raise ProviderError("upstream_error", "ths payload shape changed", source="ths_limit")
        rows.extend(info)
        # A full page means there may be more; a short page is the last one.
        if len(info) < PAGE_SIZE:
            break
    return rows


def _consecutive_from_high_days(raw: Any) -> int | None:
    """Parse 同花顺 ``high_days`` (首板 / 2天2板 / 4天3板) into 连板数."""
    text = str(raw or "").strip()
    if not text:
        return None
    match = re.search(r"(\d+)\s*板", text)
    if match:
        return int(match.group(1))
    if "首板" in text:
        return 1
    return None


def _num(value: Any) -> float | None:
    if value is None or value == "":
        return None
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


class ThsLimitProvider:
    name = "ths_limit"

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "limit_reason": [
                ParamSpec("date", required=True, description="交易日 YYYY-MM-DD"),
            ],
            "limit_pool": [
                ParamSpec("date", required=True, description="交易日 YYYY-MM-DD"),
            ],
        }

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "limit_reason":
            return self._fetch_limit_reason(params)
        if dataset == "limit_pool":
            return self._fetch_limit_pool(params)
        raise UnsupportedDataset(dataset, source=self.name)

    def _fetch_limit_reason(self, params: dict[str, Any]) -> FetchResult:
        date = _norm_date(params.get("date"))
        if not date:
            raise ProviderError(
                "invalid_params",
                "limit_reason requires date (YYYY-MM-DD)",
                dataset="limit_reason",
                source=self.name,
            )
        rows: list[dict[str, Any]] = []
        errors: list[str] = []
        up = _pool(UP_URL, date, {"field": FIELD, "order_field": "330324", "order_type": "0"})
        for item in up:
            code = normalize_code(item.get("code"))
            if not code:
                continue
            reason = str(item.get("reason_type") or "").strip() or None
            limit_type = str(item.get("limit_up_type") or "").strip() or None
            rows.append(self._row(date, code, "limit_up", reason, limit_type))
        down = _pool(DOWN_URL, date, {"field": FIELD})
        for item in down:
            code = normalize_code(item.get("code"))
            if not code:
                continue
            # 跌停池没有原因字段：如实留空。
            rows.append(self._row(date, code, "limit_down", None, None))
        # 未收盘/未发布时上游返回 total=0，不是错误：契约里 empty_ok=True。
        return FetchResult(
            dataset="limit_reason",
            source=self.name,
            rows=rows,
            raw=f"{date}: limit_up={len(up)} limit_down={len(down)}" + (" " + ";".join(errors) if errors else ""),
            schema_version=LIMIT_REASON_SCHEMA_VERSION,
            meta={"path": "ths_limit_reason", "up": len(up), "down": len(down)},
        )

    def _fetch_limit_pool(self, params: dict[str, Any]) -> FetchResult:
        """同花顺涨跌停池作为 limit_pool 的历史回退源。

        东财三池只保留近期交易日；同花顺数据中心按日期可回补到 2025-12。
        同花顺没有独立的炸板池，故只写 limit_up / limit_down（failed 留空，
        不做推断）；行业字段也留空。极端多页时按页取全。
        """
        date = _norm_date(params.get("date"))
        if not date:
            raise ProviderError(
                "invalid_params",
                "limit_pool requires date (YYYY-MM-DD)",
                dataset="limit_pool",
                source=self.name,
            )
        up = _pool(UP_URL, date, {"field": FIELD, "order_field": "330324", "order_type": "0"})
        down = _pool(DOWN_URL, date, {"field": FIELD})
        if not up and not down:
            raise ProviderError(
                "out_of_range",
                f"ths limit_pool has no rows for {date}",
                dataset="limit_pool",
                source=self.name,
            )
        now = datetime.now(MARKET_TZ).isoformat()
        rows: list[dict[str, Any]] = []
        for item in up:
            code = normalize_code(item.get("code"))
            if not code:
                continue
            close = _num(item.get("latest"))
            rows.append(
                {
                    "date": date,
                    "code": code,
                    "status": "limit_up",
                    "limit_price": close,
                    "close": close,
                    "pct": _num(item.get("change_rate")),
                    "consecutive_count": _consecutive_from_high_days(item.get("high_days")),
                    "industry": None,
                    "schema_version": LIMIT_POOL_SCHEMA_VERSION,
                    "fetched_at": now,
                }
            )
        for item in down:
            code = normalize_code(item.get("code"))
            if not code:
                continue
            close = _num(item.get("latest"))
            rows.append(
                {
                    "date": date,
                    "code": code,
                    "status": "limit_down",
                    "limit_price": close,
                    "close": close,
                    "pct": _num(item.get("change_rate")),
                    "consecutive_count": None,
                    "industry": None,
                    "schema_version": LIMIT_POOL_SCHEMA_VERSION,
                    "fetched_at": now,
                }
            )
        return FetchResult(
            dataset="limit_pool",
            source=self.name,
            rows=rows,
            raw=f"{date}: limit_up={len(up)} limit_down={len(down)}",
            schema_version=LIMIT_POOL_SCHEMA_VERSION,
            meta={"path": "ths_limit_pool", "up": len(up), "down": len(down)},
        )

    @staticmethod
    def _row(
        date: str, code: str, status: str, reason: str | None, limit_type: str | None
    ) -> dict[str, Any]:
        return {
            "date": date,
            "code": code,
            "status": status,
            "reason": reason,
            "limit_type": limit_type,
            "schema_version": LIMIT_REASON_SCHEMA_VERSION,
            "fetched_at": datetime.now(MARKET_TZ).isoformat(),
        }
