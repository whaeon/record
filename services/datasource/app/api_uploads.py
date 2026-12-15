"""通达信文件上传：接收 .day / .lc1 / .lc5（或 ZIP），解析后写入规范数据集。

解析与写库都在 datasource 服务内完成（它独占写 datasource schema）；Go 主应用
只做鉴权与转发。导入是后台作业：上传请求只落地文件并创建 import_jobs，真正的
解析/写库在单线程里串行执行，前端轮询进度。
"""

from __future__ import annotations

import json
import logging
import os
import shutil
import tempfile
import threading
import zipfile
from datetime import datetime, timezone
from typing import Any

from fastapi import APIRouter, File, Form, UploadFile
from fastapi.responses import JSONResponse
from psycopg import sql
from psycopg.rows import dict_row

from .config import load_settings
from .db import connect
from .ingestion import record_days
from .partitions import ensure_partition_for_date
from .provider.akshare_provider import DAILY_BARS_SCHEMA_VERSION, MINUTE_BARS_SCHEMA_VERSION
from .tdx_parse import (
    TDX_MAPPING_VERSION,
    TdxDayRow,
    TdxMinuteRow,
    market_matches,
    minute_period,
    parse_file,
    parse_filename,
)
from .write_lock import WRITE_LOCK

router = APIRouter(prefix="/uploads", tags=["uploads"])
settings = load_settings()
log = logging.getLogger("datasource.uploads")

# Sized for a full-exchange TDX export (a whole sh/sz lday + minline archive is
# roughly 0.7-1GB compressed); uploads are streamed to disk, not held in memory.
MAX_REQUEST_BYTES = 4 * 1024 * 1024 * 1024
MAX_UNCOMPRESSED_BYTES = 12 * 1024 * 1024 * 1024
MAX_FILES = 30000
BATCH_SIZE = 1000
# Only one import job runs at a time; individual write batches then take the
# shared WRITE_LOCK so they never stack a bulk COPY on top of a collection write.
_IMPORT_LOCK = threading.Lock()


def _table(name: str) -> sql.Identifier:
    return sql.Identifier(settings.datasource_schema, name)


def _now() -> str:
    return datetime.now(timezone.utc).isoformat()


def _job_row(row: dict[str, Any]) -> dict[str, Any]:
    out = dict(row)
    out["id"] = int(out["id"])
    out["overwrite"] = bool(out["overwrite"])
    for key in ("files_total", "files_done", "rows_read", "rows_written", "rows_skipped"):
        out[key] = int(out.get(key) or 0)
    detail = out.get("detail") or ""
    if detail:
        try:
            out["detail"] = json.loads(detail)
        except json.JSONDecodeError:
            out["detail"] = {}
    else:
        out["detail"] = {}
    return out


def _error(status: int, code: str, message: str) -> JSONResponse:
    return JSONResponse(status_code=status, content={"error": message, "code": code})


def _save_upload(upload: UploadFile, directory: str, index: int) -> tuple[str, str, int]:
    """Copy one uploaded file to the staging directory and return (path, name, bytes)."""
    name = os.path.basename(upload.filename or "").strip()
    if not name:
        raise ValueError("文件名不能为空")
    target = os.path.join(directory, f"{index:05d}-{name}")
    size = 0
    with open(target, "wb") as dst:
        while True:
            chunk = upload.file.read(1024 * 1024)
            if not chunk:
                break
            size += len(chunk)
            if size > MAX_REQUEST_BYTES:
                raise ValueError("单个文件超过 4GB 上限")
            dst.write(chunk)
    return target, name, size


def _extract_zip(path: str, directory: str, start_index: int) -> list[tuple[str, str]]:
    out: list[tuple[str, str]] = []
    total = 0
    with zipfile.ZipFile(path) as zf:
        for info in zf.infolist():
            if info.is_dir():
                continue
            if "__MACOSX" in info.filename or info.filename.startswith("."):
                continue
            # Names are reduced to their basename, and any entry that still
            # tries to climb out of the staging directory is refused outright.
            if any(part == ".." for part in info.filename.replace("\\", "/").split("/")):
                continue
            name = os.path.basename(info.filename.replace("\\", "/"))
            if not name or name.startswith("."):
                continue
            target = os.path.join(directory, f"{start_index + len(out):05d}-{name}")
            size = 0
            with zf.open(info) as src, open(target, "wb") as dst:
                while True:
                    chunk = src.read(1024 * 1024)
                    if not chunk:
                        break
                    size += len(chunk)
                    total += len(chunk)
                    if total > MAX_UNCOMPRESSED_BYTES:
                        raise ValueError("ZIP 解压后超过 12GB 上限")
                    dst.write(chunk)
            if len(out) >= MAX_FILES:
                raise ValueError("ZIP 内文件数超过 30000 上限")
            out.append((target, name))
    return out


