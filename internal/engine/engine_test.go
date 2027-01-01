package engine

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/config"
	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/models"
	"stock-predictor/internal/notify"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/tstamp"
	"stock-predictor/internal/validate"
)

func pool(t *testing.T) *sql.DB {
	t.Helper()
	p, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func TestTheReadWindowIsAWeekAndNoMore(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 11, 13, 5, 0, 0, 0, time.UTC)
	mustExec(t, p,
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES ('01a1f000-0000-7000-8000-000000000010', 'X.NS', 'stock', 'X', 'INR', 1)`)
	mustExec(t, p,
		`INSERT INTO news (id, instrument_id, published_at, title, publisher, url)
         VALUES ('01a1f000-0000-7000-8000-000000000001', '01a1f000-0000-7000-8000-000000000010', '2026-11-08T00:00:00Z', 'five days ago', 'Reuters', 'https://example.test/old')`)
	// A headline reaches a stock through the link, which is what the analyser and the rules write.
	mustExec(t, p,
		`INSERT INTO news_links (news_id, instrument_id, added_by)
         VALUES ('01a1f000-0000-7000-8000-000000000001', '01a1f000-0000-7000-8000-000000000010', 'match')`)
	kept, err := storedHeadlines(repo.For(p), "01a1f000-0000-7000-8000-000000000010", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || kept[0].Title != "five days ago" {
		t.Fatalf("%+v", kept)
	}
	mustExec(t, p,
		`INSERT INTO news (id, instrument_id, published_at, title, publisher, url)
         VALUES ('01a1f000-0000-7000-8000-000000000002', '01a1f000-0000-7000-8000-000000000010', '2026-11-04T00:00:00Z', 'nine days ago', 'Reuters', 'https://example.test/older')`)
	mustExec(t, p,
		`INSERT INTO news_links (news_id, instrument_id, added_by)
         VALUES ('01a1f000-0000-7000-8000-000000000002', '01a1f000-0000-7000-8000-000000000010', 'match')`)
	kept, _ = storedHeadlines(repo.For(p), "01a1f000-0000-7000-8000-000000000010", now)
	if len(kept) != 1 {
		t.Fatalf("nine days old is beyond the window: %+v", kept)
	}
}

func mustExec(t *testing.T, p *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := p.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

// The poll reads the last signal twice before it can decide anything, and both reads have to agree
// that an id is the UUID it was written as.
func TestASignalIDStaysTextOnTheWayBack(t *testing.T) {
	p := pool(t)
	inst := "01a1f000-0000-7000-8000-000000000031"
	sig := "01a1f000-0000-7000-8000-000000000032"
	now := time.Date(2026, 11, 13, 5, 0, 0, 0, time.UTC)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
		VALUES (?, 'X.NS', 'stock', 'X', 'INR', 1)`, inst)
	mustExec(t, p, `INSERT INTO signals (id, instrument_id, action, entry, valid_until, reason_json,
		created_at, confidence, mode, kind, status)
		VALUES (?, ?, 'BUY', 100, ?, '{"rationale":"momentum"}', ?, 'medium', 'long', 'model', 'pending')`,
		sig, inst, tstamp.From(now.Add(18*time.Hour)), tstamp.From(now))

	prev, err := latestSignal(repo.For(p), inst)
	if err != nil {
		t.Fatalf("latestSignal could not read a text id: %v", err)
	}
	if prev.ID != sig {
		t.Fatalf("id = %q, want %q", prev.ID, sig)
	}

	reused, err := reuseModelSignal(repo.For(p), inst, 100.5, 2, now)
	if err != nil {
		t.Fatalf("reuseModelSignal could not read a text id: %v", err)
	}
	if !reused {
		t.Fatal("a live model signal inside the band was not reused")
	}
	var entry float64
	if err := p.QueryRow("SELECT entry FROM signals WHERE id = ?", sig).Scan(&entry); err != nil {
		t.Fatal(err)
	}
	if entry != 100.5 {
		t.Fatalf("entry = %v, want the refreshed price", entry)
	}
}

func TestTheBandTriggerFiresOnceADayPerReason(t *testing.T) {
	p := pool(t)
	inst := models.Instrument{ID: "01a1f000-0000-7000-8000-000000000007", Symbol: "X.NS", Class: models.ClassStock}
	now := time.Date(2026, 11, 13, 6, 0, 0, 0, time.UTC)
	if ok, err := bandTriggerFires(repo.For(p), inst, "ceiling", now); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	// Same reason, same day: no second call.
	if ok, _ := bandTriggerFires(repo.For(p), inst, "ceiling", now); ok {
		t.Fatal("a second call for the same edge")
	}
	// A different reason is a different event.
	if ok, _ := bandTriggerFires(repo.For(p), inst, "broken", now); !ok {
		t.Fatal("a different reason must fire")
	}
}

