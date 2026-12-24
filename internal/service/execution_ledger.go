package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/whaeon/record/internal/calendar"
	appdb "github.com/whaeon/record/internal/db"
	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/trade"
)

var ErrFillRejected = errors.New("fill rejected")

type executionQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// userBeginTx starts a transaction on the request-pinned connection when
// present, otherwise on the pool. The schema search_path set on the pinned
// connection stays in effect inside its transaction.
func userBeginTx(ctx context.Context, database *sql.DB) (*sql.Tx, error) {
	if c := appdb.ConnFromContext(ctx); c != nil {
		return c.BeginTx(ctx, nil)
	}
	return database.BeginTx(ctx, nil)
}

// ---- live params / risk / fee validation -----------------------------------

var liveBoards = map[string]bool{"main": true, "gem": true, "star": true, "bse": true}

func validHHMM(v string) bool {
	if len(v) != 5 || v[2] != ':' {
		return false
	}
	_, err := time.Parse("15:04", v)
	return err == nil
}

func defaultLiveParams() model.LiveParams {
	return model.LiveParams{
		EvalMode:                 "snapshot",
		NoOpenBefore:             "09:30",
		NoOpenAfter:              "14:57",
		OpenEvalUntil:            "09:35",
		CloseEvalFrom:            "14:57",
		MaxSignalsPerRound:       20,
		MaxSignalsPerDay:         50,
		MaxTriggersPerCodePerDay: 1,
		MaxChaseSlippagePct:      1,
		CapitalWeight:            1,
	}
}

func normalizeLiveParams(p model.LiveParams) model.LiveParams {
	d := defaultLiveParams()
	p.EvalMode = strings.ToLower(strings.TrimSpace(p.EvalMode))
	if p.EvalMode == "" {
		p.EvalMode = d.EvalMode
	}
	p.NoOpenBefore = strings.TrimSpace(p.NoOpenBefore)
	if p.NoOpenBefore == "" {
		p.NoOpenBefore = d.NoOpenBefore
	}
	p.NoOpenAfter = strings.TrimSpace(p.NoOpenAfter)
	if p.NoOpenAfter == "" {
		p.NoOpenAfter = d.NoOpenAfter
	}
	p.OpenEvalUntil = strings.TrimSpace(p.OpenEvalUntil)
	if p.OpenEvalUntil == "" {
		p.OpenEvalUntil = d.OpenEvalUntil
	}
	p.CloseEvalFrom = strings.TrimSpace(p.CloseEvalFrom)
	if p.CloseEvalFrom == "" {
		p.CloseEvalFrom = d.CloseEvalFrom
	}
	if p.MaxSignalsPerRound <= 0 {
		p.MaxSignalsPerRound = d.MaxSignalsPerRound
	}
	if p.MaxSignalsPerDay <= 0 {
		p.MaxSignalsPerDay = d.MaxSignalsPerDay
	}
	if p.MaxTriggersPerCodePerDay <= 0 {
		p.MaxTriggersPerCodePerDay = d.MaxTriggersPerCodePerDay
	}
	if p.MaxChaseSlippagePct <= 0 {
		p.MaxChaseSlippagePct = d.MaxChaseSlippagePct
	}
	if p.CapitalWeight <= 0 {
		p.CapitalWeight = d.CapitalWeight
	}
	if p.Boards != nil {
		seen := map[string]bool{}
		boards := make([]string, 0, len(p.Boards))
		for _, b := range p.Boards {
			b = strings.ToLower(strings.TrimSpace(b))
			if b != "" && !seen[b] {
				seen[b] = true
				boards = append(boards, b)
			}
		}
		p.Boards = boards
	}
	return p
}

func validateLiveParams(p model.LiveParams) error {
	switch p.EvalMode {
	case "snapshot", "bar", "minute":
	default:
		return fmt.Errorf("%w: live_params.eval_mode must be snapshot, bar or minute", ErrInvalidExecution)
	}
	for name, v := range map[string]string{
		"no_open_before": p.NoOpenBefore, "no_open_after": p.NoOpenAfter,
		"open_eval_until": p.OpenEvalUntil, "close_eval_from": p.CloseEvalFrom,
	} {
		if !validHHMM(v) {
			return fmt.Errorf("%w: live_params.%s must be HH:MM", ErrInvalidExecution, name)
		}
	}
	if p.NoOpenAfter < p.NoOpenBefore {
		return fmt.Errorf("%w: live_params.no_open_after must be after no_open_before", ErrInvalidExecution)
	}
	if p.MaxSignalsPerRound <= 0 || p.MaxSignalsPerDay <= 0 || p.MaxTriggersPerCodePerDay <= 0 {
		return fmt.Errorf("%w: live signal limits must be positive", ErrInvalidExecution)
	}
	if p.ConfirmSeconds < 0 || p.CooldownSeconds < 0 || p.OrderTTLSeconds < 0 ||
		p.DailyMaxOpens < 0 || p.AddMinIntervalMinutes < 0 {
		return fmt.Errorf("%w: live_params counts must be non-negative", ErrInvalidExecution)
	}
	if p.CapitalWeight <= 0 || p.CapitalWeight > 1 {
		return fmt.Errorf("%w: live_params.capital_weight must be in (0,1]", ErrInvalidExecution)
	}
	if p.MaxChaseSlippagePct < 0 {
		return fmt.Errorf("%w: live_params.max_chase_slippage_pct must be >= 0", ErrInvalidExecution)
	}
	for _, b := range p.Boards {
		if !liveBoards[b] {
			return fmt.Errorf("%w: live_params.boards contains %q", ErrInvalidExecution, b)
		}
	}
	if p.MinListDays < 0 || p.MinPrice < 0 || p.MaxPrice < 0 {
		return fmt.Errorf("%w: live_params filters must be non-negative", ErrInvalidExecution)
	}
	if p.MaxPrice > 0 && p.MinPrice > p.MaxPrice {
		return fmt.Errorf("%w: live_params.min_price must be <= max_price", ErrInvalidExecution)
	}
	return nil
}

