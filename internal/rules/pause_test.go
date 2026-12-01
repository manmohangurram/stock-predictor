package rules

import (
	"testing"
	"time"
)

func TestEachPurseKeepsItsOwnWindow(t *testing.T) {
	p := pool(t)
	stockFrom, stockTo := "2026-11-01", "2026-11-30"
	mfFrom, mfTo := "2026-11-20", "2026-12-10"
	reason := "salary is late"
	if err := SetPause(p, PausePatch{
		Reason: &reason,
		Purses: map[string]PauseSpanPatch{
			PurseStock: {From: &stockFrom, To: &stockTo},
			PurseFund:  {From: &mfFrom, To: &mfTo},
		},
	}); err != nil {
		t.Fatal(err)
	}

	early := time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC)
	w, err := PauseFor(p, early)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Pauses(PurseStock) || w.Pauses(PurseFund) || w.Pauses(PurseTrade) {
		t.Fatalf("on 15 Nov only stocks are paused: %+v", w)
	}
	if !w.Active || w.Reason != reason {
		t.Fatalf("%+v", w)
	}

	late := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	w, _ = PauseFor(p, late)
	if w.Pauses(PurseStock) || !w.Pauses(PurseFund) || w.Pauses(PurseTrade) {
		t.Fatalf("on 2 Dec only funds are paused: %+v", w)
	}

	after := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	w, _ = PauseFor(p, after)
	if w.Active || w.Pauses(PurseFund) {
		t.Fatalf("both windows lapsed: %+v", w)
	}
}

func TestAPauseWithOneDateClearsItself(t *testing.T) {
	p := pool(t)
	from, to := "2026-11-01", "2026-11-30"
	if err := SetPause(p, PausePatch{Purses: map[string]PauseSpanPatch{
		PurseTrade: {From: &from, To: &to},
	}}); err != nil {
		t.Fatal(err)
	}
	empty := ""
	if err := SetPause(p, PausePatch{Purses: map[string]PauseSpanPatch{
		PurseTrade: {From: &empty},
	}}); err != nil {
		t.Fatal(err)
	}
	w, err := PauseFor(p, time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	span := w.Purses[PurseTrade]
	if span.From != "" || span.To != "" || span.Active {
		t.Fatalf("a half-written window must clear itself: %+v", span)
	}
}

func TestAPauseEndCannotPrecedeItsStart(t *testing.T) {
	p := pool(t)
	from, to := "2026-11-30", "2026-11-01"
	if err := SetPause(p, PausePatch{Purses: map[string]PauseSpanPatch{
		PurseFund: {From: &from, To: &to},
	}}); err == nil {
		t.Fatal("a backwards window was accepted")
	}
}

func TestAPauseRefusesAnUnknownPurse(t *testing.T) {
	p := pool(t)
	from, to := "2026-11-01", "2026-11-30"
	if err := SetPause(p, PausePatch{Purses: map[string]PauseSpanPatch{
		"gold": {From: &from, To: &to},
	}}); err == nil {
		t.Fatal("an unknown purse was accepted")
	}
}

func TestAPauseLeavesPursesItDoesNotNameAlone(t *testing.T) {
	p := pool(t)
	from, to := "2026-11-01", "2026-11-30"
	if err := SetPause(p, PausePatch{Purses: map[string]PauseSpanPatch{
		PurseStock: {From: &from, To: &to},
	}}); err != nil {
		t.Fatal(err)
	}
	reason := "half the month"
	if err := SetPause(p, PausePatch{Reason: &reason}); err != nil {
		t.Fatal(err)
	}
	w, _ := PauseFor(p, time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC))
	if !w.Pauses(PurseStock) || w.Reason != reason {
		t.Fatalf("a reason-only write disturbed the window: %+v", w)
	}
}
