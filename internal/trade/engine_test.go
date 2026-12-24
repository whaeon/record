package trade

import (
	"errors"
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func testEngine() *Engine {
	cfg := model.BacktestConfig{}
	cfg.Size.InitialCapital = 10000
	cfg.Size.Lot = 100
	cfg.Fees = model.BacktestFees{CommissionRate: 0.00025, MinCommission: 5, StampRate: 0.0005, TransferRate: 0.00001}
	return NewEngine(cfg)
}

func TestApplyExecutionCheckedRejectsInsufficientCashAndT1(t *testing.T) {
	e := testEngine()
	if _, err := e.ApplyExecutionChecked(ExecutionRecord{
		Code: "600000", Side: "buy", Price: 1000, Shares: 100, Date: "2026-01-05", Index: 1,
	}); !errors.Is(err, ErrInsufficientCash) {
		t.Fatalf("expected insufficient cash, got %v", err)
	}
	if len(e.Positions) != 0 || e.Cash != 10000 {
		t.Fatalf("rejected buy mutated state: cash=%v positions=%d", e.Cash, len(e.Positions))
	}
	if _, err := e.ApplyExecutionChecked(ExecutionRecord{
		Code: "600000", Side: "buy", Price: 10, Shares: 100, Date: "2026-01-05", Index: 1,
	}); err != nil {
		t.Fatalf("buy failed: %v", err)
	}
	if _, err := e.ApplyExecutionChecked(ExecutionRecord{
		Code: "600000", Side: "sell", Price: 11, Shares: 100, Date: "2026-01-05", Index: 1,
	}); !errors.Is(err, ErrT1Locked) {
		t.Fatalf("expected T+1 lock, got %v", err)
	}
	if _, err := e.ApplyExecutionChecked(ExecutionRecord{
		Code: "600000", Side: "sell", Price: 11, Shares: 100, Date: "2026-01-06", Index: 2,
	}); err != nil {
		t.Fatalf("next-day sell failed: %v", err)
	}
	if len(e.Positions) != 0 {
		t.Fatalf("position should be cleared: %+v", e.Positions)
	}
}

func TestApplyExecutionCheckedFeeOverride(t *testing.T) {
	e := testEngine()
	fee := 0.0
	fill, err := e.ApplyExecutionChecked(ExecutionRecord{
		Code: "600000", Name: "test", Side: "buy", Price: 10, Shares: 100,
		Date: "2026-01-05", Index: 1, Fee: &fee,
	})
	if err != nil {
		t.Fatalf("buy failed: %v", err)
	}
	if fill.Fee != 0 || math.Abs(e.Cash-9000) > 1e-9 {
		t.Fatalf("fee override not applied: fill=%+v cash=%v", fill, e.Cash)
	}
	sellFee := 1.5
	sell, err := e.ApplyExecutionChecked(ExecutionRecord{
		Code: "600000", Side: "sell", Price: 11, Shares: 100,
		Date: "2026-01-06", Index: 2, Fee: &sellFee,
	})
	if err != nil {
		t.Fatalf("sell failed: %v", err)
	}
	if sell.Fee != sellFee || math.Abs(sell.PnL-(1100-sellFee-1000)) > 1e-9 {
		t.Fatalf("sell fee/pnl = %+v", sell)
	}
	if math.Abs(e.Cash-(9000+1100-sellFee)) > 1e-9 {
		t.Fatalf("cash after sell = %v", e.Cash)
	}
}
