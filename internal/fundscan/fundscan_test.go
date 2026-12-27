package fundscan

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/market"
	"stock-predictor/internal/schedule"
)

type mfapiFake struct{}

func (mfapiFake) RoundTrip(r *http.Request) (*http.Response, error) {
	code := strings.TrimPrefix(r.URL.Path, "/mf/")
	start := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	points := []string{}
	for i := 0; i < 60; i++ {
		d := start.AddDate(0, 0, 7*i)
		points = append(points, fmt.Sprintf(`{"date":%q,"nav":"%.4f"}`, d.Format("02-01-2006"), float64(100+i)))
	}
	body := fmt.Sprintf(
		`{"meta":{"scheme_name":"Fund %s","scheme_category":"Equity Scheme - Flexi Cap Fund"},"data":[%s]}`,
		code, strings.Join(points, ","))
	return &http.Response{
		StatusCode: 200,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}, nil
}

// A scan proves nothing about a fund, so it proposes nothing: the bars stay for the fund you hold.
func TestAScanProposesNothingAndStoresNAVOnlyForAFundYouHold(t *testing.T) {
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	id := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, '118955', 'mutual_fund', 'HDFC Flexi Cap Fund', 'INR', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(
		`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, state, mode)
         VALUES (?, ?, 10, 90, '2026-01-01T00:00:00Z', 'open', 'long')`, ids.New(), id); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: mfapiFake{}}
	if _, err := Run(pool, client, time.Date(2026, 3, 1, 6, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var signals int
	if err := pool.QueryRow("SELECT COUNT(*) FROM signals").Scan(&signals); err != nil {
		t.Fatal(err)
	}
	if signals != 0 {
		t.Fatalf("a rules-only scan must propose nothing: %d signals", signals)
	}
	var heldBars int
	if err := pool.QueryRow("SELECT COUNT(*) FROM bars WHERE instrument_id = ?", id).Scan(&heldBars); err != nil {
		t.Fatal(err)
	}
	if heldBars == 0 {
		t.Fatal("a fund you hold keeps its NAV history")
	}
	var instruments int
	if err := pool.QueryRow("SELECT COUNT(*) FROM instruments").Scan(&instruments); err != nil {
		t.Fatal(err)
	}
	if instruments != 1 {
		t.Fatalf("the scan must not create instruments for names it does not propose: %d", instruments)
	}
}

func TestANAVSeriesBecomesDailyBars(t *testing.T) {
	h := market.FundHistory{
		Code: "120503", Name: "Axis ELSS", FundHouse: "Axis", Category: "ELSS",
		Navs: [][2]any{{"2026-11-12", 74.05}, {"2026-11-13", 74.62}},
	}
	bars := NAVBars(h)
	if len(bars) != 2 {
		t.Fatalf("%d", len(bars))
	}
	if bars[1].Ts != "2026-11-13T00:00:00Z" || bars[1].Close != 74.62 {
		t.Fatalf("%+v", bars[1])
	}
	if bars[1].Open != bars[1].High || bars[1].Volume != 0 {
		t.Fatalf("%+v", bars[1])
	}
}

func TestTheDayIsIST(t *testing.T) {
	// 20:00 UTC is 01:30 IST the next day.
	now := time.Date(2026, 11, 9, 20, 0, 0, 0, time.UTC)
	if got := schedule.ISTDay(now); got != "2026-11-10" {
		t.Fatalf("%q", got)
	}
}
