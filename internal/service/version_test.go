package service

import "testing"

func TestSemverParseAndCompare(t *testing.T) {
	valid := []string{"0.0.0", "1.0.0", "1.2.3", "10.20.30"}
	for _, raw := range valid {
		if _, err := parseSemver(raw); err != nil {
			t.Fatalf("parseSemver(%q): %v", raw, err)
		}
	}
	invalid := []string{"", "1", "1.2", "v1.2.3", "01.2.3", "1.2.3-beta", "1..2"}
	for _, raw := range invalid {
		if _, err := parseSemver(raw); err == nil {
			t.Fatalf("parseSemver(%q) unexpectedly succeeded", raw)
		}
	}

	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "1.0.1", -1},
		{"1.2.0", "1.1.9", 1},
		{"2.0.0", "1.99.99", 1},
		{"0.9.9", "0.10.0", -1},
	}
	for _, c := range cases {
		a, _ := parseSemver(c.a)
		b, _ := parseSemver(c.b)
		if got := compareSemver(a, b); got != c.want {
			t.Fatalf("compareSemver(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
