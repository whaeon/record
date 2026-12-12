package service

import (
	"testing"

	"github.com/whaeon/record/internal/repository"
)

func TestIsLimitDownUsesBoardBand(t *testing.T) {
	cases := []struct {
		name string
		bar  repository.MarketBar
		want bool
	}{
		{"main ordinary at -10%", repository.MarketBar{PreClose: 10, Close: 9, Board: "main"}, true},
		{"main ordinary above limit", repository.MarketBar{PreClose: 10, Close: 9.49, Board: "main"}, false},
		{"main ST at -10%", repository.MarketBar{PreClose: 10, Close: 9, Board: "main", IsST: true}, true},
		{"main ST at -5% is not limit-down", repository.MarketBar{PreClose: 10, Close: 9.5, Board: "main", IsST: true}, false},
		{"gem at -20%", repository.MarketBar{PreClose: 10, Close: 8, Board: "gem"}, true},
		{"star at -19% is not limit-down", repository.MarketBar{PreClose: 10, Close: 8.1, Board: "star"}, false},
		{"bse at -30%", repository.MarketBar{PreClose: 10, Close: 7, Board: "bse"}, true},
	}
	for _, c := range cases {
		if got := isLimitDown(c.bar); got != c.want {
			t.Fatalf("%s: got %v", c.name, got)
		}
	}
}
