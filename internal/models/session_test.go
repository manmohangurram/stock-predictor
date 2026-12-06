package models

import "testing"

func TestLastSessionKeepsTheNewestDay(t *testing.T) {
	bars := []Bar{
		{Ts: "2026-12-03T09:15:00+05:30", Close: 1},
		{Ts: "2026-12-04T09:15:00+05:30", Close: 2},
		{Ts: "2026-12-04T15:15:00+05:30", Close: 3},
	}
	got := LastSession(bars)
	if len(got) != 2 {
		t.Fatalf("want the last day's two bars, got %+v", got)
	}
	if got[1].Close != 3 {
		t.Fatalf("the newest bar was dropped: %+v", got)
	}
}

func TestLastSessionOfNothingIsNothing(t *testing.T) {
	if got := LastSession(nil); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}
