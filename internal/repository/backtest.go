package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/whaeon/record/internal/model"
)

// BacktestRepository persists optional strategy backtests. All tables live in
// the user schema and are completely separate from strategy_metrics.
type BacktestRepository struct {
	db *sql.DB
}

func NewBacktestRepository(db *sql.DB) *BacktestRepository {
	return &BacktestRepository{db: db}
}

const backtestRunColumns = `id, strategy_id, strategy_name, revision_id, from_date, to_date,
	status, config, ir, summary, data_versions, progress_done, progress_total,
	current_step, error, starred, parent_run_id, variant_kind, created_at, started_at, finished_at`

func decodeJSONMap(raw string) map[string]any {
	out := map[string]any{}
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func encodeJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func scanBacktestRun(scanner interface {
	Scan(dest ...any) error
}) (*model.BacktestRun, error) {
	var r model.BacktestRun
	var configRaw, irRaw, summaryRaw, dataRaw string
	err := scanner.Scan(
		&r.ID, &r.StrategyID, &r.StrategyName, &r.RevisionID, &r.From, &r.To,
		&r.Status, &configRaw, &irRaw, &summaryRaw, &dataRaw,
		&r.ProgressDone, &r.ProgressTotal, &r.CurrentStep, &r.Error, &r.Starred,
		&r.ParentRunID, &r.VariantKind, &r.CreatedAt, &r.StartedAt, &r.FinishedAt,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(configRaw), &r.Config)
	_ = json.Unmarshal([]byte(irRaw), &r.IR)
	_ = json.Unmarshal([]byte(summaryRaw), &r.Summary)
	r.DataVersions = decodeJSONMap(dataRaw)
	if r.Summary.Skipped == nil {
		r.Summary.Skipped = map[string]int{}
	}
	return &r, nil
}

func (r *BacktestRepository) Create(ctx context.Context, run *model.BacktestRun) error {
	return q(ctx, r.db).QueryRowContext(ctx,
		`INSERT INTO backtest_runs
		 (strategy_id, strategy_name, revision_id, from_date, to_date, status, config, ir,
		  summary, data_versions, progress_done, progress_total, current_step, error,
		  parent_run_id, variant_kind, created_at, started_at, finished_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		 RETURNING id`,
		run.StrategyID, run.StrategyName, run.RevisionID, run.From, run.To, run.Status,
		encodeJSON(run.Config), encodeJSON(run.IR), encodeJSON(run.Summary),
		encodeJSON(run.DataVersions), run.ProgressDone, run.ProgressTotal,
		run.CurrentStep, run.Error, run.ParentRunID, run.VariantKind,
		run.CreatedAt, run.StartedAt, run.FinishedAt,
	).Scan(&run.ID)
}

func (r *BacktestRepository) Get(ctx context.Context, id int64) (*model.BacktestRun, error) {
	row := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+backtestRunColumns+` FROM backtest_runs WHERE id = $1`, id)
	run, err := scanBacktestRun(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return run, err
}

func (r *BacktestRepository) List(ctx context.Context, limit int) ([]model.BacktestRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT `+backtestRunColumns+` FROM backtest_runs
		 WHERE variant_kind <> 'walk_forward_internal'
		 ORDER BY starred DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.BacktestRun, 0, limit)
	for rows.Next() {
		run, serr := scanBacktestRun(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *run)
	}
	return out, rows.Err()
}

func (r *BacktestRepository) Variants(ctx context.Context, parentID int64) ([]model.BacktestRun, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT `+backtestRunColumns+` FROM backtest_runs
		 WHERE parent_run_id = $1 AND variant_kind <> 'walk_forward_internal'
		 ORDER BY id ASC`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.BacktestRun, 0, 4)
	for rows.Next() {
		run, serr := scanBacktestRun(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *run)
	}
	return out, rows.Err()
}

func (r *BacktestRepository) Active(ctx context.Context) (*model.BacktestRun, error) {
	row := q(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+backtestRunColumns+` FROM backtest_runs
		 WHERE status IN ('pending','running') ORDER BY id ASC LIMIT 1`)
	run, err := scanBacktestRun(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return run, err
}

func (r *BacktestRepository) MarkRunning(ctx context.Context, id int64, at string) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs SET status='running', started_at=$2 WHERE id=$1 AND status='pending'`,
		id, at)
	return err
}

func (r *BacktestRepository) UpdateDataVersions(ctx context.Context, id int64, versions map[string]any) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs SET data_versions=$2 WHERE id=$1`, id, encodeJSON(versions))
	return err
}

func (r *BacktestRepository) UpdateProgress(ctx context.Context, id int64, done, total int, step string) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs SET progress_done=$2, progress_total=$3, current_step=$4 WHERE id=$1`,
		id, done, total, step)
	return err
}

func (r *BacktestRepository) Finalize(
	ctx context.Context, id int64, status string, summary model.BacktestSummary,
	errorText, at string, done, total int,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs
		 SET status=$2, summary=$3, error=$4, finished_at=$5, progress_done=$6, progress_total=$7
		 WHERE id=$1`,
		id, status, encodeJSON(summary), errorText, at, done, total)
	return err
}

// FinalizePreserveProgress writes a terminal status without overwriting the
// last reported progress/current_step. Failure paths use it so a timeout keeps
// the day it was working on visible instead of resetting the UI to 0/0.
func (r *BacktestRepository) FinalizePreserveProgress(
	ctx context.Context, id int64, status string, summary model.BacktestSummary,
	errorText, at string,
) error {
	_, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs
		 SET status=$2, summary=$3, error=$4, finished_at=$5
		 WHERE id=$1`,
		id, status, encodeJSON(summary), errorText, at)
	return err
}

