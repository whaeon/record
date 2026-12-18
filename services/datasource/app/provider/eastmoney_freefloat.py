"""Free-float shares change-point adapter (HTTP source).

akshare does not expose free-float shares, so this dataset uses a dedicated
EastMoney (东方财富) F10 data-center source. Only raw HTTP is used here to keep
the dependency surface small; the parsing lives entirely inside this module.

Canonical semantics (see ``docs/DATASETS.md``):
- ``free_float_shares`` is the *free-float* share count (``FREELIQCI_SHARES``),
  which is strictly smaller than ordinary circulating / total shares and must
  never be substituted with them.
- ``total_shares`` is the separate total share capital (``TOTAL_SHARES``) from
  the same equity record, used to derive total market cap without conflating it
  with free-float shares.
- Rows are change points keyed by ``(code, effective_date)`` where
  ``effective_date`` is the upstream equity record's ``END_DATE``. Market cap
  and free-float turnover are derived on read from the trade-date close/volume
  and are never stored here.

Request shapes:
- ``date``: as-of snapshot. Returns each code's latest change point with
  ``effective_date <= date`` (one row per code), which is what the daily
  schedule uses. Days without upstream changes write zero rows.
- ``start`` / ``end``: range mode. Returns *all* change points inside the
  window (bounded on either side), used for one-time historical backfill.
- no params: range mode over the whole upstream history.
"""

from __future__ import annotations

import json
import time
import urllib.parse
import urllib.request
from typing import Any

from .base import FetchResult, OutOfRange, ParamSpec, ProviderError

FREE_FLOAT_SCHEMA_VERSION = 5
DATACENTER_URL = "https://datacenter-web.eastmoney.com/api/data/v1/get"
HTTP_TIMEOUT = 30.0
PAGE_SIZE = 50000
# A valid all-market result should cover the bulk of the market; a sharp drop
# means the request window is wrong or upstream is degraded, so we refuse to
# emit a partial write (WORKFLOW: never write dirty data).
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
            # ``result`` is null when the window holds no equity records.
            return rows
        data = result.get("data") or []
        rows.extend(data)
        pages = int(result.get("pages") or 1)
        if page >= pages or not data:
            return rows
        page += 1
    return rows


class EastmoneyFreeFloatProvider:
    """HTTP free-float source: EastMoney F10 equity change points."""

    name = "eastmoney_ff"

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "free_float": [
                ParamSpec(
                    "date",
                    required=False,
                    description="截至日 YYYY-MM-DD；返回每 code 该日之前最新一条股本变更点",
                ),
                ParamSpec(
                    "start",
                    required=False,
                    description="区间起始日 YYYY-MM-DD；区间模式返回窗口内全部变更点",
                ),
                ParamSpec(
                    "end",
                    required=False,
                    description="区间结束日 YYYY-MM-DD；区间模式返回窗口内全部变更点",
                ),
            ],
        }

    # ---- free_float -------------------------------------------------------
    def _fetch_free_float(self, params: dict[str, Any]) -> FetchResult:
        date = _normalize_date(params.get("date"))
        start = _normalize_date(params.get("start"))
        end = _normalize_date(params.get("end"))
        for key, raw, normalized in (
            ("date", params.get("date"), date),
            ("start", params.get("start"), start),
            ("end", params.get("end"), end),
        ):
            if raw and not normalized:
                raise ProviderError(
                    "invalid_params",
                    f"{key} must be YYYY-MM-DD",
                    dataset="free_float",
                    source=self.name,
                )
        if date and (start or end):
            raise ProviderError(
                "invalid_params",
                "free_float accepts either date or start/end, not both",
                dataset="free_float",
                source=self.name,
            )

        range_mode = not date
        filters = ['(IS_USE="1")']
        if range_mode:
            if start:
                filters.append(f"(END_DATE>='{start}')")
            if end:
                filters.append(f"(END_DATE<='{end}')")
        else:
            filters.append(f"(END_DATE<='{date}')")

        equity = _fetch_pages(
            report="RPT_F10_EH_EQUITY",
            columns="SECUCODE,SECURITY_CODE,END_DATE,FREELIQCI_SHARES,TOTAL_SHARES",
            filter_expr="".join(filters),
            sort_col="END_DATE",
            sort_type=-1,
        )

        # Range mode keeps every change point; as-of mode keeps the latest one
        # per code (rows arrive END_DATE desc, so the first hit wins).
        change_points: dict[tuple[str, str], dict[str, Any]] = {}
        latest_by_code: dict[str, dict[str, Any]] = {}
        for row in equity:
            code = _normalize_code(row.get("SECURITY_CODE"))
            effective_date = _normalize_date(row.get("END_DATE"))
            shares = _to_int(row.get("FREELIQCI_SHARES"))
            if not code or not effective_date or shares is None or shares <= 0:
                continue
            total_shares = _to_int(row.get("TOTAL_SHARES"))
            if total_shares is not None and total_shares <= 0:
                total_shares = None
            record = {
                "code": code,
                "effective_date": effective_date,
                "free_float_shares": shares,
                "total_shares": total_shares,
                "schema_version": FREE_FLOAT_SCHEMA_VERSION,
            }
            if range_mode:
                change_points[(code, effective_date)] = record
            elif code not in latest_by_code:
                latest_by_code[code] = record

        rows = list(change_points.values()) if range_mode else list(latest_by_code.values())

        # As-of and full-history pulls must cover the market; a bounded range
        # may legitimately hold only a few (or zero) changes, so it just needs
        # to be a successful upstream response.
        if range_mode:
            if not start and not end:
                floor = MIN_EXPECTED_ROWS
            elif start and end:
                floor = 0
            else:
                floor = 1
        else:
            floor = MIN_EXPECTED_ROWS
        if len(rows) < floor:
            raise OutOfRange(
                "free_float",
                source=self.name,
                detail=(
                    f"only {len(rows)} free-float rows "
                    f"(mode={'range' if range_mode else 'as_of'}, "
                    f"date={date or '-'}, start={start or '-'}, end={end or '-'}); "
                    "below sanity floor, treating as out of range"
                ),
            )

        return FetchResult(
            dataset="free_float",
            source=self.name,
            rows=rows,
            raw=f"[equity] rows={len(equity)} mode={'range' if range_mode else 'as_of'}",
            schema_version=FREE_FLOAT_SCHEMA_VERSION,
            meta={
                "mode": "range" if range_mode else "as_of",
                "rows": len(rows),
                "codes": len({r["code"] for r in rows}),
                "date": date or "",
                "start": start or "",
                "end": end or "",
            },
        )

    # ---- dispatch ---------------------------------------------------------
    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "free_float":
            return self._fetch_free_float(params)
        from .base import UnsupportedDataset

        raise UnsupportedDataset(dataset, source=self.name)
