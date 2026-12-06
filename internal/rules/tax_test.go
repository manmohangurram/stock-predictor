package rules

import (
	"math"
	"testing"
	"time"
)

func day(y, m, d int) time.Time {
	return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
}

func TestAShortHoldingIsTaxedAtTheShortRate(t *testing.T) {
	rt := DefaultRuntime()
	got := TaxOn(1000, day(2025, 1, 1), day(2025, 6, 1), 0, rt)
	if math.Abs(got-200) > 1e-9 {
		t.Fatalf("short-term tax = %v, want 200", got)
	}
}

func TestALongHoldingUnderTheAllowancePaysNothing(t *testing.T) {
	rt := DefaultRuntime()
	got := TaxOn(1000, day(2024, 1, 1), day(2026, 1, 1), 0, rt)
	if got != 0 {
		t.Fatalf("a gain under the allowance is not taxed: %v", got)
	}
}

func TestALongGainAboveTheAllowanceIsTaxedOnTheExcess(t *testing.T) {
	rt := DefaultRuntime()
	got := TaxOn(200_000, day(2024, 1, 1), day(2026, 1, 1), 0, rt)
	// 200,000 - 125,000 = 75,000 at 12.5%.
	if math.Abs(got-9_375) > 1e-9 {
		t.Fatalf("long-term tax = %v, want 9375", got)
	}
}

func TestTheAllowanceIsSpentOnlyOnceAcrossTheYear(t *testing.T) {
	rt := DefaultRuntime()
	// 100,000 already booked uses most of the allowance, so this gain starts partly taxable.
	got := TaxOn(200_000, day(2024, 1, 1), day(2026, 1, 1), 100_000, rt)
	if math.Abs(got-21_875) > 1e-9 {
		t.Fatalf("tax = %v, want 21875", got)
	}
	// With the allowance already gone, the whole gain is taxable.
	got = TaxOn(200_000, day(2024, 1, 1), day(2026, 1, 1), 200_000, rt)
	if math.Abs(got-25_000) > 1e-9 {
		t.Fatalf("tax = %v, want 25000", got)
	}
}

func TestALossIsNeverTaxed(t *testing.T) {
	rt := DefaultRuntime()
	if got := TaxOn(-5_000, day(2025, 1, 1), day(2026, 6, 1), 0, rt); got != 0 {
		t.Fatalf("a loss must not be taxed: %v", got)
	}
}

func TestTheMonthlyThresholdIsExact(t *testing.T) {
	rt := DefaultRuntime()
	bought := day(2025, 1, 10)
	if HeldLong(bought, bought.AddDate(0, 12, -1), rt.LTCGAfterMonths) {
		t.Fatal("eleven months and twenty-nine days is not long term")
	}
	if !HeldLong(bought, bought.AddDate(0, 12, 0), rt.LTCGAfterMonths) {
		t.Fatal("twelve months is long term")
	}
}

func TestTheGrossMoveNeededToNetTheMinimum(t *testing.T) {
	rt := DefaultRuntime()
	if got := GrossForNet(5, rt); math.Abs(got-6.25) > 1e-9 {
		t.Fatalf("gross = %v, want 6.25", got)
	}
	if got := NetOfShortTerm(10, rt); math.Abs(got-8) > 1e-9 {
		t.Fatalf("net = %v, want 8", got)
	}
}