func normalizeRiskConfig(r model.LiveRiskConfig) model.LiveRiskConfig {
	r.NoOpenBefore = strings.TrimSpace(r.NoOpenBefore)
	r.NoOpenAfter = strings.TrimSpace(r.NoOpenAfter)
	return r
}

func validateRiskConfig(r model.LiveRiskConfig) error {
	for name, v := range map[string]float64{
		"max_total_pct": r.MaxTotalPct, "max_position_pct": r.MaxPositionPct,
		"min_cash_reserve_pct": r.MinCashReservePct,
	} {
		if v < 0 || v > 1 {
			return fmt.Errorf("%w: risk_config.%s must be in [0,1]", ErrInvalidExecution, name)
		}
	}
	if r.MaxPositions < 0 || r.DailyMaxBuyCount < 0 || r.MaxConsecutiveLosses < 0 ||
		r.MaxOrderShares < 0 || r.DailyMaxBuyAmount < 0 || r.DailyMaxLoss < 0 ||
		r.MaxOrderAmount < 0 || r.PriceDeviationPct < 0 {
		return fmt.Errorf("%w: risk_config values must be non-negative", ErrInvalidExecution)
	}
	for name, v := range map[string]string{"no_open_before": r.NoOpenBefore, "no_open_after": r.NoOpenAfter} {
		if v != "" && !validHHMM(v) {
			return fmt.Errorf("%w: risk_config.%s must be HH:MM or empty", ErrInvalidExecution, name)
		}
	}
	if r.NoOpenBefore != "" && r.NoOpenAfter != "" && r.NoOpenAfter < r.NoOpenBefore {
		return fmt.Errorf("%w: risk_config.no_open_after must be after no_open_before", ErrInvalidExecution)
	}
	return nil
}

func validateFeeConfig(f *model.BacktestFees) error {
	if f == nil {
		return nil
	}
	if f.CommissionRate < 0 || f.MinCommission < 0 || f.StampRate < 0 || f.TransferRate < 0 || f.Slippage < 0 {
		return fmt.Errorf("%w: fee_config values must be non-negative", ErrInvalidExecution)
	}
	return nil
}

// ---- live configs -----------------------------------------------------------

type ExecutionConfigInput struct {
	StrategyID     int64
	Enabled        bool
	PriceMode      string
	BacktestRunID  int64
	ConfigJSON     string
	LiveParamsJSON string
}

const executionConfigColumns = `id, strategy_id, strategy_name, enabled, price_mode, config, live_params, backtest_run_id, created_at, updated_at`

