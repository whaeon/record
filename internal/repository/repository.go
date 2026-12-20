package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/whaeon/record/internal/model"
)

// encodeParams serializes structured strategy params for storage. An empty
// params value falls back to the JSON defaults so behavior stays deterministic.
func encodeParams(p model.StrategyParams) string {
	b, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// encodeIR serializes the executable condition tree.
func encodeIR(ir model.StrategyIR) string {
	b, err := json.Marshal(ir)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// decodeIR parses a stored IR blob; empty/malformed values return the zero IR
// so callers can fall back to compiling legacy params.
func decodeIR(raw string) model.StrategyIR {
	if raw == "" || raw == "{}" {
		return model.StrategyIR{}
	}
	var ir model.StrategyIR
	if err := json.Unmarshal([]byte(raw), &ir); err != nil {
		return model.StrategyIR{}
	}
	return ir
}

// decodeParams parses a stored params JSON blob; malformed values fall back to
// defaults rather than failing the read.
func decodeParams(raw string) model.StrategyParams {
	if raw == "" || raw == "{}" {
		// Rows created before params existed (or saved empty) inherit the
		// canonical screening defaults.
		return model.DefaultStrategyParams()
	}
	var p model.StrategyParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return model.DefaultStrategyParams()
	}
	return p
}

type StrategyRepository struct {
	db *sql.DB
}

func NewStrategyRepository(db *sql.DB) *StrategyRepository {
	return &StrategyRepository{db: db}
}

func (r *StrategyRepository) Create(ctx context.Context, s *model.Strategy, revision *model.StrategyRevision) error {
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	err = tx.QueryRowContext(ctx,
		`INSERT INTO strategies (name, current_detail, params, ir, is_active, sort_order, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, COALESCE((SELECT MAX(sort_order) FROM strategies), 0) + 1, $6, $7)
		 RETURNING id, sort_order`,
		s.Name, s.CurrentDetail, encodeParams(s.Params), encodeIR(s.IR), s.IsActive, s.CreatedAt, s.UpdatedAt,
	).Scan(&s.ID, &s.SortOrder)
	if err != nil {
		return err
	}
	revision.StrategyID = s.ID

	err = tx.QueryRowContext(ctx,
		`INSERT INTO strategy_revisions (strategy_id, detail, params, ir, note, changed_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 RETURNING id`,
		revision.StrategyID, revision.Detail, encodeParams(revision.Params), encodeIR(revision.IR), revision.Note, revision.ChangedAt,
	).Scan(&revision.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *StrategyRepository) GetByID(ctx context.Context, id int64) (*model.Strategy, error) {
	var s model.Strategy
	var paramsRaw, irRaw string
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT id, name, current_detail, params, ir, is_active, sort_order, created_at, updated_at FROM strategies WHERE id = $1`,
		id,
	).Scan(&s.ID, &s.Name, &s.CurrentDetail, &paramsRaw, &irRaw, &s.IsActive, &s.SortOrder, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Params = decodeParams(paramsRaw)
	s.IR = decodeIR(irRaw)
	return &s, nil
}

func (r *StrategyRepository) GetByName(ctx context.Context, name string) (*model.Strategy, error) {
	var s model.Strategy
	var paramsRaw, irRaw string
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT id, name, current_detail, params, ir, is_active, sort_order, created_at, updated_at FROM strategies WHERE name = $1`,
		name,
	).Scan(&s.ID, &s.Name, &s.CurrentDetail, &paramsRaw, &irRaw, &s.IsActive, &s.SortOrder, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Params = decodeParams(paramsRaw)
	s.IR = decodeIR(irRaw)
	return &s, nil
}

func (r *StrategyRepository) List(ctx context.Context) ([]model.Strategy, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT id, name, current_detail, params, ir, is_active, sort_order, created_at, updated_at FROM strategies ORDER BY sort_order ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.Strategy, 0)
	for rows.Next() {
		var s model.Strategy
		var paramsRaw, irRaw string
		if err := rows.Scan(&s.ID, &s.Name, &s.CurrentDetail, &paramsRaw, &irRaw, &s.IsActive, &s.SortOrder, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.Params = decodeParams(paramsRaw)
		s.IR = decodeIR(irRaw)
		list = append(list, s)
	}
	return list, rows.Err()
}

// RawStrategyParams returns each strategy's stored params JSON keyed by id.
// The decoded model maps "{}" to the canonical defaults, which loses the
// "never saved" marker the IR repair relies on.
func (r *StrategyRepository) RawStrategyParams(ctx context.Context) (map[int64]string, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx, `SELECT id, COALESCE(params,'') FROM strategies`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]string, 16)
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		out[id] = raw
	}
	return out, rows.Err()
}

