// Package schedule holds the market clock: when the exchange is open and when a trade plan
// has a slot.
package schedule

import (
	"fmt"
	"time"
)

// NSE session. Polling starts five minutes before the open and stops five after the close.
func InStockWindow(now time.Time) bool {
	ist := now.UTC().Add(330 * time.Minute) // 15:30 IST == 10:00 UTC; NSE has no DST
	if ist.Weekday() == time.Saturday || ist.Weekday() == time.Sunday {
		return false
	}
	mins := ist.Hour()*60 + ist.Minute()
	// The session is 09:15–15:30; the wider 09:00–16:00 window picks up the open and the close.
	return mins >= 9*60 && mins <= 16*60
}

// AttemptLive is how long an attempt owns the clock: the gap between two attempts, so a tick that
// wakes late still belongs to the attempt it was meant for.
const AttemptLive = 15 * time.Minute

// SlotAt is the attempt the clock is in, for attempts given as seconds of the IST day.
func SlotAt(now time.Time, attempts []int) (string, bool) {
	ist := now.UTC().Add(330 * time.Minute)
	if ist.Weekday() == time.Saturday || ist.Weekday() == time.Sunday {
		return "", false
	}
	secs := ist.Hour()*3600 + ist.Minute()*60 + ist.Second()
	at := -1
	for _, a := range attempts {
		if a <= secs && secs < a+int(AttemptLive/time.Second) && a > at {
			at = a
		}
	}
	if at < 0 {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d", ist.Year(), int(ist.Month()), ist.Day(),
		at/3600, at%3600/60, at%60), true
}

// NextBoundary is the wait until the next attempt on a weekday; zero when the set is empty.
func NextBoundary(now time.Time, attempts []int) time.Duration {
	ist := now.UTC().In(time.FixedZone("IST", 330*60))
	for day := 0; day < 5; day++ {
		d := ist.AddDate(0, 0, day)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		for _, a := range attempts {
			at := time.Date(d.Year(), d.Month(), d.Day(), a/3600, a%3600/60, a%60, 0, d.Location())
			if at.After(ist) {
				return at.Sub(ist)
			}
		}
	}
	return 0
}

// ISTSeconds is the time of day in IST, for comparing against an attempt.
func ISTSeconds(now time.Time) int {
	ist := now.UTC().Add(330 * time.Minute)
	return ist.Hour()*3600 + ist.Minute()*60 + ist.Second()
}

// ISTDay is YYYY-MM-DD of the current IST day — the unit the daily gates are written in.
func ISTDay(now time.Time) string {
	ist := now.UTC().Add(330 * time.Minute)
	return fmt.Sprintf("%04d-%02d-%02d", ist.Year(), int(ist.Month()), ist.Day())
}

var istZone = time.FixedZone("IST", 330*60)

// WireSlotDue says the day's wire read may start: 08:30 IST on weekdays, 18:30 on Sunday.
func WireSlotDue(now time.Time) bool {
	ist := now.UTC().In(istZone)
	secs := ist.Hour()*3600 + ist.Minute()*60 + ist.Second()
	switch ist.Weekday() {
	case time.Sunday:
		return secs >= 18*3600+1800
	case time.Saturday:
		return false
	}
	return secs >= 8*3600+1800
}

// NextWireSlot is the next opening of the wire slot strictly after now.
func NextWireSlot(now time.Time) time.Time {
	ist := now.UTC().In(istZone)
	for day := 0; day < 8; day++ {
		d := ist.AddDate(0, 0, day)
		var at time.Time
		switch d.Weekday() {
		case time.Saturday:
			continue
		case time.Sunday:
			at = time.Date(d.Year(), d.Month(), d.Day(), 18, 30, 0, 0, istZone)
		default:
			at = time.Date(d.Year(), d.Month(), d.Day(), 8, 30, 0, 0, istZone)
		}
		if at.After(ist) {
			return at
		}
	}
	return ist
}

// IPOSlotDue is the first tick at or after 08:30 IST on a weekday: NSE publishes its issue list
// for the day by then.
func IPOSlotDue(now time.Time) bool {
	ist := now.UTC().In(istZone)
	switch ist.Weekday() {
	case time.Saturday, time.Sunday:
		return false
	}
	return ist.Hour()*3600+ist.Minute()*60+ist.Second() >= 8*3600+1800
}

// NextIPOSlot is the next 08:30 IST weekday strictly after now.
// AnalyseWindow is the analyser's: every day, the pre-open and the session. A weekend or a holiday
// still reads what arrived since the last pass, so Monday starts from Sunday evening.
func AnalyseWindow(now time.Time) bool { return newsHours(now, true) }

// SessionWindow is when a new headline may ask for a per-stock decision: the exchange's weekdays.
func SessionWindow(now time.Time) bool { return newsHours(now, false) }

func newsHours(now time.Time, anyDay bool) bool {
	ist := now.UTC().In(istZone)
	if !anyDay && (ist.Weekday() == time.Saturday || ist.Weekday() == time.Sunday) {
		return false
	}
	secs := ist.Hour()*3600 + ist.Minute()*60 + ist.Second()
	return secs >= 9*3600 && secs <= 15*3600+1800
}

// UntilOpen is how long until the next 09:00 IST, so the first run of a day lands on the hour
// rather than at the end of an off-hours sleep.
func UntilOpen(now time.Time) time.Duration {
	ist := now.UTC().In(istZone)
	open := time.Date(ist.Year(), ist.Month(), ist.Day(), 9, 0, 0, 0, istZone)
	if !open.After(ist) {
		open = open.AddDate(0, 0, 1)
	}
	return open.Sub(ist)
}

func NextIPOSlot(now time.Time) time.Time {
	ist := now.UTC().In(istZone)
	for day := 0; day < 8; day++ {
		d := ist.AddDate(0, 0, day)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		at := time.Date(d.Year(), d.Month(), d.Day(), 8, 30, 0, 0, istZone)
		if at.After(ist) {
			return at
		}
	}
	return ist
}
