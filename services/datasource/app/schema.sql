-- datasource schema DDL. __SCHEMA__ is replaced by a validated schema name.
-- All statements are idempotent; safe to run on every startup.

-- TimescaleDB powers the intraday dataset (minute_bars). It is a PostgreSQL
-- extension, so the rest of the schema stays plain PostgreSQL.
CREATE EXTENSION IF NOT EXISTS timescaledb;

CREATE TABLE IF NOT EXISTS __SCHEMA__.securities (
	code TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	board TEXT NOT NULL CHECK (board IN ('main', 'gem', 'star', 'bse')),
	list_date TEXT,
	is_st BOOLEAN NOT NULL DEFAULT FALSE,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_securities_board ON __SCHEMA__.securities (board);

CREATE TABLE IF NOT EXISTS __SCHEMA__.daily_bars (
	date TEXT NOT NULL,
	code TEXT NOT NULL,
	open DOUBLE PRECISION NOT NULL,
	high DOUBLE PRECISION NOT NULL,
	low DOUBLE PRECISION NOT NULL,
	close DOUBLE PRECISION NOT NULL,
	pre_close DOUBLE PRECISION NOT NULL,
	pct_chg DOUBLE PRECISION NOT NULL,
	volume DOUBLE PRECISION NOT NULL,
	amount DOUBLE PRECISION NOT NULL,
	turnover DOUBLE PRECISION,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, code)
);
CREATE INDEX IF NOT EXISTS idx_daily_bars_code_date ON __SCHEMA__.daily_bars (code, date);

-- T-151: 分红送转/除权除息事件。日期为除权除息日，金额与股数均按每股口径。
CREATE TABLE IF NOT EXISTS __SCHEMA__.corporate_actions (
	date TEXT NOT NULL,
	code TEXT NOT NULL,
	report_period TEXT NOT NULL DEFAULT '',
	cash_dividend DOUBLE PRECISION NOT NULL DEFAULT 0,
	bonus_shares DOUBLE PRECISION NOT NULL DEFAULT 0,
	transfer_shares DOUBLE PRECISION NOT NULL DEFAULT 0,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, code)
);
CREATE INDEX IF NOT EXISTS idx_corporate_actions_code_date ON __SCHEMA__.corporate_actions (code, date);

-- T-90: 全市场 1 分钟 K 线。TimescaleDB hypertable：按 ts 每天分块，历史块可压缩，
-- 时间区间扫描成本可预期。ts 是分钟时间点（Asia/Shanghai，存 timestamptz）；
-- 行内不存 fetched_at，采集时间记在 fetch_runs 与本地 spool，避免每行重复元数据。
CREATE TABLE IF NOT EXISTS __SCHEMA__.minute_bars (
	date TEXT NOT NULL,
	ts TIMESTAMPTZ NOT NULL,
	code TEXT NOT NULL,
	open DOUBLE PRECISION NOT NULL,
	high DOUBLE PRECISION NOT NULL,
	low DOUBLE PRECISION NOT NULL,
	close DOUBLE PRECISION NOT NULL,
	volume DOUBLE PRECISION NOT NULL,
	amount DOUBLE PRECISION,
	schema_version INTEGER NOT NULL,
	PRIMARY KEY (code, ts)
);
CREATE INDEX IF NOT EXISTS idx_minute_bars_date ON __SCHEMA__.minute_bars (date);
CREATE INDEX IF NOT EXISTS idx_minute_bars_code_date ON __SCHEMA__.minute_bars (code, date);
-- Tencent's minute history has OHLCV but no per-minute amount; allow NULL so a
-- rescue source can stay honest instead of estimating. Idempotent for tables
-- created before this rule.
ALTER TABLE __SCHEMA__.minute_bars ALTER COLUMN amount DROP NOT NULL;
SELECT create_hypertable('__SCHEMA__.minute_bars', 'ts',
	chunk_time_interval => INTERVAL '1 day', if_not_exists => TRUE, migrate_data => TRUE);
ALTER TABLE __SCHEMA__.minute_bars SET (
	timescaledb.compress,
	timescaledb.compress_segmentby = 'code',
	timescaledb.compress_orderby = 'ts DESC'
);
SELECT add_compression_policy('__SCHEMA__.minute_bars', INTERVAL '7 days', if_not_exists => TRUE);

