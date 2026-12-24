package service

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/whaeon/record/internal/model"
)

const (
	VariantFeesX2              = "fees_x2"
	VariantSlippageX2          = "slippage_x2"
	VariantDelay1D             = "delay_1d"
	VariantProbabilityDiscount = "probability_discount"
)

// BacktestVariantKinds is the canonical order for stress-test variants.
var BacktestVariantKinds = []string{
	VariantFeesX2, VariantSlippageX2, VariantDelay1D, VariantProbabilityDiscount,
}

func VariantLabel(kind string) string {
	switch kind {
	case VariantFeesX2:
		return "费用 ×2"
	case VariantSlippageX2:
		return "滑点 ×2"
	case VariantDelay1D:
		return "信号延迟 1 日"
	case VariantProbabilityDiscount:
		return "成交概率 ×0.5"
	default:
		return kind
	}
}

func NormalizeVariantKinds(kinds []string) ([]string, error) {
	if len(kinds) == 0 {
		return append([]string(nil), BacktestVariantKinds...), nil
	}
	valid := map[string]bool{}
	for _, k := range BacktestVariantKinds {
		valid[k] = true
	}
	out := make([]string, 0, len(kinds))
	seen := map[string]bool{}
	for _, raw := range kinds {
		kind := strings.ToLower(strings.TrimSpace(raw))
		if kind == "" {
			continue
		}
		if !valid[kind] {
			return nil, fmt.Errorf("%w: unknown variant kind %q", ErrInvalidBacktest, raw)
		}
		if seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: at least one variant kind is required", ErrInvalidBacktest)
	}
	return out, nil
}

// BuildVariantConfig derives one stress-test configuration from a base
// backtest config without mutating the base configuration.
func BuildVariantConfig(base model.BacktestConfig, kind string) (model.BacktestConfig, error) {
	cfg := normalizeBacktestConfig(base)
	cfg.WalkForward = nil
	switch kind {
	case VariantFeesX2:
		cfg.Fees.CommissionRate *= 2
		cfg.Fees.MinCommission *= 2
		cfg.Fees.StampRate *= 2
		cfg.Fees.TransferRate *= 2
	case VariantSlippageX2:
		cfg.Fees.Slippage = math.Min(1, cfg.Fees.Slippage*2)
		cfg.Fees.ImpactCoef = math.Min(1, cfg.Fees.ImpactCoef*2)
	case VariantDelay1D:
		if cfg.Execution.SignalMode == model.SignalModeMinuteReplay {
			// Minute replay already evaluates signals during the same day; one
			// additional day maps to next_day with no extra delay.
			cfg.Execution.SignalMode = model.SignalModeNextDay
			cfg.Execution.SignalDelayDays = 0
		} else {
			if cfg.Execution.SignalMode == "" {
				cfg.Execution.SignalMode = model.SignalModeNextDay
			}
			cfg.Execution.SignalDelayDays = cfg.Execution.SignalDelayDays + 1
		}
	case VariantProbabilityDiscount:
		baseProb := 1.0
		if cfg.Fill.Mode == model.FillModeProbability {
			baseProb = cfg.Fill.FillProbability
		}
		cfg.Fill.Mode = model.FillModeProbability
		cfg.Fill.FillProbability = baseProb * 0.5
	default:
		return cfg, fmt.Errorf("%w: unknown variant kind %q", ErrInvalidBacktest, kind)
	}
	if err := validateBacktestConfig(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// CreateVariants creates child backtest runs derived from a successful base
// run. Child runs execute sequentially in the background and never overwrite
// the base run or its orders/daily rows.
func (s *BacktestService) CreateVariants(
	ctx context.Context,
	userID int64,
	baseRunID int64,
	kinds []string,
) ([]*model.BacktestRun, error) {
	if s == nil || s.db == nil {
		return nil, ErrNotFound
	}
	base, err := s.runs.Get(ctx, baseRunID)
	if err != nil {
		return nil, err
	}
	if base == nil {
		return nil, ErrNotFound
	}
	if base.Status != "success" {
		return nil, fmt.Errorf("%w: base run must be successful", ErrInvalidBacktest)
	}
	active, err := s.runs.Active(ctx)
	if err != nil {
		return nil, err
	}
	if active != nil {
		return nil, ErrBacktestActive
	}
	created, err := s.createVariantRuns(ctx, base, kinds)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(created))
	for _, run := range created {
		ids = append(ids, run.ID)
	}
	go s.executeVariants(base.StrategyID, ids, userID)
	return created, nil
}

func (s *BacktestService) createVariantRuns(
	ctx context.Context,
	base *model.BacktestRun,
	kinds []string,
) ([]*model.BacktestRun, error) {
	normalizedKinds, err := NormalizeVariantKinds(kinds)
	if err != nil {
		return nil, err
	}
	type plannedVariant struct {
		kind string
		cfg  model.BacktestConfig
	}
	planned := make([]plannedVariant, 0, len(normalizedKinds))
	for _, kind := range normalizedKinds {
		cfg, berr := BuildVariantConfig(base.Config, kind)
		if berr != nil {
			return nil, berr
		}
		planned = append(planned, plannedVariant{kind: kind, cfg: cfg})
	}
	now := nowISO()
	created := make([]*model.BacktestRun, 0, len(planned))
	for _, p := range planned {
		dv := make(map[string]any, len(base.DataVersions))
		for k, v := range base.DataVersions {
			dv[k] = v
		}
		run := &model.BacktestRun{
			StrategyID: base.StrategyID, StrategyName: base.StrategyName,
			RevisionID: base.RevisionID, From: base.From, To: base.To,
			Status: "pending", Config: p.cfg, IR: base.IR,
			Summary: baselineSummary(p.cfg.Size.InitialCapital), DataVersions: dv,
			CreatedAt: now, ParentRunID: base.ID, VariantKind: p.kind,
		}
		if cerr := s.runs.Create(ctx, run); cerr != nil {
			for _, done := range created {
				_, _ = s.runs.Delete(ctx, done.ID)
			}
			return nil, cerr
		}
		created = append(created, run)
	}
	return created, nil
}

func (s *BacktestService) executeVariants(strategyID int64, ids []int64, userID int64) {
	for _, id := range ids {
		s.execute(strategyID, id, userID)
	}
}

func (s *BacktestService) ListVariants(ctx context.Context, baseRunID int64) ([]model.BacktestRun, error) {
	if s == nil || s.db == nil {
		return nil, ErrNotFound
	}
	base, err := s.runs.Get(ctx, baseRunID)
	if err != nil {
		return nil, err
	}
	if base == nil {
		return nil, ErrNotFound
	}
	return s.runs.Variants(ctx, baseRunID)
}
