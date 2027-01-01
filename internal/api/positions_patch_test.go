package api

import (
	"database/sql"
	"net/http"
	"testing"

	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/trades"
)

func TestPatchingAPositionMovesMoneyWithTheUnits(t *testing.T) {
	pool, r, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	var posID string
	if err := pool.QueryRow("SELECT id FROM positions WHERE instrument_id = ?", id).Scan(&posID); err != nil {
		t.Fatal(err)
	}
	before, err := rules.AvailableIn(pool, models.ModeLong)
	if err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodPatch, "/api/positions/"+posID, map[string]any{"qty": 15}, nil)
	if code != http.StatusOK {
		t.Fatalf("increase: %d %s", code, body)
	}
	after, err := rules.AvailableIn(pool, models.ModeLong)
	if err != nil {
		t.Fatal(err)
	}
	if got := before - after; got < 499.99 || got > 500.01 {
		t.Fatalf("five added units must cost 500 at the average cost, moved %.2f", got)
	}
	code, body = do(t, r, http.MethodPatch, "/api/positions/"+posID, map[string]any{"qty": -1}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("negative qty: %d %s", code, body)
	}
	code, body = do(t, r, http.MethodPatch, "/api/positions/"+posID, map[string]any{"state": "oops"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bad state: %d %s", code, body)
	}
	var qty float64
	var state string
	if err := pool.QueryRow("SELECT qty, state FROM positions WHERE id = ?", posID).Scan(&qty, &state); err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	if qty != 15 || state != "open" {
		t.Fatalf("refused patches changed the row: qty %v state %q", qty, state)
	}
}