-- T-93: security-pool memberships as intervals. ``securities`` stays the
-- current dimension; this table answers "what was the universe on date D" and
-- "what was this code called then". valid_to NULL means still a member.
-- T-94: what has been exported out of PostgreSQL and detached. The parquet file
-- is the source of truth for an archived year; this row is the manifest.
CREATE TABLE IF NOT EXISTS __SCHEMA__.archive_manifest (
	dataset TEXT NOT NULL,
	period TEXT NOT NULL,
	path TEXT NOT NULL,
	rows BIGINT NOT NULL,
	min_date TEXT NOT NULL,
	max_date TEXT NOT NULL,
	checksum TEXT NOT NULL,
	size_bytes BIGINT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (dataset, period)
);

CREATE TABLE IF NOT EXISTS __SCHEMA__.securities_memberships (
	code TEXT NOT NULL,
	valid_from TEXT NOT NULL,
	valid_to TEXT,
	name TEXT NOT NULL,
	board TEXT NOT NULL,
	list_date TEXT,
	is_st BOOLEAN NOT NULL DEFAULT FALSE,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (code, valid_from),
	CONSTRAINT securities_memberships_range CHECK (valid_to IS NULL OR valid_to > valid_from)
);
CREATE INDEX IF NOT EXISTS idx_securities_memberships_asof
	ON __SCHEMA__.securities_memberships (valid_from, valid_to);
CREATE INDEX IF NOT EXISTS idx_securities_memberships_code
	ON __SCHEMA__.securities_memberships (code, valid_from);

CREATE TABLE IF NOT EXISTS __SCHEMA__.limit_pool (
	date TEXT NOT NULL,
	code TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('limit_up', 'failed', 'limit_down')),
	limit_price DOUBLE PRECISION,
	close DOUBLE PRECISION,
	pct DOUBLE PRECISION,
	consecutive_count INTEGER,
	industry TEXT,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, code)
);
-- 涨跌停原因（同花顺）。东财三个池没有原因字段，单独成表。
CREATE TABLE IF NOT EXISTS __SCHEMA__.limit_reason (
	date TEXT NOT NULL,
	code TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('limit_up', 'limit_down')),
	reason TEXT,
	limit_type TEXT,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, code)
);
CREATE INDEX IF NOT EXISTS idx_limit_reason_date_status ON __SCHEMA__.limit_reason (date, status);

-- 全市场行业映射（新浪行业分类）。当前维度表，按 code 覆盖更新。
CREATE TABLE IF NOT EXISTS __SCHEMA__.securities_industry (
	code TEXT PRIMARY KEY,
	industry TEXT NOT NULL,
	source TEXT NOT NULL DEFAULT '',
	fetched_at TEXT NOT NULL
);

-- Industry of a limit stock, as reported by the upstream pools (T-101c).
ALTER TABLE __SCHEMA__.limit_pool ADD COLUMN IF NOT EXISTS industry TEXT;
CREATE INDEX IF NOT EXISTS idx_limit_pool_date_status ON __SCHEMA__.limit_pool (date, status);
-- Idempotent migration: older deployments only allow limit_up/failed.
ALTER TABLE __SCHEMA__.limit_pool DROP CONSTRAINT IF EXISTS limit_pool_status_check;
ALTER TABLE __SCHEMA__.limit_pool ADD CONSTRAINT limit_pool_status_check CHECK (status IN ('limit_up', 'failed', 'limit_down'));

-- T-69: free_float is now a free-float share *change-point* table keyed by
-- (code, effective_date); market cap / free-float turnover are derived on read.
-- The legacy daily snapshot table is not migrated (data can be recollected):
-- drop it once when the old ``date`` column is detected, then recreate.
DO $$
BEGIN
	IF EXISTS (
		SELECT 1 FROM pg_attribute
		WHERE attrelid = to_regclass('__SCHEMA__.free_float')
		  AND attname = 'date'
		  AND NOT attisdropped
	) THEN
		DROP TABLE __SCHEMA__.free_float;
	END IF;
END $$;

CREATE TABLE IF NOT EXISTS __SCHEMA__.free_float (
	effective_date TEXT NOT NULL,
	code TEXT NOT NULL,
	free_float_shares BIGINT NOT NULL,
	total_shares BIGINT,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (code, effective_date)
);
ALTER TABLE __SCHEMA__.free_float ADD COLUMN IF NOT EXISTS total_shares BIGINT;
CREATE INDEX IF NOT EXISTS idx_free_float_effective_date ON __SCHEMA__.free_float (effective_date, code);

