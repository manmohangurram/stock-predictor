package llm

import (
	"strings"
	"testing"

	"stock-predictor/internal/models"
)

func TestWeeklyFoldsDaysIntoWeeks(t *testing.T) {
	daily := []models.Bar{
		{Ts: "2026-11-02T00:00:00Z", Open: 100, High: 102, Low: 99, Close: 101, Volume: 10},
		{Ts: "2026-11-03T00:00:00Z", Open: 101, High: 105, Low: 100, Close: 104, Volume: 20},
		{Ts: "2026-11-04T00:00:00Z", Open: 104, High: 106, Low: 98, Close: 99, Volume: 30},
		{Ts: "2026-11-09T00:00:00Z", Open: 99, High: 100, Low: 95, Close: 96, Volume: 40},
	}
	weeks := Weekly(daily)
	if len(weeks) != 2 {
		t.Fatalf("weeks %d: %+v", len(weeks), weeks)
	}
	if weeks[0].Open != 100 || weeks[0].High != 106 || weeks[0].Low != 98 ||
		weeks[0].Close != 99 || weeks[0].Volume != 60 {
		t.Fatalf("first week %+v", weeks[0])
	}
	if weeks[1].Close != 96 || weeks[1].Volume != 40 {
		t.Fatalf("second week %+v", weeks[1])
	}
}

func TestFormatSeriesUsesDatesForDailyBars(t *testing.T) {
	bars := []models.Bar{
		{Ts: "2025-12-01T00:00:00Z", Open: 1, High: 2, Low: 0.5, Close: 1.5, Volume: 10},
		{Ts: "2026-12-01T00:00:00Z", Open: 2, High: 3, Low: 1.5, Close: 2.5, Volume: 20},
	}
	out := FormatSeries(bars, true)
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatalf("%q", out)
	}
	if !strings.HasPrefix(lines[0], "2025-12-01 ") || !strings.HasPrefix(lines[1], "2026-12-01 ") {
		t.Fatalf("a year must be visible on a three-year monthly series: %q", out)
	}
}

func TestSeriesHorizonsMatchTheBook(t *testing.T) {
	if interval, span := FirstSeries(models.ModeLong); interval != "1wk" || span != "1y" {
		t.Fatalf("long starts at %s/%s", interval, span)
	}
	if interval, span := DeepSeries(models.ModeLong); interval != "1mo" || span != "3y" {
		t.Fatalf("long deepens to %s/%s", interval, span)
	}
	if interval, span := FirstSeries(models.ModeTrade); interval != "60m" || span != "7d" {
		t.Fatalf("trade starts at %s/%s", interval, span)
	}
	if interval, span := DeepSeries(models.ModeTrade); interval != "1d" || span != "3mo" {
		t.Fatalf("trade deepens to %s/%s", interval, span)
	}
}
