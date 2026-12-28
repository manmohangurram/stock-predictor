package trades

import (
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/ledger"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
)

func setup(t *testing.T) (*sql.DB, string) {
	t.Helper()
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	id := ids.New()
	if _, err := pool.Exec(
		"INSERT INTO instruments (id, symbol, class, name, currency, active) VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)",
		id,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.EnsureMonth(pool, models.ModeLong, "", 100_000, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return pool, id
}

func TestASellDownToZeroKeepsTheRowVisible(t *testing.T) {
	pool, id := setup(t)
	if err := Record(pool, id, SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	if err := Record(pool, id, SideSell, 10, 120, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}

	rows, err := ledger.Positions(pool, models.ModeLong)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Qty != 0 {
		t.Fatalf("the sold-out holding must stay, with 0 units: %+v", rows)
	}
	if rows[0].State != "closed" {
		t.Fatalf("state %q", rows[0].State)
	}

	hist, err := History(pool, nil, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("both fills stay in the history: %+v", hist)
	}
	if hist[0].Name != "Infosys" {
		t.Fatalf("the fill carries its instrument's name: %+v", hist[0])
	}

	// Archiving is what removes it from the ledger.
	if _, err := pool.Exec("UPDATE instruments SET active = 0, archived_at = '2026-11-16T00:00:00Z' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	rows, err = ledger.Positions(pool, models.ModeLong)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("an archived instrument leaves the ledger: %+v", rows)
	}
}

func TestRebuyingAfterAFullExitReusesThePositionRow(t *testing.T) {
	pool, id := setup(t)
	if err := Record(pool, id, SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	if err := Record(pool, id, SideSell, 10, 120, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	if err := Record(pool, id, SideBuy, 5, 90, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}

	rows, err := ledger.Positions(pool, models.ModeLong)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("one row per instrument and purse: %+v", rows)
	}
	if rows[0].State != "open" || rows[0].Qty != 5 || math.Abs(rows[0].AvgCost-90) > 1e-9 {
		t.Fatalf("the row must reopen at the new buy: %+v", rows[0])
	}
}

func TestEditingAFillUnarchivesItsInstrument(t *testing.T) {
	pool, id := setup(t)
	if err := Record(pool, id, SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec("UPDATE instruments SET active = 0, archived_at = '2026-11-16T00:00:00Z' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}

	var tradeID string
	if err := pool.QueryRow("SELECT id FROM trades LIMIT 1").Scan(&tradeID); err != nil {
		t.Fatal(err)
	}
	newQty := 12.0
	if err := Edit(pool, tradeID, &newQty, nil, nil); err != nil {
		t.Fatal(err)
	}

	var active int
	var archived sql.NullString
	if err := pool.QueryRow("SELECT active, archived_at FROM instruments WHERE id = ?", id).Scan(&active, &archived); err != nil {
		t.Fatal(err)
	}
	if active != 1 || archived.Valid {
		t.Fatalf("editing an archived fill must restore it: active=%d archived=%v", active, archived)
	}
	rows, err := ledger.Positions(pool, models.ModeLong)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Qty != 12 {
		t.Fatalf("the corrected holding is back: %+v", rows)
	}
}

func TestDeletingASellKeepsTheCostBasis(t *testing.T) {
	for _, tc := range []struct {
		name string
		sell float64
	}{
		{"partial", 5}, {"full", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, id := setup(t)
			if err := Record(pool, id, SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
				t.Fatal(err)
			}
			if err := Record(pool, id, SideSell, tc.sell, 120, nil, nil, models.ModeLong); err != nil {
				t.Fatal(err)
			}
			var sellID string
			if err := pool.QueryRow("SELECT id FROM trades WHERE side = 'sell'").Scan(&sellID); err != nil {
				t.Fatal(err)
			}
			if err := Delete(pool, sellID); err != nil {
				t.Fatal(err)
			}
			var qty, cost float64
			var state string
			if err := pool.QueryRow("SELECT qty, avg_cost, state FROM positions WHERE instrument_id = ?", id).
				Scan(&qty, &cost, &state); err != nil {
				t.Fatal(err)
			}
			if qty != 10 || math.Abs(cost-100) > 1e-9 || state != "open" {
				t.Fatalf("the removed sale became profit: qty %v cost %v state %q", qty, cost, state)
			}
		})
	}
}

func TestEditingASellKeepsTheCostBasis(t *testing.T) {
	pool, id := setup(t)
	if err := Record(pool, id, SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	if err := Record(pool, id, SideSell, 5, 120, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	var sellID string
	if err := pool.QueryRow("SELECT id FROM trades WHERE side = 'sell'").Scan(&sellID); err != nil {
		t.Fatal(err)
	}
	newQty := 6.0
	if err := Edit(pool, sellID, &newQty, nil, nil); err != nil {
		t.Fatal(err)
	}
	var qty, cost, realised float64
	if err := pool.QueryRow("SELECT qty, avg_cost FROM positions WHERE instrument_id = ?", id).
		Scan(&qty, &cost); err != nil {
		t.Fatal(err)
	}
	if qty != 4 || math.Abs(cost-100) > 1e-9 {
		t.Fatalf("an edited sale moved the cost basis: qty %v cost %v", qty, cost)
	}
	if err := pool.QueryRow("SELECT realised FROM trades WHERE id = ?", sellID).Scan(&realised); err != nil {
		t.Fatal(err)
	}
	if math.Abs(realised-120) > 1e-9 {
		t.Fatalf("realised %v, want 120", realised)
	}
}

func TestAFundFillAdjustmentStaysInTheFundPurse(t *testing.T) {
	pool, _ := setup(t)
	fundID := ids.New()
	if _, err := pool.Exec(
		"INSERT INTO instruments (id, symbol, class, name, currency, active) VALUES (?, 'AMFI:118955', 'mutual_fund', 'Fund', 'INR', 1)",
		fundID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.EnsureMonth(pool, models.ModeLong, "mf", 10_000, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := Record(pool, fundID, SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	newPrice := 90.0
	var buyID string
	if err := pool.QueryRow("SELECT id FROM trades WHERE instrument_id = ?", fundID).Scan(&buyID); err != nil {
		t.Fatal(err)
	}
	if err := Edit(pool, buyID, nil, &newPrice, nil); err != nil {
		t.Fatal(err)
	}
	if mf, err := rules.AvailableMF(pool); err != nil || math.Abs(mf-9_100) > 1e-6 {
		t.Fatalf("the edited fund fill must adjust the fund purse: %v %v", mf, err)
	}
	if err := Delete(pool, buyID); err != nil {
		t.Fatal(err)
	}
	if mf, err := rules.AvailableMF(pool); err != nil || math.Abs(mf-10_000) > 1e-6 {
		t.Fatalf("the refund must return to the fund purse: %v %v", mf, err)
	}
	if main, err := rules.AvailableIn(pool, models.ModeLong); err != nil || math.Abs(main-100_000) > 1e-6 {
		t.Fatalf("the stock purse took the fund money: %v %v", main, err)
	}
}

func TestABuyMustFitThePurse(t *testing.T) {
	pool, id := setup(t)
	if err := Record(pool, id, SideBuy, 2000, 100, nil, nil, models.ModeLong); err == nil {
		t.Fatal("buy beyond the allowance accepted")
	}
}

func TestAMutualFundCannotEnterTheTradingPot(t *testing.T) {
	pool, _ := setup(t)
	fundID := "01a1f000-0000-7000-8000-0000000000f1"
	if _, err := pool.Exec(
		"INSERT INTO instruments (id, symbol, class, name, currency, active) VALUES (?, 'F', 'mutual_fund', 'Fund', 'INR', 1)", fundID,
	); err != nil {
		t.Fatal(err)
	}
	if err := Record(pool, fundID, SideBuy, 1, 100, nil, nil, models.ModeTrade); err == nil {
		t.Fatal("a fund entered the trading pot")
	}
}

func TestParseWhenStampsABareDateAtTheClose(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	got, err := ParseWhen("2026-11-13", now)
	if err != nil {
		t.Fatal(err)
	}
	// 15:30 IST == 10:00 UTC.
	if got.Hour() != 10 || got.Minute() != 0 {
		t.Fatalf("got %s", got)
	}
	if _, err := ParseWhen("2099-01-01", now); err == nil {
		t.Fatal("a future fill accepted")
	}
}

// A deleted fill puts its decision back in the queue. The note carries the signal's uuid, so a
// numeric parse would silently never fire.
func TestDeletingAFillReopensItsDecision(t *testing.T) {
	pool, id := setup(t)
	signalID := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, mode, kind, status, filled_qty, filled_price)
         VALUES (?, ?, 'BUY', 5, 100, '2026-12-20T15:30:00+05:30', '{}',
                 '2026-12-09T04:00:00Z', 'long', 'plan', 'approved', 5, 100)`,
		signalID, id); err != nil {
		t.Fatal(err)
	}
	note := "decision " + signalID
	when := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC)
	if err := Record(pool, id, SideBuy, 5, 100, &note, &when, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	var fillID string
	if err := pool.QueryRow("SELECT id FROM trades WHERE note = ?", note).Scan(&fillID); err != nil {
		t.Fatal(err)
	}
	if err := Delete(pool, fillID); err != nil {
		t.Fatal(err)
	}
	var status string
	var filledQty sql.NullFloat64
	if err := pool.QueryRow("SELECT status, filled_qty FROM signals WHERE id = ?", signalID).
		Scan(&status, &filledQty); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || filledQty.Valid {
		t.Fatalf("decision after the delete: status %q, filled_qty %v", status, filledQty)
	}
}