func (r *StrategyRepository) Update(ctx context.Context, s *model.Strategy, revision *model.StrategyRevision) error {
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx,
		`UPDATE strategies SET name = $1, current_detail = $2, params = $3, ir = $4, is_active = $5, sort_order = $6, updated_at = $7 WHERE id = $8`,
		s.Name, s.CurrentDetail, encodeParams(s.Params), encodeIR(s.IR), s.IsActive, s.SortOrder, s.UpdatedAt, s.ID,
	)
	if err != nil {
		return err
	}
	if revision != nil {
		err = tx.QueryRowContext(ctx,
			`INSERT INTO strategy_revisions (strategy_id, detail, params, ir, note, changed_at)
			 VALUES ($1, $2, $3, $4, $5, $6)
			 RETURNING id`,
			revision.StrategyID, revision.Detail, encodeParams(revision.Params), encodeIR(revision.IR), revision.Note, revision.ChangedAt,
		).Scan(&revision.ID)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *StrategyRepository) Reorder(ctx context.Context, ids []int64) error {
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for i, id := range ids {
		res, err := tx.ExecContext(ctx, `UPDATE strategies SET sort_order = $1 WHERE id = $2`, i+1, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("strategy %d not updated", id)
		}
	}
	return tx.Commit()
}

func (r *StrategyRepository) Delete(ctx context.Context, id int64) error {
	_, err := q(ctx, r.db).ExecContext(ctx, `DELETE FROM strategies WHERE id = $1`, id)
	return err
}

func (r *StrategyRepository) CountMetrics(ctx context.Context, strategyID int64) (int, error) {
	var n int
	err := q(ctx, r.db).QueryRowContext(ctx, `SELECT COUNT(*) FROM strategy_metrics WHERE strategy_id = $1`, strategyID).Scan(&n)
	return n, err
}

func (r *StrategyRepository) CountRevisions(ctx context.Context, strategyID int64) (int, error) {
	var n int
	err := q(ctx, r.db).QueryRowContext(ctx, `SELECT COUNT(*) FROM strategy_revisions WHERE strategy_id = $1`, strategyID).Scan(&n)
	return n, err
}

func (r *StrategyRepository) GetRevision(ctx context.Context, id int64) (*model.StrategyRevision, error) {
	var rev model.StrategyRevision
	var paramsRaw, irRaw string
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT id, strategy_id, detail, params, ir, note, changed_at
		 FROM strategy_revisions WHERE id = $1`, id,
	).Scan(&rev.ID, &rev.StrategyID, &rev.Detail, &paramsRaw, &irRaw, &rev.Note, &rev.ChangedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rev.Params = decodeParams(paramsRaw)
	rev.IR = decodeIR(irRaw)
	return &rev, nil
}

func (r *StrategyRepository) LatestRevisionID(ctx context.Context, strategyID int64) (int64, error) {
	var id int64
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) FROM strategy_revisions WHERE strategy_id = $1`, strategyID).Scan(&id)
	return id, err
}

