package schedule

import (
	"testing"
	"time"
)

func ist(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.FixedZone("IST", 330*60)).UTC()
}

// The default short-term schedule: four attempts in the opening hour, two into the close.
var rush = []int{
	9*3600 + 5*60, 9*3600 + 20*60, 9*3600 + 35*60, 9*3600 + 50*60,
	14*3600 + 45*60, 15 * 3600,
}

func TestAnAttemptOwnsItsFifteenMinutes(t *testing.T) {
	cases := []struct {
		at   time.Time
		want string
		ok   bool
	}{
		{ist(2026, 11, 11, 9, 5), "2026-11-11T09:05:00", true},
		{ist(2026, 11, 11, 9, 4), "", false},
		{ist(2026, 11, 11, 9, 19), "2026-11-11T09:05:00", true},
		{ist(2026, 11, 11, 9, 20), "2026-11-11T09:20:00", true},
		{ist(2026, 11, 11, 9, 51), "2026-11-11T09:50:00", true},
		{ist(2026, 11, 11, 10, 5), "", false},
		{ist(2026, 11, 11, 10, 4), "2026-11-11T09:50:00", true},
		{ist(2026, 11, 11, 14, 45), "2026-11-11T14:45:00", true},
		{ist(2026, 11, 11, 15, 14), "2026-11-11T15:00:00", true},
		{ist(2026, 11, 11, 15, 16), "", false},
		{ist(2026, 11, 14, 10, 0), "", false},
	}
	for _, c := range cases {
		got, ok := SlotAt(c.at, rush)
		if ok != c.ok || got != c.want {
			t.Fatalf("%s: got %q,%v want %q,%v", c.at, got, ok, c.want, c.ok)
		}
	}
}

func TestInStockWindowIsISTAndWeekdaysOnly(t *testing.T) {
	if InStockWindow(ist(2026, 11, 14, 10, 0)) {
		t.Fatal("Saturday is not a session")
	}
	if !InStockWindow(ist(2026, 11, 16, 9, 30)) {
		t.Fatal("Monday morning is a session")
	}
	if InStockWindow(ist(2026, 11, 16, 17, 0)) {
		t.Fatal("after the close")
	}
}

func TestISTDayUsesTheMarketDay(t *testing.T) {
	// 19:30 UTC is 01:00 IST the next day.
	if got := ISTDay(time.Date(2026, 11, 30, 19, 30, 0, 0, time.UTC)); got != "2026-12-01" {
		t.Fatalf("%q", got)
	}
}

func TestISTSecondsReadsTheMarketClock(t *testing.T) {
	if got := ISTSeconds(ist(2026, 11, 17, 9, 5)); got != 9*3600+5*60 {
		t.Fatalf("%d", got)
	}
}
