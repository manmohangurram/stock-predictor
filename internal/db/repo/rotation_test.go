package repo_test

import (
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
)

func TestARotationPairLandsInItsOwnColumns(t *testing.T) {
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	for _, sym := range []string{"SELL.NS", "BUY.NS"} {
		if _, err := pool.Exec(
			`INSERT INTO instruments (id, symbol, class, name, currency, active)
             VALUES (?, ?, 'stock', ?, 'INR', 1)`, ids.New(), sym, sym); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC)
	conf := "high"
	sellID, err := repo.NewSignals(pool).InsertRotationSell(repo.RotationSell{
		Qty: 10, Price: 250.5, ValidUntil: "2026-12-10T15:30:00+05:30",
		ReasonJSON: `{"reasons":["target"]}`, CreatedAt: now, Confidence: &conf, Symbol: "SELL.NS",
	})
	if err != nil {
		t.Fatal(err)
	}
	buyID, err := repo.NewSignals(pool).InsertRotationBuy(repo.RotationBuy{
		Qty: 4, Price: 800, ValidUntil: "2026-12-10T15:30:00+05:30",
		ReasonJSON: `{"reasons":[]}`, CreatedAt: now, Confidence: &conf, PairID: sellID,
		Symbol: "BUY.NS",
	})
	if err != nil {
		t.Fatal(err)
	}

	var id, action, mode, kind, status, confidence, pair string
	var qty, entry, stop, target float64
	if err := pool.QueryRow(
		`SELECT id, action, qty, entry, COALESCE(stop,0), COALESCE(target,0), mode, kind, status,
                COALESCE(confidence,''), COALESCE(pair_id,'')
           FROM signals WHERE id = ?`, buyID).
		Scan(&id, &action, &qty, &entry, &stop, &target, &mode, &kind, &status, &confidence, &pair); err != nil {
		t.Fatal(err)
	}
	if id != buyID || len(id) != 36 {
		t.Fatalf("id column holds %q, want the uuid %q", id, buyID)
	}
	if action != "BUY" || mode != "long" || kind != "rotation" || status != "pending" {
		t.Fatalf("action/mode/kind/status = %s/%s/%s/%s", action, mode, kind, status)
	}
	if qty != 4 || entry != 800 || stop != 0 || target != 0 {
		t.Fatalf("qty/entry/stop/target = %v/%v/%v/%v", qty, entry, stop, target)
	}
	if confidence != "high" {
		t.Fatalf("confidence = %q, want high — the uuid must not land here", confidence)
	}
	if pair != sellID {
		t.Fatalf("pair_id = %q, want the sell id %q", pair, sellID)
	}
	var sellQty float64
	var sellConf string
	if err := pool.QueryRow("SELECT qty, COALESCE(confidence,'') FROM signals WHERE id = ?", sellID).
		Scan(&sellQty, &sellConf); err != nil {
		t.Fatal(err)
	}
	if sellQty != 10 || sellConf != "high" {
		t.Fatalf("sell qty/confidence = %v/%q", sellQty, sellConf)
	}
}