func f64(v float64) *float64 { return &v }

func TestACandidateIsClampedToThePotLimits(t *testing.T) {
	limits := rulesLimits()
	c := models.Candidate{Action: models.ActionBuy, Entry: 100, Qty: 1000}
	clamped, ok := clampToLimits(c, limits, 50_000, 0)
	if !ok {
		t.Fatal("dropped")
	}
	// 25% of 50k = 12,500 max fill = 125 units; the rules had 1000.
	if clamped.Qty != 125 {
		t.Fatalf("qty %v", clamped.Qty)
	}
	if _, ok := clampToLimits(c, limits, 50_000, 12_500); ok {
		t.Fatal("no room left must drop it")
	}
	small := models.Candidate{Action: models.ActionBuy, Entry: 100, Qty: 1}
	if _, ok := clampToLimits(small, limits, 50_000, 0); ok {
		t.Fatal("a buy below the minimum is not worth its fees")
	}
	// A sell of a tiny remainder still goes through.
	sell := models.Candidate{Action: models.ActionSell, Entry: 100, Qty: 1}
	if _, ok := clampToLimits(sell, limits, 50_000, 0); !ok {
		t.Fatal("a tiny sell is still a sale")
	}
}

func rulesLimits() rules.Limits {
	return rules.Limits{
		MinProfitPct: 5, MaxProfitPct: 50, MinTradeAmount: 500,
		MaxTradeAmount: 50_000, MaxInstrumentPct: 25,
	}
}

func TestResolveKeepsRulesAsTheSpineForAPass(t *testing.T) {
	now := time.Date(2026, 11, 13, 6, 0, 0, 0, time.UTC)
	c := models.Candidate{Action: models.ActionBuy, Entry: 100, Qty: 10}
	if _, ok := resolve(c, llm.Outcome{Kind: llm.OutcomePass}, now); ok {
		t.Fatal("a pass records nothing")
	}
	res, ok := resolve(c, llm.Outcome{Kind: llm.OutcomeLlm, Proposal: &llm.Proposal{
		Action: models.ActionBuy, Entry: 101, ValidUntil: "2026-11-14T00:00:00Z", Rationale: "x",
	}}, now)
	if !ok || res.entry != 101 || res.qty != 10 {
		t.Fatalf("%+v", res)
	}
	// An urgent rules sell overrides what the model said.
	c.Urgent = true
	res, _ = resolve(c, llm.Outcome{Kind: llm.OutcomeLlm, Proposal: &llm.Proposal{
		Action: models.ActionHold, Entry: 90, Qty: f64(3), ValidUntil: "2026-11-14T00:00:00Z",
	}}, now)
	if res.action != models.ActionBuy || res.qty != 10 {
		t.Fatalf("urgent rules must win: %+v", res)
	}
}

// The rules layer no longer raises a buy of its own: a fee-free entry still needs the model.
func TestRulesOnlyBuysAreNotRecordedButExitsAre(t *testing.T) {
	now := time.Date(2026, 11, 13, 6, 0, 0, 0, time.UTC)
	buy := models.Candidate{Action: models.ActionBuy, Entry: 100, Qty: 10}
	rulesOnly := llm.Outcome{Kind: llm.OutcomeRules, Candidate: &buy}
	if _, ok := resolve(buy, rulesOnly, now); ok {
		t.Fatal("a rules-only buy must not become a decision")
	}
	refused := llm.Outcome{Kind: llm.OutcomeRejected, Error: &validate.Error{Kind: validate.KindStopOnWrongSide}}
	if _, ok := resolve(buy, refused, now); ok {
		t.Fatal("a rejected model answer must not fall back to a rules-only buy")
	}
	sell := models.Candidate{Action: models.ActionSell, Entry: 90, Qty: 10}
	exit := llm.Outcome{Kind: llm.OutcomeRules, Candidate: &sell}
	res, ok := resolve(buy, exit, now)
	if !ok || res.action != models.ActionSell {
		t.Fatalf("a stop or target exit still records: %+v", res)
	}
}

