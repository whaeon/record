"""Free-float shares/market-cap adapter (HTTP source).

akshare does not expose free-float shares, so this dataset uses a dedicated
EastMoney (东方财富) F10 data-center source. Only raw HTTP is used here to keep
the dependency surface small; the parsing lives entirely inside this module.

Canonical semantics (see ``docs/DATASETS.md``):
- ``free_float_shares`` is the *free-float* share count (``FREELIQCI_SHARES``),
  which is strictly smaller than ordinary circulating / total shares and must
  never be substituted with them.
- ``free_float_mktcap`` = ``free_float_shares`` × close on the trade date.

Request shape: one trading date per fetch. Free-float shares are taken as the
latest equity record with ``END_DATE <= date`` per code; close is the trade-date
close. Codes without a trade-date close (suspended/delisted) are skipped, so the
result is the tradable universe on that date.
"""

from __future__ import annotations

import json
import time
import urllib.parse
import urllib.request
from typing import Any

from .base import FetchResult, OutOfRange, ParamSpec, ProviderError

FREE_FLOAT_SCHEMA_VERSION = 2
DATACENTER_URL = "https://datacenter-web.eastmoney.com/api/data/v1/get"
HTTP_TIMEOUT = 30.0
PAGE_SIZE = 50000
# A valid all-market snapshot should cover the bulk of the market; a sharp drop
# means the trading day is wrong or upstream is degraded, so we refuse to emit
# a partial write (WORKFLOW: never write dirty data).
MIN_EXPECTED_ROWS = 500


def _normalize_code(raw: Any) -> str | None:
    s = str(raw).strip()
    if not s:
        return None
    for suffix in (".SH", ".SZ", ".BJ"):
        if s.upper().endswith(suffix):
            s = s[: -len(suffix)]
            break
    s = s.zfill(6)
    return s if s.isdigit() else None


def _normalize_date(raw: Any) -> str | None:
    if raw is None:
        return None
    s = str(raw).strip()
    if not s:
        return None
    if " " in s:
        s = s.split(" ", 1)[0]
    if "/" in s:
        s = s.replace("/", "-")
    if len(s) == 8 and s.isdigit():
        s = f"{s[:4]}-{s[4:6]}-{s[6:]}"
    return s if len(s) == 10 else None


def _to_int(value: Any) -> int | None:
    try:
        if value is None or value == "":
            return None
        return int(float(str(value).replace(",", "")))
    except (TypeError, ValueError):
        return None


def _to_float(value: Any) -> float | None:
    try:
        if value is None or value == "":
            return None
        f = float(str(value).replace(",", ""))
    except (TypeError, ValueError):
        return None
    if f != f or f in (float("inf"), float("-inf")):
        return None
    return f


def _request(params: dict[str, Any]) -> dict[str, Any]:
    query = urllib.parse.urlencode(params)
    req = urllib.request.Request(
        f"{DATACENTER_URL}?{query}",
        headers={
            "User-Agent": "Mozilla/5.0",
            "Referer": "https://data.eastmoney.com/",
        },
    )
    last_exc: Exception | None = None
    for attempt in range(2):
        try:
            with urllib.request.urlopen(req, timeout=HTTP_TIMEOUT) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except Exception as exc:  # noqa: BLE001 - normalize upstream failures
            last_exc = exc
            if attempt == 0:
                time.sleep(1.0)
    text = str(last_exc)
    if "timed out" in text.lower():
        raise ProviderError("upstream_timeout", f"eastmoney timeout: {text[:200]}")
    raise ProviderError("upstream_error", f"eastmoney request failed: {text[:300]}")


def _fetch_pages(report: str, columns: str, filter_expr: str, sort_col: str, sort_type: int) -> list[dict[str, Any]]:
    rows: list[dict[str, Any]] = []
    page = 1
    while True:
        payload = _request(
            {
                "reportName": report,
                "columns": columns,
                "filter": filter_expr,
                "pageNumber": page,
                "pageSize": PAGE_SIZE,
                "sortColumns": sort_col,
                "sortTypes": sort_type,
            }
        )
        result = payload.get("result")
        if not result:
            # ``result`` is null for non-trading dates / empty windows.
            return rows
        data = result.get("data") or []
        rows.extend(data)
        pages = int(result.get("pages") or 1)
        if page >= pages or not data:
            return rows
        page += 1
    return rows


