"""Free-float CSV fallback adapter.

Manual / exported CSV import path for the ``free_float`` dataset, used when the
HTTP free-float source is unavailable. Files live in a configured directory and
must contain the columns ``effective_date,code,free_float_shares`` (the legacy
``date`` header is accepted as the effective date; extra columns ignored).

Rows are free-float share *change points*: ``effective_date`` is the date the
share count took effect. Request shapes mirror the HTTP source:

- ``date``: as-of snapshot, latest change point per code with
  ``effective_date <= date``.
- ``start`` / ``end``: all change points inside the window.
- no params: every change point in the CSVs.

The CSV path provides free-float *shares* only. Market cap and free-float
turnover are derived on read from the trade-date close/volume, never stored.
"""

from __future__ import annotations

import csv
from pathlib import Path
from typing import Any

from .base import FetchResult, OutOfRange, ParamSpec, ProviderError

FREE_FLOAT_SCHEMA_VERSION = 5
DEFAULT_CSV_DIR = "data/free_float"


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
        if value is None or str(value).strip() == "":
            return None
        return int(float(str(value).replace(",", "")))
    except (TypeError, ValueError):
        return None


class CsvFreeFloatProvider:
    """Directory-backed CSV source for free-float share change points."""

    name = "csv_free_float"

    def __init__(self, csv_dir: str | Path | None = None) -> None:
        self.csv_dir = Path(csv_dir) if csv_dir else Path(DEFAULT_CSV_DIR)

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "free_float": [
                ParamSpec("date", required=False, description="截至日 YYYY-MM-DD"),
                ParamSpec("start", required=False, description="区间起始日 YYYY-MM-DD"),
                ParamSpec("end", required=False, description="区间结束日 YYYY-MM-DD"),
            ],
        }

    def _read_files(self) -> tuple[list[dict[str, Any]], list[str]]:
        rows: list[dict[str, Any]] = []
        sources: list[str] = []
        if not self.csv_dir.exists():
            return rows, sources
        for path in sorted(self.csv_dir.glob("*.csv")):
            sources.append(path.name)
            try:
                with path.open("r", encoding="utf-8-sig", newline="") as fh:
                    for record in csv.DictReader(fh):
                        effective_date = _normalize_date(
                            record.get("effective_date") or record.get("date")
                        )
                        code = _normalize_code(record.get("code"))
                        shares = _to_int(record.get("free_float_shares"))
                        if not effective_date or not code or shares is None or shares <= 0:
                            continue
                        total_shares = _to_int(record.get("total_shares"))
                        if total_shares is not None and total_shares <= 0:
                            total_shares = None
                        rows.append(
                            {
                                "code": code,
                                "effective_date": effective_date,
                                "free_float_shares": shares,
                                "total_shares": total_shares,
                                "schema_version": FREE_FLOAT_SCHEMA_VERSION,
                            }
                        )
            except OSError as exc:
                raise ProviderError(
                    "upstream_error",
                    f"failed to read {path.name}: {exc}",
                    dataset="free_float",
                    source=self.name,
                ) from exc
        return rows, sources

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

        raw_rows, sources = self._read_files()
        if not sources:
            raise OutOfRange(
                "free_float",
                source=self.name,
                detail=f"no CSV files in {self.csv_dir}",
            )

        if date:
            # As-of snapshot: latest change point per code on/before date.
            latest: dict[str, dict[str, Any]] = {}
            for row in sorted(raw_rows, key=lambda r: r["effective_date"]):
                if row["effective_date"] <= date:
                    latest[row["code"]] = row
            rows = list(latest.values())
        else:
            # Range / all-history: keep every change point, later rows win.
            deduped: dict[tuple[str, str], dict[str, Any]] = {}
            for row in raw_rows:
                if start and row["effective_date"] < start:
                    continue
                if end and row["effective_date"] > end:
                    continue
                deduped[(row["code"], row["effective_date"])] = row
            rows = list(deduped.values())

        if not rows:
            raise OutOfRange(
                "free_float",
                source=self.name,
                detail=(
                    f"no CSV rows for date={date or '-'} "
                    f"start={start or '-'} end={end or '-'} (dir {self.csv_dir})"
                ),
            )

        dates = sorted({r["effective_date"] for r in rows})
        return FetchResult(
            dataset="free_float",
            source=self.name,
            rows=rows,
            raw=f"[csv] files={sources} rows={len(rows)}",
            schema_version=FREE_FLOAT_SCHEMA_VERSION,
            meta={
                "mode": "as_of" if date else "range",
                "files": sources,
                "date_min": dates[0],
                "date_max": dates[-1],
            },
        )

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "free_float":
            return self._fetch_free_float(params)
        from .base import UnsupportedDataset

        raise UnsupportedDataset(dataset, source=self.name)
