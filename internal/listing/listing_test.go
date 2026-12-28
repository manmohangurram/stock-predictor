package listing

import (
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

func pool(t *testing.T) *sql.DB {
	t.Helper()
	p, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func sessionNow() time.Time {
	return time.Date(2026, 12, 28, 4, 30, 0, 0, time.UTC) // 10:00 IST, Monday
}

func fptr(v float64) *float64 { return &v }
func sptr(v string) *string   { return &v }

type fakeMarket struct {
	daily    map[string][]models.Bar
	intraday map[string][]models.Bar
	fail     map[string]bool
}

func (f *fakeMarket) Bars(symbol string) ([]models.Bar, error) {
	if f.fail[symbol] {
		return nil, errors.New("bars unavailable")
	}
	if bars, ok := f.daily[symbol]; ok {
		return bars, nil
	}
	return nil, errors.New("no daily bars")
}

func (f *fakeMarket) Intraday(symbol, interval, rangeStr string) ([]models.Bar, error) {
	if f.fail[symbol] {
		return nil, errors.New("intraday unavailable")
	}
	if bars, ok := f.intraday[symbol]; ok {
		return bars, nil
	}
	return nil, errors.New("no intraday")
}

func seedIssue(t *testing.T, p *sql.DB, symbol, name, closes string, low, high float64, now time.Time) {
	t.Helper()
	if err := repo.For(p).NSEIssues.ReplaceAll([]repo.NSEIssue{{
		Symbol: symbol, Name: name, PriceLow: fptr(low), PriceHigh: fptr(high),
		Board: "Equity", OpensAt: sptr("2026-12-22"), ClosesAt: sptr(closes), Status: "Active",
	}}, now); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverFindsAListingFromItsFirstBar(t *testing.T) {
	p := pool(t)
	now := sessionNow()
	seedIssue(t, p, "OSWALCABLE", "Oswal Cables Limited", "2026-12-24", 100, 110, now)
	m := &fakeMarket{daily: map[string][]models.Bar{
		"OSWALCABLE.NS": {{Ts: "2026-12-28T03:45:00Z", Open: 105, High: 120, Low: 104, Close: 118}},
	}}
	n, err := Discover(p, m, now)
	if err != nil || n != 1 {
		t.Fatalf("discovered %d, %v", n, err)
	}
	rows, err := Fresh(p, now)
	if err != nil || len(rows) != 1 {
		t.Fatalf("fresh %+v, %v", rows, err)
	}
	r := rows[0]
	if r.Symbol != "OSWALCABLE.NS" || r.Name != "Oswal Cables Limited" || r.ListedOn != "2026-12-28" {
		t.Fatalf("%+v", r)
	}
	if r.Open != 105 || r.Price != 118 || r.Days != 0 {
		t.Fatalf("%+v", r)
	}
	if r.BandLow == nil || *r.BandLow != 100 || r.BandHigh == nil || *r.BandHigh != 110 {
		t.Fatalf("band %+v", r)
	}
	if math.Abs(r.Change-13) > 1e-9 || math.Abs(r.ChangePct-(13.0/105.0*100)) > 1e-9 {
		t.Fatalf("move %+v", r)
	}
	var active int
	if err := p.QueryRow("SELECT active FROM instruments WHERE symbol = 'OSWALCABLE.NS'").Scan(&active); err != nil {
		t.Fatalf("the fresh listing must have an inactive instrument: %v", err)
	}
	if active != 0 {
		t.Fatalf("active %d", active)
	}
	var bars int
	if err := p.QueryRow(
		`SELECT COUNT(*) FROM bars b JOIN instruments i ON i.id = b.instrument_id
          WHERE i.symbol = 'OSWALCABLE.NS'`).Scan(&bars); err != nil || bars == 0 {
		t.Fatalf("bars %d, %v", bars, err)
	}
}

func TestDiscoverSkipsAnOldListingAndOneNotTradingYet(t *testing.T) {
	p := pool(t)
	now := sessionNow()
	seedIssue(t, p, "OLDCO", "Old Co", "2026-12-14", 100, 110, now)
	seedIssue(t, p, "PREIPO", "Pre IPO", "2026-12-26", 100, 110, now)
	m := &fakeMarket{daily: map[string][]models.Bar{
		"OLDCO.NS": {{Ts: "2026-12-15T03:45:00Z", Open: 105, Close: 110}},
	}}
	n, err := Discover(p, m, now)
	if err != nil || n != 0 {
		t.Fatalf("discovered %d, %v", n, err)
	}
	rows, err := Fresh(p, now)
	if err != nil || len(rows) != 0 {
		t.Fatalf("fresh %+v, %v", rows, err)
	}
	var instruments int
	if err := p.QueryRow("SELECT COUNT(*) FROM instruments").Scan(&instruments); err != nil || instruments != 0 {
		t.Fatalf("instruments %d, %v", instruments, err)
	}
}

func TestALiveSampleUpdatesThePriceAndTape(t *testing.T) {
	p := pool(t)
	now := sessionNow()
	seedIssue(t, p, "NEWCO", "New Co Limited", "2026-12-25", 100, 110, now)
	m := &fakeMarket{
		daily: map[string][]models.Bar{
			"NEWCO.NS": {{Ts: "2026-12-28T03:45:00Z", Open: 100, Close: 100}},
		},
		intraday: map[string][]models.Bar{
			"NEWCO.NS": {{Close: 101}, {Close: 104}, {Close: 108}},
		},
	}
	if _, err := Discover(p, m, now); err != nil {
		t.Fatal(err)
	}
	res, err := Sync(p, m, now)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Updated != 1 || len(res.Triggered) != 0 {
		t.Fatalf("result %+v", res)
	}
	rows, err := Fresh(p, now)
	if err != nil || len(rows) != 1 {
		t.Fatalf("fresh %+v, %v", rows, err)
	}
	r := rows[0]
	if math.Abs(r.Price-108) > 1e-9 || len(r.Tape) != 3 || math.Abs(r.Tape[2]-108) > 1e-9 {
		t.Fatalf("%+v", r)
	}
	if math.Abs(r.Change-8) > 1e-9 {
		t.Fatalf("%+v", r)
	}
}

func TestATenRupeeRiseTriggersAndClearingResetsTheReference(t *testing.T) {
	p := pool(t)
	now := sessionNow()
	seedIssue(t, p, "NEWCO", "New Co Limited", "2026-12-25", 100, 110, now)
	m := &fakeMarket{
		daily: map[string][]models.Bar{
			"NEWCO.NS": {{Ts: "2026-12-28T03:45:00Z", Open: 100, Close: 100}},
		},
		intraday: map[string][]models.Bar{
			"NEWCO.NS": {{Close: 110}},
		},
	}
	if _, err := Discover(p, m, now); err != nil {
		t.Fatal(err)
	}
	res, err := Sync(p, m, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Triggered) != 1 || res.Triggered[0] != "NEWCO.NS" {
		t.Fatalf("triggered %+v", res.Triggered)
	}
	triggered, err := Triggered(p, now)
	if err != nil || len(triggered) != 1 {
		t.Fatalf("triggered rows %+v, %v", triggered, err)
	}
	if err := ClearTriggers(p, []string{"NEWCO.NS"}, now); err != nil {
		t.Fatal(err)
	}
	if left, err := Triggered(p, now); err != nil || len(left) != 0 {
		t.Fatalf("after clear %+v, %v", left, err)
	}
	stored, err := repo.For(p).FreshListings.All()
	if err != nil || len(stored) != 1 || stored[0].LastLooked != 110 {
		t.Fatalf("stored %+v, %v", stored, err)
	}

	m.intraday["NEWCO.NS"] = []models.Bar{{Close: 115}}
	if res, err := Sync(p, m, now); err != nil || len(res.Triggered) != 0 {
		t.Fatalf("a five-rupee move must not trigger: %+v, %v", res, err)
	}
	m.intraday["NEWCO.NS"] = []models.Bar{{Close: 120}}
	if res, err := Sync(p, m, now); err != nil || len(res.Triggered) != 1 {
		t.Fatalf("the next ten-rupee step must trigger: %+v, %v", res, err)
	}
}

func TestAFailedIntradayKeepsTheLastPrice(t *testing.T) {
	p := pool(t)
	now := sessionNow()
	seedIssue(t, p, "NEWCO", "New Co Limited", "2026-12-25", 100, 110, now)
	m := &fakeMarket{
		daily: map[string][]models.Bar{
			"NEWCO.NS": {{Ts: "2026-12-28T03:45:00Z", Open: 100, Close: 104}},
		},
	}
	if _, err := Discover(p, m, now); err != nil {
		t.Fatal(err)
	}
	res, err := Sync(p, m, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 0 {
		t.Fatalf("result %+v", res)
	}
	rows, err := Fresh(p, now)
	if err != nil || len(rows) != 1 || rows[0].Price != 104 {
		t.Fatalf("fresh %+v, %v", rows, err)
	}
}

func TestActiveKeepsTheMinuteWakeOnlyWhenWorkRemains(t *testing.T) {
	now := sessionNow()
	t.Run("fresh row in window", func(t *testing.T) {
		p := pool(t)
		first := tstamp.From(now)
		if err := repo.For(p).FreshListings.Insert(repo.FreshListing{
			Symbol: "XL.NS", Name: "XL", ListedOn: schedule.ISTDay(now), Open: 100, Price: 110,
			PriceAt: first, LastLooked: 100, UpdatedAt: first,
		}); err != nil {
			t.Fatal(err)
		}
		if !Active(p, now) {
			t.Fatal("a fresh row in the window must keep the minute wake")
		}
	})
	t.Run("unseen closed IPO", func(t *testing.T) {
		p := pool(t)
		seedIssue(t, p, "NEWCO", "New Co", "2026-12-24", 100, 110, now)
		if !Active(p, now) {
			t.Fatal("a recently closed unseen IPO must keep the minute wake")
		}
	})
	t.Run("resolved old listing", func(t *testing.T) {
		p := pool(t)
		seedIssue(t, p, "OLDCO", "Old Co", "2026-12-15", 100, 110, now)
		first := tstamp.From(now)
		if err := repo.For(p).FreshListings.Insert(repo.FreshListing{
			Symbol: "OLDCO.NS", Name: "Old Co", ListedOn: "2026-12-16", Open: 100, Price: 110,
			PriceAt: first, LastLooked: 100, UpdatedAt: first,
		}); err != nil {
			t.Fatal(err)
		}
		if Active(p, now) {
			t.Fatal("a resolved old listing must not keep waking")
		}
	})
}

func TestOldListingsDropOutOfTheFreshWindow(t *testing.T) {
	p := pool(t)
	now := sessionNow()
	first := tstamp.From(now)
	for _, r := range []repo.FreshListing{
		{Symbol: "OLD.NS", Name: "Old", ListedOn: "2026-12-21", Open: 100, Price: 105,
			PriceAt: first, LastLooked: 100, UpdatedAt: first},
		{Symbol: "NEW.NS", Name: "New", ListedOn: "2026-12-26", Open: 100, Price: 105,
			PriceAt: first, LastLooked: 100, UpdatedAt: first},
	} {
		if err := repo.For(p).FreshListings.Insert(r); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := Fresh(p, now)
	if err != nil || len(rows) != 1 || rows[0].Symbol != "NEW.NS" || rows[0].Days != 2 {
		t.Fatalf("fresh %+v, %v", rows, err)
	}
}

func TestDiscoveryRunsOutsideTheSession(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC) // 16:30 IST, after the close
	seedIssue(t, p, "ANJALILAB", "Anjali Labtech Limited", "2026-12-22", 512, 539, now)
	m := &fakeMarket{daily: map[string][]models.Bar{
		"ANJALILAB.NS": {{Ts: "2026-12-28T03:45:00Z", Open: 539, High: 851, Low: 539, Close: 822}},
	}}
	res, err := Sync(p, m, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 0 {
		t.Fatalf("prices must wait for the session: %+v", res)
	}
	rows, err := Fresh(p, now)
	if err != nil || len(rows) != 1 {
		t.Fatalf("fresh %+v, %v", rows, err)
	}
	if rows[0].Symbol != "ANJALILAB.NS" || rows[0].ListedOn != "2026-12-28" {
		t.Fatalf("%+v", rows[0])
	}
}
