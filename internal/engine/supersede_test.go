package engine

import (
	"testing"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
)

func TestANewTradePlanRetiresTheOneItReplaces(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)
	id := ids.New()
	mustExec(t, p,
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, id)

	// A plan is a group of rows that point at their first leg.
	insert := func(planID, status, mode string, at time.Time) {
		mustExec(t, p,
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode, kind, plan_id)
             VALUES (?, ?, 'BUY', 1, 100, '2030-01-01T00:00:00Z', '{"plan":true}',
                ?, ?, ?, 'plan', ?)`,
			ids.New(), id, at.Format(time.RFC3339), status, mode, planID)
	}
	older := ids.New()
	insert(older, "pending", "trade", now.Add(-time.Hour))
	approved := ids.New()
	insert(approved, "approved", "trade", now.Add(-2*time.Hour))
	long := ids.New()
	insert(long, "pending", "long", now.Add(-time.Hour))
	keep := ids.New()
	insert(keep, "pending", "trade", now)

	if err := supersedePendingPlans(repo.For(p), keep, now); err != nil {
		t.Fatal(err)
	}

	status := func(planID string) string {
		var s string
		if err := p.QueryRow("SELECT status FROM signals WHERE plan_id = ?", planID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := status(older); got != "rejected" {
		t.Fatalf("the replaced plan is still %s", got)
	}
	if got := status(approved); got != "approved" {
		t.Fatalf("an approved plan was touched: %s", got)
	}
	if got := status(long); got != "pending" {
		t.Fatalf("the long purse's plan was touched: %s", got)
	}
	if got := status(keep); got != "pending" {
		t.Fatalf("the new plan was retired by its own write: %s", got)
	}
}
