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

func TestTheWireSlotOpensOnWeekdaysAndSundayEvening(t *testing.T) {
	cases := []struct {
		at    time.Time
		open  bool
		label string
	}{
		{ist(2026, 12, 7, 8, 29), false, "Monday before 08:30"},
		{ist(2026, 12, 7, 8, 30), true, "Monday at 08:30"},
		{ist(2026, 12, 11, 10, 0), true, "Friday mid-morning"},
		{ist(2026, 12, 12, 10, 0), false, "Saturday"},
		{ist(2026, 12, 13, 18, 29), false, "Sunday before 18:30"},
		{ist(2026, 12, 13, 18, 30), true, "Sunday 18:30"},
	}
	for _, c := range cases {
		if got := WireSlotDue(c.at); got != c.open {
			t.Fatalf("%s: got %v want %v", c.label, got, c.open)
		}
	}
}

func TestTheNextWireSlotSkipsSaturday(t *testing.T) {
	if got := NextWireSlot(ist(2026, 12, 11, 10, 0)); !got.Equal(ist(2026, 12, 13, 18, 30)) {
		t.Fatalf("Friday after the read: got %s", got)
	}
	if got := NextWireSlot(ist(2026, 12, 10, 6, 0)); !got.Equal(ist(2026, 12, 10, 8, 30)) {
		t.Fatalf("Thursday before the slot: got %s", got)
	}
	if got := NextWireSlot(ist(2026, 12, 13, 19, 0)); !got.Equal(ist(2026, 12, 14, 8, 30)) {
		t.Fatalf("Sunday after the read: got %s", got)
	}
}

func TestTheAnalyserWindowIsThePreOpenAndTheSession(t *testing.T) {
	ist := time.FixedZone("IST", 330*60)
	cases := []struct {
		at   string
		want bool
	}{
		{"2026-12-07T08:59:00", false},
		{"2026-12-07T09:00:00", true},
		{"2026-12-07T12:30:00", true},
		{"2026-12-07T15:30:00", true},
		{"2026-12-07T15:31:00", false},
		{"2026-12-07T20:00:00", false},
		{"2026-12-05T11:00:00", true},
	}
	for _, c := range cases {
		at, err := time.ParseInLocation("2006-01-02T15:04:05", c.at, ist)
		if err != nil {
			t.Fatal(err)
		}
		if got := AnalyseWindow(at.UTC()); got != c.want {
			t.Errorf("%s → %v, want %v", c.at, got, c.want)
		}
	}
}

func TestSessionWindowKeepsTheWeekend(t *testing.T) {
	ist := time.FixedZone("IST", 330*60)
	sat, _ := time.ParseInLocation("2006-01-02T15:04:05", "2026-12-05T11:00:00", ist)
	mon, _ := time.ParseInLocation("2006-01-02T15:04:05", "2026-12-07T11:00:00", ist)
	if SessionWindow(sat.UTC()) {
		t.Error("a Saturday may not ask for a per-stock decision")
	}
	if !SessionWindow(mon.UTC()) {
		t.Error("a Monday morning may")
	}
}

func TestUntilOpenIsTheNextNine(t *testing.T) {
	ist := time.FixedZone("IST", 330*60)
	at, _ := time.ParseInLocation("2006-01-02T15:04:05", "2026-12-05T07:30:00", ist)
	if got := UntilOpen(at.UTC()); got != 90*time.Minute {
		t.Errorf("07:30 → %v, want 1h30m", got)
	}
	after, _ := time.ParseInLocation("2006-01-02T15:04:05", "2026-12-05T16:10:00", ist)
	if got := UntilOpen(after.UTC()); got <= 0 || got > 17*time.Hour {
		t.Errorf("16:10 → %v, want tomorrow's open", got)
	}
}
