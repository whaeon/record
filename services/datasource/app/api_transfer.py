"""Canonical dataset transfer: gzip CSV export/import between environments.

Only the market-data datasets that are expensive to recollect (``minute_bars``
and ``daily_bars``) are supported in this first version. Exports use the same
column order as the dataset catalog; imports validate the gzip CSV header,
upsert through a temporary staging table, and refresh ``dataset_days`` so the
target environment's health/coverage view reflects the transferred rows.
"""

from __future__ import annotations

import asyncio
import csv
import gzip
import io
import zlib
from datetime import datetime
from typing import Any, BinaryIO, Iterator

from fastapi import APIRouter, File, Form, Request, UploadFile
from fastapi.responses import JSONResponse, StreamingResponse
from psycopg import sql

from .catalog import READ_SPECS
from .config import Settings
from .db import connect
from .ingestion import record_days
from .partitions import ensure_partition_for_date

router = APIRouter(prefix="/transfer", tags=["transfer"])

SUPPORTED_DATASETS = ("minute_bars", "daily_bars")
PRIMARY_KEYS: dict[str, tuple[str, ...]] = {
    "minute_bars": ("code", "ts"),
    "daily_bars": ("date", "code"),
}


class TransferError(Exception):
    def __init__(self, status: int, code: str, message: str):
        super().__init__(message)
        self.status = status
        self.code = code
        self.message = message


def _error(status: int, code: str, message: str) -> JSONResponse:
    return JSONResponse(status_code=status, content={"error": message, "code": code})


def _settings(request: Request) -> Settings:
    return request.app.state.settings


def _validate_dataset(dataset: str) -> None:
    if dataset not in SUPPORTED_DATASETS:
        raise TransferError(
            400,
            "invalid_params",
            f"dataset must be one of {', '.join(SUPPORTED_DATASETS)}",
        )


def _validate_date(value: str, name: str) -> str:
    try:
        datetime.strptime(value, "%Y-%m-%d")
    except ValueError as exc:
        raise TransferError(400, "invalid_params", f"{name} must be YYYY-MM-DD") from exc
    return value


def _export_stream(
    settings: Settings, dataset: str, start: str, end: str
) -> Iterator[bytes]:
    spec = READ_SPECS[dataset]
    schema = sql.Identifier(settings.datasource_schema)
    table = sql.SQL("{}.{}").format(schema, sql.Identifier(spec.table))
    columns = sql.SQL(", ").join(sql.Identifier(c) for c in spec.columns)
    order = sql.SQL(", ").join(sql.Identifier(c) for c in spec.sort)
    date_col = sql.Identifier(spec.date_col or "date")
    copy_sql = sql.SQL(
        "COPY (SELECT {} FROM {} WHERE {} >= %s AND {} <= %s ORDER BY {}) "
        "TO STDOUT WITH (FORMAT csv, HEADER true)"
    ).format(columns, table, date_col, date_col, order)
    compressor = zlib.compressobj(6, zlib.DEFLATED, 16 + zlib.MAX_WBITS)
    with connect(settings) as conn:
        with conn.cursor() as cur:
            with cur.copy(copy_sql, (start, end)) as copy:
                for chunk in copy:
                    data = compressor.compress(bytes(chunk))
                    if data:
                        yield data
    tail = compressor.flush()
    if tail:
        yield tail


@router.get("/export")
def export_canonical(request: Request, dataset: str, start: str, end: str) -> Any:
    settings = _settings(request)
    try:
        _validate_dataset(dataset)
        start = _validate_date(start, "start")
        end = _validate_date(end, "end")
        if start > end:
            raise TransferError(400, "invalid_params", "start must be <= end")
    except TransferError as exc:
        return _error(exc.status, exc.code, exc.message)
    filename = f"{dataset}_{start}_{end}.csv.gz"
    return StreamingResponse(
        _export_stream(settings, dataset, start, end),
        media_type="application/gzip",
        headers={"Content-Disposition": f'attachment; filename="{filename}"'},
    )


def _header_matches(file_obj: BinaryIO, expected: tuple[str, ...]) -> bool:
    file_obj.seek(0)
    try:
        with gzip.GzipFile(fileobj=file_obj, mode="rb") as gz:
            with io.TextIOWrapper(gz, encoding="utf-8", newline="") as tf:
                reader = csv.reader(tf)
                header = next(reader, None)
    except (OSError, EOFError, UnicodeDecodeError, csv.Error):
        return False
    finally:
        try:
            file_obj.seek(0)
        except Exception:  # noqa: BLE001
            pass
    return header == list(expected)


