"""Free-float CSV fallback adapter.

Manual / exported CSV import path for the ``free_float`` dataset, used when the
HTTP free-float source is unavailable. Files live in a configured directory and
must contain the columns ``date,code,free_float_shares`` (extra columns ignored).
Each fetch covers a trading-date range and only returns rows inside it.

The CSV path provides free-float *shares*. It cannot compute market cap without
a close price, so ``free_float_mktcap`` is left null here; the market-cap field
is filled by the HTTP source. This keeps the free-float share count authoritative
from CSV while never substituting ordinary circulating shares.
"""

from __future__ import annotations

import csv
from pathlib import Path
from typing import Any

from .base import FetchResult, OutOfRange, ParamSpec, ProviderError

FREE_FLOAT_SCHEMA_VERSION = 2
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
    """Directory-backed CSV source for free-float shares."""

    name = "csv_free_float"

    def __init__(self, csv_dir: str | Path | None = None) -> None:
        self.csv_dir = Path(csv_dir) if csv_dir else Path(DEFAULT_CSV_DIR)

    def capabilities(self) -> dict[str, list[ParamSpec]]:
        return {
            "free_float": [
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
                        date = _normalize_date(record.get("date"))
                        code = _normalize_code(record.get("code"))
                        shares = _to_int(record.get("free_float_shares"))
                        if not date or not code or shares is None or shares <= 0:
                            continue
                        rows.append(
                            {
                                "date": date,
                                "code": code,
                                "free_float_shares": shares,
                                "free_float_mktcap": None,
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
        start = _normalize_date(params.get("start"))
        end = _normalize_date(params.get("end"))
        if params.get("start") and not start:
            raise ProviderError(
                "invalid_params",
                "start must be YYYY-MM-DD",
                dataset="free_float",
                source=self.name,
            )
        if params.get("end") and not end:
            raise ProviderError(
                "invalid_params",
                "end must be YYYY-MM-DD",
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

        # (date, code) dedup, later rows win (files sorted by name).
        deduped: dict[tuple[str, str], dict[str, Any]] = {}
        for row in raw_rows:
            if start and row["date"] < start:
                continue
            if end and row["date"] > end:
                continue
            deduped[(row["date"], row["code"])] = row

        rows = list(deduped.values())
        if not rows:
            raise OutOfRange(
                "free_float",
                source=self.name,
                detail=(
                    f"no CSV rows in range start={start or '-'} end={end or '-'} "
                    f"(dir {self.csv_dir})"
                ),
            )

        dates = sorted({r["date"] for r in rows})
        return FetchResult(
            dataset="free_float",
            source=self.name,
            rows=rows,
            raw=f"[csv] files={sources} rows={len(rows)}",
            schema_version=FREE_FLOAT_SCHEMA_VERSION,
            meta={"files": sources, "date_min": dates[0], "date_max": dates[-1]},
        )

    def fetch(self, dataset: str, params: dict[str, Any]) -> FetchResult:
        if dataset == "free_float":
            return self._fetch_free_float(params)
        from .base import UnsupportedDataset

        raise UnsupportedDataset(dataset, source=self.name)
