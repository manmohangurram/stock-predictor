package rules

import (
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
)

// The month boundary of a pot.
//
// Money arrives once a month and does not roll over: on the first tick of a new month the
// previous balance expires as its own ledger kind, then the allowance is granted. Both are
// inserts — the ledger stays append-only — and the expiry is never counted as a trading
// result.

type MonthReport struct {
	Month   string
	Expired float64
	Granted float64
}

// YYYY-MM in IST — the month the market is in, not the server's month.
func ISTMonth(now time.Time) string {
	ist := now.Add(330 * time.Minute) // 15:30 IST == 10:00 UTC; NSE has no DST
	y, m, _ := ist.Date()
	return fmt.Sprintf("%04d-%02d", y, int(m))
}

func monthKey(mode models.Mode, bucket string) string {
	if bucket != "" {
		return fmt.Sprintf("pot_month_%s_%s", mode, bucket)
	}
	return fmt.Sprintf("pot_month_%s", mode)
}

func grantedKey(mode models.Mode, bucket string) string {
	if bucket != "" {
		return fmt.Sprintf("pot_granted_%s_%s", mode, bucket)
	}
	return fmt.Sprintf("pot_granted_%s", mode)
}

// Idempotent for a given allowance: it grants on the first call of a month, and again only
// if the configured allowance changed — raising it mid-month tops the pot up, lowering it
// takes the difference back as an expiry. Never twice for the same numbers.
func EnsureMonth(pool *sql.DB, mode models.Mode, bucket string, allowance float64, now time.Time) (MonthReport, error) {
	month := ISTMonth(now)
	gKey := grantedKey(mode, bucket)

	seen, err := repo.For(pool).Settings.Get(monthKey(mode, bucket))
	if err != nil {
		return MonthReport{}, err
	}
	found := seen != nil
	var granted float64
	if gv, err := repo.For(pool).Settings.Get(gKey); err == nil && gv != nil {
		if f, perr := strconv.ParseFloat(strings.TrimSpace(*gv), 64); perr == nil {
			granted = f
		}
	}

	sameMonth := found && *seen == month
	if sameMonth && math.Abs(granted-allowance) < 1e-9 {
		return MonthReport{Month: month, Expired: 0, Granted: 0}, nil
	}

	existing, err := CashInBucket(pool, mode, bucket)
	if err != nil {
		return MonthReport{}, err
	}
	expired := 0.0
	if !sameMonth && existing > 0.0 {
		expired = existing
	}
	delta := allowance
	if sameMonth {
		delta = allowance - granted
	}

	entries := []repo.CashEntry{}
	if expired > 0.0 {
		entries = append(entries, repo.CashEntry{
			Kind: string(CashExpiry), Amount: -expired,
			Ref: fmt.Sprintf("unspent allowance expired %s", month), Mode: string(mode), Bucket: bucket,
		})
	}
	if math.Abs(delta) > 1e-9 {
		ref := fmt.Sprintf("allowance %s", month)
		if sameMonth {
			ref = fmt.Sprintf("allowance changed to %v", allowance)
		}
		entries = append(entries, repo.CashEntry{
			Kind: string(CashBudget), Amount: delta, Ref: ref, Mode: string(mode), Bucket: bucket,
		})
	}
	markers := []repo.SettingKV{
		{Key: monthKey(mode, bucket), Value: month},
		{Key: gKey, Value: TrimNumber(allowance)},
	}
	if err := repo.For(pool).CashLedger.PostMonth(entries, markers, now); err != nil {
		return MonthReport{}, err
	}

	return MonthReport{Month: month, Expired: expired, Granted: delta}, nil
}