def _import_into_db(
    settings: Settings, dataset: str, overwrite: bool, file_obj: BinaryIO
) -> dict[str, Any]:
    spec = READ_SPECS[dataset]
    pk = PRIMARY_KEYS[dataset]
    if not _header_matches(file_obj, spec.columns):
        raise TransferError(
            400,
            "invalid_export_file",
            "文件不是该数据集的规范 gzip CSV 导出文件（表头不匹配或文件已损坏）",
        )

    schema = sql.Identifier(settings.datasource_schema)
    table = sql.SQL("{}.{}").format(schema, sql.Identifier(spec.table))
    stage_name = "canonical_import_stage"
    stage = sql.Identifier(stage_name)
    columns = sql.SQL(", ").join(sql.Identifier(c) for c in spec.columns)
    pk_sql = sql.SQL(", ").join(sql.Identifier(c) for c in pk)
    copy_query = sql.SQL(
        "COPY {} ({}) FROM STDIN WITH (FORMAT csv, HEADER true)"
    ).format(stage, columns)
    update_cols = [c for c in spec.columns if c not in pk]
    if overwrite:
        conflict = sql.SQL("DO UPDATE SET {}").format(
            sql.SQL(", ").join(
                sql.SQL("{}=EXCLUDED.{}").format(sql.Identifier(c), sql.Identifier(c))
                for c in update_cols
            )
        )
    else:
        conflict = sql.SQL("DO NOTHING")
    insert_query = sql.SQL(
        "INSERT INTO {} ({}) SELECT DISTINCT ON ({}) {} FROM {} ORDER BY {} ON CONFLICT ({}) {}"
    ).format(table, columns, pk_sql, columns, stage, pk_sql, pk_sql, conflict)

    rows_read = rows_written = 0
    dates: list[str] = []
    with connect(settings) as conn:
        with conn.cursor() as cur:
            cur.execute(sql.SQL("DROP TABLE IF EXISTS {}").format(stage))
            cur.execute(
                sql.SQL("CREATE TEMP TABLE {} (LIKE {}.{})").format(
                    stage, schema, sql.Identifier(spec.table)
                )
            )
            file_obj.seek(0)
            with gzip.GzipFile(fileobj=file_obj, mode="rb") as gz:
                with cur.copy(copy_query) as copy:
                    while True:
                        chunk = gz.read(1024 * 1024)
                        if not chunk:
                            break
                        copy.write(chunk)
            cur.execute(sql.SQL("SELECT count(*) FROM {}").format(stage))
            rows_read = int(cur.fetchone()[0])
            if rows_read == 0:
                raise TransferError(400, "invalid_export_file", "导出文件中没有数据行")
            date_col = sql.Identifier(spec.date_col or "date")
            cur.execute(
                sql.SQL("SELECT DISTINCT {} FROM {} ORDER BY 1").format(date_col, stage)
            )
            dates = [str(r[0]) for r in cur.fetchall() if r[0]]
            if dataset == "daily_bars":
                for day in dates:
                    ensure_partition_for_date(settings, day)
            cur.execute(insert_query)
            if cur.rowcount and cur.rowcount > 0:
                rows_written = int(cur.rowcount)
            else:
                rows_written = rows_read if overwrite else 0
            cur.execute(sql.SQL("DROP TABLE IF EXISTS {}").format(stage))
    if dates:
        record_days(settings, dataset, dates)
    return {
        "dataset": dataset,
        "overwrite": overwrite,
        "rows_read": rows_read,
        "rows_written": rows_written,
        "rows_skipped": max(0, rows_read - rows_written),
        "dates": dates,
        "min_date": dates[0] if dates else "",
        "max_date": dates[-1] if dates else "",
    }


@router.post("/import")
async def import_canonical(
    request: Request,
    dataset: str = Form(...),
    overwrite: bool = Form(False),
    file: UploadFile = File(...),
) -> Any:
    settings = _settings(request)
    try:
        _validate_dataset(dataset)
    except TransferError as exc:
        return _error(exc.status, exc.code, exc.message)
    try:
        result = await asyncio.to_thread(
            _import_into_db, settings, dataset, overwrite, file.file
        )
    except TransferError as exc:
        return _error(exc.status, exc.code, exc.message)
    except (gzip.BadGzipFile, EOFError, UnicodeDecodeError, csv.Error) as exc:
        return _error(400, "invalid_export_file", f"无法解析导出文件：{exc}")
    except Exception as exc:  # noqa: BLE001
        return _error(500, "internal", f"{type(exc).__name__}: {str(exc)[:200]}")
    return result
