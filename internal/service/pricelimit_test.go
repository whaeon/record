package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestLimitRatioOn(t *testing.T) {
	cases := []struct {
		board string
		isST  bool
		date  string
		want  float64
	}{
		{"main", false, "2026-12-11", 0.10},
		{"main", true, "2026-07-05", 0.05}, // 主板 ST 5%，调整前
		{"main", true, "2026-07-06", 0.10}, // 调整生效当天
		{"main", true, "2026-12-11", 0.10}, // 调整后
		{"gem", true, "2026-01-05", 0.20},  // 创业板 ST 不受影响
		{"star", true, "2026-01-05", 0.20}, // 科创板 ST
		{"bse", true, "2026-01-05", 0.30},  // 北交所 ST
		{"", false, "2026-12-11", 0.10},    // 未知板块按主板
		{"weird", false, "2026-12-11", 0.10},
	}
	for _, c := range cases {
		if got := limitRatioOn(c.board, c.isST, c.date); got != c.want {
			t.Fatalf("%s st=%v %s: got %v want %v", c.board, c.isST, c.date, got, c.want)
		}
	}
}

func TestLimitPricesRounding(t *testing.T) {
	cases := []struct {
		preClose float64
		ratio    float64
		up       float64
		down     float64
	}{
		{10, 0.10, 11.00, 9.00},
		{10.05, 0.10, 11.06, 9.05}, // 11.055 半入 → 11.06；9.045 → 9.05
		{2.67, 0.10, 2.94, 2.40},   // 2.937 → 2.94；2.403 → 2.40
		{10, 0.05, 10.50, 9.50},
		{10, 0.20, 12.00, 8.00},
		{10, 0.30, 13.00, 7.00},
	}
	for _, c := range cases {
		up, down, ok := limitPrices(c.preClose, c.ratio)
		if !ok || up != c.up || down != c.down {
			t.Fatalf("pre=%v ratio=%v: got up=%v down=%v ok=%v, want %v/%v", c.preClose, c.ratio, up, down, ok, c.up, c.down)
		}
	}
	if _, _, ok := limitPrices(0, 0.1); ok {
		t.Fatal("pre_close 0 must be unusable")
	}
	if _, _, ok := limitPrices(10, 0); ok {
		t.Fatal("ratio 0 must be unusable")
	}
}

func TestLimitSessionShapes(t *testing.T) {
	oneWord := model.SelectionBar{Open: 11, High: 11, Low: 11, Close: 11}
	if !oneWordUp(oneWord, 11) {
		t.Fatal("locked limit-up should be one-word")
	}
	if openedAfterSeal(oneWord, 11) {
		t.Fatal("one-word must not count as opened")
	}
	touchedThenOpened := model.SelectionBar{Open: 10.5, High: 11, Low: 10.2, Close: 10.8}
	if oneWordUp(touchedThenOpened, 11) {
		t.Fatal("board that opened is not one-word")
	}
	if !openedAfterSeal(touchedThenOpened, 11) {
		t.Fatal("touched then traded below must count as opened")
	}
	lockedDown := model.SelectionBar{Open: 9, High: 9, Low: 9, Close: 9}
	if !oneWordDown(lockedDown, 9) {
		t.Fatal("locked limit-down should be one-word")
	}
}

func TestSellFillRules(t *testing.T) {
	// Opens above limit-down: sell at open.
	if price, ok := sellFillAtOpen(model.SelectionBar{Open: 9.5, High: 10, Low: 9.2}, 9); !ok || price != 9.5 {
		t.Fatalf("open above down: %v %v", price, ok)
	}
	// Opens at limit-down: cannot sell at the open.
	if _, ok := sellFillAtOpen(model.SelectionBar{Open: 9, High: 9.6, Low: 9}, 9); ok {
		t.Fatal("open at limit-down must not fill at the open")
	}
	// Closes at limit-down but the board opened: fill at limit-down.
	if price, ok := sellFillAtClose(model.SelectionBar{Open: 9.6, High: 9.6, Low: 9, Close: 9}, 9); !ok || price != 9 {
		t.Fatalf("close at down with opened board: %v %v", price, ok)
	}
	// One-word limit-down: cannot sell.
	if _, ok := sellFillAtClose(model.SelectionBar{Open: 9, High: 9, Low: 9, Close: 9}, 9); ok {
		t.Fatal("one-word limit-down must not fill")
	}
	// Ordinary close above limit-down: sell at close.
	if price, ok := sellFillAtClose(model.SelectionBar{Open: 9.6, High: 9.8, Low: 9.4, Close: 9.7}, 9); !ok || price != 9.7 {
		t.Fatalf("ordinary close: %v %v", price, ok)
	}
}

func TestPositionAvailableShares(t *testing.T) {
	pos := &btPosition{
		Shares: 600,
		Lots: []btLot{
			{Date: "2026-12-09", Shares: 200},
			{Date: "2026-12-10", Shares: 400},
		},
	}
	if got := pos.availableShares("2026-12-10"); got != 200 {
		t.Fatalf("available on 12-10 = %d, want 200 (T+1)", got)
	}
	if got := pos.availableShares("2026-12-11"); got != 600 {
		t.Fatalf("available on 12-11 = %d, want 600", got)
	}
	pos.Lots = append(pos.Lots, btLot{Date: "2026-12-11", Shares: 100})
	pos.Shares += 100
	if got := pos.availableShares("2026-12-11"); got != 600 {
		t.Fatalf("same-day add must stay locked, got %d", got)
	}
}

func TestContextForUsesRealLimitPrices(t *testing.T) {
	cfg := defaultBacktestConfig()
	e := newBacktestEngine(0, model.StrategyIR{}, cfg, &backtestPlan{dates: []string{"2026-12-11"}})
	e.lastDate = "2026-12-11"
	pos := &btPosition{Shares: 100, Cost: 1000, Tranches: 1}
	bar := model.SelectionBar{Board: "main", PreClose: 10, Open: 10.5, High: 10.8, Low: 10.4, Close: 10.6}
	ctx := e.contextFor(pos, bar, bar.Open, 1)
	if ctx.LimitPrice != 11 || ctx.LimitDown != 9 {
		t.Fatalf("limit prices = %v/%v, want 11/9", ctx.LimitPrice, ctx.LimitDown)
	}
	if ctx.OpenLimit {
		t.Fatal("opening at 10.5 is not a limit-up open")
	}
	if ctx.OneWord {
		t.Fatal("ordinary session must not be one-word")
	}
	if ctx.AtLimitUp || ctx.AtLimitDown {
		t.Fatal("price inside the band must not sit on a limit")
	}
	// A stock that opens at the limit-up price must report OpenLimit, and the
	// same session is not a one-word board unless the low also stays there.
	limitOpen := model.SelectionBar{Board: "main", PreClose: 10, Open: 11, High: 11, Low: 10.6, Close: 11}
	ctx = e.contextFor(pos, limitOpen, limitOpen.Open, 1)
	if !ctx.OpenLimit || ctx.OneWord {
		t.Fatalf("open at limit: openLimit=%v oneWord=%v", ctx.OpenLimit, ctx.OneWord)
	}
}
