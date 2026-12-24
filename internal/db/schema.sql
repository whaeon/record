CREATE TABLE IF NOT EXISTS __SCHEMA__.strategies (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	current_detail TEXT NOT NULL,
	is_active BOOLEAN NOT NULL DEFAULT TRUE,
	sort_order INTEGER NOT NULL DEFAULT 0,
	params TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
ALTER TABLE __SCHEMA__.strategies ADD COLUMN IF NOT EXISTS is_active BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE __SCHEMA__.strategies ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.strategies ADD COLUMN IF NOT EXISTS params TEXT NOT NULL DEFAULT '{}';
UPDATE __SCHEMA__.strategies SET sort_order = id WHERE sort_order = 0;
CREATE TABLE IF NOT EXISTS __SCHEMA__.strategy_revisions (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	strategy_id INTEGER NOT NULL,
	detail TEXT NOT NULL,
	params TEXT NOT NULL DEFAULT '{}',
	note TEXT NOT NULL DEFAULT '',
	changed_at TEXT NOT NULL,
	FOREIGN KEY (strategy_id) REFERENCES __SCHEMA__.strategies(id) ON DELETE CASCADE
);
ALTER TABLE __SCHEMA__.strategy_revisions ADD COLUMN IF NOT EXISTS params TEXT NOT NULL DEFAULT '{}';
CREATE INDEX IF NOT EXISTS idx_revisions_strategy ON __SCHEMA__.strategy_revisions (strategy_id, changed_at);
CREATE TABLE IF NOT EXISTS __SCHEMA__.strategy_metrics (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	date TEXT NOT NULL,
	strategy_id INTEGER NOT NULL,
	total_picks INTEGER NOT NULL DEFAULT 0,
	limit_up_count INTEGER NOT NULL DEFAULT 0,
	failed_limit_count INTEGER NOT NULL DEFAULT 0,
	source TEXT NOT NULL DEFAULT 'manual',
	UNIQUE(date, strategy_id),
	FOREIGN KEY (strategy_id) REFERENCES __SCHEMA__.strategies(id) ON DELETE CASCADE
);
ALTER TABLE __SCHEMA__.strategy_metrics ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE __SCHEMA__.strategy_metrics ADD COLUMN IF NOT EXISTS provenance TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.strategy_metrics ADD COLUMN IF NOT EXISTS auto_total_picks INTEGER;
ALTER TABLE __SCHEMA__.strategy_metrics ADD COLUMN IF NOT EXISTS auto_limit_up_count INTEGER;
ALTER TABLE __SCHEMA__.strategy_metrics ADD COLUMN IF NOT EXISTS auto_failed_limit_count INTEGER;
ALTER TABLE __SCHEMA__.strategy_metrics ADD COLUMN IF NOT EXISTS corrected_at TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_metrics_date_strategy ON __SCHEMA__.strategy_metrics(date, strategy_id);
CREATE TABLE IF NOT EXISTS __SCHEMA__.schedule_runs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	date TEXT NOT NULL,
	trigger TEXT NOT NULL DEFAULT 'auto',
	status TEXT NOT NULL,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	steps TEXT NOT NULL DEFAULT '[]',
	error TEXT NOT NULL DEFAULT '',
	retry_of INTEGER
);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_date ON __SCHEMA__.schedule_runs (date, started_at);
ALTER TABLE __SCHEMA__.schedule_runs ADD COLUMN IF NOT EXISTS round INTEGER NOT NULL DEFAULT 0;
-- T-59: a trading day now runs as one collection session with multiple rounds,
-- so the old "at most one auto run per day" unique index no longer applies.
DROP INDEX IF EXISTS __SCHEMA__.idx_schedule_runs_auto_once;
CREATE TABLE IF NOT EXISTS __SCHEMA__.schedule_sessions (
	date TEXT PRIMARY KEY,
	status TEXT NOT NULL DEFAULT 'pending',
	round INTEGER NOT NULL DEFAULT 0,
	complete_datasets TEXT NOT NULL DEFAULT '[]',
	incomplete_datasets TEXT NOT NULL DEFAULT '[]',
	datasets TEXT NOT NULL DEFAULT '[]',
	selection_done BOOLEAN NOT NULL DEFAULT FALSE,
	next_retry_at TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS __SCHEMA__.review_notes (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	date TEXT NOT NULL UNIQUE,
	content TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
-- T-70: persistent, cancellable, resumable background backfill jobs. Jobs live
-- in the user schema (never the shared datasource schema) and are executed one
-- at a time by a single worker so upstream is never pressed concurrently.
CREATE TABLE IF NOT EXISTS __SCHEMA__.backfill_jobs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	dataset TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	from_date TEXT NOT NULL,
	to_date TEXT NOT NULL,
	params TEXT NOT NULL DEFAULT '{}',
	total_units INTEGER NOT NULL DEFAULT 0,
	done_units INTEGER NOT NULL DEFAULT 0,
	failed_units INTEGER NOT NULL DEFAULT 0,
	rows_written BIGINT NOT NULL DEFAULT 0,
	current_unit TEXT NOT NULL DEFAULT '',
	failed_unit_keys TEXT NOT NULL DEFAULT '[]',
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_backfill_jobs_status ON __SCHEMA__.backfill_jobs (status, id DESC);
-- T-99: strategy screening over a date range (fills selection_picks for history).
CREATE TABLE IF NOT EXISTS __SCHEMA__.screening_jobs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	trigger TEXT NOT NULL DEFAULT 'manual',
	status TEXT NOT NULL DEFAULT 'pending',
	from_date TEXT NOT NULL,
	to_date TEXT NOT NULL,
	strategy_ids TEXT NOT NULL DEFAULT '',
	total_days INTEGER NOT NULL DEFAULT 0,
	done_days INTEGER NOT NULL DEFAULT 0,
	skipped_days INTEGER NOT NULL DEFAULT 0,
	failed_days INTEGER NOT NULL DEFAULT 0,
	current_day TEXT NOT NULL DEFAULT '',
	skipped_detail TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_screening_jobs_status ON __SCHEMA__.screening_jobs (status, id DESC);
-- T-71: persist which units failed so a failed batch can be retried on its own
-- without re-running the whole job.
ALTER TABLE __SCHEMA__.backfill_jobs ADD COLUMN IF NOT EXISTS failed_unit_keys TEXT NOT NULL DEFAULT '[]';
-- T-80: immutable snapshot of each strategy's daily picks. One row per
-- (date, strategy, code); rerunning the same date replaces that date's rows.
CREATE TABLE IF NOT EXISTS __SCHEMA__.selection_picks (
	date TEXT NOT NULL,
	strategy_id INTEGER NOT NULL,
	code TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	board TEXT NOT NULL DEFAULT '',
	close DOUBLE PRECISION NOT NULL DEFAULT 0,
	pct_chg DOUBLE PRECISION NOT NULL DEFAULT 0,
	amplitude DOUBLE PRECISION NOT NULL DEFAULT 0,
	free_float_mktcap DOUBLE PRECISION NOT NULL DEFAULT 0,
	consecutive_count INTEGER NOT NULL DEFAULT 0,
	is_limit_up BOOLEAN NOT NULL DEFAULT FALSE,
	is_failed_limit BOOLEAN NOT NULL DEFAULT FALSE,
	strategy_revision_id INTEGER NOT NULL DEFAULT 0,
	params TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	PRIMARY KEY (date, strategy_id, code),
	FOREIGN KEY (strategy_id) REFERENCES __SCHEMA__.strategies(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_selection_picks_strategy_date ON __SCHEMA__.selection_picks (strategy_id, date DESC);
-- T-82: every strategy and revision carries its executable IR (condition tree).
ALTER TABLE __SCHEMA__.strategies ADD COLUMN IF NOT EXISTS ir TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.strategy_revisions ADD COLUMN IF NOT EXISTS ir TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.selection_picks ADD COLUMN IF NOT EXISTS ir TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.selection_picks ADD COLUMN IF NOT EXISTS ir_version INTEGER NOT NULL DEFAULT 0;
-- T-84: per-condition evidence for each pick snapshot.
ALTER TABLE __SCHEMA__.selection_picks ADD COLUMN IF NOT EXISTS evidence TEXT NOT NULL DEFAULT '[]';
-- Snapshot version metadata: every pick/funnel snapshot records the strategy
-- revision and normalized IR fingerprint that produced it, including 0-hit
-- days. Tracking and backtests use it to reject stale strategy snapshots.
ALTER TABLE __SCHEMA__.selection_picks ADD COLUMN IF NOT EXISTS ir_hash TEXT NOT NULL DEFAULT '';
-- T-84: cumulative per-condition match counts for each strategy/date.
CREATE TABLE IF NOT EXISTS __SCHEMA__.selection_funnels (
	date TEXT NOT NULL,
	strategy_id INTEGER NOT NULL,
	funnel TEXT NOT NULL DEFAULT '[]',
	ir_version INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	PRIMARY KEY (date, strategy_id),
	FOREIGN KEY (strategy_id) REFERENCES __SCHEMA__.strategies(id) ON DELETE CASCADE
);
ALTER TABLE __SCHEMA__.selection_funnels ADD COLUMN IF NOT EXISTS strategy_revision_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.selection_funnels ADD COLUMN IF NOT EXISTS ir_hash TEXT NOT NULL DEFAULT '';
-- T-88: optional strategy backtests. Runs are isolated from manual/auto
-- metrics; even a cancelled run keeps its orders and daily marks.
CREATE TABLE IF NOT EXISTS __SCHEMA__.backtest_runs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	strategy_id INTEGER NOT NULL,
	strategy_name TEXT NOT NULL DEFAULT '',
	revision_id INTEGER NOT NULL DEFAULT 0,
	from_date TEXT NOT NULL,
	to_date TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	config TEXT NOT NULL DEFAULT '{}',
	ir TEXT NOT NULL DEFAULT '{}',
	summary TEXT NOT NULL DEFAULT '{}',
	data_versions TEXT NOT NULL DEFAULT '{}',
	progress_done INTEGER NOT NULL DEFAULT 0,
	progress_total INTEGER NOT NULL DEFAULT 0,
	current_step TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	starred BOOLEAN NOT NULL DEFAULT FALSE,
	parent_run_id BIGINT NOT NULL DEFAULT 0,
	variant_kind TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT ''
);
ALTER TABLE __SCHEMA__.backtest_runs ADD COLUMN IF NOT EXISTS starred BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE __SCHEMA__.backtest_runs ADD COLUMN IF NOT EXISTS parent_run_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.backtest_runs ADD COLUMN IF NOT EXISTS variant_kind TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_backtest_runs_parent ON __SCHEMA__.backtest_runs (parent_run_id, id);
CREATE INDEX IF NOT EXISTS idx_backtest_runs_strategy ON __SCHEMA__.backtest_runs (strategy_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_backtest_runs_status ON __SCHEMA__.backtest_runs (status, id);
CREATE TABLE IF NOT EXISTS __SCHEMA__.backtest_orders (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	run_id INTEGER NOT NULL,
	date TEXT NOT NULL,
	code TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	side TEXT NOT NULL,
	tranche INTEGER NOT NULL DEFAULT 0,
	price DOUBLE PRECISION NOT NULL DEFAULT 0,
	shares BIGINT NOT NULL DEFAULT 0,
	amount DOUBLE PRECISION NOT NULL DEFAULT 0,
	fee DOUBLE PRECISION NOT NULL DEFAULT 0,
	pnl DOUBLE PRECISION NOT NULL DEFAULT 0,
	minute TEXT NOT NULL DEFAULT '',
	free_float_turnover DOUBLE PRECISION,
	planned_shares BIGINT NOT NULL DEFAULT 0,
	unfilled_shares BIGINT NOT NULL DEFAULT 0,
	unfilled_reason TEXT NOT NULL DEFAULT '',
	slippage_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
	reason TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	FOREIGN KEY (run_id) REFERENCES __SCHEMA__.backtest_runs(id) ON DELETE CASCADE
);
ALTER TABLE __SCHEMA__.backtest_orders ADD COLUMN IF NOT EXISTS minute TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.backtest_orders ADD COLUMN IF NOT EXISTS free_float_turnover DOUBLE PRECISION;
ALTER TABLE __SCHEMA__.backtest_orders ADD COLUMN IF NOT EXISTS planned_shares BIGINT NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.backtest_orders ADD COLUMN IF NOT EXISTS unfilled_shares BIGINT NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.backtest_orders ADD COLUMN IF NOT EXISTS unfilled_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.backtest_orders ADD COLUMN IF NOT EXISTS slippage_cost DOUBLE PRECISION NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_backtest_orders_run ON __SCHEMA__.backtest_orders (run_id, date, id);
CREATE TABLE IF NOT EXISTS __SCHEMA__.backtest_daily (
	run_id INTEGER NOT NULL,
	date TEXT NOT NULL,
	equity DOUBLE PRECISION NOT NULL DEFAULT 0,
	cash DOUBLE PRECISION NOT NULL DEFAULT 0,
	market_value DOUBLE PRECISION NOT NULL DEFAULT 0,
	positions INTEGER NOT NULL DEFAULT 0,
	signals INTEGER NOT NULL DEFAULT 0,
	buys INTEGER NOT NULL DEFAULT 0,
	adds INTEGER NOT NULL DEFAULT 0,
	sells INTEGER NOT NULL DEFAULT 0,
	drawdown DOUBLE PRECISION NOT NULL DEFAULT 0,
	skips TEXT NOT NULL DEFAULT '{}',
	benchmark_equity DOUBLE PRECISION NOT NULL DEFAULT 0,
	benchmark_return DOUBLE PRECISION NOT NULL DEFAULT 0,
	excess_return DOUBLE PRECISION NOT NULL DEFAULT 0,
	PRIMARY KEY (run_id, date),
	FOREIGN KEY (run_id) REFERENCES __SCHEMA__.backtest_runs(id) ON DELETE CASCADE
);
ALTER TABLE __SCHEMA__.backtest_daily ADD COLUMN IF NOT EXISTS benchmark_equity DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.backtest_daily ADD COLUMN IF NOT EXISTS benchmark_return DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.backtest_daily ADD COLUMN IF NOT EXISTS excess_return DOUBLE PRECISION NOT NULL DEFAULT 0;

-- 执行队列（T-142）：服务端保存人工确认单并通过 WebSocket 主动派发给本地
-- Windows 同花顺半自动 Agent；服务端不直接连接券商，也不自动提交委托。
CREATE TABLE IF NOT EXISTS __SCHEMA__.execution_intents (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	code TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	side TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
	action TEXT NOT NULL DEFAULT '',
	shares BIGINT NOT NULL CHECK (shares > 0),
	price_mode TEXT NOT NULL DEFAULT 'limit' CHECK (price_mode IN ('limit', 'manual')),
	limit_price DOUBLE PRECISION,
	strategy_id INTEGER NOT NULL DEFAULT 0,
	strategy_name TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT 'manual',
	signal_key TEXT NOT NULL DEFAULT '',
	config_id INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'received', 'filling', 'filled', 'skipped', 'failed', 'cancelled')),
	message TEXT NOT NULL DEFAULT '',
	filled_price DOUBLE PRECISION,
	filled_shares BIGINT NOT NULL DEFAULT 0,
	filled_fee DOUBLE PRECISION NOT NULL DEFAULT 0,
	expires_at TEXT NOT NULL DEFAULT '',
	created_by TEXT NOT NULL DEFAULT 'manual',
	created_at TEXT NOT NULL,
	acked_at TEXT NOT NULL DEFAULT '',
	completed_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS action TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS signal_key TEXT NOT NULL DEFAULT '';
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS config_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS filled_price DOUBLE PRECISION;
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS filled_shares BIGINT NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS filled_fee DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.execution_intents ADD COLUMN IF NOT EXISTS expires_at TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_execution_intents_status ON __SCHEMA__.execution_intents (status, id);
CREATE INDEX IF NOT EXISTS idx_execution_intents_created ON __SCHEMA__.execution_intents (id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_execution_intents_signal_key ON __SCHEMA__.execution_intents (signal_key) WHERE signal_key <> '';

-- 实时策略配置：选择策略并绑定一套回测同源的交易规则/仓位/费用配置。
CREATE TABLE IF NOT EXISTS __SCHEMA__.execution_configs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	strategy_id INTEGER NOT NULL UNIQUE,
	strategy_name TEXT NOT NULL DEFAULT '',
	enabled BOOLEAN NOT NULL DEFAULT FALSE,
	price_mode TEXT NOT NULL DEFAULT 'limit' CHECK (price_mode IN ('limit', 'manual')),
	config TEXT NOT NULL DEFAULT '{}',
	live_params TEXT NOT NULL DEFAULT '{}',
	backtest_run_id INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
ALTER TABLE __SCHEMA__.execution_configs ADD COLUMN IF NOT EXISTS live_params TEXT NOT NULL DEFAULT '{}';

-- 实时持仓账本：成交回执记录实际成交价/数量后按与回测相同的 FIFO、T+1 规则记账。
CREATE TABLE IF NOT EXISTS __SCHEMA__.live_account (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	initial_capital DOUBLE PRECISION NOT NULL DEFAULT 100000,
	cash DOUBLE PRECISION NOT NULL DEFAULT 100000,
	risk_config TEXT NOT NULL DEFAULT '{}',
	fee_config TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
ALTER TABLE __SCHEMA__.live_account ADD COLUMN IF NOT EXISTS risk_config TEXT NOT NULL DEFAULT '{}';
ALTER TABLE __SCHEMA__.live_account ADD COLUMN IF NOT EXISTS fee_config TEXT NOT NULL DEFAULT '';
INSERT INTO __SCHEMA__.live_account (id, initial_capital, cash, updated_at)
VALUES (1, 100000, 100000, '') ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS __SCHEMA__.live_positions (
	code TEXT PRIMARY KEY,
	name TEXT NOT NULL DEFAULT '',
	board TEXT NOT NULL DEFAULT '',
	shares BIGINT NOT NULL DEFAULT 0,
	cost DOUBLE PRECISION NOT NULL DEFAULT 0,
	tranches INTEGER NOT NULL DEFAULT 0,
	entry_date TEXT NOT NULL DEFAULT '',
	entry_index INTEGER NOT NULL DEFAULT 0,
	last_add_index INTEGER NOT NULL DEFAULT -1,
	last_price DOUBLE PRECISION NOT NULL DEFAULT 0,
	prev_sealed BOOLEAN NOT NULL DEFAULT FALSE,
	lots TEXT NOT NULL DEFAULT '[]',
	entry_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
	realized DOUBLE PRECISION NOT NULL DEFAULT 0,
	config_id INTEGER NOT NULL DEFAULT 0,
	peak_price DOUBLE PRECISION NOT NULL DEFAULT 0,
	entry_atr DOUBLE PRECISION NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL DEFAULT ''
);
ALTER TABLE __SCHEMA__.live_positions ADD COLUMN IF NOT EXISTS config_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.live_positions ADD COLUMN IF NOT EXISTS peak_price DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE __SCHEMA__.live_positions ADD COLUMN IF NOT EXISTS entry_atr DOUBLE PRECISION NOT NULL DEFAULT 0;

-- 实时成交流水：每笔人工确认成交一行，账本按流水顺序重放（支持更正/冲正）。
CREATE TABLE IF NOT EXISTS __SCHEMA__.live_trades (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	intent_id INTEGER NOT NULL DEFAULT 0,
	code TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	board TEXT NOT NULL DEFAULT '',
	side TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
	action TEXT NOT NULL DEFAULT '',
	shares BIGINT NOT NULL CHECK (shares >= 0),
	price DOUBLE PRECISION NOT NULL DEFAULT 0,
	amount DOUBLE PRECISION NOT NULL DEFAULT 0,
	fee DOUBLE PRECISION NOT NULL DEFAULT 0,
	realized_pnl DOUBLE PRECISION NOT NULL DEFAULT 0,
	trade_date TEXT NOT NULL DEFAULT '',
	config_id INTEGER NOT NULL DEFAULT 0,
	source TEXT NOT NULL DEFAULT 'manual',
	reversed BOOLEAN NOT NULL DEFAULT FALSE,
	corrected BOOLEAN NOT NULL DEFAULT FALSE,
	note TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS __SCHEMA__.live_cash_flows (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	amount DOUBLE PRECISION NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS __SCHEMA__.live_trade_corrections (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	trade_id INTEGER NOT NULL,
	old_shares BIGINT NOT NULL DEFAULT 0,
	old_price DOUBLE PRECISION NOT NULL DEFAULT 0,
	old_fee DOUBLE PRECISION NOT NULL DEFAULT 0,
	new_shares BIGINT NOT NULL DEFAULT 0,
	new_price DOUBLE PRECISION NOT NULL DEFAULT 0,
	new_fee DOUBLE PRECISION NOT NULL DEFAULT 0,
	reason TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

-- 盘中扫描日志：记录信号、跳过原因与数据质量异常，便于排查。
CREATE TABLE IF NOT EXISTS __SCHEMA__.live_scan_logs (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	scan_at TEXT NOT NULL,
	trading_date TEXT NOT NULL DEFAULT '',
	config_id INTEGER NOT NULL DEFAULT 0,
	strategy_id INTEGER NOT NULL DEFAULT 0,
	code TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL DEFAULT '',
	outcome TEXT NOT NULL DEFAULT '',
	reason TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_live_scan_logs_created ON __SCHEMA__.live_scan_logs (id DESC);

-- 盘中信号确认（ConfirmSeconds）：连续多轮看到同一信号才派发。
CREATE TABLE IF NOT EXISTS __SCHEMA__.live_pending_signals (
	config_id INTEGER NOT NULL,
	trading_date TEXT NOT NULL,
	signal_key TEXT NOT NULL,
	code TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL DEFAULT '',
	first_seen_at TEXT NOT NULL,
	last_seen_at TEXT NOT NULL,
	price DOUBLE PRECISION NOT NULL DEFAULT 0,
	PRIMARY KEY (config_id, trading_date, signal_key)
);

-- 盘中当日风控状态（炸板计数），跨扫描轮次保留。
CREATE TABLE IF NOT EXISTS __SCHEMA__.live_guard_state (
	config_id INTEGER NOT NULL,
	trading_date TEXT NOT NULL,
	day_board_fills INTEGER NOT NULL DEFAULT 0,
	day_board_broken BOOLEAN NOT NULL DEFAULT FALSE,
	updated_at TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (config_id, trading_date)
);
