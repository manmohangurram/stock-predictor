package engine

import (
	"testing"
	"time"

	"stock-predictor/internal/config"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/runs"
)

// fakeMarket answers the book refresh and records what it was asked for.
type fakeMarket struct{ asked []string }

func (m *fakeMarket) Bars(symbol string) ([]models.Bar, error) {
	m.asked = append(m.asked, symbol)
	return []models.Bar{{Ts: "2026-11-27T10:00:00Z", Close: 101.5}}, nil
}
func (m *fakeMarket) Intraday(string, string, string) ([]models.Bar, error) { return nil, nil }
func (m *fakeMarket) News(string) ([]models.Headline, error)                { return nil, nil }
func (m *fakeMarket) Constituents() ([]market.Constituent, error)           { return nil, nil }

// The plan weighs a holding at the price it has now, not the one the last poll wrote. Without this,
// a book question asked at 10:05 reads a 09:45 price.
func TestThePlanRefreshesTheBookBeforeAsking(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")

	id := ids.New()
	if _, err := p.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(
		`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, state, mode)
         VALUES (?, ?, 10, 100, ?, 'open', 'long')`,
		ids.New(), id, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.EnsureMonth(p, models.ModeLong, "", 100_000, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	m := &fakeMarket{}
	deps := &EngineDeps{Pool: p, Runtime: rules.DefaultRuntime(), Transport: &passingModel{}, Market: m}
	runID, err := runs.Start(p, runs.PlanStock, runs.TriggerManual, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := planBookWith(deps, time.Now().UTC(), llm.ScopeStock, &runID, "", true); err != nil {
		t.Fatal(err)
	}
	if len(m.asked) == 0 || m.asked[0] != "INFY.NS" {
		t.Fatalf("the book was not refreshed before the ask: %v", m.asked)
	}
}
