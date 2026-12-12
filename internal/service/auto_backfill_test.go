package service

import (
	"testing"
	"time"

	"github.com/whaeon/record/internal/model"
)

func TestParseWindowMinutes(t *testing.T) {
	cases := []struct {
		raw        string
		start, end int
	}{
		{"20:00-08:00", 20 * 60, 8 * 60},
		{"00:30-06:15", 30, 6*60 + 15},
		{"bad", 20 * 60, 8 * 60},
		{"24:00-08:00", 20 * 60, 8 * 60},
	}
	for _, c := range cases {
		start, end := parseWindowMinutes(c.raw)
		if start != c.start || end != c.end {
			t.Fatalf("%q: got %d-%d", c.raw, start, end)
		}
	}
}

func TestAutoWindowActive(t *testing.T) {
	s := &SchedulerService{autoStartMin: 20 * 60, autoEndMin: 8 * 60}
	cases := map[int]bool{
		19*60 + 59: false,
		20 * 60:    true,
		23 * 60:    true,
		0:          true,
		7*60 + 59:  true,
		8 * 60:     false,
		12 * 60:    false,
	}
	for minute, want := range cases {
		now := time.Date(2026, 12, 12, minute/60, minute%60, 0, 0, time.Local)
		if got := s.autoWindowActive(now); got != want {
			t.Fatalf("%02d:%02d: got %v want %v", minute/60, minute%60, got, want)
		}
	}
}

func TestMissingTradingDays(t *testing.T) {
	covered := map[string]bool{"2026-12-09": true, "2026-12-10": true}
	got := missingTradingDays("2026-12-08", "2026-12-11", covered)
	want := []string{"2026-12-08", "2026-12-11"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestNthTradingDayBefore(t *testing.T) {
	// 2026-12-11 is a Friday; 20 trading days back is 2026-11-13.
	if got := nthTradingDayBefore("2026-12-11", 20); got != "2026-11-13" {
		t.Fatalf("got %s", got)
	}
	if got := nthTradingDayBefore("2026-12-11", 0); got != "2026-12-11" {
		t.Fatalf("got %s", got)
	}
}

func TestAutoAttemptAndUnits(t *testing.T) {
	jobs := []model.BackfillJob{
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 5, DoneUnits: 5, CreatedAt: "2026-12-12T20:00:00Z", Params: map[string]any{"_auto": true}},
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 5, DoneUnits: 3, CreatedAt: "2026-12-12T21:00:00Z", Params: map[string]any{"_auto": true}},
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 5, DoneUnits: 5, CreatedAt: "2026-12-11T21:00:00Z", Params: map[string]any{"_auto": true}},
		{Dataset: "limit_pool", From: "2026-12-01", To: "2026-12-05", TotalUnits: 9, DoneUnits: 9, CreatedAt: "2026-12-12T22:00:00Z", Params: map[string]any{}},
	}
	if got := autoAttemptCount(jobs, "limit_pool", "2026-12-01", "2026-12-05"); got != 3 {
		t.Fatalf("attempts: got %d", got)
	}
	if got := autoUnitsUsed(jobs, "2026-12-12"); got != 8 {
		t.Fatalf("units: got %d", got)
	}
	if !containsString([]string{"a", "b"}, "b") || containsString(nil, "a") {
		t.Fatal("containsString")
	}
}

func TestNextAutoRunSkipsCollectionWindow(t *testing.T) {
	s := &SchedulerService{autoStartMin: 20 * 60, autoEndMin: 8 * 60, atTime: "15:30", deadline: "23:00"}
	now := time.Date(2026, 12, 12, 19, 30, 0, 0, time.Local)
	next, ok := s.nextAutoRun(now)
	if !ok {
		t.Fatal("no next run")
	}
	if got := next.Format("2006-01-02 15:04"); got != "2026-12-12 23:00" {
		t.Fatalf("got %s", got)
	}
}
