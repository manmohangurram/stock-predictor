package engine

import (
	"database/sql"
	"testing"
	"time"

	"stock-predictor/internal/config"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/listing"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
)

func freshRow(ts string, price float64, triggered bool) repo.FreshListing {
	row := repo.FreshListing{
		Symbol: "XL.NS", Name: "XL Limited", BandLow: f64(100), BandHigh: f64(110),
		ListedOn: "2026-12-28", Open: 100, Price: price, PriceAt: ts, LastLooked: 100,
		Tape: `[105,110,115]`, UpdatedAt: ts,
	}
	if triggered {
		row.TriggeredAt = &ts
	}
	return row
}

func TestATriggeredFreshListingAsksTheTradePlanNow(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	// 12:00 IST, outside the short-term plan's default slots: the trigger itself must be enough.
	now := time.Date(2026, 12, 28, 6, 30, 0, 0, time.UTC)
	if _, err := rules.EnsureMonth(p, models.ModeTrade, "", 100_000, now); err != nil {
		t.Fatal(err)
	}
	id, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited")
	if err != nil {
		t.Fatal(err)
	}
	_ = id
	ts := now.Format(time.RFC3339)
	if err := repo.For(p).FreshListings.Insert(freshRow(ts, 115, true)); err != nil {
		t.Fatal(err)
	}
	plan := &planModel{plan: `{"moves":[{"action":"BUY","symbol":"XL.NS","qty":10,
        "price":115,"entry_basis":"now","reference":115,"stop":110,"target":125,
        "valid_until":"2026-12-28T15:30:00+05:30","why":"fresh listing move"}]}`}
	deps := &EngineDeps{
		Pool: p, Runtime: rules.DefaultRuntime(), Rules: rules.DefaultRuleConfig(),
		Market: &quoteMarket{bars: quoteBars(220, 115)}, Transport: plan,
		CandidateBlock: func(*sql.DB, market.MarketSource, llm.Transport, time.Time) (string, map[string]llm.Quote) {
			return "Freshly listed — moved at least ₹10 since the app last looked:\nXL.NS · 115.00 live\n",
				map[string]llm.Quote{"XL.NS": {Price: 115, ATR: 1.5, At: now}}
		},
	}
	if _, err := RefreshListings(deps, now); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	var action string
	var qty, stop, target float64
	if err := p.QueryRow(
		`SELECT s.action, s.qty, s.stop, s.target FROM signals s
           JOIN instruments i ON i.id = s.instrument_id
          WHERE i.symbol = 'XL.NS' AND s.status = 'pending'`).Scan(&action, &qty, &stop, &target); err != nil {
		t.Fatalf("the fresh listing produced no short-term suggestion: %v", err)
	}
	if action != "BUY" || qty != 10 || stop != 110 || target != 125 {
		t.Fatalf("signal %s qty %v stop %v target %v", action, qty, stop, target)
	}
	if left, err := listing.Triggered(p, now); err != nil || len(left) != 0 {
		t.Fatalf("the trigger was not cleared: %+v, %v", left, err)
	}
	stored, err := repo.For(p).FreshListings.All()
	if err != nil || len(stored) != 1 || stored[0].LastLooked != 115 {
		t.Fatalf("the looked price is the next reference: %+v, %v", stored, err)
	}
}