class EastmoneyFreeFloatProvider:
    """HTTP free-float source: EastMoney F10 equity + trade-date close."""

    name = "eastmoney_ff"

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "free_float": [
                ParamSpec("date", required=True, description="交易日 YYYY-MM-DD（单个交易日快照）"),
            ],
        }

    # ---- free_float -------------------------------------------------------
    def _fetch_free_float(self, params: dict[str, Any]) -> FetchResult:
        date = _normalize_date(params.get("date"))
        if not date:
            raise ProviderError(
                "invalid_params",
                "free_float requires date (YYYY-MM-DD)",
                dataset="free_float",
                source=self.name,
            )

        raw_parts: list[str] = []

        # 1) Free-float shares as the latest equity record on/before the date.
        equity = _fetch_pages(
            report="RPT_F10_EH_EQUITY",
            columns="SECUCODE,SECURITY_CODE,END_DATE,FREELIQCI_SHARES",
            filter_expr=f'(IS_USE="1")(END_DATE<=\'{date}\')',
            sort_col="END_DATE",
            sort_type=-1,
        )
        raw_parts.append(f"[equity] rows={len(equity)}")
        shares_by_code: dict[str, int] = {}
        for row in equity:
            code = _normalize_code(row.get("SECURITY_CODE"))
            shares = _to_int(row.get("FREELIQCI_SHARES"))
            if not code or shares is None or shares <= 0:
                continue
            # Rows are sorted END_DATE desc; first hit per code is the latest.
            if code not in shares_by_code:
                shares_by_code[code] = shares

        # 2) Trade-date close for the tradable universe.
        close_rows = _fetch_pages(
            report="RPT_VALUEANALYSIS_DET",
            columns="SECURITY_CODE,TRADE_DATE,CLOSE_PRICE",
            filter_expr=f"(TRADE_DATE='{date}')",
            sort_col="SECURITY_CODE",
            sort_type=1,
        )
        raw_parts.append(f"[close] rows={len(close_rows)}")
        close_by_code: dict[str, float] = {}
        for row in close_rows:
            code = _normalize_code(row.get("SECURITY_CODE"))
            close = _to_float(row.get("CLOSE_PRICE"))
            if code and close is not None and close > 0:
                close_by_code[code] = close

        if not close_by_code:
            raise OutOfRange(
                "free_float",
                source=self.name,
                detail=f"no trade-date close for {date}; not a trading day or out of range",
            )

        rows: list[dict[str, Any]] = []
        for code, close in close_by_code.items():
            shares = shares_by_code.get(code)
            if shares is None:
                continue
            rows.append(
                {
                    "date": date,
                    "code": code,
                    "free_float_shares": shares,
                    "free_float_mktcap": round(shares * close, 2),
                    "schema_version": FREE_FLOAT_SCHEMA_VERSION,
                }
            )

        if len(rows) < MIN_EXPECTED_ROWS:
            raise OutOfRange(
                "free_float",
                source=self.name,
                detail=(
                    f"only {len(rows)} free-float rows for {date}; "
                    "below sanity floor, treating as out of range"
                ),
            )

        return FetchResult(
            dataset="free_float",
            source=self.name,
            rows=rows,
            raw="\n".join(raw_parts),
            schema_version=FREE_FLOAT_SCHEMA_VERSION,
            meta={
                "date": date,
                "codes_with_close": len(close_by_code),
                "codes_with_shares": len(shares_by_code),
            },
        )

    # ---- dispatch ---------------------------------------------------------
    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "free_float":
            return self._fetch_free_float(params)
        from .base import UnsupportedDataset

        raise UnsupportedDataset(dataset, source=self.name)
