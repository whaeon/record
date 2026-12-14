"""通达信（TDX）日线与分钟线文件解析。

文件来自 Windows 客户端安装目录：

* ``vipdoc/<market>/lday/<market><code>.day`` —— 日线，32 字节/条；
* ``vipdoc/<market>/minline/<market><code>.lc1`` / ``.lc5`` —— 1/5 分钟线，
  同样 32 字节/条。

日期/价格的字节布局是通达信公开格式；成交量单位（股/手）在不同版本可能
不同，导入后用「分钟成交量按日求和 == daily_bars.volume」对账确认，解析器
本身不做单位猜测。
"""

from __future__ import annotations

import re
import struct
from dataclasses import dataclass
from datetime import date as date_cls, datetime
from zoneinfo import ZoneInfo

MARKET_TZ = ZoneInfo("Asia/Shanghai")

# Version of this binary mapping, tracked per import in ``import_jobs.detail``.
# It is deliberately not the dataset ``schema_version``: rows take the current
# daily_bars/minute_bars dictionary version so old and new data stay readable
# under one version (see docs/DATASETS.md).
TDX_MAPPING_VERSION = 1

DAY_RECORD = struct.Struct("<IIIIIfII")
MIN_RECORD = struct.Struct("<HHfffffII")

PRICE_SCALE = 100.0
OHLC_EPS = 0.011  # tolerate one cent of rounding

NAME_RE = re.compile(r"^(sh|sz|bj)(\d{6})\.(day|lc1|lc5)$", re.IGNORECASE)

# Code ranges that belong to each exchange. The market prefix in the file name
# is not trustworthy on its own: ``vipdoc/sh/lday/sh000010.day`` is the SSE 180
# index, and its code collides with the Shenzhen stock 000010. Importing it
# without this check would overwrite a real stock with index levels.
MARKET_CODE_PREFIXES = {
    "sh": ("60", "68", "90", "73", "78"),
    "sz": ("00", "30", "20", "39"),
    "bj": ("43", "83", "87", "92"),
}


def market_for_code(code: str) -> str | None:
    """Return the exchange implied by a 6-digit code, or None if unrecognized."""
    for market, prefixes in MARKET_CODE_PREFIXES.items():
        if code.startswith(prefixes):
            return market
    return None


def market_matches(market: str, code: str) -> bool:
    """True when the file-name market and the code range agree."""
    return market_for_code(code) == market


@dataclass(slots=True)
class TdxDayRow:
    date: str
    open: float
    high: float
    low: float
    close: float
    amount: float
    volume: float


@dataclass(slots=True)
class TdxMinuteRow:
    date: str
    ts: datetime
    open: float
    high: float
    low: float
    close: float
    amount: float | None
    volume: float


@dataclass(slots=True)
class ParseResult:
    rows: list
    skipped: int
    duplicates: int


def parse_filename(name: str) -> tuple[str, str, str] | None:
    """Return (market, code, kind) for a TDX file name, or None."""
    base = name.replace("\\", "/").rsplit("/", 1)[-1]
    match = NAME_RE.match(base)
    if not match:
        return None
    market, code, ext = match.groups()
    return market.lower(), code, ext.lower()


def _valid_ohlc(open_: float, high: float, low: float, close: float) -> bool:
    if min(open_, high, low, close) <= 0:
        return False
    if high + OHLC_EPS < low:
        return False
    return low - OHLC_EPS <= open_ <= high + OHLC_EPS and low - OHLC_EPS <= close <= high + OHLC_EPS


def _date_text(y: int, m: int, d: int) -> str | None:
    try:
        return date_cls(y, m, d).isoformat()
    except ValueError:
        return None


def parse_day_bytes(data: bytes) -> ParseResult:
    """Parse a .day file. Records are chronological; duplicates keep the last."""
    rows: dict[str, TdxDayRow] = {}
    skipped = 0
    duplicates = 0
    for offset in range(0, len(data) - DAY_RECORD.size + 1, DAY_RECORD.size):
        raw_date, o, h, l, c, amount, volume, _ = DAY_RECORD.unpack_from(data, offset)
        text = _date_text(raw_date // 10000, (raw_date // 100) % 100, raw_date % 100)
        if text is None:
            skipped += 1
            continue
        open_, high, low, close = o / PRICE_SCALE, h / PRICE_SCALE, l / PRICE_SCALE, c / PRICE_SCALE
        if not _valid_ohlc(open_, high, low, close):
            skipped += 1
            continue
        if text in rows:
            duplicates += 1
        rows[text] = TdxDayRow(text, open_, high, low, close, float(amount), float(volume))
    if len(data) % DAY_RECORD.size:
        # A truncated tail is a corrupt record, not silently ignorable.
        skipped += 1
    ordered = [rows[k] for k in sorted(rows)]
    return ParseResult(ordered, skipped, duplicates)


def parse_minute_bytes(data: bytes) -> ParseResult:
    """Parse a .lc1/.lc5 file. Records are chronological; duplicates keep the last."""
    rows: dict[datetime, TdxMinuteRow] = {}
    skipped = 0
    duplicates = 0
    for offset in range(0, len(data) - MIN_RECORD.size + 1, MIN_RECORD.size):
        raw_date, raw_time, o, h, l, c, amount, volume, _ = MIN_RECORD.unpack_from(data, offset)
        year = raw_date // 2048 + 2004
        month = (raw_date % 2048) // 100
        day = (raw_date % 2048) % 100
        text = _date_text(year, month, day)
        if text is None:
            skipped += 1
            continue
        hour, minute = divmod(raw_time, 60)
        if not (9 <= hour < 16) or (hour == 15 and minute > 5):
            skipped += 1
            continue
        if hour == 9 and minute < 15:
            skipped += 1
            continue
        if not _valid_ohlc(o, h, l, c):
            skipped += 1
            continue
        ts = datetime(year, month, day, hour, minute, tzinfo=MARKET_TZ)
        if ts in rows:
            duplicates += 1
        rows[ts] = TdxMinuteRow(text, ts, o, h, l, c, float(amount), float(volume))
    if len(data) % MIN_RECORD.size:
        skipped += 1
    ordered = [rows[k] for k in sorted(rows)]
    return ParseResult(ordered, skipped, duplicates)


def parse_file(data: bytes, kind: str) -> ParseResult:
    if kind == "day":
        return parse_day_bytes(data)
    if kind in ("lc1", "lc5"):
        return parse_minute_bytes(data)
    raise ValueError(f"unsupported tdx file type: {kind}")


def minute_period(kind: str) -> int:
    return 1 if kind == "lc1" else 5