def _collect(
    uploads: list[UploadFile], directory: str
) -> tuple[list[tuple[str, str]], int]:
    """Materialize uploads (including zips) and keep only recognized TDX files."""
    staged: list[tuple[str, str]] = []
    ignored = 0
    for index, upload in enumerate(uploads):
        path, name, _ = _save_upload(upload, directory, index)
        if name.lower().endswith(".zip"):
            staged.extend(_extract_zip(path, directory, len(staged)))
        else:
            staged.append((path, name))
    recognized: list[tuple[str, str]] = []
    for path, name in staged:
        if parse_filename(name) is None:
            ignored += 1
            continue
        recognized.append((path, name))
    return recognized, ignored


def _insert_job(conn, overwrite: bool, files_total: int) -> int:
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "INSERT INTO {} (source, status, overwrite, files_total, created_at)"
                " VALUES ('tdx_upload', 'pending', %s, %s, %s) RETURNING id"
            ).format(_table("import_jobs")),
            (overwrite, files_total, _now()),
        )
        job_id = int(cur.fetchone()[0])
    conn.commit()
    return job_id


def _update_job(conn, job_id: int, **fields: Any) -> None:
    if not fields:
        return
    assignments = sql.SQL(", ").join(
        sql.SQL("{} = {}").format(sql.Identifier(k), sql.Placeholder()) for k in fields
    )
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL("UPDATE {} SET {} WHERE id = {}").format(
                _table("import_jobs"), assignments, sql.Placeholder()
            ),
            (*fields.values(), job_id),
        )
    conn.commit()


def _previous_close(conn, code: str, before: str) -> float | None:
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "SELECT close FROM {} WHERE code = %s AND date < %s"
                " ORDER BY date DESC LIMIT 1"
            ).format(_table("daily_bars")),
            (code, before),
        )
        row = cur.fetchone()
    return float(row[0]) if row else None


def _flush_daily(conn, batch: list[tuple], overwrite: bool) -> tuple[int, int]:
    if not batch:
        return 0, 0
    code = batch[0][1]
    dates = [row[0] for row in batch]
    existing: set[str] = set()
    with conn.cursor() as cur:
        cur.execute(
            sql.SQL(
                "SELECT date FROM {} WHERE code = %s AND date = ANY(%s)"
            ).format(_table("daily_bars")),
            (code, dates),
        )
        existing = {str(r[0]) for r in cur.fetchall()}
    if overwrite:
        rows = batch
    else:
        rows = [row for row in batch if row[0] not in existing]
    if not rows:
        return 0, len(existing)
    conflict = (
        "DO UPDATE SET open = EXCLUDED.open, high = EXCLUDED.high,"
        " low = EXCLUDED.low, close = EXCLUDED.close,"
        " pre_close = EXCLUDED.pre_close, pct_chg = EXCLUDED.pct_chg,"
        " volume = EXCLUDED.volume, amount = EXCLUDED.amount,"
        " turnover = EXCLUDED.turnover, schema_version = EXCLUDED.schema_version,"
        " fetched_at = EXCLUDED.fetched_at"
        if overwrite
        else "DO NOTHING"
    )
    # Yearly partitions are created on demand, exactly like a normal collection
    # write: a TDX history file can reach back before any existing partition.
    for day in {row[0] for row in rows}:
        ensure_partition_for_date(settings, day)
    statement = sql.SQL(
        "INSERT INTO {} (date, code, open, high, low, close, pre_close, pct_chg,"
        " volume, amount, turnover, schema_version, fetched_at)"
        " VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)"
        " ON CONFLICT (date, code) {}"
    ).format(_table("daily_bars"), sql.SQL(conflict))
    with WRITE_LOCK:
        with conn.cursor() as cur:
            cur.executemany(statement, rows)
        conn.commit()
    return len(rows), len(existing)


def _import_daily(
    conn, code: str, rows: list[TdxDayRow], overwrite: bool, fetched_at: str
) -> tuple[int, int, int]:
    written = existing = no_prev = 0
    prev_close: float | None = None
    batch: list[tuple] = []
    for row in rows:
        if prev_close is None:
            prev_close = _previous_close(conn, code, row.date)
        if prev_close is None or prev_close <= 0:
            no_prev += 1
            prev_close = row.close
            continue
        pct = (row.close - prev_close) / prev_close * 100
        batch.append(
            (
                row.date,
                code,
                row.open,
                row.high,
                row.low,
                row.close,
                prev_close,
                pct,
                row.volume,
                row.amount,
                None,
                DAILY_BARS_SCHEMA_VERSION,
                fetched_at,
            )
        )
        prev_close = row.close
        if len(batch) >= BATCH_SIZE:
            w, e = _flush_daily(conn, batch, overwrite)
            written += w
            existing += e
            batch = []
    if batch:
        w, e = _flush_daily(conn, batch, overwrite)
        written += w
        existing += e
    return written, existing, no_prev


