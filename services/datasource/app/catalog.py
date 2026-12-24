"""Canonical dataset read catalog.

Defines how each dataset is queried from the ``datasource`` schema: output
columns, the date column, sort order and allowed equality filters. Kept free of
any provider/source concept so the read API exposes datasets only.
"""

from __future__ import annotations

from dataclasses import dataclass

from .provider.base import DATASETS


@dataclass(frozen=True)
class ReadSpec:
    table: str
    columns: tuple[str, ...]
    date_col: str | None
    has_code: bool
    sort: tuple[str, ...]
    extra_eq: tuple[str, ...] = ()
    code_col: str = "code"


READ_SPECS: dict[str, ReadSpec] = {
    "securities": ReadSpec(
        table="securities",
        columns=(
            "code",
            "name",
            "board",
            "list_date",
            "is_st",
            "schema_version",
            "fetched_at",
        ),
        date_col=None,
        has_code=True,
        sort=("code",),
        extra_eq=("board",),
    ),
    "daily_bars": ReadSpec(
        table="daily_bars",
        columns=(
            "date",
            "code",
            "open",
            "high",
            "low",
            "close",
            "pre_close",
            "pct_chg",
            "volume",
            "amount",
            "turnover",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
    ),
    "corporate_actions": ReadSpec(
        table="corporate_actions",
        columns=(
            "date",
            "code",
            "report_period",
            "cash_dividend",
            "bonus_shares",
            "transfer_shares",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
    ),
    "minute_bars": ReadSpec(
        table="minute_bars",
        columns=(
            "date",
            "ts",
            "code",
            "open",
            "high",
            "low",
            "close",
            "volume",
            "amount",
            "schema_version",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code", "ts"),
    ),
    "limit_pool": ReadSpec(
        table="limit_pool",
        columns=(
            "date",
            "code",
            "status",
            "limit_price",
            "close",
            "pct",
            "consecutive_count",
            "industry",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
        extra_eq=("status",),
    ),
    "limit_reason": ReadSpec(
        table="limit_reason",
        columns=(
            "date",
            "code",
            "status",
            "reason",
            "limit_type",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
        extra_eq=("status",),
    ),
    "free_float": ReadSpec(
        table="free_float",
        columns=(
            "effective_date",
            "code",
            "free_float_shares",
            "total_shares",
            "schema_version",
            "fetched_at",
        ),
        date_col="effective_date",
        has_code=True,
        sort=("code", "effective_date"),
    ),
    "suspension": ReadSpec(
        table="suspension",
        columns=(
            "date",
            "code",
            "name",
            "suspend_start",
            "suspend_end",
            "suspend_duration",
            "reason",
            "market",
            "resume_date",
            "schema_version",
            "fetched_at",
        ),
        date_col="date",
        has_code=True,
        sort=("date", "code"),
    ),
    "indices": ReadSpec(
        table="indices",
        columns=("date", "symbol", "name", "market", "sort_order", "schema_version", "fetched_at"),
        date_col="date",
        has_code=False,
        sort=("date", "sort_order", "symbol"),
    ),
    "index_daily_bars": ReadSpec(
        table="index_daily_bars",
        columns=("date", "symbol", "open", "high", "low", "close", "pre_close", "pct_chg",
                 "volume", "amount", "schema_version", "fetched_at"),
        date_col="date",
        has_code=True,
        sort=("date", "symbol"),
        code_col="symbol",
    ),
    "index_minute_bars": ReadSpec(
        table="index_minute_bars",
        columns=("date", "ts", "symbol", "open", "high", "low", "close", "volume", "amount", "schema_version"),
        date_col="date",
        has_code=True,
        sort=("date", "symbol", "ts"),
        code_col="symbol",
    ),
    "index_quotes": ReadSpec(
        table="index_quotes",
        columns=("date", "symbol", "name", "price", "pre_close", "open", "high", "low", "pct_chg",
                 "volume", "amount", "quote_time", "schema_version", "fetched_at"),
        date_col="date",
        has_code=True,
        sort=("date", "symbol"),
        code_col="symbol",
    ),
}

# Guard the catalog against drift from the canonical dataset list.
assert set(READ_SPECS) == set(DATASETS), "read catalog out of sync with DATASETS"

DEFAULT_LIMIT = 200
MAX_LIMIT = 5000


@dataclass(frozen=True)
class DatasetDisplay:
    """Presentation metadata owned by the datasource service."""

    label: str
    purpose: str


# Display metadata is declared here once. Go and the web UI read it through
# GET /metadata instead of keeping local dictionaries. ``purpose`` is also the
# source for the contract's purpose field.
DATASET_DISPLAY: dict[str, DatasetDisplay] = {
    "securities": DatasetDisplay(label="股票名单", purpose="用于搜股票"),
    "daily_bars": DatasetDisplay(label="每日行情", purpose="用于看开高低收"),
    "corporate_actions": DatasetDisplay(label="分红送转", purpose="用于除权除息与复权计算"),
    "minute_bars": DatasetDisplay(label="分钟行情", purpose="用于分钟级回看与回测"),
    "limit_pool": DatasetDisplay(label="涨跌停名单", purpose="用于看当日涨停跌停"),
    "limit_reason": DatasetDisplay(label="涨跌停原因", purpose="涨跌停原因（来自同花顺）"),
    "free_float": DatasetDisplay(label="自由流通/总股本", purpose="用于算自由流通市值、总市值和真实换手"),
    "suspension": DatasetDisplay(label="停复牌", purpose="用于判断当日是否停牌"),
    "indices": DatasetDisplay(label="指数清单", purpose="核心宽基指数代码、名称与市场前缀"),
    "index_daily_bars": DatasetDisplay(label="指数日线", purpose="核心指数历史日线"),
    "index_minute_bars": DatasetDisplay(label="指数分钟线", purpose="核心指数 1 分钟行情"),
    "index_quotes": DatasetDisplay(label="指数最新快照", purpose="核心指数盘中/最新点位与涨跌幅"),
}

# Column labels used by the dataset browser and detail tables.
FIELD_LABELS: dict[str, str] = {
    "date": "数据日期",
    "code": "股票代码",
    "name": "股票名称",
    "board": "板块",
    "list_date": "上市日期",
    "is_st": "是否ST",
    "ts": "分钟时间",
    "open": "开盘价",
    "high": "最高价",
    "low": "最低价",
    "close": "收盘价",
    "pre_close": "昨收价",
    "pct_chg": "涨跌幅",
    "volume": "成交量",
    "amount": "成交额",
    "turnover": "换手率",
    "report_period": "报告期",
    "cash_dividend": "每股现金分红",
    "bonus_shares": "每股送股",
    "transfer_shares": "每股转增",
    "status": "状态",
    "limit_price": "涨停价",
    "pct": "涨跌幅",
    "consecutive_count": "连板数",
    "industry": "所属行业",
    "free_float_shares": "自由流通股本",
    "total_shares": "总股本",
    "free_float_mktcap": "自由流通市值",
    "effective_date": "股本变更日",
    "suspend_start": "停牌开始日",
    "suspend_end": "停牌结束日",
    "suspend_duration": "停牌时长",
    "reason": "停牌原因",
    "limit_type": "涨停类型",
    "market": "交易市场",
    "resume_date": "预计复牌日",
    "symbol": "指数代码",
    "price": "最新点位",
    "quote_time": "行情时间",
    "sort_order": "排序",
    "schema_version": "数据版本",
    "fetched_at": "最后更新时间",
}

# Diagnostic display labels for internal provider sources. Source names never
# enter dataset contracts or data read responses; they only appear in run
# records, routing diagnostics and capability matrices.
SOURCE_LABELS: dict[str, str] = {
    "akshare": "akshare",
    "tencent_batch": "腾讯批量",
    "sina_batch": "新浪批量",
    "sina_minute": "新浪分钟",
    "tencent_minute": "腾讯分钟",
    "eastmoney_ff": "东财 F10",
    "csv_free_float": "CSV 导入",
    "ths_limit": "同花顺",
    "index_market": "指数行情",
}

assert set(DATASET_DISPLAY) == set(DATASETS), "dataset display metadata out of sync with DATASETS"
for _name, _read in READ_SPECS.items():
    _missing = [col for col in _read.columns if col not in FIELD_LABELS]
    assert not _missing, f"{_name}: missing field labels {_missing}"


def metadata_payload() -> dict:
    """Return dataset/field/source display metadata for API consumers."""
    return {
        "datasets": {
            name: {
                "label": DATASET_DISPLAY[name].label,
                "purpose": DATASET_DISPLAY[name].purpose,
            }
            for name in DATASETS
        },
        "fields": dict(FIELD_LABELS),
        "sources": dict(SOURCE_LABELS),
    }


@dataclass(frozen=True)
class WriteSpec:
    """How normalized rows are persisted for one dataset."""

    table: str
    columns: tuple[str, ...]
    conflict_keys: tuple[str, ...]
    # Change-only datasets (free_float change points) count only new/changed
    # rows so "no upstream change" is a successful 0-row run instead of
    # rewriting identical history every day.
    change_only: bool = False
    # High-volume datasets (minute_bars) omit the per-row fetched_at to keep the
    # row narrow; collection time lives in fetch_runs/spool instead.
    has_fetched_at: bool = True


# Columns must match schema.sql column order minus fetched_at (set at write time).
WRITE_SPECS: dict[str, WriteSpec] = {
    "securities": WriteSpec(
        table="securities",
        columns=(
            "code",
            "name",
            "board",
            "list_date",
            "is_st",
            "schema_version",
        ),
        conflict_keys=("code",),
    ),
    "daily_bars": WriteSpec(
        table="daily_bars",
        columns=(
            "date",
            "code",
            "open",
            "high",
            "low",
            "close",
            "pre_close",
            "pct_chg",
            "volume",
            "amount",
            "turnover",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "corporate_actions": WriteSpec(
        table="corporate_actions",
        columns=(
            "date",
            "code",
            "report_period",
            "cash_dividend",
            "bonus_shares",
            "transfer_shares",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "minute_bars": WriteSpec(
        table="minute_bars",
        columns=(
            "date",
            "ts",
            "code",
            "open",
            "high",
            "low",
            "close",
            "volume",
            "amount",
            "schema_version",
        ),
        conflict_keys=("code", "ts"),
        has_fetched_at=False,
    ),
    "limit_pool": WriteSpec(
        table="limit_pool",
        columns=(
            "date",
            "code",
            "status",
            "limit_price",
            "close",
            "pct",
            "consecutive_count",
            "industry",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "limit_reason": WriteSpec(
        table="limit_reason",
        columns=(
            "date",
            "code",
            "status",
            "reason",
            "limit_type",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "free_float": WriteSpec(
        table="free_float",
        columns=(
            "code",
            "effective_date",
            "free_float_shares",
            "total_shares",
            "schema_version",
        ),
        conflict_keys=("code", "effective_date"),
        change_only=True,
    ),
    "suspension": WriteSpec(
        table="suspension",
        columns=(
            "date",
            "code",
            "name",
            "suspend_start",
            "suspend_end",
            "suspend_duration",
            "reason",
            "market",
            "resume_date",
            "schema_version",
        ),
        conflict_keys=("date", "code"),
    ),
    "indices": WriteSpec(
        table="indices",
        columns=("date", "symbol", "name", "market", "sort_order", "schema_version"),
        conflict_keys=("date", "symbol"),
    ),
    "index_daily_bars": WriteSpec(
        table="index_daily_bars",
        columns=("date", "symbol", "open", "high", "low", "close", "pre_close", "pct_chg",
                 "volume", "amount", "schema_version"),
        conflict_keys=("date", "symbol"),
    ),
    "index_minute_bars": WriteSpec(
        table="index_minute_bars",
        columns=("date", "ts", "symbol", "open", "high", "low", "close", "volume", "amount", "schema_version"),
        conflict_keys=("symbol", "ts"),
        has_fetched_at=False,
    ),
    "index_quotes": WriteSpec(
        table="index_quotes",
        columns=("date", "symbol", "name", "price", "pre_close", "open", "high", "low", "pct_chg",
                 "volume", "amount", "quote_time", "schema_version"),
        conflict_keys=("date", "symbol"),
    ),
}

assert set(WRITE_SPECS) == set(DATASETS), "write specs out of sync with DATASETS"
