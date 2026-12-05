package rules

import (
	"fmt"
	"math"
	"time"
)

// TaxNote is the capital-gains rule a prompt carries, in the runtime's numbers.
func TaxNote(rt Runtime) string {
	return fmt.Sprintf("%.0f%% on a sale within %d months; %.1f%% beyond it, on the year's long-term gains above ₹%.0f",
		rt.STCGTaxPct, rt.LTCGAfterMonths, rt.LTCGTaxPct, rt.LTCGExempt)
}

// TaxOn is the tax on one realised gain, given the holding period and the long-term gains already
// booked this financial year. A loss is never taxed.
func TaxOn(gain float64, bought, sold time.Time, ytdLongTerm float64, rt Runtime) float64 {
	if gain <= 0 {
		return 0
	}
	if !HeldLong(bought, sold, rt.LTCGAfterMonths) {
		return gain * rt.STCGTaxPct / 100.0
	}
	before := math.Max(0, ytdLongTerm-rt.LTCGExempt)
	after := math.Max(0, ytdLongTerm+gain-rt.LTCGExempt)
	return (after - before) * rt.LTCGTaxPct / 100.0
}

// HeldLong reports whether a sale has passed the long-term threshold.
func HeldLong(bought, sold time.Time, months uint32) bool {
	if bought.IsZero() {
		return false
	}
	if months == 0 {
		months = 12
	}
	return !sold.Before(bought.AddDate(0, int(months), 0))
}

// NetOfShortTerm is what a gross percentage move keeps after the short-term rate.
func NetOfShortTerm(grossPct float64, rt Runtime) float64 {
	return grossPct * (1 - rt.STCGTaxPct/100.0)
}

// GrossForNet is the move needed for the net result to reach netPct.
func GrossForNet(netPct float64, rt Runtime) float64 {
	if rt.STCGTaxPct >= 100 {
		return netPct
	}
	return netPct / (1 - rt.STCGTaxPct/100.0)
}