func alternatingBars(n int) []models.Bar {
	out := make([]models.Bar, n)
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	c := 100.0
	for i := range out {
		if i > 0 {
			if i%2 == 1 {
				c += 2
			} else {
				c -= 1
			}
		}
		out[i] = models.Bar{
			Ts:   base.AddDate(0, 0, i).Format(time.RFC3339),
			Open: c, High: c + 1, Low: c - 1, Close: c, Volume: 1000,
		}
	}
	return out
}

// Without a key the rules layer still raises a buy candidate, and nothing may be recorded for it;
// a breached stop is an exit, not a suggestion, so it still is.
func TestNoKeyRecordsNoRulesBuyButAStopExitStillRecords(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "")
	now := time.Date(2026, 12, 3, 5, 0, 0, 0, time.UTC)
	if _, err := rules.EnsureMonth(p, models.ModeLong, "", 200_000, now); err != nil {
		t.Fatal(err)
	}
	id := ids.New()
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES (?, 'BUY.NS', 'stock', 'Buy Co', 'INR', 1)`, id)
	bars := alternatingBars(250)
	instrument := models.Instrument{
		ID: id, Symbol: "BUY.NS", Name: "Buy Co", Class: models.ClassStock,
		Currency: "INR", Active: true,
	}
	deps := &EngineDeps{
		Pool: p, Market: &quoteMarket{bars: bars}, Runtime: rules.DefaultRuntime(),
		Rules: rules.DefaultRuleConfig(), Force: true, Notifier: &notify.FakeNotifier{},
	}
	report := PollReport{}
	if err := pollInstrument(deps, instrument, now, &report); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := p.QueryRow("SELECT COUNT(*) FROM signals").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("no key must record no rules-only buy: %d signals", n)
	}

	close := bars[len(bars)-1].Close
	mustExec(t, p, `INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, stop, state, mode)
        VALUES (?, ?, 10, 90, '2026-11-01T00:00:00Z', ?, 'open', 'long')`, ids.New(), id, close+5)
	if err := pollInstrument(deps, instrument, now, &report); err != nil {
		t.Fatal(err)
	}
	var action string
	if err := p.QueryRow("SELECT action FROM signals").Scan(&action); err != nil {
		t.Fatal(err)
	}
	if action != "SELL" {
		t.Fatalf("a breached stop must still record without a key, got %q", action)
	}
}

func TestFormatBookSortsByValueAndMarksTheOne(t *testing.T) {
	rows := []llm.HoldingLine{
		{Symbol: "A", Name: "A", Qty: 1, AvgCost: 10, LTP: f64(10)},
		{Symbol: "B", Name: "B", Qty: 1, AvgCost: 100, LTP: f64(100)},
	}
	out := FormatBook(rows, "A")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.HasPrefix(lines[0], "B ") {
		t.Fatalf("richest first: %q", out)
	}
	if !strings.Contains(out, "← this one") {
		t.Fatalf("the instrument under review is marked: %q", out)
	}
	if empty := FormatBook(nil, "A"); !strings.Contains(empty, "nothing is held") {
		t.Fatalf("%q", empty)
	}
}

func TestTheWindowIsClampedToTheRequestedHours(t *testing.T) {
	now := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	bars := []models.Bar{
		{Ts: "2026-11-13T04:00:00Z", Close: 1},
		{Ts: "2026-11-13T08:00:00Z", Close: 2},
	}
	out := formatWindow(bars, 4, now)
	if strings.Contains(out, "1.00") {
		t.Fatalf("an old bar leaked in: %q", out)
	}
	if !strings.Contains(out, "2.00") {
		t.Fatalf("the recent bar is missing: %q", out)
	}
	if none := formatWindow(nil, 4, now); none != "(no bars in the last window)" {
		t.Fatalf("%q", none)
	}
}

func TestMergeTapeAppendsTodaysCandleOnce(t *testing.T) {
	now := time.Date(2026, 11, 17, 6, 0, 0, 0, time.UTC)
	daily := []models.Bar{
		{Ts: "2026-11-15T00:00:00.000000000+00:00", Close: 100},
		{Ts: "2026-11-16T00:00:00.000000000+00:00", Close: 101},
	}
	tape := []models.Bar{
		{Ts: "2026-11-17T03:45:00.000000000+00:00", Open: 101, High: 103, Low: 100, Close: 102, Volume: 10},
		{Ts: "2026-11-17T04:00:00.000000000+00:00", Open: 102, High: 104, Low: 101, Close: 103, Volume: 20},
	}
	merged := mergeTape(daily, tape, now)
	if len(merged) != 3 {
		t.Fatalf("%d bars", len(merged))
	}
	today := merged[2]
	if today.Close != 103 || today.High != 104 || today.Low != 100 || today.Volume != 30 {
		t.Fatalf("%+v", today)
	}
	if again := mergeTape(merged, tape, now); len(again) != 3 || again[2].Close != 103 {
		t.Fatalf("%+v", again)
	}
	if len(mergeTape(daily, nil, now)) != 2 {
		t.Fatal("no tape must leave the series alone")
	}
}

func TestAMarketableLimitSitsOnTheSafeSide(t *testing.T) {
	if got := marketable(100, models.ActionBuy, 0.1); got != 100.1 {
		t.Fatalf("buy %v", got)
	}
	if got := marketable(100, models.ActionSell, 0.1); got != 99.9 {
		t.Fatalf("sell %v", got)
	}
	if got := marketable(1146.3, models.ActionBuy, 0.1); got != 1147.45 {
		t.Fatalf("tick rounding %v", got)
	}
}

// A watched name is inactive, so the poll never gathers it. Without a series its state cannot turn,
// and the short-term screen has nothing to suggest — so it gets a daily fetch of its own.
func TestAWatchedNameGetsItsOwnDailySeries(t *testing.T) {
	p := pool(t)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES ('01a1f000-0000-7000-8000-0000000000a1', 'SPICEJET.BSE', 'stock', 'SPICEJET', 'INR', 0)`)
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
        VALUES ('01a1f000-0000-7000-8000-0000000000a2', 'SPICEJET', 'SPICEJET', 'stock', 'model',
                '2026-12-08T06:00:00Z', '2027-06-06T06:00:00Z', 'watching')`)

	bars := []models.Bar{}
	base := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 30; i++ {
		close := 100 - float64(i) // a fall, then the last few days turn up
		if i > 26 {
			close += 6
		}
		bars = append(bars, models.Bar{
			Ts:   base.AddDate(0, 0, i).Format("2006-01-02") + "T00:00:00.000000000+00:00",
			Open: close, High: close + 1, Low: close - 1, Close: close, Volume: 1000,
		})
	}
	deps := &EngineDeps{Pool: p, Market: &quoteMarket{bars: bars}, Runtime: rules.DefaultRuntime()}
	n, err := RefreshWatched(deps, time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	if err != nil || n != 1 {
		t.Fatalf("refreshed %d, %v", n, err)
	}
	var stored int
	if err := p.QueryRow("SELECT COUNT(*) FROM bars WHERE instrument_id = ?",
		"01a1f000-0000-7000-8000-0000000000a1").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == 0 {
		t.Fatal("no bars stored for the watched name")
	}
	var tape sql.NullString
	var fell sql.NullFloat64
	if err := p.QueryRow("SELECT tape, fell_pct FROM watchlist WHERE symbol = 'SPICEJET'").
		Scan(&tape, &fell); err != nil {
		t.Fatal(err)
	}
	if !tape.Valid || !fell.Valid {
		t.Fatalf("the row has no metrics: tape %v fell %v", tape, fell)
	}

	// Per row: the next tick a day later would fetch again, but an hour later it does not.
	if again, err := RefreshWatched(deps, time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC)); err != nil || again != 0 {
		t.Fatalf("refreshed %d again within the day, %v", again, err)
	}
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES ('01a1f000-0000-7000-8000-0000000000a3', 'NEWCO.NS', 'stock', 'NEWCO', 'INR', 0)`)
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
        VALUES ('01a1f000-0000-7000-8000-0000000000a4', 'NEWCO.NS', 'NEWCO', 'stock', 'model',
                '2026-12-02T04:30:00Z', '2026-12-09T04:30:00Z', 'watching')`)
	if later, err := RefreshWatched(deps, time.Date(2026, 12, 2, 5, 30, 0, 0, time.UTC)); err != nil || later != 1 {
		t.Fatalf("a name added later in the day was not refreshed: %d, %v", later, err)
	}
}

type failingBarsMarket struct {
	quoteMarket
	calls int
}

func (m *failingBarsMarket) Bars(string) ([]models.Bar, error) {
	m.calls++
	return nil, errors.New("yahoo: status 502")
}

func TestAWatchedNameThatTurnedIsMarkedTurning(t *testing.T) {
	p := pool(t)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES ('01a1f000-0000-7000-8000-0000000000d1', 'STEADY.NS', 'stock', 'STEADY', 'INR', 0)`)
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
        VALUES ('01a1f000-0000-7000-8000-0000000000d2', 'STEADY.NS', 'STEADY', 'stock', 'model',
                '2026-12-08T06:00:00Z', '2026-12-15T06:00:00Z', 'watching')`)
	closes := []float64{}
	for i := 0; i < 192; i++ {
		closes = append(closes, 100+28*float64(i)/191)
	}
	for i := 0; i < 60; i++ {
		closes = append(closes, 128+0.01*float64(i%2))
	}
	base := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	bars := make([]models.Bar, len(closes))
	for i, c := range closes {
		bars[i] = models.Bar{
			Ts:   base.AddDate(0, 0, i).Format("2006-01-02") + "T00:00:00.000000000+00:00",
			Open: c, High: c, Low: c, Close: c, Volume: 1000,
		}
	}
	deps := &EngineDeps{Pool: p, Market: &quoteMarket{bars: bars}, Runtime: rules.DefaultRuntime()}
	if n, err := RefreshWatched(deps, time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)); err != nil || n != 1 {
		t.Fatalf("refreshed %d, %v", n, err)
	}
	var state string
	if err := p.QueryRow("SELECT state FROM watchlist WHERE symbol = 'STEADY.NS'").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "turning" {
		t.Fatalf("a steady watched name is %q, want turning", state)
	}
}

func TestAFailedWatchFetchWaitsForTheNextDay(t *testing.T) {
	p := pool(t)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES ('01a1f000-0000-7000-8000-0000000000c1', 'BADCO.NS', 'stock', 'BADCO', 'INR', 0)`)
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
        VALUES ('01a1f000-0000-7000-8000-0000000000c2', 'BADCO.NS', 'BADCO', 'stock', 'model',
                '2026-12-08T06:00:00Z', '2026-12-15T06:00:00Z', 'watching')`)
	market := &failingBarsMarket{}
	deps := &EngineDeps{Pool: p, Market: market, Runtime: rules.DefaultRuntime()}
	if n, err := RefreshWatched(deps, time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)); err != nil || n != 0 {
		t.Fatalf("refreshed %d, %v", n, err)
	}
	if n, err := RefreshWatched(deps, time.Date(2026, 12, 2, 4, 15, 0, 0, time.UTC)); err != nil || n != 0 {
		t.Fatalf("refreshed %d, %v", n, err)
	}
	if market.calls != 1 {
		t.Fatalf("fetched %d times in one day, want 1", market.calls)
	}
	if _, err := RefreshWatched(deps, time.Date(2026, 12, 3, 4, 15, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if market.calls != 2 {
		t.Fatalf("fetched %d times across two days, want 2", market.calls)
	}
}

// The morning search walks the book and the watch room: a watched name is inactive, so the active
// list alone would skip it and the row would show no headlines.
func TestTheMorningSearchCoversAWatchedName(t *testing.T) {
	p := pool(t)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES ('01a1f000-0000-7000-8000-0000000000b1', 'SPICEJET.NS', 'stock', 'SpiceJet', 'INR', 0)`)
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
        VALUES ('01a1f000-0000-7000-8000-0000000000b2', 'SPICEJET.NS', 'SpiceJet', 'stock', 'user',
                '2026-12-08T06:00:00Z', '2026-12-15T06:00:00Z', 'watching')`)
	searched := []string{}
	deps := &EngineDeps{
		Pool: p, Runtime: rules.DefaultRuntime(), Market: &quoteMarket{},
		NewsSearch: func(_ *http.Client, name string, _ int) ([]models.Headline, error) {
			searched = append(searched, name)
			return []models.Headline{{
				Title: "SpiceJet grounds three aircraft", Publisher: "Test",
				PublishedAt: "2026-12-13T06:00:00Z", URL: "https://example.com/a",
			}}, nil
		},
	}
	n, err := RefreshNews(deps, time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(searched) != 1 || searched[0] != "SpiceJet" {
		t.Fatalf("searched %v, want the watched name", searched)
	}
	if n != 1 {
		t.Fatalf("stored %d headlines", n)
	}
	var rows int
	if err := p.QueryRow("SELECT COUNT(*) FROM news WHERE instrument_id = ?",
		"01a1f000-0000-7000-8000-0000000000b1").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("%d headlines stored for the watched name", rows)
	}
}