def _flush_minute(conn, code: str, batch: list[tuple]) -> tuple[int, int]:
    """Upsert one minute batch and report (added, updated) rows."""
    statement = sql.SQL(
        "INSERT INTO {} (date, ts, code, open, high, low, close, volume, amount, schema_version)"
        " VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s)"
        " ON CONFLICT (code, ts) DO UPDATE SET date = EXCLUDED.date,"
        " open = EXCLUDED.open, high = EXCLUDED.high, low = EXCLUDED.low,"
        " close = EXCLUDED.close, volume = EXCLUDED.volume,"
        " amount = EXCLUDED.amount, schema_version = EXCLUDED.schema_version"
    ).format(_table("minute_bars"))
    stamps = [row[1] for row in batch]
    with WRITE_LOCK:
        with conn.cursor() as cur:
            cur.execute(
                sql.SQL("SELECT count(*) FROM {} WHERE code = %s AND ts = ANY(%s)").format(
                    _table("minute_bars")
                ),
                (code, stamps),
            )
            existing = int(cur.fetchone()[0])
            cur.executemany(statement, batch)
        conn.commit()
    return len(batch) - existing, existing


def _import_minute(conn, code: str, rows: list[TdxMinuteRow], fetched_at: str) -> tuple[int, int]:
    added = updated = 0
    batch: list[tuple] = []
    for row in rows:
        batch.append(
            (
                row.date,
                row.ts,
                code,
                row.open,
                row.high,
                row.low,
                row.close,
                row.volume,
                row.amount,
                MINUTE_BARS_SCHEMA_VERSION,
            )
        )
        if len(batch) >= BATCH_SIZE:
            a, u = _flush_minute(conn, code, batch)
            added += a
            updated += u
            batch = []
    if batch:
        a, u = _flush_minute(conn, code, batch)
        added += a
        updated += u
    return added, updated