CREATE TABLE IF NOT EXISTS __SCHEMA__.suspension (
	date TEXT NOT NULL,
	code TEXT NOT NULL,
	name TEXT,
	suspend_start TEXT,
	suspend_end TEXT,
	suspend_duration TEXT,
	reason TEXT,
	market TEXT,
	resume_date TEXT,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, code)
);
CREATE INDEX IF NOT EXISTS idx_suspension_code_date ON __SCHEMA__.suspension (code, date);

CREATE TABLE IF NOT EXISTS __SCHEMA__.fetch_runs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	dataset TEXT NOT NULL,
	params TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT,
	status TEXT NOT NULL CHECK (status IN ('running', 'success', 'invalid', 'failed')),
	rows_fetched INTEGER NOT NULL DEFAULT 0,
	error_code TEXT,
	error_detail TEXT,
	request_summary TEXT,
	raw_payload TEXT,
	attempts TEXT NOT NULL DEFAULT '',
	-- T-92: added/updated/deleted counts for an explicit force re-fetch.
	diff_json TEXT
);
-- Existing tables predate the force diff column.
ALTER TABLE __SCHEMA__.fetch_runs ADD COLUMN IF NOT EXISTS diff_json TEXT;
CREATE INDEX IF NOT EXISTS idx_fetch_runs_dataset_started ON __SCHEMA__.fetch_runs (dataset, started_at);
CREATE INDEX IF NOT EXISTS idx_fetch_runs_status ON __SCHEMA__.fetch_runs (status);
-- Idempotent column add for existing deployments.
ALTER TABLE __SCHEMA__.fetch_runs ADD COLUMN IF NOT EXISTS attempts TEXT NOT NULL DEFAULT '';

-- Manual file imports (T-107): one row per upload job. Files are staged and
-- parsed in a background thread; the row carries progress and the per-file
-- summary so the UI can show what happened without keeping the raw files.
CREATE TABLE IF NOT EXISTS __SCHEMA__.import_jobs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	source TEXT NOT NULL DEFAULT 'tdx_upload',
	status TEXT NOT NULL DEFAULT 'pending'
		CHECK (status IN ('pending', 'running', 'success', 'partial', 'failed')),
	overwrite BOOLEAN NOT NULL DEFAULT FALSE,
	files_total INTEGER NOT NULL DEFAULT 0,
	files_done INTEGER NOT NULL DEFAULT 0,
	rows_read BIGINT NOT NULL DEFAULT 0,
	rows_written BIGINT NOT NULL DEFAULT 0,
	rows_skipped BIGINT NOT NULL DEFAULT 0,
	min_date TEXT NOT NULL DEFAULT '',
	max_date TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON __SCHEMA__.import_jobs (status, id DESC);

-- One row per dataset per collection day. This is the authoritative coverage
-- ledger: it distinguishes "collected and empty" (success, rows=0) from "never
-- collected" (no row) and "last attempt failed". A day the upstream simply does
-- not cover (out_of_range) is recorded as "no_data" so historical backfills do
-- not look like failures. Snapshot datasets have no date column, so their ledger
-- row is keyed by the collection day.
CREATE TABLE IF NOT EXISTS __SCHEMA__.dataset_days (
	dataset TEXT NOT NULL,
	date TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('success', 'failed', 'no_data')),
	rows INTEGER NOT NULL DEFAULT 0,
	last_error_code TEXT,
	fetched_at TEXT NOT NULL,
	last_attempt_at TEXT NOT NULL,
	PRIMARY KEY (dataset, date)
);
CREATE INDEX IF NOT EXISTS idx_dataset_days_dataset_date ON __SCHEMA__.dataset_days (dataset, date DESC);
CREATE INDEX IF NOT EXISTS idx_dataset_days_status_date ON __SCHEMA__.dataset_days (status, date DESC);
-- T-72: allow the no_data status on existing deployments (idempotent).
ALTER TABLE __SCHEMA__.dataset_days DROP CONSTRAINT IF EXISTS dataset_days_status_check;
ALTER TABLE __SCHEMA__.dataset_days ADD CONSTRAINT dataset_days_status_check
	CHECK (status IN ('success', 'failed', 'no_data'));
