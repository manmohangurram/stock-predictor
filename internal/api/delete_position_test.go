package api

import (
	"net/http"
	"testing"

	"stock-predictor/internal/models"
	"stock-predictor/internal/trades"
)

func TestAClosedPositionRowCanBeDeleted(t *testing.T) {
	pool, r, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	var posID string
	if err := pool.QueryRow(
		"SELECT id FROM positions WHERE instrument_id = ? AND state = 'open'", id).Scan(&posID); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodDelete, "/api/positions/"+posID, nil, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("an open position delete answered %d %s", code, body)
	}
	if err := trades.Record(pool, id, trades.SideSell, 10, 120, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	code, body = do(t, r, http.MethodDelete, "/api/positions/"+posID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("a closed position delete answered %d %s", code, body)
	}
	var left int
	if err := pool.QueryRow("SELECT COUNT(*) FROM positions WHERE id = ?", posID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatal("the closed position stayed")
	}
	code, _ = do(t, r, http.MethodDelete, "/api/positions/"+posID, nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("a second delete answered %d", code)
	}
}