func scanExecutionConfig(row interface{ Scan(...any) error }) (*model.ExecutionConfig, error) {
	var c model.ExecutionConfig
	var liveRaw string
	if err := row.Scan(&c.ID, &c.StrategyID, &c.StrategyName, &c.Enabled, &c.PriceMode, &c.ConfigJSON,
		&liveRaw, &c.BacktestRunID, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	p := defaultLiveParams()
	if strings.TrimSpace(liveRaw) != "" {
		_ = json.Unmarshal([]byte(liveRaw), &p)
	}
	c.LiveParams = normalizeLiveParams(p)
	return &c, nil
}

func (s *ExecutionService) ListConfigs(ctx context.Context) ([]model.ExecutionConfig, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	rows, err := userQ(ctx, s.db).QueryContext(ctx,
		`SELECT `+executionConfigColumns+` FROM execution_configs ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.ExecutionConfig, 0)
	for rows.Next() {
		c, err := scanExecutionConfig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func loadConfigJSON(ctx context.Context, q executionQuerier, id int64) (model.BacktestConfig, error) {
	var raw string
	if id > 0 {
		err := q.QueryRowContext(ctx, `SELECT config FROM execution_configs WHERE id = $1`, id).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return model.BacktestConfig{}, err
		}
	}
	cfg := defaultBacktestConfig()
	if strings.TrimSpace(raw) != "" {
		var parsed model.BacktestConfig
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return model.BacktestConfig{}, fmt.Errorf("%w: config json: %v", ErrInvalidExecution, err)
		}
		cfg = normalizeBacktestConfig(parsed)
	}
	if err := validateBacktestConfig(cfg); err != nil {
		return model.BacktestConfig{}, fmt.Errorf("%w: %v", ErrInvalidExecution, err)
	}
	return cfg, nil
}

func (s *ExecutionService) UpsertConfig(ctx context.Context, in ExecutionConfigInput) (*model.ExecutionConfig, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if in.StrategyID <= 0 {
		return nil, fmt.Errorf("%w: strategy_id is required", ErrInvalidExecution)
	}
	priceMode := strings.TrimSpace(in.PriceMode)
	if priceMode == "" {
		priceMode = "limit"
	}
	if priceMode != "limit" && priceMode != "manual" {
		return nil, fmt.Errorf("%w: price_mode must be limit or manual", ErrInvalidExecution)
	}
	q := userQ(ctx, s.db)
	var strategyName string
	err := q.QueryRowContext(ctx, `SELECT name FROM strategies WHERE id = $1`, in.StrategyID).Scan(&strategyName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	cfgRaw := strings.TrimSpace(in.ConfigJSON)
	runID := in.BacktestRunID
	if in.BacktestRunID > 0 {
		err := q.QueryRowContext(ctx, `SELECT config FROM backtest_runs WHERE id = $1`, in.BacktestRunID).Scan(&cfgRaw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
	}
	liveRaw := strings.TrimSpace(in.LiveParamsJSON)
	existingLive := ""
	if cfgRaw == "" || runID == 0 || liveRaw == "" {
		var existingConfig string
		err := q.QueryRowContext(ctx,
			`SELECT config, live_params, backtest_run_id FROM execution_configs WHERE strategy_id = $1`,
			in.StrategyID).Scan(&existingConfig, &existingLive, &runID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if cfgRaw == "" {
			cfgRaw = existingConfig
		}
		if strings.TrimSpace(in.ConfigJSON) != "" {
			runID = 0
		}
		if liveRaw == "" {
			liveRaw = existingLive
		}
	}
	cfg := defaultBacktestConfig()
	if cfgRaw != "" {
		var parsed model.BacktestConfig
		if err := json.Unmarshal([]byte(cfgRaw), &parsed); err != nil {
			return nil, fmt.Errorf("%w: config json: %v", ErrInvalidExecution, err)
		}
		cfg = normalizeBacktestConfig(parsed)
	}
	if err := validateBacktestConfig(cfg); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidExecution, err)
	}
	liveParams := defaultLiveParams()
	if liveRaw != "" {
		if err := json.Unmarshal([]byte(liveRaw), &liveParams); err != nil {
			return nil, fmt.Errorf("%w: live_params json: %v", ErrInvalidExecution, err)
		}
	}
	liveParams = normalizeLiveParams(liveParams)
	if err := validateLiveParams(liveParams); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	encodedLive, err := json.Marshal(liveParams)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	row := q.QueryRowContext(ctx,
		`INSERT INTO execution_configs (strategy_id, strategy_name, enabled, price_mode, config, live_params, backtest_run_id, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)
		 ON CONFLICT (strategy_id) DO UPDATE SET
		   strategy_name = EXCLUDED.strategy_name,
		   enabled = EXCLUDED.enabled,
		   price_mode = EXCLUDED.price_mode,
		   config = EXCLUDED.config,
		   live_params = EXCLUDED.live_params,
		   backtest_run_id = EXCLUDED.backtest_run_id,
		   updated_at = EXCLUDED.updated_at
		 RETURNING `+executionConfigColumns,
		in.StrategyID, strategyName, in.Enabled, priceMode, string(encoded), string(encodedLive), runID, now,
	)
	cfgRow, err := scanExecutionConfig(row)
	if err != nil {
		return nil, err
	}
	return cfgRow, nil
}

// ---- live account -----------------------------------------------------------

func ensureLiveAccountTx(ctx context.Context, q executionQuerier) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO live_account (id, initial_capital, cash, risk_config, fee_config, updated_at)
		 VALUES (1, 100000, 100000, '{}', '', '') ON CONFLICT (id) DO NOTHING`)
	return err
}

func loadRiskConfig(ctx context.Context, q executionQuerier) (model.LiveRiskConfig, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT risk_config FROM live_account WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return model.LiveRiskConfig{}, nil
	}
	if err != nil {
		return model.LiveRiskConfig{}, err
	}
	var r model.LiveRiskConfig
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &r)
	}
	return normalizeRiskConfig(r), nil
}

func loadFeeConfig(ctx context.Context, q executionQuerier) (*model.BacktestFees, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT fee_config FROM live_account WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var f model.BacktestFees
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return nil, fmt.Errorf("%w: fee_config json: %v", ErrInvalidExecution, err)
	}
	return &f, nil
}