-- T-76: manual acknowledgement of a failed day (idempotent). A new failed
-- attempt for the same day clears both columns, reactivating the failure.
ALTER TABLE __SCHEMA__.dataset_days ADD COLUMN IF NOT EXISTS acknowledged_at TEXT;
ALTER TABLE __SCHEMA__.dataset_days ADD COLUMN IF NOT EXISTS ack_note TEXT;
-- T-77: snapshot universe tracking. first/last seen and retired dates let the
-- service answer "how many stocks on date X" and "which ones left". Existing
-- rows are backfilled from fetched_at once (idempotent), and the old sentinel
-- ledger row is dropped because snapshots now write one row per collection day.
ALTER TABLE __SCHEMA__.securities ADD COLUMN IF NOT EXISTS first_seen_date TEXT;
ALTER TABLE __SCHEMA__.securities ADD COLUMN IF NOT EXISTS last_seen_date TEXT;
ALTER TABLE __SCHEMA__.securities ADD COLUMN IF NOT EXISTS retired_date TEXT;
UPDATE __SCHEMA__.securities SET last_seen_date = substr(fetched_at, 1, 10)
	WHERE last_seen_date IS NULL;
UPDATE __SCHEMA__.securities SET first_seen_date = '1970-01-01'
	WHERE first_seen_date IS NULL;
DELETE FROM __SCHEMA__.dataset_days WHERE dataset = 'securities' AND date = '1970-01-01';


-- T-139: core broad-market index datasets. Symbols are market-prefixed
-- (sh/sz/bj) so they never collide with stock codes.
CREATE TABLE IF NOT EXISTS __SCHEMA__.indices (
	date TEXT NOT NULL,
	symbol TEXT NOT NULL,
	name TEXT NOT NULL,
	market TEXT NOT NULL CHECK (market IN ('sh', 'sz', 'bj')),
	sort_order INTEGER NOT NULL DEFAULT 0,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, symbol)
);

CREATE TABLE IF NOT EXISTS __SCHEMA__.index_daily_bars (
	date TEXT NOT NULL,
	symbol TEXT NOT NULL,
	open DOUBLE PRECISION NOT NULL,
	high DOUBLE PRECISION NOT NULL,
	low DOUBLE PRECISION NOT NULL,
	close DOUBLE PRECISION NOT NULL,
	pre_close DOUBLE PRECISION NOT NULL,
	pct_chg DOUBLE PRECISION NOT NULL,
	volume DOUBLE PRECISION NOT NULL,
	amount DOUBLE PRECISION,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, symbol)
);
CREATE INDEX IF NOT EXISTS idx_index_daily_bars_symbol_date ON __SCHEMA__.index_daily_bars (symbol, date DESC);

CREATE TABLE IF NOT EXISTS __SCHEMA__.index_minute_bars (
	date TEXT NOT NULL,
	ts TIMESTAMPTZ NOT NULL,
	symbol TEXT NOT NULL,
	open DOUBLE PRECISION NOT NULL,
	high DOUBLE PRECISION NOT NULL,
	low DOUBLE PRECISION NOT NULL,
	close DOUBLE PRECISION NOT NULL,
	volume DOUBLE PRECISION NOT NULL,
	amount DOUBLE PRECISION,
	schema_version INTEGER NOT NULL,
	PRIMARY KEY (symbol, ts)
);
CREATE INDEX IF NOT EXISTS idx_index_minute_bars_date ON __SCHEMA__.index_minute_bars (date);
CREATE INDEX IF NOT EXISTS idx_index_minute_bars_symbol_date ON __SCHEMA__.index_minute_bars (symbol, date);

CREATE TABLE IF NOT EXISTS __SCHEMA__.index_quotes (
	date TEXT NOT NULL,
	symbol TEXT NOT NULL,
	name TEXT NOT NULL,
	price DOUBLE PRECISION NOT NULL,
	pre_close DOUBLE PRECISION NOT NULL,
	open DOUBLE PRECISION NOT NULL,
	high DOUBLE PRECISION NOT NULL,
	low DOUBLE PRECISION NOT NULL,
	pct_chg DOUBLE PRECISION NOT NULL,
	volume DOUBLE PRECISION NOT NULL,
	amount DOUBLE PRECISION NOT NULL,
	quote_time TEXT NOT NULL,
	schema_version INTEGER NOT NULL,
	fetched_at TEXT NOT NULL,
	PRIMARY KEY (date, symbol)
);
