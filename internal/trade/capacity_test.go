package trade

import (
	"math"
	"testing"

	"github.com/whaeon/record/internal/model"
)

func capacityEngine() *Engine {
	cfg := model.BacktestConfig{
		Execution: model.BacktestExecution{Level: "daily", PartialFillMode: model.PartialFillAllow},
		Size:      model.BacktestSize{Lot: 100},
	}
	return NewEngine(cfg)
}

func TestPlanOrderCapacityCaps(t *testing.T) {
	e := capacityEngine()
	e.Config.Execution.MaxOrderShares = 1000
	e.Config.Execution.MaxOrderAmount = 5000
	cap := e.PlanOrderCapacity(3000, 10, 0)
	if cap.FirstShares != 500 || cap.Unfilled != 2500 || cap.Reason != "max_order_amount" {
		t.Fatalf("amount cap=%+v, want first 500 unfilled 2500 max_order_amount", cap)
	}
	e.Config.Execution.MaxOrderAmount = 1000
	cap = e.PlanOrderCapacity(3000, 10, 0)
	if cap.FirstShares != 100 || cap.Unfilled != 2900 || cap.Reason != "max_order_amount" {
		t.Fatalf("amount cap first=%d unfilled=%d reason=%q", cap.FirstShares, cap.Unfilled, cap.Reason)
	}
	e.Config.Execution.MaxOrderAmount = 5000
	e.Config.Execution.MaxVolumeParticipationPct = 0.1
	cap = e.PlanOrderCapacity(3000, 10, 2000) // volume cap 200
	if cap.FirstShares != 200 || cap.Unfilled != 2800 || cap.Reason == "" {
		t.Fatalf("volume cap=%+v, want first 200 unfilled 2800 with reason", cap)
	}
	cap = e.PlanOrderCapacity(3000, 10, 0)
	if cap.FirstShares != 0 || cap.Unfilled != 3000 {
		t.Fatalf("zero volume with participation cap=%+v, want no fill", cap)
	}
}

func TestPlanOrderCapacityCancelAndRetry(t *testing.T) {
	e := capacityEngine()
	e.Config.Execution.MaxVolumeParticipationPct = 0.1
	e.Config.Execution.PartialFillMode = model.PartialFillCancel
	cap := e.PlanOrderCapacity(1000, 10, 500) // by volume 50 < 1000
	if cap.FirstShares != 0 || cap.Unfilled != 1000 || cap.Reason != "liquidity_cap" {
		t.Fatalf("cancel capacity=%+v", cap)
	}
	e.Config.Execution.PartialFillMode = model.PartialFillRetry
	cap = e.PlanOrderCapacity(1000, 10, 500)
	if cap.FirstShares != 0 {
		// 50 shares floors to 0 lots when the order is not fully fillable.
		t.Fatalf("retry first=%d, want 0 (below one lot)", cap.FirstShares)
	}
	cap = e.PlanOrderCapacity(1000, 10, 2500) // 250 shares = 2 lots
	if cap.FirstShares != 200 || cap.RetryRemaining != 800 || cap.Unfilled != 0 {
		t.Fatalf("retry capacity=%+v, want first=200 retry=800 unfilled=0", cap)
	}
	e.Config.Execution.PartialFillMode = model.PartialFillAllow
	cap = e.PlanOrderCapacity(1000, 10, 2500)
	if cap.FirstShares != 200 || cap.RetryRemaining != 0 || cap.Unfilled != 800 {
		t.Fatalf("allow capacity=%+v, want first=200 unfilled=800", cap)
	}
}

func TestRetryLiquidityLimitUpAndImpact(t *testing.T) {
	e := capacityEngine()
	e.MinuteLevel = "minute"
	e.Config.Execution.MaxVolumeParticipationPct = 0.1
	bar := model.SelectionBar{Code: "000001", Board: "main", PreClose: 10}
	e.MinuteLoader = func(code string) ([]model.MinuteBar, bool) {
		return []model.MinuteBar{
			{TS: "09:31", Open: 11, High: 11, Low: 11, Close: 11, Volume: 1000},   // locked, no retry fill
			{TS: "10:00", Open: 11, High: 11, Low: 10.9, Close: 11, Volume: 2000}, // opened, 200 shares available
			{TS: "10:01", Open: 11, High: 11, Low: 10.8, Close: 11, Volume: 1000},
		}, true
	}
	slices := e.RetryLiquidity(bar, "buy", 11, 11, 9, 0, 350)
	if len(slices) != 2 || slices[0].Shares != 200 || slices[0].MinuteIndex != 1 || slices[1].Shares != 100 || slices[1].MinuteIndex != 2 {
		t.Fatalf("retry slices=%+v, want 200@10:00 + 100@10:01", slices)
	}
	e.Config.Fees.Slippage = 0.001
	e.Config.Fees.ImpactCoef = 0.1
	price := e.BuyFillForShares(10, 11, 10.6, 200, 5000)
	want := RoundPrice(10 * (1 + 0.001 + 0.1*200.0/5000.0))
	if math.Abs(price-want) > 1e-9 {
		t.Fatalf("impact buy fill=%v, want %v", price, want)
	}
}
