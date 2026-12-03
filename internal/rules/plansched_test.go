package rules

import (
	"strings"
	"testing"
)

func TestAClockIsTwentyFourHourAndMayCarrySeconds(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"09:05", 9*3600 + 5*60, true},
		{"09:05:30", 9*3600 + 5*60 + 30, true},
		{"9:05", 9*3600 + 5*60, true},
		{" 15:29:59 ", 15*3600 + 29*60 + 59, true},
		{"24:00", 0, false},
		{"09:5", 0, false},
		{"09:60", 0, false},
		{"", 0, false},
		{"nine", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseClock(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("%q: got %d,%v want %d,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestARangeAsksEveryCadenceThroughItsEnd(t *testing.T) {
	p := PlanPurse{Ranges: []PlanRange{
		{From: "09:05:00", To: "10:00:00", Every: 900},
		{From: "14:45:00", To: "15:15:00", Every: 900},
	}}
	got := p.Attempts()
	want := []int{
		9*3600 + 5*60, 9*3600 + 20*60, 9*3600 + 35*60, 9*3600 + 50*60,
		14*3600 + 45*60, 15 * 3600, 15*3600 + 15*60,
	}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
}

func TestTheDefaultsAreValid(t *testing.T) {
	s := DefaultPlanSchedule()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if !s.Stock.Daily() || s.Stock.Days != 1 {
		t.Fatalf("stocks ask in days: %+v", s.Stock)
	}
	if got := s.AllAttempts(); len(got) != 7 {
		t.Fatalf("seven boundaries to wake on: %v", got)
	}
}

func TestTwoRangesMayNotOverlap(t *testing.T) {
	s := DefaultPlanSchedule()
	s.Trade.Ranges[1] = PlanRange{From: "09:50:00", To: "11:00:00", Every: 900}
	err := s.Validate()
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("want an overlap refusal, got %v", err)
	}
	s.Trade.Ranges[1] = PlanRange{From: "10:00:00", To: "11:00:00", Every: 900}
	if err := s.Validate(); err != nil {
		t.Fatalf("adjacent ranges are allowed: %v", err)
	}
}

func TestABadScheduleIsRefusedWithTheReason(t *testing.T) {
	cases := []struct {
		mutate func(*PlanSchedule)
		want   string
	}{
		{func(s *PlanSchedule) { s.Trade.Ranges[0].To = "09:00:00" }, "end has to be after the start"},
		{func(s *PlanSchedule) { s.Trade.Ranges[0] = PlanRange{From: "08:00", To: "09:30", Every: 900} }, "inside 09:00"},
		{func(s *PlanSchedule) { s.Trade.Ranges[0].Every = 90 }, "whole minutes"},
		{func(s *PlanSchedule) { s.Trade.Ranges[0].Every = 30 }, "1 to 240"},
		{func(s *PlanSchedule) { s.Stock.Days = 0 }, "1 to 30 days"},
		{func(s *PlanSchedule) { s.Fund.Days = 31 }, "1 to 30 days"},
		{func(s *PlanSchedule) {
			s.Trade.Ranges = append(s.Trade.Ranges,
				PlanRange{From: "11:00", To: "11:30", Every: 900},
				PlanRange{From: "12:00", To: "12:30", Every: 900})
		}, "at most three"},
	}
	for _, c := range cases {
		s := DefaultPlanSchedule()
		c.mutate(&s)
		err := s.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("want %q, got %v", c.want, err)
		}
	}
}

func TestADayPurseWaitsItsInterval(t *testing.T) {
	if !PlanDueToday("", "2026-12-03", 3) {
		t.Fatal("never asked is due")
	}
	if PlanDueToday("2026-12-03", "2026-12-03", 1) {
		t.Fatal("asked today, so not again today")
	}
	if PlanDueToday("2026-12-01", "2026-12-03", 3) {
		t.Fatal("three days means three days")
	}
	if !PlanDueToday("2026-11-30", "2026-12-03", 3) {
		t.Fatal("three days have passed")
	}
}