func (r *StrategyRepository) ListRevisions(ctx context.Context, strategyID int64) ([]model.StrategyRevision, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT id, strategy_id, detail, params, ir, note, changed_at
		 FROM strategy_revisions WHERE strategy_id = $1
		 ORDER BY changed_at DESC, id DESC`,
		strategyID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.StrategyRevision, 0)
	for rows.Next() {
		var rev model.StrategyRevision
		var paramsRaw, irRaw string
		if err := rows.Scan(&rev.ID, &rev.StrategyID, &rev.Detail, &paramsRaw, &irRaw, &rev.Note, &rev.ChangedAt); err != nil {
			return nil, err
		}
		rev.Params = decodeParams(paramsRaw)
		rev.IR = decodeIR(irRaw)
		list = append(list, rev)
	}
	return list, rows.Err()
}

type MetricRepository struct {
	db *sql.DB
}

func NewMetricRepository(db *sql.DB) *MetricRepository {
	return &MetricRepository{db: db}
}

const metricSelect = `SELECT m.id, m.date, m.strategy_id, s.name, m.total_picks, m.limit_up_count, m.failed_limit_count, m.source, COALESCE(m.provenance,''),
	m.auto_total_picks, m.auto_limit_up_count, m.auto_failed_limit_count, COALESCE(m.corrected_at,'')
	FROM strategy_metrics m JOIN strategies s ON s.id = m.strategy_id`

func scanMetric(scanner interface {
	Scan(dest ...any) error
}) (model.StrategyMetric, error) {
	var m model.StrategyMetric
	var autoTotal, autoLimit, autoFailed sql.NullInt64
	err := scanner.Scan(&m.ID, &m.Date, &m.StrategyID, &m.StrategyName, &m.TotalPicks, &m.LimitUpCount, &m.FailedLimitCount, &m.Source, &m.Provenance,
		&autoTotal, &autoLimit, &autoFailed, &m.CorrectedAt)
	if autoTotal.Valid {
		v := int(autoTotal.Int64)
		m.AutoTotalPicks = &v
	}
	if autoLimit.Valid {
		v := int(autoLimit.Int64)
		m.AutoLimitUpCount = &v
	}
	if autoFailed.Valid {
		v := int(autoFailed.Int64)
		m.AutoFailedLimitCount = &v
	}
	return m, err
}

func (r *MetricRepository) Create(ctx context.Context, m *model.StrategyMetric) error {
	err := q(ctx, r.db).QueryRowContext(ctx,
		`INSERT INTO strategy_metrics (date, strategy_id, total_picks, limit_up_count, failed_limit_count)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id`,
		m.Date, m.StrategyID, m.TotalPicks, m.LimitUpCount, m.FailedLimitCount,
	).Scan(&m.ID)
	if err != nil {
		return err
	}
	return r.fillName(ctx, m)
}

func (r *MetricRepository) fillName(ctx context.Context, m *model.StrategyMetric) error {
	full, err := r.GetByID(ctx, m.ID)
	if err != nil || full == nil {
		return err
	}
	*m = *full
	return nil
}

func (r *MetricRepository) GetByID(ctx context.Context, id int64) (*model.StrategyMetric, error) {
	row := q(ctx, r.db).QueryRowContext(ctx, metricSelect+` WHERE m.id = $1`, id)
	m, err := scanMetric(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *MetricRepository) GetByDateAndStrategy(ctx context.Context, date string, strategyID int64) (*model.StrategyMetric, error) {
	row := q(ctx, r.db).QueryRowContext(ctx, metricSelect+` WHERE m.date = $1 AND m.strategy_id = $2`, date, strategyID)
	m, err := scanMetric(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *MetricRepository) Update(ctx context.Context, m *model.StrategyMetric) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE strategy_metrics
		 SET date = $1, strategy_id = $2, total_picks = $3, limit_up_count = $4, failed_limit_count = $5,
		     source = $6, provenance = $7,
		     auto_total_picks = $8, auto_limit_up_count = $9, auto_failed_limit_count = $10,
		     corrected_at = $11
		 WHERE id = $12`,
		m.Date, m.StrategyID, m.TotalPicks, m.LimitUpCount, m.FailedLimitCount,
		m.Source, m.Provenance,
		nullableInt(m.AutoTotalPicks), nullableInt(m.AutoLimitUpCount), nullableInt(m.AutoFailedLimitCount),
		m.CorrectedAt, m.ID,
	)
	if err != nil {
		return err
	}
	return r.fillName(ctx, m)
}