func TestAForcedFreshListingPlanInsideASlotRecordsTheSlot(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	// 09:37 IST, inside the 09:35 trade slot: the forced call must still mark the slot.
	now := time.Date(2026, 12, 28, 4, 7, 0, 0, time.UTC)
	if _, err := rules.EnsureMonth(p, models.ModeTrade, "", 100_000, now); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited"); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(freshRow(now.Format(time.RFC3339), 115, true)); err != nil {
		t.Fatal(err)
	}
	plan := &planModel{plan: `{"moves":[{"action":"BUY","symbol":"XL.NS","qty":10,
        "price":115,"entry_basis":"now","reference":115,"stop":110,"target":125,
        "valid_until":"2026-12-28T15:30:00+05:30","why":"fresh listing move"}]}`}
	deps := &EngineDeps{
		Pool: p, Runtime: rules.DefaultRuntime(), Rules: rules.DefaultRuleConfig(),
		Market: &quoteMarket{bars: quoteBars(220, 115)}, Transport: plan,
		CandidateBlock: func(*sql.DB, market.MarketSource, llm.Transport, time.Time) (string, map[string]llm.Quote) {
			return "Freshly listed — moved at least ₹10 since the app last looked:\nXL.NS · 115.00 live\n",
				map[string]llm.Quote{"XL.NS": {Price: 115, ATR: 1.5, At: now}}
		},
	}
	if _, err := RefreshListings(deps, now); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	marker, err := getSetting(repo.For(p), "trade_plan_last_slot")
	if err != nil {
		t.Fatal(err)
	}
	if marker == nil || *marker != "2026-12-28T09:35:00" {
		t.Fatalf("slot marker %v, want the 09:35 slot", marker)
	}
}

func TestAHeldFreshListingDoesNotForceAPlan(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	now := time.Date(2026, 12, 28, 6, 30, 0, 0, time.UTC)
	if _, err := rules.EnsureMonth(p, models.ModeTrade, "", 100_000, now); err != nil {
		t.Fatal(err)
	}
	id, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, mode, status, kind)
         VALUES (?, ?, 'BUY', 10, 115, '2026-12-28T15:30:00+05:30', '{}',
                 '2026-12-28T04:00:00Z', 'trade', 'pending', 'plan')`, ids.New(), id,
	); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(freshRow(now.Format(time.RFC3339), 115, true)); err != nil {
		t.Fatal(err)
	}
	deps := &EngineDeps{
		Pool: p, Runtime: rules.DefaultRuntime(), Rules: rules.DefaultRuleConfig(),
		Market: &quoteMarket{bars: quoteBars(220, 115)}, Transport: &planModel{plan: `{}`},
		CandidateBlock: func(*sql.DB, market.MarketSource, llm.Transport, time.Time) (string, map[string]llm.Quote) {
			t.Fatal("a held fresh listing must not ask the plan")
			return "", nil
		},
	}
	if _, err := RefreshListings(deps, now); err != nil {
		t.Fatal(err)
	}
	if left, err := listing.Triggered(p, now); err != nil || len(left) != 0 {
		t.Fatalf("the trigger was not cleared: %+v, %v", left, err)
	}
}

func TestASmallMoveDoesNotAskTheTradePlan(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	now := time.Date(2026, 12, 28, 6, 30, 0, 0, time.UTC)
	if _, err := rules.EnsureMonth(p, models.ModeTrade, "", 100_000, now); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.For(p).Instruments.CreateStock("XL.NS", "XL Limited"); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(p).FreshListings.Insert(freshRow(now.Format(time.RFC3339), 108, false)); err != nil {
		t.Fatal(err)
	}
	deps := &EngineDeps{
		Pool: p, Runtime: rules.DefaultRuntime(), Rules: rules.DefaultRuleConfig(),
		Market: &quoteMarket{bars: quoteBars(220, 108)}, Transport: &planModel{plan: `{}`},
		CandidateBlock: func(*sql.DB, market.MarketSource, llm.Transport, time.Time) (string, map[string]llm.Quote) {
			t.Fatal("a move under ten rupees must not ask the plan")
			return "", nil
		},
	}
	if _, err := RefreshListings(deps, now); err != nil {
		t.Fatal(err)
	}
	var signals int
	if err := p.QueryRow("SELECT COUNT(*) FROM signals").Scan(&signals); err != nil || signals != 0 {
		t.Fatalf("signals %d, %v", signals, err)
	}
	if left, err := listing.Triggered(p, now); err != nil || len(left) != 0 {
		t.Fatalf("triggered %+v, %v", left, err)
	}
}