func (r *BacktestRepository) Cancel(ctx context.Context, id int64, at string) (bool, error) {
	res, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs SET status='cancelled', finished_at=$2
		 WHERE id=$1 AND status IN ('pending','running')`, id, at)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *BacktestRepository) SetStarred(ctx context.Context, id int64, starred bool) (bool, error) {
	res, err := q(ctx, r.db).ExecContext(ctx,
		`UPDATE backtest_runs SET starred=$2 WHERE id=$1`, id, starred)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *BacktestRepository) Delete(ctx context.Context, id int64) (bool, error) {
	res, err := q(ctx, r.db).ExecContext(ctx, `DELETE FROM backtest_runs WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *BacktestRepository) InsertOrders(ctx context.Context, orders []model.BacktestOrder) error {
	if len(orders) == 0 {
		return nil
	}
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, o := range orders {
		var fft any
		if o.FreeFloatTurnover != nil {
			fft = *o.FreeFloatTurnover
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO backtest_orders
			 (run_id, date, code, name, side, tranche, price, shares, amount, fee, pnl, minute, free_float_turnover,
			  planned_shares, unfilled_shares, unfilled_reason, slippage_cost, reason, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			o.RunID, o.Date, o.Code, o.Name, o.Side, o.Tranche, o.Price, o.Shares,
			o.Amount, o.Fee, o.PnL, o.Minute, fft,
			o.PlannedShares, o.UnfilledShares, o.UnfilledReason, o.SlippageCost, o.Reason, o.CreatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *BacktestRepository) InsertDaily(ctx context.Context, days []model.BacktestDaily) error {
	if len(days) == 0 {
		return nil
	}
	tx, err := beginTx(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range days {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO backtest_daily
			 (run_id, date, equity, cash, market_value, positions, signals, buys, adds, sells, drawdown, skips,
			  benchmark_equity, benchmark_return, excess_return)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			 ON CONFLICT (run_id, date) DO UPDATE SET
			   equity=EXCLUDED.equity, cash=EXCLUDED.cash, market_value=EXCLUDED.market_value,
			   positions=EXCLUDED.positions, signals=EXCLUDED.signals, buys=EXCLUDED.buys,
			   adds=EXCLUDED.adds, sells=EXCLUDED.sells, drawdown=EXCLUDED.drawdown, skips=EXCLUDED.skips,
			   benchmark_equity=EXCLUDED.benchmark_equity, benchmark_return=EXCLUDED.benchmark_return,
			   excess_return=EXCLUDED.excess_return`,
			d.RunID, d.Date, d.Equity, d.Cash, d.MarketValue, d.Positions,
			d.Signals, d.Buys, d.Adds, d.Sells, d.Drawdown, encodeJSON(d.Skips),
			d.BenchmarkEquity, d.BenchmarkReturn, d.ExcessReturn,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *BacktestRepository) Orders(ctx context.Context, runID int64) ([]model.BacktestOrder, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT id, run_id, date, code, name, side, tranche, price, shares, amount, fee, pnl, minute, free_float_turnover,
		        planned_shares, unfilled_shares, unfilled_reason, slippage_cost, reason, created_at
		 FROM backtest_orders WHERE run_id=$1 ORDER BY date ASC, id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.BacktestOrder, 0, 64)
	for rows.Next() {
		var o model.BacktestOrder
		var fft sql.NullFloat64
		if err := rows.Scan(&o.ID, &o.RunID, &o.Date, &o.Code, &o.Name, &o.Side,
			&o.Tranche, &o.Price, &o.Shares, &o.Amount, &o.Fee, &o.PnL, &o.Minute, &fft,
			&o.PlannedShares, &o.UnfilledShares, &o.UnfilledReason, &o.SlippageCost, &o.Reason, &o.CreatedAt); err != nil {
			return nil, err
		}
		if fft.Valid {
			v := fft.Float64
			o.FreeFloatTurnover = &v
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (r *BacktestRepository) Daily(ctx context.Context, runID int64) ([]model.BacktestDaily, error) {
	rows, err := q(ctx, r.db).QueryContext(ctx,
		`SELECT run_id, date, equity, cash, market_value, positions, signals, buys, adds, sells, drawdown, skips,
		        benchmark_equity, benchmark_return, excess_return
		 FROM backtest_daily WHERE run_id=$1 ORDER BY date ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.BacktestDaily, 0, 64)
	for rows.Next() {
		var d model.BacktestDaily
		var skipsRaw string
		if err := rows.Scan(&d.RunID, &d.Date, &d.Equity, &d.Cash, &d.MarketValue,
			&d.Positions, &d.Signals, &d.Buys, &d.Adds, &d.Sells, &d.Drawdown, &skipsRaw,
			&d.BenchmarkEquity, &d.BenchmarkReturn, &d.ExcessReturn); err != nil {
			return nil, err
		}
		d.Skips = decodeIntMap(skipsRaw)
		out = append(out, d)
	}
	return out, rows.Err()
}

func decodeIntMap(raw string) map[string]int {
	out := map[string]int{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}