func (s *ExecutionService) GetLiveAccount(ctx context.Context) (*model.LiveAccount, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	q := userQ(ctx, s.db)
	if err := ensureLiveAccountTx(ctx, q); err != nil {
		return nil, err
	}
	acc := &model.LiveAccount{Positions: []model.LivePosition{}}
	var riskRaw, feeRaw string
	if err := q.QueryRowContext(ctx,
		`SELECT initial_capital, cash, risk_config, fee_config, updated_at FROM live_account WHERE id = 1`).
		Scan(&acc.InitialCapital, &acc.Cash, &riskRaw, &feeRaw, &acc.UpdatedAt); err != nil {
		return nil, err
	}
	if strings.TrimSpace(riskRaw) != "" {
		_ = json.Unmarshal([]byte(riskRaw), &acc.RiskConfig)
	}
	acc.RiskConfig = normalizeRiskConfig(acc.RiskConfig)
	if strings.TrimSpace(feeRaw) != "" {
		var f model.BacktestFees
		if err := json.Unmarshal([]byte(feeRaw), &f); err == nil {
			acc.FeeConfig = &f
		}
	}
	rows, err := q.QueryContext(ctx,
		`SELECT code, name, board, shares, cost, tranches, entry_date, entry_index, last_add_index,
		        last_price, prev_sealed, lots, entry_cost, realized, config_id, peak_price, entry_atr
		 FROM live_positions ORDER BY code ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	today := time.Now().In(marketLocation).Format("2006-01-02")
	for rows.Next() {
		var p model.LivePosition
		var lotsRaw string
		if err := rows.Scan(&p.Code, &p.Name, &p.Board, &p.Shares, &p.Cost, &p.Tranches,
			&p.EntryDate, &p.EntryIndex, &p.LastAddIndex, &p.LastPrice, &p.PrevSealed, &lotsRaw,
			&p.EntryCost, &p.Realized, &p.ConfigID, &p.PeakPrice, &p.EntryATR); err != nil {
			return nil, err
		}
		p.LotsJSON = lotsRaw
		p.Available = liveAvailableShares(lotsRaw, today)
		acc.MarketValue += float64(p.Shares) * p.LastPrice
		acc.UnrealizedPnl += float64(p.Shares)*p.LastPrice - p.Cost
		acc.Positions = append(acc.Positions, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	acc.Equity = acc.Cash + acc.MarketValue
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(realized_pnl), 0) FROM live_trades`).Scan(&acc.RealizedPnl); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(realized_pnl), 0) FROM live_trades WHERE trade_date = $1 AND reversed = FALSE`,
		today).Scan(&acc.TodayRealized); err != nil {
		return nil, err
	}
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount), 0) FROM live_cash_flows`).Scan(&acc.CashFlowTotal); err != nil {
		return nil, err
	}
	return acc, nil
}

func liveAvailableShares(lotsRaw, date string) int64 {
	var lots []trade.Lot
	if err := json.Unmarshal([]byte(lotsRaw), &lots); err != nil {
		return 0
	}
	var n int64
	for _, lot := range lots {
		if lot.Date < date {
			n += lot.Shares
		}
	}
	return n
}

// UpdateLiveAccountSettings persists account-level risk and fee settings.
// risk == nil keeps the existing risk config. setFee distinguishes "not
// provided" from an explicit JSON null (clear fee config -> fall back to the
// strategy / default fee configuration).
func (s *ExecutionService) UpdateLiveAccountSettings(
	ctx context.Context, risk *model.LiveRiskConfig, setFee bool, fee *model.BacktestFees,
) (*model.LiveAccount, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if risk != nil {
		r := normalizeRiskConfig(*risk)
		if err := validateRiskConfig(r); err != nil {
			return nil, err
		}
	}
	if err := validateFeeConfig(fee); err != nil {
		return nil, err
	}
	q := userQ(ctx, s.db)
	if err := ensureLiveAccountTx(ctx, q); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if risk != nil {
		raw, _ := json.Marshal(normalizeRiskConfig(*risk))
		if _, err := q.ExecContext(ctx,
			`UPDATE live_account SET risk_config = $1, updated_at = $2 WHERE id = 1`, string(raw), now); err != nil {
			return nil, err
		}
	}
	if setFee {
		feeRaw := ""
		if fee != nil {
			raw, _ := json.Marshal(fee)
			feeRaw = string(raw)
		}
		if _, err := q.ExecContext(ctx,
			`UPDATE live_account SET fee_config = $1, updated_at = $2 WHERE id = 1`, feeRaw, now); err != nil {
			return nil, err
		}
	}
	return s.GetLiveAccount(ctx)
}

