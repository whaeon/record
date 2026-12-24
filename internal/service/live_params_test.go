package service

import (
	"math"
	"testing"
	"time"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/trade"
)

func TestLiveParamsNormalizeValidate(t *testing.T) {
	p := normalizeLiveParams(model.LiveParams{})
	if p.EvalMode != "snapshot" || p.NoOpenBefore != "09:30" || p.CapitalWeight != 1 {
		t.Fatalf("defaults = %+v", p)
	}
	if err := validateLiveParams(p); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	bad := p
	bad.EvalMode = "future"
	if err := validateLiveParams(bad); err == nil {
		t.Fatalf("invalid eval mode accepted")
	}
	bad = p
	bad.Boards = []string{"main", "unknown"}
	if err := validateLiveParams(bad); err == nil {
		t.Fatalf("invalid board accepted")
	}
	bad = p
	bad.CapitalWeight = 1.2
	if err := validateLiveParams(bad); err == nil {
		t.Fatalf("capital weight > 1 accepted")
	}
	r := normalizeRiskConfig(model.LiveRiskConfig{MaxTotalPct: 1.5})
	if err := validateRiskConfig(r); err == nil {
		t.Fatalf("risk max_total_pct > 1 accepted")
	}
}

func TestLiveSignalPriceAndTimingGuards(t *testing.T) {
	lp := normalizeLiveParams(model.LiveParams{MaxChaseSlippagePct: 1})
	risk := model.LiveRiskConfig{PriceDeviationPct: 2}
	if p := capSignalPrice("buy", 10.2, 10, lp, risk); p != 0 {
		t.Fatalf("chase buy should reject: %v", p)
	}
	if p := capSignalPrice("buy", 10.05, 10, lp, risk); p <= 0 {
		t.Fatalf("normal buy rejected")
	}
	if p := capSignalPrice("sell", 9.8, 10, lp, risk); p != 0 {
		t.Fatalf("chase sell should reject: %v", p)
	}
	risk2 := model.LiveRiskConfig{PriceDeviationPct: 1}
	if p := capSignalPrice("buy", 10.5, 10, lp, risk2); p != 0 {
		t.Fatalf("price deviation should reject: %v", p)
	}
	if entryTimingAllowed(lp, risk, "09:29") {
		t.Fatalf("entry before window allowed")
	}
	if !entryTimingAllowed(lp, risk, "09:35") {
		t.Fatalf("entry in window rejected")
	}
	if entryTimingAllowed(lp, risk, "14:58") {
		t.Fatalf("entry after window allowed")
	}
}

func TestAdjustBuyPlanAccountCaps(t *testing.T) {
	l := NewLiveEngine(nil, nil, nil, nil, nil)
	b := liveConfigBundle{
		row: model.ExecutionConfig{ID: 1},
		lp:  normalizeLiveParams(model.LiveParams{}),
		cfg: model.BacktestConfig{
			Size: model.BacktestSize{Lot: 100},
			Fees: model.BacktestFees{CommissionRate: 0.00025, MinCommission: 5, TransferRate: 0.00001},
		},
	}
	bar := model.SelectionBar{Code: "600000", Close: 10, High: 10.5, Low: 9.5}
	plan := &trade.Plan{Code: "600000", Action: "open", Side: "buy", Price: 10, Shares: 1000}
	eng := trade.NewEngine(model.BacktestConfig{
		Size: model.BacktestSize{Lot: 100},
		Fees: model.BacktestFees{CommissionRate: 0.00025, MinCommission: 5, TransferRate: 0.00001},
	})
	sh := &liveScanShared{
		now:         time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC),
		nowHHMM:     "10:00",
		cash:        100000,
		cashAvail:   100000,
		equity:      100000,
		exposure:    90000,
		exposureCfg: map[int64]float64{1: 90000},
		positions:   0,
		held:        map[string]bool{},
		posConfig:   map[string]int64{},
		lastBuyAt:   map[string]time.Time{},
		risk:        model.LiveRiskConfig{MaxTotalPct: 1, MaxOrderShares: 300},
	}
	shares, amount, fee, skip := l.adjustBuyPlan(sh, b, plan, bar, eng)
	if skip != "" {
		t.Fatalf("unexpected skip: %s", skip)
	}
	if shares != 300 || math.Abs(amount-3000) > 1e-9 || fee <= 0 {
		t.Fatalf("capped plan = shares %d amount %v fee %v", shares, amount, fee)
	}
	// min cash reserve blocks the buy.
	sh.risk = model.LiveRiskConfig{MinCashReservePct: 1}
	sh.cashAvail = 100000
	sh.equity = 100000
	sh.exposure = 0
	plan2 := &trade.Plan{Code: "600000", Action: "open", Side: "buy", Price: 10, Shares: 1000}
	if _, _, _, skip := l.adjustBuyPlan(sh, b, plan2, bar, eng); skip == "" {
		t.Fatalf("min cash reserve should block buy")
	}
}
