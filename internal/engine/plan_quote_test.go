package engine

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/benchmark"
	"stock-predictor/internal/config"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
)

type quoteMarket struct{ bars []models.Bar }

func (m *quoteMarket) Bars(string) ([]models.Bar, error) { return m.bars, nil }
func (m *quoteMarket) Intraday(string, string, string) ([]models.Bar, error) {
	return nil, nil
}
func (m *quoteMarket) News(string) ([]models.Headline, error)      { return nil, nil }
func (m *quoteMarket) Constituents() ([]market.Constituent, error) { return nil, nil }

type planModel struct{ plan string }

func (m *planModel) Post(string, string) (llm.HttpReply, error) {
	content, err := json.Marshal(m.plan)
	if err != nil {
		return llm.HttpReply{}, err
	}
	return llm.HttpReply{
		Status: 200,
		Body: fmt.Sprintf(
			`{"choices":[{"message":{"content":%s}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
			content),
	}, nil
}

func quoteBars(n int, close float64) []models.Bar {
	out := make([]models.Bar, n)
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range out {
		c := close - float64(n-1-i)*0.5
		out[i] = models.Bar{
			Ts:   base.AddDate(0, 0, i).Format(time.RFC3339),
			Open: c, High: c + 10, Low: c - 10, Close: c,
		}
	}
	return out
}

func TestTheOfferCarriesTheAskTimeQuote(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 30, 0, 0, time.UTC)
	deps := &EngineDeps{Market: &quoteMarket{bars: quoteBars(220, 3420)}}
	out, quotes := offerBlock(deps,
		[]benchmark.Pick{{Symbol: "INFY.NS", Name: "Infosys", Close: 3400, Slice: "momentum"}},
		now, "INR")
	q, ok := quotes["INFY.NS"]
	if !ok || math.Abs(q.Price-3420) > 1e-9 || q.ATR <= 0 {
		t.Fatalf("quote %+v", q)
	}
	if !strings.Contains(out, "now 3420.00") {
		t.Fatalf("the line does not show the quote: %q", out)
	}
}

func TestAnUnquotableCandidateIsNotOffered(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 30, 0, 0, time.UTC)
	deps := &EngineDeps{Market: &quoteMarket{}}
	out, quotes := offerBlock(deps,
		[]benchmark.Pick{{Symbol: "INFY.NS", Name: "Infosys", Close: 3400}}, now, "INR")
	if len(quotes) != 0 {
		t.Fatalf("quotes %+v", quotes)
	}
	if strings.Contains(out, "INFY.NS") {
		t.Fatalf("an unpriceable name was offered: %q", out)
	}
	if !strings.Contains(out, "nothing to offer") {
		t.Fatalf("%q", out)
	}
}

func TestAPlanBuyIsStoredAtTheQuotePlusTheAllowance(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	if _, err := p.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, ids.New()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 4, 30, 0, 0, time.UTC)
	if _, err := rules.EnsureMonth(p, models.ModeLong, "", 100_000, now); err != nil {
		t.Fatal(err)
	}
	model := &planModel{plan: `{"moves":[{"action":"BUY","symbol":"INFY.NS","qty":1,
        "price":3420,"entry_basis":"now","reference":3420,"stop":3300,"target":3600,
        "why":"above both averages"}]}`}
	deps := &EngineDeps{
		Pool: p, Runtime: rules.DefaultRuntime(), Transport: model,
		Market: &quoteMarket{bars: quoteBars(220, 3420)},
		DailyList: func(*sql.DB, market.MarketSource, time.Time) ([]benchmark.Pick, error) {
			return []benchmark.Pick{
				{Symbol: "INFY.NS", Name: "Infosys", Close: 3400, Slice: "momentum"},
			}, nil
		},
	}
	ok, note, err := planBookWith(deps, now, llm.ScopeStock, nil, "", true)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v note=%s", ok, err, note)
	}
	var entry float64
	if err := p.QueryRow(
		`SELECT s.entry FROM signals s JOIN instruments i ON i.id = s.instrument_id
          WHERE i.symbol = 'INFY.NS' AND s.action = 'BUY' AND s.status = 'pending'`,
	).Scan(&entry); err != nil {
		t.Fatal(err)
	}
	if math.Abs(entry-3423.4) > 0.001 {
		t.Fatalf("stored %v, want the marketable limit 3423.40", entry)
	}
}

func TestAHeldNameWithoutIndicatorsStillGetsAQuote(t *testing.T) {
	p := pool(t)
	if _, err := p.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, ids.New()); err != nil {
		t.Fatal(err)
	}
	ltp := 100.0
	quotes := map[string]llm.Quote{}
	addHeldQuotes(repo.For(p), []llm.HoldingLine{{Symbol: "INFY.NS", Qty: 1, AvgCost: 90, LTP: &ltp}},
		quotes, time.Now().UTC())
	q, ok := quotes["INFY.NS"]
	if !ok || q.Price != 100 {
		t.Fatalf("a sellable holding got no quote: %+v", quotes)
	}
}