func nullableInt(v *int) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*v), Valid: true}
}

func (r *MetricRepository) List(ctx context.Context, from, to string, strategyID int64, source string) ([]model.StrategyMetric, error) {
	query := metricSelect + ` WHERE TRUE`
	args := make([]any, 0, 3)
	if from != "" {
		args = append(args, from)
		query += fmt.Sprintf(` AND m.date >= $%d`, len(args))
	}
	if to != "" {
		args = append(args, to)
		query += fmt.Sprintf(` AND m.date <= $%d`, len(args))
	}
	if strategyID > 0 {
		args = append(args, strategyID)
		query += fmt.Sprintf(` AND m.strategy_id = $%d`, len(args))
	}
	if source == "auto" {
		// A manual row may coexist with automatic calculations. When the
		// automatic columns have been recorded (backfill/scheduled/manual
		// recompute), expose that effective auto result under source=auto without
		// overwriting the manual row's own numbers.
		query += ` AND (m.source = 'auto' OR (m.source = 'manual' AND m.auto_total_picks IS NOT NULL AND m.auto_limit_up_count IS NOT NULL AND m.auto_failed_limit_count IS NOT NULL))`
	} else if source != "" {
		args = append(args, source)
		query += fmt.Sprintf(` AND m.source = $%d`, len(args))
	}
	query += ` ORDER BY m.date ASC, s.name ASC`

	rows, err := q(ctx, r.db).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.StrategyMetric, 0)
	for rows.Next() {
		m, err := scanMetric(rows)
		if err != nil {
			return nil, err
		}
		if source == "auto" && m.Source == "manual" {
			if m.AutoTotalPicks == nil || m.AutoLimitUpCount == nil || m.AutoFailedLimitCount == nil {
				return nil, fmt.Errorf("manual metric %d has incomplete auto values", m.ID)
			}
			m.TotalPicks = *m.AutoTotalPicks
			m.LimitUpCount = *m.AutoLimitUpCount
			m.FailedLimitCount = *m.AutoFailedLimitCount
			m.Source = "auto"
			m.CorrectedAt = ""
			m.AutoTotalPicks = nil
			m.AutoLimitUpCount = nil
			m.AutoFailedLimitCount = nil
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

func (r *MetricRepository) ListAggregatedByDate(ctx context.Context, from, to, source string) ([]model.StrategyMetric, error) {
	totalExpr := "SUM(m.total_picks)"
	limitExpr := "SUM(m.limit_up_count)"
	failedExpr := "SUM(m.failed_limit_count)"
	sourceExpr := "CASE WHEN BOOL_OR(m.source = 'auto') THEN 'auto' ELSE 'manual' END"
	where := " WHERE TRUE"
	switch source {
	case "auto":
		totalExpr = "SUM(CASE WHEN m.source = 'manual' THEN COALESCE(m.auto_total_picks, 0) ELSE m.total_picks END)"
		limitExpr = "SUM(CASE WHEN m.source = 'manual' THEN COALESCE(m.auto_limit_up_count, 0) ELSE m.limit_up_count END)"
		failedExpr = "SUM(CASE WHEN m.source = 'manual' THEN COALESCE(m.auto_failed_limit_count, 0) ELSE m.failed_limit_count END)"
		sourceExpr = "'auto'"
		where += " AND (m.source = 'auto' OR (m.source = 'manual' AND m.auto_total_picks IS NOT NULL AND m.auto_limit_up_count IS NOT NULL AND m.auto_failed_limit_count IS NOT NULL))"
	case "manual":
		sourceExpr = "'manual'"
		where += " AND m.source = 'manual'"
	}
	query := `SELECT m.date, ` + totalExpr + `, ` + limitExpr + `, ` + failedExpr + `, ` + sourceExpr + `
		FROM strategy_metrics m` + where
	args := make([]any, 0, 2)
	if from != "" {
		args = append(args, from)
		query += fmt.Sprintf(` AND m.date >= $%d`, len(args))
	}
	if to != "" {
		args = append(args, to)
		query += fmt.Sprintf(` AND m.date <= $%d`, len(args))
	}
	query += ` GROUP BY m.date ORDER BY m.date ASC`

	rows, err := q(ctx, r.db).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.StrategyMetric, 0)
	for rows.Next() {
		var m model.StrategyMetric
		if err := rows.Scan(&m.Date, &m.TotalPicks, &m.LimitUpCount, &m.FailedLimitCount, &m.Source); err != nil {
			return nil, err
		}
		m.StrategyName = "全部策略"
		list = append(list, m)
	}
	return list, rows.Err()
}

func (r *MetricRepository) ListDates(ctx context.Context) ([]string, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx, `SELECT DISTINCT date FROM strategy_metrics ORDER BY date ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	dates := make([]string, 0)
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		dates = append(dates, d)
	}
	return dates, rows.Err()
}

type NoteRepository struct {
	db *sql.DB
}

func NewNoteRepository(db *sql.DB) *NoteRepository {
	return &NoteRepository{db: db}
}

func (r *NoteRepository) List(ctx context.Context) ([]model.ReviewNote, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT id, date, content, updated_at FROM review_notes ORDER BY date DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.ReviewNote, 0)
	for rows.Next() {
		var n model.ReviewNote
		if err := rows.Scan(&n.ID, &n.Date, &n.Content, &n.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, n)
	}
	return list, rows.Err()
}

func (r *NoteRepository) GetByDate(ctx context.Context, date string) (*model.ReviewNote, error) {
	var n model.ReviewNote
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT id, date, content, updated_at FROM review_notes WHERE date = $1`,
		date,
	).Scan(&n.ID, &n.Date, &n.Content, &n.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (r *NoteRepository) Upsert(ctx context.Context, date, content, updatedAt string) (*model.ReviewNote, error) {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`INSERT INTO review_notes (date, content, updated_at)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (date) DO UPDATE SET content = EXCLUDED.content, updated_at = EXCLUDED.updated_at`,
		date, content, updatedAt,
	)
	if err != nil {
		return nil, err
	}
	return r.GetByDate(ctx, date)
}

// LatestRevisionID returns the newest strategy revision id, or 0 when the
// strategy has never been revised. Picks store it so a snapshot can be traced
// back to the params that produced it.
func (r *MetricRepository) LatestRevisionID(ctx context.Context, strategyID int64) (int64, error) {
	var id int64
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) FROM strategy_revisions WHERE strategy_id = $1`,
		strategyID).Scan(&id)
	return id, err
}

// irHashFromRaw fingerprints a stored IR JSON blob. Empty/zero IR values
// return "" so legacy rows without a real IR are treated as unknown versions.
func irHashFromRaw(raw string) string {
	if raw == "" || raw == "{}" {
		return ""
	}
	ir := decodeIR(raw)
	if ir.Version == 0 && ir.Logic == "" && len(ir.Conditions) == 0 {
		return ""
	}
	return model.IRFingerprint(ir)
}

// snapshotVersionStale reports whether a stored snapshot version differs from
// the strategy's latest revision/IR. Unknown metadata is always stale: it is
// safer to recompute a day than to silently reuse an unverified hit pool.
func snapshotVersionStale(snapshotRevisionID int64, snapshotHash string, latestRevisionID int64, latestHash string) bool {
	if snapshotHash == "" || latestHash == "" {
		return true
	}
	return snapshotRevisionID != latestRevisionID || snapshotHash != latestHash
}

// ReplacePicks rewrites one strategy/date snapshot. Picks from other dates are
// never touched; rerunning a date is idempotent and clears stale codes.
func (r *MetricRepository) ReplacePicks(
	ctx context.Context,
	date string,
	strategyID int64,
	revisionID int64,
	irHash string,
	paramsJSON string,
	irJSON string,
	irVersion int,
	picks []model.Pick,
	now string,
) error {
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM selection_picks WHERE strategy_id = $1 AND date = $2`,
		strategyID, date); err != nil {
		return err
	}
	for _, p := range picks {
		evidence, eerr := json.Marshal(p.Evidence)
		if eerr != nil {
			return eerr
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO selection_picks
			 (date, strategy_id, code, name, board, close, pct_chg, amplitude,
			  free_float_mktcap, consecutive_count, is_limit_up, is_failed_limit,
			  strategy_revision_id, params, ir, ir_version, ir_hash, evidence, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			date, strategyID, p.Code, p.Name, p.Board, p.Close, p.PctChg, p.Amplitude,
			p.FreeFloatMktcap, p.ConsecutiveCount, p.IsLimitUp, p.IsFailedLimit,
			revisionID, paramsJSON, irJSON, irVersion, irHash, string(evidence), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReplaceFunnel stores one strategy/date's cumulative condition counts. It is
// written for every screened day (including zero-hit days) and carries the same
// revision/hash metadata as the day's picks.
func (r *MetricRepository) ReplaceFunnel(
	ctx context.Context,
	date string,
	strategyID int64,
	revisionID int64,
	irHash string,
	funnelJSON string,
	irVersion int,
	now string,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`INSERT INTO selection_funnels
		   (date, strategy_id, strategy_revision_id, ir_hash, funnel, ir_version, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (date, strategy_id) DO UPDATE SET
		   strategy_revision_id = EXCLUDED.strategy_revision_id,
		   ir_hash = EXCLUDED.ir_hash,
		   funnel = EXCLUDED.funnel,
		   ir_version = EXCLUDED.ir_version,
		   created_at = EXCLUDED.created_at`,
		date, strategyID, revisionID, irHash, funnelJSON, irVersion, now)
	return err
}

// latestSnapshotVersion returns the strategy's latest revision id and the
// normalized fingerprint of its current IR.
func (r *MetricRepository) latestSnapshotVersion(ctx context.Context, strategyID int64) (int64, string, error) {
	var latestRev int64
	var currentIRRaw string
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) FROM strategy_revisions WHERE strategy_id = $1`,
		strategyID).Scan(&latestRev); err != nil {
		return 0, "", err
	}
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(ir, '') FROM strategies WHERE id = $1`, strategyID).Scan(&currentIRRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return latestRev, "", nil
		}
		return 0, "", err
	}
	return latestRev, irHashFromRaw(currentIRRaw), nil
}

