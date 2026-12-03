package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func ptrF(v float64) *float64 { return &v }
func ptrI(v int) *int         { return &v }

func defaults() model.StrategyParams {
	return model.DefaultStrategyParams()
}

// baseBar passes the default conditions: main board, non-ST, not new,
// amplitude within default (no bounds), high > pre*1.05, open not at limit,
// pct > 5.
func baseBar() model.SelectionBar {
	return model.SelectionBar{
		Code:     "600000",
		Name:     "浦发银行",
		Board:    "main",
		ListDate: "2000-01-01",
		IsST:     false,
		Open:     10.0,
		High:     10.8,
		Low:      9.9,
		Close:    10.5,
		PreClose: 10.0,
		PctChg:   5.0 + 1, // 6 > 5
	}
}

func TestScreen_defaultPasses(t *testing.T) {
	if !Screen(defaults(), baseBar()) {
		t.Fatal("expected base bar to pass default conditions")
	}
}

func TestScreen_excludeST(t *testing.T) {
	b := baseBar()
	b.IsST = true
	if Screen(defaults(), b) {
		t.Fatal("ST should be excluded")
	}
}

func TestScreen_mainBoardOnly(t *testing.T) {
	b := baseBar()
	b.Board = "gem"
	if Screen(defaults(), b) {
		t.Fatal("non-main board should be excluded")
	}
}

func TestScreen_highOverPreClose(t *testing.T) {
	b := baseBar()
	b.High = 10.4 // <= 10 * 1.05
	if Screen(defaults(), b) {
		t.Fatal("high not exceeding pre_close*1.05 should fail")
	}
}

func TestScreen_openAtLimit(t *testing.T) {
	b := baseBar()
	b.Open = 11.0 // main board limit = 10*1.1
	if Screen(defaults(), b) {
		t.Fatal("open at limit price should fail")
	}
}

func TestScreen_minPct(t *testing.T) {
	b := baseBar()
	b.PctChg = 5.0 // not > 5
	if Screen(defaults(), b) {
		t.Fatal("pct <= threshold should fail")
	}
}

func TestScreen_consecutive(t *testing.T) {
	b := baseBar()
	b.ConsecutiveCount = ptrI(3)
	if Screen(defaults(), b) {
		t.Fatal("consecutive >= 3 should fail")
	}
	b.ConsecutiveCount = ptrI(2)
	if !Screen(defaults(), b) {
		t.Fatal("consecutive 2 should pass")
	}
}

func TestScreen_amplitudeBounds(t *testing.T) {
	p := defaults()
	p.AmplitudeMin = ptrF(20)
	b := baseBar() // amplitude ~9%
	if Screen(p, b) {
		t.Fatal("amplitude below min should fail")
	}
	p.AmplitudeMin = nil
	p.AmplitudeMax = ptrF(5)
	if Screen(p, b) {
		t.Fatal("amplitude above max should fail")
	}
}

func TestScreen_freeFloatRange(t *testing.T) {
	p := defaults()
	p.FreeFloatMktcapMin = ptrF(20)
	p.FreeFloatMktcapMax = ptrF(100)
	b := baseBar()
	if Screen(p, b) {
		t.Fatal("missing free-float should fail when range required")
	}
	b.FreeFloatMktcap = ptrF(50 * 1e8) // 50 亿
	if !Screen(p, b) {
		t.Fatal("50亿 within [20,100] should pass")
	}
	b.FreeFloatMktcap = ptrF(150 * 1e8)
	if Screen(p, b) {
		t.Fatal("150亿 above max should fail")
	}
}

func TestScreen_priceCeiling(t *testing.T) {
	p := defaults()
	p.MaxPrice = ptrF(5)
	b := baseBar()
	if Screen(p, b) {
		t.Fatal("close above ceiling should fail")
	}
}

func TestScreen_newListing(t *testing.T) {
	p := defaults()
	p.ExcludeNew = true
	b := baseBar()
	b.ListDate = "2026-12-01" // recent
	if Screen(p, b) {
		t.Fatal("recently listed should be excluded")
	}
}
