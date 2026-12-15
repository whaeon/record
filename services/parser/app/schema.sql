-- parser schema DDL. __SCHEMA__ is replaced by a validated schema name.
-- All statements are idempotent; run on every startup.

CREATE TABLE IF NOT EXISTS __SCHEMA__.grammar_versions (
	id INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	version INTEGER NOT NULL UNIQUE,
	status TEXT NOT NULL CHECK (status IN ('draft', 'active', 'archived')),
	definition TEXT NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	published_at TEXT NOT NULL DEFAULT ''
);
-- At most one active grammar version.
CREATE UNIQUE INDEX IF NOT EXISTS idx_grammar_versions_single_active
	ON __SCHEMA__.grammar_versions ((status)) WHERE status = 'active';

CREATE TABLE IF NOT EXISTS __SCHEMA__.parse_unknowns (
	normalized TEXT PRIMARY KEY,
	fragment TEXT NOT NULL,
	count INTEGER NOT NULL DEFAULT 0,
	first_seen TEXT NOT NULL,
	last_seen TEXT NOT NULL,
	first_grammar_version INTEGER NOT NULL DEFAULT 0,
	last_grammar_version INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'ignored')),
	resolved_version INTEGER
);
CREATE INDEX IF NOT EXISTS idx_parse_unknowns_status_count
	ON __SCHEMA__.parse_unknowns (status, count DESC);
CREATE INDEX IF NOT EXISTS idx_parse_unknowns_last_seen
	ON __SCHEMA__.parse_unknowns (last_seen DESC);

CREATE TABLE IF NOT EXISTS __SCHEMA__.parse_unknown_samples (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	normalized TEXT NOT NULL REFERENCES __SCHEMA__.parse_unknowns(normalized) ON DELETE CASCADE,
	sample_text TEXT NOT NULL,
	grammar_version INTEGER NOT NULL DEFAULT 0,
	seen_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_parse_unknown_samples_normalized
	ON __SCHEMA__.parse_unknown_samples (normalized, seen_at DESC);
