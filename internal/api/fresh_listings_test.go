package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

func TestFreshListingsReturnsThisWeeksRows(t *testing.T) {
	pool, r, _ := setup(t)
	now := time.Now().UTC()
	today := schedule.ISTDay(now)
	old := schedule.ISTDay(now.AddDate(0, 0, -30))
	at := tstamp.From(now)
	repos := repo.For(pool)
	low, high := 90.0, 100.0
	if err := repos.FreshListings.Insert(repo.FreshListing{
		Symbol: "NEWCO.NS", Name: "New Co", BandLow: &low, BandHigh: &high,
		ListedOn: today, Open: 105, Price: 120, PriceAt: at, LastLooked: 105,
		Tape: `[105,110,120]`, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repos.FreshListings.Insert(repo.FreshListing{
		Symbol: "OLDCO.NS", Name: "Old Co", ListedOn: old, Open: 50, Price: 55,
		PriceAt: at, LastLooked: 50, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodGet, "/api/fresh-listings", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var rows []struct {
		Symbol    string    `json:"symbol"`
		Price     float64   `json:"price"`
		Change    float64   `json:"change"`
		ChangePct float64   `json:"change_pct"`
		Days      int       `json:"days"`
		Open      float64   `json:"open_price"`
		Tape      []float64 `json:"tape"`
		BandLow   *float64  `json:"band_low"`
		BandHigh  *float64  `json:"band_high"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Symbol != "NEWCO.NS" {
		t.Fatalf("rows: %s", body)
	}
	got := rows[0]
	if got.Price != 120 || got.Open != 105 || got.Change != 15 || got.Days != 0 {
		t.Fatalf("row: %+v", got)
	}
	if got.ChangePct < 14.28 || got.ChangePct > 14.29 {
		t.Fatalf("change_pct: %v", got.ChangePct)
	}
	if len(got.Tape) != 3 || got.BandLow == nil || *got.BandLow != 90 || got.BandHigh == nil {
		t.Fatalf("row: %+v", got)
	}
}
