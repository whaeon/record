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
-- T-99: which numbers the tracking page shows when a manual metric exists.
ALTER TABLE __SCHEMA__.strategies ADD COLUMN IF NOT EXISTS display_source TEXT NOT NULL DEFAULT 'auto';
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
-- T-82: unresolved strategy-text fragments, recorded so the deterministic
-- parser's lexicon can be extended without blocking saves.
CREATE TABLE IF NOT EXISTS __SCHEMA__.strategy_parse_unknowns (
	normalized TEXT PRIMARY KEY,
	fragment TEXT NOT NULL,
	count INTEGER NOT NULL DEFAULT 1,
	first_seen TEXT NOT NULL,
	last_seen TEXT NOT NULL,
	sample_detail TEXT NOT NULL DEFAULT '',
	parser_version INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_parse_unknowns_count ON __SCHEMA__.strategy_parse_unknowns (count DESC, last_seen DESC);
-- T-83: user-maintained parse lexicon and unknown-fragment status.
ALTER TABLE __SCHEMA__.strategy_parse_unknowns ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'new';
CREATE TABLE IF NOT EXISTS __SCHEMA__.strategy_parse_lexicon (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	phrase TEXT NOT NULL,
	normalized TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('synonym', 'clause')),
	mapping TEXT NOT NULL DEFAULT '{}',
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	source TEXT NOT NULL DEFAULT 'user',
	created_at TEXT NOT NULL,
	UNIQUE (normalized, kind)
);
CREATE INDEX IF NOT EXISTS idx_parse_lexicon_kind ON __SCHEMA__.strategy_parse_lexicon (kind, enabled);
-- T-84: per-condition evidence for each pick snapshot.
ALTER TABLE __SCHEMA__.selection_picks ADD COLUMN IF NOT EXISTS evidence TEXT NOT NULL DEFAULT '[]';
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
	created_at TEXT NOT NULL,
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT ''
);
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
	reason TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	FOREIGN KEY (run_id) REFERENCES __SCHEMA__.backtest_runs(id) ON DELETE CASCADE
);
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
	PRIMARY KEY (run_id, date),
	FOREIGN KEY (run_id) REFERENCES __SCHEMA__.backtest_runs(id) ON DELETE CASCADE
);