// Picks returns one strategy/date snapshot plus its aggregate counts. The
// strategy name is resolved even when the snapshot is empty.
func (r *MetricRepository) Picks(ctx context.Context, strategyID int64, date string) (model.SelectionPickList, error) {
	out := model.SelectionPickList{
		Date:       date,
		StrategyID: strategyID,
		Picks:      []model.SelectionPick{},
	}
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT name FROM strategies WHERE id = $1`, strategyID).Scan(&out.StrategyName); err != nil {
		return out, err
	}
	latestRev, latestHash, err := r.latestSnapshotVersion(ctx, strategyID)
	if err != nil {
		return out, err
	}
	out.LatestRevisionID = latestRev
	// Attach the same day's metric so the UI can flag manual overrides whose
	// total intentionally differs from the engine snapshot.
	var metricTotal int
	var metricSource string
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT total_picks, source FROM strategy_metrics
		 WHERE date = $2 AND strategy_id = $1`, strategyID, date,
	).Scan(&metricTotal, &metricSource); err == nil {
		out.MetricTotal = metricTotal
		out.MetricSource = metricSource
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT date, strategy_id, code, name, board, close, pct_chg, amplitude,
		        free_float_mktcap, consecutive_count, is_limit_up, is_failed_limit,
		        strategy_revision_id, ir_hash, created_at, params, ir, evidence
		 FROM selection_picks
		 WHERE strategy_id = $1 AND date = $2
		 ORDER BY pct_chg DESC, code ASC`, strategyID, date)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	paramsRaw := ""
	irRaw := ""
	pickHash := ""
	revisionID := int64(0)
	pickCreatedAt := ""
	for rows.Next() {
		var p model.SelectionPick
		var params, ir, evidence, pickIRHash string
		if err := rows.Scan(&p.Date, &p.StrategyID, &p.Code, &p.Name, &p.Board,
			&p.Close, &p.PctChg, &p.Amplitude, &p.FreeFloatMktcap,
			&p.ConsecutiveCount, &p.IsLimitUp, &p.IsFailedLimit,
			&p.StrategyRevisionID, &pickIRHash, &p.CreatedAt, &params, &ir, &evidence); err != nil {
			return out, err
		}
		if paramsRaw == "" {
			paramsRaw = params
			irRaw = ir
			pickHash = pickIRHash
			revisionID = p.StrategyRevisionID
			pickCreatedAt = p.CreatedAt
		}
		p.Evidence = []model.ConditionResult{}
		if evidence != "" {
			_ = json.Unmarshal([]byte(evidence), &p.Evidence)
		}
		out.Picks = append(out.Picks, p)
		if p.IsLimitUp {
			out.LimitUp++
		}
		if p.IsFailedLimit {
			out.FailedLimit++
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Total = len(out.Picks)
	out.Params = decodeParams(paramsRaw)
	out.IR = decodeIR(irRaw)

	// The funnel row establishes that a day was screened even when it had zero
	// picks, and carries the authoritative snapshot version metadata.
	out.Funnel = []model.FunnelStep{}
	var funnelRaw string
	var funnelRev int64
	var funnelHash, funnelCreated string
	hasFunnel := true
	if err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT COALESCE(funnel, ''), strategy_revision_id, COALESCE(ir_hash, ''), created_at
		 FROM selection_funnels WHERE strategy_id = $1 AND date = $2`,
		strategyID, date).Scan(&funnelRaw, &funnelRev, &funnelHash, &funnelCreated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			hasFunnel = false
		} else {
			return out, err
		}
	}
	if funnelRaw != "" {
		_ = json.Unmarshal([]byte(funnelRaw), &out.Funnel)
	}
	snapshotRev := funnelRev
	snapshotHash := funnelHash
	snapshotAt := funnelCreated
	if !hasFunnel || snapshotRev == 0 {
		if len(out.Picks) > 0 && (snapshotRev == 0 || !hasFunnel) {
			snapshotRev = revisionID
		}
	}
	if !hasFunnel {
		snapshotAt = pickCreatedAt
	}
	if snapshotHash == "" {
		if pickHash != "" {
			snapshotHash = pickHash
		} else if len(out.Picks) > 0 {
			snapshotHash = irHashFromRaw(irRaw)
		}
	}
	if snapshotAt == "" {
		snapshotAt = pickCreatedAt
	}
	out.StrategyRevisionID = snapshotRev
	out.IRHash = snapshotHash
	out.SnapshotAt = snapshotAt
	out.HasSnapshot = hasFunnel || len(out.Picks) > 0
	out.Stale = out.HasSnapshot && snapshotVersionStale(snapshotRev, snapshotHash, latestRev, latestHash)

	// Snapshot-time detail/params/IR: for zero-hit snapshots there are no pick
	// rows, so resolve them from the snapshot revision metadata.
	if snapshotRev > 0 {
		var detail, revParams, revIR string
		if err := q(ctx, r.db).QueryRowContext(ctx,
			`SELECT detail, params, COALESCE(ir, '')
			 FROM strategy_revisions WHERE id = $1 AND strategy_id = $2`,
			snapshotRev, strategyID).Scan(&detail, &revParams, &revIR); err == nil {
			if out.Detail == "" {
				out.Detail = detail
			}
			if len(out.Picks) == 0 {
				out.Params = decodeParams(revParams)
				if len(out.IR.Conditions) == 0 {
					out.IR = decodeIR(revIR)
				}
			}
		}
	}
	return out, nil
}