def _process(job_id: int, files: list[tuple[str, str]], overwrite: bool, directory: str) -> None:
    with _IMPORT_LOCK:
        fetched_at = _now()
        rows_read = rows_written = rows_skipped = 0
        files_done = 0
        min_date = ""
        max_date = ""
        details: list[dict[str, Any]] = []
        unknown_codes: list[str] = []
        errors = 0
        touched_daily: set[str] = set()
        touched_minute: set[str] = set()
        ledger_error = ""
        try:
            with connect(settings) as conn:
                _update_job(conn, job_id, status="running", started_at=fetched_at)
                for path, name in files:
                    parsed_name = parse_filename(name)
                    if parsed_name is None:
                        continue
                    market, code, kind = parsed_name
                    detail: dict[str, Any] = {"file": name, "code": code, "kind": kind}
                    try:
                        with open(path, "rb") as fh:
                            data = fh.read()
                        with conn.cursor() as cur:
                            cur.execute(
                                sql.SQL("SELECT 1 FROM {} WHERE code = %s").format(
                                    sql.Identifier(settings.datasource_schema, "securities")
                                ),
                                (code,),
                            )
                            known = cur.fetchone() is not None
                        if not market_matches(market, code):
                            detail["error"] = (
                                f"market mismatch: {market}{code} 不是该市场代码（指数或目录放错）"
                            )
                            errors += 1
                        elif not known:
                            unknown_codes.append(code)
                            detail["error"] = "unknown code"
                            errors += 1
                        else:
                            result = parse_file(data, kind)
                            invalid = result.skipped + result.duplicates
                            detail["rows"] = len(result.rows)
                            detail["invalid"] = invalid
                            rows_read += len(result.rows)
                            rows_skipped += invalid
                            if invalid:
                                errors += 1
                            detail["mapping_version"] = TDX_MAPPING_VERSION
                            if kind == "day":
                                written, existing, no_prev = _import_daily(
                                    conn, code, result.rows, overwrite, fetched_at
                                )
                                added = written - existing if overwrite else written
                                updated = existing if overwrite else 0
                                skipped = invalid + no_prev + (0 if overwrite else existing)
                                rows_written += written
                                rows_skipped += skipped
                                detail["added"] = added
                                detail["updated"] = updated
                                detail["existing"] = 0 if overwrite else existing
                                detail["no_prev_close"] = no_prev
                                detail["skipped"] = skipped
                                touched_daily.update(row.date for row in result.rows)
                                for row in result.rows:
                                    if not min_date or row.date < min_date:
                                        min_date = row.date
                                    if row.date > max_date:
                                        max_date = row.date
                            else:
                                added, updated = _import_minute(conn, code, result.rows, fetched_at)
                                rows_written += added + updated
                                detail["added"] = added
                                detail["updated"] = updated
                                detail["period"] = minute_period(kind)
                                detail["skipped"] = invalid
                                touched_minute.update(row.date for row in result.rows)
                                for row in result.rows:
                                    if not min_date or row.date < min_date:
                                        min_date = row.date
                                    if row.date > max_date:
                                        max_date = row.date
                    except Exception as exc:  # one bad file must not abort the batch
                        errors += 1
                        detail["error"] = f"{type(exc).__name__}: {str(exc)[:200]}"
                    files_done += 1
                    if len(details) < 500:
                        details.append(detail)
                    _update_job(
                        conn,
                        job_id,
                        files_done=files_done,
                        rows_read=rows_read,
                        rows_written=rows_written,
                        rows_skipped=rows_skipped,
                        min_date=min_date,
                        max_date=max_date,
                    )
                # TDX writes go straight into the canonical tables; bring the
                # coverage ledger in line with what is actually stored so the
                # health page and dataset rows agree.
                try:
                    record_days(settings, "daily_bars", touched_daily)
                    record_days(settings, "minute_bars", touched_minute)
                except Exception as exc:  # keep the imported rows; surface the failure
                    ledger_error = f"{type(exc).__name__}: {str(exc)[:200]}"
                    log.warning("upload ledger sync failed: %s", ledger_error)
                status = "partial" if (errors or ledger_error) else "success"
                detail_payload = json.dumps(
                    {
                        "files": details,
                        "unknown_codes": unknown_codes[:100],
                        **({"ledger_error": ledger_error} if ledger_error else {}),
                    },
                    ensure_ascii=False,
                )
                _update_job(
                    conn,
                    job_id,
                    status=status,
                    files_done=files_done,
                    rows_read=rows_read,
                    rows_written=rows_written,
                    rows_skipped=rows_skipped,
                    min_date=min_date,
                    max_date=max_date,
                    detail=detail_payload,
                    finished_at=_now(),
                )
        except Exception as exc:  # top-level failure (db down, etc.)
            try:
                with connect(settings) as conn:
                    _update_job(
                        conn,
                        job_id,
                        status="failed",
                        error=f"{type(exc).__name__}: {str(exc)[:500]}",
                        finished_at=_now(),
                    )
            except Exception:
                pass
        finally:
            shutil.rmtree(directory, ignore_errors=True)


@router.post("")
def create_upload(
    overwrite: bool = Form(False),
    files: list[UploadFile] = File(...),
) -> Any:
    if not files:
        return _error(400, "invalid_params", "至少选择一个文件")
    directory = tempfile.mkdtemp(prefix="tdx-upload-")
    try:
        recognized, ignored = _collect(files, directory)
        if not recognized:
            shutil.rmtree(directory, ignore_errors=True)
            return _error(400, "invalid_params", "没有可识别的 .day/.lc1/.lc5 文件")
        with connect(settings) as conn:
            job_id = _insert_job(conn, overwrite, len(recognized))
        threading.Thread(
            target=_process,
            args=(job_id, recognized, overwrite, directory),
            daemon=True,
            name=f"tdx-import-{job_id}",
        ).start()
        return {
            "id": job_id,
            "status": "pending",
            "files_total": len(recognized),
            "ignored": ignored,
        }
    except ValueError as exc:
        shutil.rmtree(directory, ignore_errors=True)
        return _error(400, "invalid_params", str(exc))
    except Exception as exc:
        shutil.rmtree(directory, ignore_errors=True)
        return _error(500, "internal", f"{type(exc).__name__}: {str(exc)[:200]}")


@router.get("")
def list_uploads(limit: int = 20) -> Any:
    limit = max(1, min(limit, 200))
    with connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(
                sql.SQL("SELECT * FROM {} ORDER BY id DESC LIMIT %s").format(
                    _table("import_jobs")
                ),
                (limit,),
            )
            rows = cur.fetchall()
    return {"jobs": [_job_row(row) for row in rows]}


@router.get("/{job_id}")
def get_upload(job_id: int) -> Any:
    with connect(settings) as conn:
        with conn.cursor(row_factory=dict_row) as cur:
            cur.execute(
                sql.SQL("SELECT * FROM {} WHERE id = %s").format(_table("import_jobs")),
                (job_id,),
            )
            row = cur.fetchone()
    if row is None:
        return _error(404, "not_found", "导入作业不存在")
    return _job_row(row)
