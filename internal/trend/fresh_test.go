package trend

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
)

type freshMarket struct{ bars map[string][]models.Bar }

func (f freshMarket) Bars(symbol string) ([]models.Bar, error) { return f.bars[symbol], nil }
func (f freshMarket) Intraday(string, string, string) ([]models.Bar, error) {
	return nil, nil
}
func (f freshMarket) News(string) ([]models.Headline, error)      { return nil, nil }
func (f freshMarket) Constituents() ([]market.Constituent, error) { return nil, nil }

type offlineTransport struct{}

func (offlineTransport) Post(string, string) (llm.HttpReply, error) {
	return llm.HttpReply{}, errors.New("offline")
}

func TestATriggeredFreshListingIsOfferedWithItsBandAndTape(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 28, 4, 30, 0, 0, time.UTC)
	ts := "2026-12-28T04:30:00.000000000+00:00"
	if _, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited"); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(repo.FreshListing{
		Symbol: "XL.NS", Name: "XL Limited", BandLow: f64(100), BandHigh: f64(110),
		ListedOn: "2026-12-28", Open: 100, Price: 118, PriceAt: ts, LastLooked: 100,
		TriggeredAt: &ts, Tape: `[105,112,118]`, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	out, quotes := freshCandidates(p, now)
	if !strings.Contains(out, "Freshly listed") || !strings.Contains(out, "XL.NS") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "118.00") || !strings.Contains(out, "+18.00") ||
		!strings.Contains(out, "100.00–110.00") {
		t.Fatalf("the line must carry the price, the move and the band: %q", out)
	}
	if !strings.Contains(out, "105.00, 112.00, 118.00") {
		t.Fatalf("the tape is missing: %q", out)
	}
	q, ok := quotes["XL.NS"]
	if !ok || math.Abs(q.Price-118) > 1e-9 || q.ATR <= 0 {
		t.Fatalf("quote %+v", quotes)
	}
}

func TestAFreshListingAlreadyHeldIsNotOfferedAgain(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 28, 4, 30, 0, 0, time.UTC)
	ts := "2026-12-28T04:30:00.000000000+00:00"
	id, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(
		`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, state, mode)
         VALUES ('01a1f000-0000-7000-8000-0000000000a1', ?, 10, 105, '2026-12-28T04:00:00Z', 'open', 'trade')`,
		id); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(repo.FreshListing{
		Symbol: "XL.NS", Name: "XL Limited", ListedOn: "2026-12-28", Open: 100, Price: 118,
		PriceAt: ts, LastLooked: 100, TriggeredAt: &ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	out, quotes := freshCandidates(p, now)
	if out != "" || len(quotes) != 0 {
		t.Fatalf("a held fresh listing was offered again: %q %+v", out, quotes)
	}
}

func TestAFreshListingAlsoOnTheDailyListIsOfferedOnce(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 28, 4, 30, 0, 0, time.UTC)
	ts := now.Format(time.RFC3339)
	if _, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited"); err != nil {
		t.Fatal(err)
	}
	if err := storeCandidate(p, schedule.ISTDay(now), candidate{
		symbol: "XL.NS", source: "gainers", ltp: f64(115), changePct: f64(3),
		previousClose: f64(112), turnover: f64(50_000_000),
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(repo.FreshListing{
		Symbol: "XL.NS", Name: "XL Limited", BandLow: f64(100), BandHigh: f64(110),
		ListedOn: schedule.ISTDay(now), Open: 100, Price: 115, PriceAt: ts, LastLooked: 100,
		TriggeredAt: &ts, Tape: `[110,115]`, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	m := freshMarket{bars: map[string][]models.Bar{
		"XL.NS": {{Ts: "2026-12-28T03:45:00Z", Open: 100, High: 120, Low: 100, Close: 115}},
	}}
	out, quotes := CandidateBlock(p, m, offlineTransport{}, now)
	if got := strings.Count(out, "XL.NS"); got != 1 {
		t.Fatalf("XL.NS appears %d times: %q", got, out)
	}
	if math.Abs(quotes["XL.NS"].ATR-5) > 1e-9 {
		t.Fatalf("the fresh quote was replaced: %+v", quotes["XL.NS"])
	}
}

func TestAnUntriggeredFreshListingIsNotOffered(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 28, 4, 30, 0, 0, time.UTC)
	ts := "2026-12-28T04:30:00.000000000+00:00"
	if _, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited"); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(repo.FreshListing{
		Symbol: "XL.NS", Name: "XL Limited", ListedOn: "2026-12-28", Open: 100, Price: 102,
		PriceAt: ts, LastLooked: 100, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	out, quotes := freshCandidates(p, now)
	if out != "" || len(quotes) != 0 {
		t.Fatalf("a listing that has not moved ten rupees was offered: %q %+v", out, quotes)
	}
}