// PickDays lists dates that have picks for a strategy, newest first, with
// per-day counts for the history navigator.
// HasPicksForDate reports whether any strategy already has a pick snapshot for
// the date. The screening catch-up uses it to avoid recomputing days that are
// already recorded.
func (r *MetricRepository) HasPicksForDate(ctx context.Context, date string) (bool, error) {
	var exists bool
	err := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM selection_picks WHERE date = $1)`, date).Scan(&exists)
	return exists, err
}

func (r *MetricRepository) PickDays(ctx context.Context, strategyID int64, from, to string) ([]model.SelectionPickDay, error) {
	latestRev, latestHash, err := r.latestSnapshotVersion(ctx, strategyID)
	if err != nil {
		return nil, err
	}
	// A snapshot exists for a strategy/date when either its funnel row (written
	// for every screened day, including zero-pick days) or pick rows exist.
	// Starting from the union keeps zero-hit snapshots visible as 0 instead of
	// "not computed", which is how a history backfill used to look missing.
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`WITH days AS (
		   SELECT date FROM selection_funnels
		    WHERE strategy_id = $1
		      AND ($2 = '' OR date >= $2)
		      AND ($3 = '' OR date <= $3)
		   UNION
		   SELECT date FROM selection_picks
		    WHERE strategy_id = $1
		      AND ($2 = '' OR date >= $2)
		      AND ($3 = '' OR date <= $3)
		 ), counts AS (
		   SELECT date, COUNT(*) AS total, COUNT(*) FILTER (WHERE is_limit_up) AS limit_up
		   FROM selection_picks
		   WHERE strategy_id = $1
		   GROUP BY date
		 ), funnels AS (
		   SELECT date, strategy_revision_id, ir_hash, created_at
		   FROM selection_funnels WHERE strategy_id = $1
		 ), pickmeta AS (
		   SELECT date, MAX(strategy_revision_id) AS rev, MAX(ir_hash) AS hash,
		          MAX(created_at) AS created
		   FROM selection_picks WHERE strategy_id = $1 GROUP BY date
		 )
		 SELECT d.date, COALESCE(c.total, 0)::int, COALESCE(c.limit_up, 0)::int,
		        COALESCE(NULLIF(f.strategy_revision_id, 0), pm.rev, 0)::bigint,
		        COALESCE(NULLIF(f.ir_hash, ''), NULLIF(pm.hash, ''), ''),
		        COALESCE(NULLIF(f.created_at, ''), NULLIF(pm.created, ''), '')
		 FROM days d
		 LEFT JOIN counts c ON c.date = d.date
		 LEFT JOIN funnels f ON f.date = d.date
		 LEFT JOIN pickmeta pm ON pm.date = d.date
		 ORDER BY d.date DESC
		 LIMIT 200`, strategyID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []model.SelectionPickDay{}
	for rows.Next() {
		var d model.SelectionPickDay
		if err := rows.Scan(&d.Date, &d.Total, &d.LimitUp,
			&d.StrategyRevisionID, &d.IRHash, &d.SnapshotAt); err != nil {
			return nil, err
		}
		d.LatestRevisionID = latestRev
		d.Stale = snapshotVersionStale(d.StrategyRevisionID, d.IRHash, latestRev, latestHash)
		list = append(list, d)
	}
	return list, rows.Err()
}