func (s *ExecutionService) ResetLiveAccount(ctx context.Context, initialCapital float64) (*model.LiveAccount, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if math.IsNaN(initialCapital) || math.IsInf(initialCapital, 0) || initialCapital <= 0 || initialCapital > 1e12 {
		return nil, fmt.Errorf("%w: initial_capital must be positive", ErrInvalidExecution)
	}
	initialCapital = math.Round(initialCapital*100) / 100
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := userBeginTx(ctx, s.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := ensureLiveAccountTx(ctx, tx); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE live_account SET initial_capital = $1, cash = $1, updated_at = $2 WHERE id = 1`,
		initialCapital, now); err != nil {
		return nil, err
	}
	for _, table := range []string{"live_positions", "live_trades", "live_trade_corrections", "live_cash_flows", "live_guard_state"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetLiveAccount(ctx)
}

var tradingDayIndexMu sync.Mutex
var tradingDayIndexCache = map[string]int{}

// liveTradingDayIndex maps a date to an ordinal in trading days from
// 2020-01-01. Stored position entry indices use the same scale, so holding
// days = today's ordinal - entry ordinal.
func liveTradingDayIndex(date string) int {
	tradingDayIndexMu.Lock()
	defer tradingDayIndexMu.Unlock()
	if v, ok := tradingDayIndexCache[date]; ok {
		return v
	}
	start, err := time.Parse("2006-01-02", "2020-01-01")
	if err != nil {
		return 0
	}
	end, err := time.Parse("2006-01-02", date)
	if err != nil || end.Before(start) {
		return 0
	}
	count := 0
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if isTradingDate(d.Format("2006-01-02")) {
			count++
		}
	}
	tradingDayIndexCache[date] = count
	return count
}

func isTradingDate(date string) bool {
	return calendar.IsTradingDay(date)
}

// feeForIntent computes the standard fee for one fill delta using the account
// fee config (if set) or the strategy config / defaults.
func feeForIntent(ctx context.Context, q executionQuerier, intent *model.ExecutionIntent, price float64, shares int64) (float64, error) {
	cfg := defaultBacktestConfig()
	if acctFees, err := loadFeeConfig(ctx, q); err == nil && acctFees != nil {
		cfg.Fees = *acctFees
	} else if cfg2, err := loadConfigJSON(ctx, q, intent.ConfigID); err == nil {
		cfg = cfg2
	}
	eng := trade.NewEngine(cfg)
	amount := price * float64(shares)
	if intent.Side == "sell" {
		return eng.SellFee(amount), nil
	}
	return eng.BuyFee(amount), nil
}

func securityBoard(ctx context.Context, q executionQuerier, code string) string {
	var board string
	_ = q.QueryRowContext(ctx, `SELECT COALESCE(board, '') FROM datasource.securities WHERE code = $1`, code).Scan(&board)
	return board
}

func securityNameBoard(ctx context.Context, q executionQuerier, code string) (string, string) {
	var name, board string
	_ = q.QueryRowContext(ctx, `SELECT COALESCE(name, ''), COALESCE(board, '') FROM datasource.securities WHERE code = $1`, code).Scan(&name, &board)
	return name, board
}

// rebuildLiveLedgerTx replays every non-reversed live trade in order using the
// shared trade engine, then materializes live_account / live_positions.
// Callers must hold a transaction and lock live_account FOR UPDATE.
func rebuildLiveLedgerTx(ctx context.Context, tx *sql.Tx, now string) (*trade.Engine, error) {
	var initial float64
	if err := tx.QueryRowContext(ctx,
		`SELECT initial_capital FROM live_account WHERE id = 1 FOR UPDATE`).Scan(&initial); err != nil {
		return nil, err
	}
	cfg := defaultBacktestConfig()
	if fees, err := loadFeeConfig(ctx, tx); err == nil && fees != nil {
		cfg.Fees = *fees
	}
	eng := trade.NewEngine(cfg)
	eng.Cash = initial
	eng.Positions = map[string]*trade.Position{}

	rows, err := tx.QueryContext(ctx,
		`SELECT id, code, name, board, side, action, shares, price, fee, trade_date, config_id, reversed, created_at
		 FROM live_trades ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	type tradeRow struct {
		id       int64
		rec      trade.ExecutionRecord
		configID int64
		reversed bool
		realized float64
		at       string
	}
	var trades []tradeRow
	for rows.Next() {
		var r tradeRow
		var shares int64
		var price, fee float64
		var createdAt string
		if err := rows.Scan(&r.id, &r.rec.Code, &r.rec.Name, &r.rec.Board, &r.rec.Side, &r.rec.Action,
			&shares, &price, &fee, &r.rec.Date, &r.configID, &r.reversed, &createdAt); err != nil {
			rows.Close()
			return nil, err
		}
		r.rec.Shares = shares
		r.rec.Price = price
		r.rec.Fee = &fee
		r.rec.Index = liveTradingDayIndex(r.rec.Date)
		r.rec.Reason = "execution:" + r.rec.Action
		r.at = createdAt
		trades = append(trades, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	flowRows, err := tx.QueryContext(ctx, `SELECT id, amount, created_at FROM live_cash_flows ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	type flowRow struct {
		id     int64
		amount float64
		at     string
	}
	var flows []flowRow
	for flowRows.Next() {
		var f flowRow
		if err := flowRows.Scan(&f.id, &f.amount, &f.at); err != nil {
			flowRows.Close()
			return nil, err
		}
		flows = append(flows, f)
	}
	if err := flowRows.Close(); err != nil {
		return nil, err
	}
	if err := flowRows.Err(); err != nil {
		return nil, err
	}
	// Replay trades and cash flows in chronological order.
	type event struct {
		at    time.Time
		order int // 0 cash flow, 1 trade for equal timestamps
		trade *tradeRow
		flow  *flowRow
	}
	events := make([]event, 0, len(trades)+len(flows))
	for i := range trades {
		t, _ := time.Parse(time.RFC3339Nano, trades[i].at)
		events = append(events, event{at: t, order: 1, trade: &trades[i]})
	}
	for i := range flows {
		t, _ := time.Parse(time.RFC3339Nano, flows[i].at)
		events = append(events, event{at: t, order: 0, flow: &flows[i]})
	}
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].at.Equal(events[j].at) {
			return events[i].at.Before(events[j].at)
		}
		return events[i].order < events[j].order
	})
	posConfig := map[string]int64{}
	for _, ev := range events {
		if ev.flow != nil {
			eng.Cash += ev.flow.amount
			if eng.Cash < -1e-6 {
				return nil, fmt.Errorf("%w: cash flow #%d leaves negative cash", ErrFillRejected, ev.flow.id)
			}
			continue
		}
		tr := ev.trade
		if tr.reversed || tr.rec.Shares <= 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE live_trades SET realized_pnl = 0 WHERE id = $1`, tr.id); err != nil {
				return nil, err
			}
			continue
		}
		fill, ferr := eng.ApplyExecutionChecked(tr.rec)
		if ferr != nil {
			return nil, fmt.Errorf("%w: trade #%d %s %s: %v", ErrFillRejected, tr.id, tr.rec.Side, tr.rec.Code, ferr)
		}
		if tr.rec.Side == "buy" {
			if _, ok := posConfig[tr.rec.Code]; !ok {
				posConfig[tr.rec.Code] = tr.configID
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE live_trades SET realized_pnl = $1 WHERE id = $2`, fill.PnL, tr.id); err != nil {
			return nil, err
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE live_account SET cash = $1, updated_at = $2 WHERE id = 1`, eng.Cash, now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM live_positions`); err != nil {
		return nil, err
	}
	for _, pos := range eng.Positions {
		lotsJSON, _ := json.Marshal(pos.Lots)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO live_positions
			 (code, name, board, shares, cost, tranches, entry_date, entry_index, last_add_index,
			  last_price, prev_sealed, lots, entry_cost, realized, config_id, peak_price, entry_atr, updated_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
			pos.Code, pos.Name, pos.Board, pos.Shares, pos.Cost, pos.Tranches, pos.EntryDate,
			pos.EntryIndex, pos.LastAddIndex, pos.LastPrice, pos.PrevSealed, string(lotsJSON),
			pos.EntryCost, pos.Realized, posConfig[pos.Code], pos.PeakPrice, pos.EntryATR, now); err != nil {
			return nil, err
		}
	}
	return eng, nil
}

// applyLiveFillTx records one actual fill delta to the trade ledger and
// rebuilds the materialized account from the full trade history.
func applyLiveFillTx(ctx context.Context, tx *sql.Tx, intent *model.ExecutionIntent, deltaShares int64, price float64, fee float64, now string) error {
	if deltaShares <= 0 || price <= 0 {
		return fmt.Errorf("%w: fill delta must be positive", ErrInvalidExecution)
	}
	if err := ensureLiveAccountTx(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM live_account WHERE id = 1 FOR UPDATE`); err != nil {
		return err
	}
	name := intent.Name
	board := securityBoard(ctx, tx, intent.Code)
	if name == "" {
		name, board = securityNameBoard(ctx, tx, intent.Code)
	}
	amount := float64(deltaShares) * price
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO live_trades
		 (intent_id, code, name, board, side, action, shares, price, amount, fee, realized_pnl,
		  trade_date, config_id, source, reversed, corrected, note, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,0,$11,$12,$13,FALSE,FALSE,$14,$15,$15)`,
		intent.ID, intent.Code, name, board, intent.Side, intent.Action, deltaShares, price, amount, fee,
		time.Now().In(marketLocation).Format("2006-01-02"), intent.ConfigID, intent.Source, "", now); err != nil {
		return err
	}
	_, err := rebuildLiveLedgerTx(ctx, tx, now)
	return err
}

// ---- cash flows ------------------------------------------------------------

func (s *ExecutionService) ListCashFlows(ctx context.Context, limit int) ([]model.LiveCashFlow, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q := userQ(ctx, s.db)
	if err := ensureLiveAccountTx(ctx, q); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx,
		`SELECT id, amount, note, created_at FROM live_cash_flows ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.LiveCashFlow, 0)
	for rows.Next() {
		var f model.LiveCashFlow
		if err := rows.Scan(&f.ID, &f.Amount, &f.Note, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// AddCashFlow records a manual cash deposit (positive) or withdrawal
// (negative), audited in live_cash_flows, and replays the ledger so the cash
// balance and cash-sufficiency checks stay consistent with history.
func (s *ExecutionService) AddCashFlow(ctx context.Context, amount float64, note string) (*model.LiveCashFlow, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount == 0 || math.Abs(amount) > 1e12 {
		return nil, fmt.Errorf("%w: amount must be non-zero", ErrInvalidExecution)
	}
	amount = math.Round(amount*100) / 100
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := userBeginTx(ctx, s.db)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := ensureLiveAccountTx(ctx, tx); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO live_cash_flows (amount, note, created_at) VALUES ($1,$2,$3) RETURNING id`,
		amount, truncateRunes(strings.TrimSpace(note), 500), now).Scan(&id); err != nil {
		return nil, err
	}
	if _, err := rebuildLiveLedgerTx(ctx, tx, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &model.LiveCashFlow{ID: id, Amount: amount, Note: truncateRunes(strings.TrimSpace(note), 500), CreatedAt: now}, nil
}

// ---- trade history / corrections -------------------------------------------

func (s *ExecutionService) ListTrades(ctx context.Context, limit int, date string) ([]model.LiveTrade, error) {
	if s == nil || s.db == nil {
		return nil, ErrInvalidExecution
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q := userQ(ctx, s.db)
	if err := ensureLiveAccountTx(ctx, q); err != nil {
		return nil, err
	}
	query := `SELECT id, intent_id, code, name, board, side, action, shares, price, amount, fee,
	                 realized_pnl, trade_date, config_id, source, reversed, corrected, note, created_at, updated_at
	          FROM live_trades`
	args := []any{}
	if strings.TrimSpace(date) != "" {
		query += ` WHERE trade_date = $1`
		args = append(args, strings.TrimSpace(date))
	}
	query += fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit)
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.LiveTrade, 0)
	for rows.Next() {
		var t model.LiveTrade
		if err := rows.Scan(&t.ID, &t.IntentID, &t.Code, &t.Name, &t.Board, &t.Side, &t.Action,
			&t.Shares, &t.Price, &t.Amount, &t.Fee, &t.RealizedPnL, &t.TradeDate, &t.ConfigID,
			&t.Source, &t.Reversed, &t.Corrected, &t.Note, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CorrectTrade corrects one recorded fill (price/shares/fee; shares=0 voids
// the fill), replays the whole ledger, and recomputes the execution intent's
// aggregate fill state. Failed replays (e.g. negative cash or T+1 violation)
// roll back completely.
func (s *ExecutionService) CorrectTrade(
	ctx context.Context, userID, tradeID int64, newPrice float64, newShares int64, newFee *float64, reason string,
) (*model.LiveTrade, *model.ExecutionIntent, error) {
	if s == nil || s.db == nil {
		return nil, nil, ErrInvalidExecution
	}
	if tradeID <= 0 || newShares < 0 || math.IsNaN(newPrice) || math.IsInf(newPrice, 0) || newPrice < 0 {
		return nil, nil, fmt.Errorf("%w: invalid correction", ErrInvalidExecution)
	}
	if newShares > 0 && (newPrice <= 0 || newPrice > 1000000) {
		return nil, nil, fmt.Errorf("%w: corrected price must be positive", ErrInvalidExecution)
	}
	if newFee != nil && (math.IsNaN(*newFee) || math.IsInf(*newFee, 0) || *newFee < 0) {
		return nil, nil, fmt.Errorf("%w: corrected fee must be non-negative", ErrInvalidExecution)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := userBeginTx(ctx, s.db)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	if err := ensureLiveAccountTx(ctx, tx); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM live_account WHERE id = 1 FOR UPDATE`); err != nil {
		return nil, nil, err
	}
	var tr model.LiveTrade
	err = tx.QueryRowContext(ctx,
		`SELECT id, intent_id, code, name, board, side, action, shares, price, amount, fee,
		        realized_pnl, trade_date, config_id, source, reversed, corrected, note, created_at, updated_at
		 FROM live_trades WHERE id = $1 FOR UPDATE`, tradeID).
		Scan(&tr.ID, &tr.IntentID, &tr.Code, &tr.Name, &tr.Board, &tr.Side, &tr.Action,
			&tr.Shares, &tr.Price, &tr.Amount, &tr.Fee, &tr.RealizedPnL, &tr.TradeDate,
			&tr.ConfigID, &tr.Source, &tr.Reversed, &tr.Corrected, &tr.Note, &tr.CreatedAt, &tr.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	fee := tr.Fee
	if newShares == 0 {
		newPrice = 0
		fee = 0
	} else {
		if newPrice == 0 {
			newPrice = tr.Price
		}
		if newFee != nil {
			fee = *newFee
		} else {
			intentForFee := &model.ExecutionIntent{ConfigID: tr.ConfigID, Side: tr.Side, Action: tr.Action}
			if f, ferr := feeForIntent(ctx, tx, intentForFee, newPrice, newShares); ferr == nil {
				fee = f
			}
		}
	}
	newPrice = math.Round(newPrice*1000) / 1000
	amount := float64(newShares) * newPrice
	if _, err := tx.ExecContext(ctx,
		`UPDATE live_trades SET shares = $1, price = $2, amount = $3, fee = $4, reversed = $5,
		        corrected = TRUE, note = $6, updated_at = $7 WHERE id = $8`,
		newShares, newPrice, amount, fee, newShares == 0, truncateRunes(strings.TrimSpace(reason), 500), now, tradeID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO live_trade_corrections
		 (trade_id, old_shares, old_price, old_fee, new_shares, new_price, new_fee, reason, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		tradeID, tr.Shares, tr.Price, tr.Fee, newShares, newPrice, fee,
		truncateRunes(strings.TrimSpace(reason), 500), now); err != nil {
		return nil, nil, err
	}

	var intent *model.ExecutionIntent
	if tr.IntentID > 0 {
		row := tx.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM execution_intents WHERE id = $1 FOR UPDATE`, tr.IntentID)
		intent, err = scanExecutionIntent(row)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, nil, err
		}
		if intent != nil {
			var totalShares int64
			var totalAmount, totalFee float64
			if err := tx.QueryRowContext(ctx,
				`SELECT COALESCE(SUM(shares), 0), COALESCE(SUM(shares * price), 0), COALESCE(SUM(fee), 0)
				 FROM live_trades WHERE intent_id = $1 AND reversed = FALSE`,
				intent.ID).Scan(&totalShares, &totalAmount, &totalFee); err != nil {
				return nil, nil, err
			}
			status := "cancelled"
			completedAt := now
			message := intent.Message
			if totalShares >= intent.Shares {
				status = "filled"
				message = "corrected"
			} else if totalShares > 0 {
				status = "filling"
				completedAt = ""
				message = "partially corrected"
			} else {
				status = "cancelled"
				message = "corrected to zero"
			}
			var avgPrice any
			if totalShares > 0 {
				avgPrice = math.Round(totalAmount/float64(totalShares)*1000) / 1000
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE execution_intents SET status = $2, message = $3, filled_price = $4, filled_shares = $5,
				        filled_fee = $6, completed_at = $7, updated_at = $8 WHERE id = $1`,
				intent.ID, status, message, avgPrice, totalShares, totalFee, completedAt, now); err != nil {
				return nil, nil, err
			}
			intent.Status, intent.Message, intent.FilledShares, intent.FilledFee = status, message, totalShares, totalFee
			intent.CompletedAt, intent.UpdatedAt = completedAt, now
			if avgPrice != nil {
				v := avgPrice.(float64)
				intent.FilledPrice = &v
			} else {
				intent.FilledPrice = nil
			}
		}
	}
	if _, err := rebuildLiveLedgerTx(ctx, tx, now); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	if intent != nil && s.hub != nil {
		s.hub.Publish(userID, ExecutionEvent{Type: "intent", Intent: intent})
	}
	tr.Shares, tr.Price, tr.Amount, tr.Fee, tr.Reversed, tr.Corrected, tr.Note, tr.UpdatedAt =
		newShares, newPrice, amount, fee, newShares == 0, true, truncateRunes(strings.TrimSpace(reason), 500), now
	return &tr, intent, nil
}

// loadLiveEngineState loads the persisted live ledger into a trade engine so
// the live scanner and fill accounting use exactly the same portfolio rules.
func loadLiveEngineState(ctx context.Context, q executionQuerier, cfg model.BacktestConfig, _ string) (*trade.Engine, error) {
	if err := ensureLiveAccountTx(ctx, q); err != nil {
		return nil, err
	}
	if fees, err := loadFeeConfig(ctx, q); err == nil && fees != nil {
		cfg.Fees = *fees
	}
	eng := trade.NewEngine(cfg)
	if err := q.QueryRowContext(ctx, `SELECT cash FROM live_account WHERE id = 1`).Scan(&eng.Cash); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx,
		`SELECT code, name, board, shares, cost, tranches, entry_date, entry_index, last_add_index,
		        last_price, prev_sealed, lots, entry_cost, realized, config_id, peak_price, entry_atr
		 FROM live_positions ORDER BY code ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Update IDs/boards into a side map via the engine positions. Config IDs are
	// preserved by the caller when needed.
	for rows.Next() {
		var p trade.Position
		var lotsRaw string
		var configID int64
		if err := rows.Scan(&p.Code, &p.Name, &p.Board, &p.Shares, &p.Cost, &p.Tranches,
			&p.EntryDate, &p.EntryIndex, &p.LastAddIndex, &p.LastPrice, &p.PrevSealed, &lotsRaw,
			&p.EntryCost, &p.Realized, &configID, &p.PeakPrice, &p.EntryATR); err != nil {
			return nil, err
		}
		if jerr := json.Unmarshal([]byte(lotsRaw), &p.Lots); jerr != nil {
			p.Lots = nil
		}
		if p.PeakPrice <= 0 {
			if p.LastPrice > 0 {
				p.PeakPrice = p.LastPrice
			} else if p.Shares > 0 {
				p.PeakPrice = p.Cost / float64(p.Shares)
			}
		}
		eng.Positions[p.Code] = &p
	}
	return eng, rows.Err()
}
