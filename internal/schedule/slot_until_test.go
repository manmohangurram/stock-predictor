package schedule

import (
	"testing"
	"time"
)

func TestTheLoopWakesOnTheNextAttempt(t *testing.T) {
	cases := []struct {
		at   time.Time
		want time.Duration
	}{
		{ist(2026, 11, 17, 9, 0), 5 * time.Minute},
		{ist(2026, 11, 17, 9, 6), 14 * time.Minute},
		{ist(2026, 11, 17, 9, 51), 4*time.Hour + 54*time.Minute},
		{ist(2026, 11, 17, 14, 50), 10 * time.Minute},
		{ist(2026, 11, 17, 15, 30), 17*time.Hour + 35*time.Minute},
	}
	for _, c := range cases {
		if got := NextBoundary(c.at, rush); got != c.want {
			t.Fatalf("%s: got %s want %s", c.at, got, c.want)
		}
	}
}

func TestTheWeekendIsSkipped(t *testing.T) {
	// Friday after the last attempt reaches Monday's first one.
	got := NextBoundary(ist(2026, 11, 13, 16, 0), rush)
	want := 65*time.Hour + 5*time.Minute
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestNoAttemptsIsNoBoundary(t *testing.T) {
	if got := NextBoundary(ist(2026, 11, 17, 10, 0), nil); got != 0 {
		t.Fatalf("%s", got)
	}
}
