package main

import (
	"testing"
	"time"

	"stock-predictor/internal/rules"
)

func TestTheOffHoursIntervalDrivesTheFullCycle(t *testing.T) {
	rt := rules.DefaultRuntime()
	rt.PollSecs = 900
	rt.OffHoursSecs = 300
	off := time.Date(2026, 12, 28, 16, 30, 0, 0, time.UTC) // 22:00 IST, closed
	if !fullCycleDue(off.Add(-5*time.Minute), off, rt) {
		t.Fatal("off-hours must use off_hours_secs for the cycle")
	}
	in := time.Date(2026, 12, 28, 5, 30, 0, 0, time.UTC) // 11:00 IST, open
	if fullCycleDue(in.Add(-5*time.Minute), in, rt) {
		t.Fatal("the session must keep poll_secs")
	}
	if !fullCycleDue(in.Add(-15*time.Minute), in, rt) {
		t.Fatal("the session must cycle after poll_secs")
	}
}
