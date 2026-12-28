package repo_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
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

func instrument(t *testing.T, p *sql.DB, symbol string) string {
	t.Helper()
	id, err := repo.NewInstruments(p).CreateStock(symbol, symbol)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func headline(t *testing.T, p *sql.DB, id, title, at string) {
	t.Helper()
	newsID := ids.New()
	if _, err := p.Exec(
		`INSERT INTO news (id, published_at, title, publisher, url) VALUES (?, ?, ?, ?, ?)`,
		newsID, at, title, "wire", "https://example.test/"+newsID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(`INSERT INTO news_links (news_id, instrument_id, added_by) VALUES (?, ?, 'model')`,
		newsID, id); err != nil {
		t.Fatal(err)
	}
}

func TestOneStoryLinksToTwoCompanies(t *testing.T) {
	p := pool(t)
	bp := instrument(t, p, "BPCL.NS")
	sp := instrument(t, p, "SPICEJET.NS")
	headline(t, p, bp, "Oil spikes on the war", "2026-12-07T06:00:00Z")
	headline(t, p, sp, "Oil spikes on the war", "2026-12-07T06:00:00Z")

	now := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	for _, id := range []string{bp, sp} {
		rows, err := repo.NewNews(p).Recent(id, now.AddDate(0, 0, -7), 8)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Title != "Oil spikes on the war" {
			t.Fatalf("%s: %+v", id, rows)
		}
	}
}

func TestTheWindowAndTheLimitAreTheCallers(t *testing.T) {
	p := pool(t)
	id := instrument(t, p, "INFY.NS")
	headline(t, p, id, "Old news", "2026-11-01T06:00:00Z")
	headline(t, p, id, "Newer news", "2026-12-06T06:00:00Z")
	headline(t, p, id, "Newest news", "2026-12-07T06:00:00Z")

	now := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	rows, err := repo.NewNews(p).Recent(id, now.AddDate(0, 0, -3), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Title != "Newest news" || rows[1].Title != "Newer news" {
		t.Fatalf("%+v", rows)
	}
}

func TestASyncKeepsRecentlyClosedIPOs(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 28, 4, 30, 0, 0, time.UTC)
	issues := repo.NewNSEIssues(p)
	str := func(v string) *string { return &v }
	issue := func(symbol, closes string) repo.NSEIssue {
		return repo.NSEIssue{Symbol: symbol, Name: symbol, ClosesAt: str(closes), Status: "Active"}
	}
	if err := issues.ReplaceAll([]repo.NSEIssue{
		issue("NEWCO", "2026-12-24"), issue("OLDCO", "2026-09-01"),
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := issues.ReplaceAll([]repo.NSEIssue{issue("LATER", "2026-12-26")}, now); err != nil {
		t.Fatal(err)
	}
	got, err := issues.ClosedSince("2026-12-14", "2026-12-28")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Symbol != "LATER" || got[1].Symbol != "NEWCO" {
		t.Fatalf("closed since: %+v", got)
	}
}

func TestASweepKeepsAFreshListingInstrument(t *testing.T) {
	p := pool(t)
	id := instrument(t, p, "FRESH.NS")
	if _, err := p.Exec(
		"INSERT INTO bars (instrument_id, ts, close) VALUES (?, '2026-12-28', 118.0)", id); err != nil {
		t.Fatal(err)
	}
	if err := repo.NewFreshListings(p).Insert(repo.FreshListing{
		Symbol: "FRESH.NS", Name: "Fresh Limited", ListedOn: "2026-12-28", Open: 100,
		Price: 118, PriceAt: "2026-12-28T04:30:00Z", LastLooked: 100,
		UpdatedAt: "2026-12-28T04:30:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	dropped, err := repo.NewInstruments(p).SweepUnusedGlances()
	if err != nil || dropped != 0 {
		t.Fatalf("dropped %d, %v", dropped, err)
	}
	var left, bars int
	if err := p.QueryRow("SELECT COUNT(*) FROM instruments WHERE id = ?", id).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if err := p.QueryRow("SELECT COUNT(*) FROM bars WHERE instrument_id = ?", id).Scan(&bars); err != nil {
		t.Fatal(err)
	}
	if left != 1 || bars != 1 {
		t.Fatalf("the sweep removed the fresh listing: instruments %d, bars %d", left, bars)
	}
}

func TestASettingReadThatWasNeverWrittenIsNil(t *testing.T) {
	p := pool(t)
	got, err := repo.NewSettings(p).Get("stock_plan_last")
	if err != nil || got != nil {
		t.Fatalf("%v %v", got, err)
	}
	now := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC)
	if err := repo.NewSettings(p).Put("stock_plan_last", "2026-12-08", now); err != nil {
		t.Fatal(err)
	}
	if err := repo.NewSettings(p).Put("stock_plan_last", "2026-12-09", now); err != nil {
		t.Fatal(err)
	}
	got, err = repo.NewSettings(p).Get("stock_plan_last")
	if err != nil || got == nil || *got != "2026-12-09" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestThePoolGetsOneSetOfRepositories(t *testing.T) {
	p := pool(t)
	first, second := repo.For(p), repo.For(p)
	if first != second {
		t.Fatal("For built a second set for the same pool")
	}
	if first.News != second.News || first.Signals != second.Signals {
		t.Fatal("the fields are not the same pointers")
	}
	if first.Pool() != p {
		t.Fatal("Pool did not return the connection it was built on")
	}
}

func TestASweepKeepsANameThatIsBeingWatched(t *testing.T) {
	p := pool(t)
	id, err := repo.NewInstruments(p).CreateStock("SPICEJET", "SPICEJET")
	if err != nil {
		t.Fatal(err)
	}
	// The watchlist row is what makes this a name the reader can still click.
	if _, err := p.Exec(
		`INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
         VALUES (?, 'SPICEJET', 'SPICEJET', 'stock', 'model', '2026-12-08T06:00:00Z',
                 '2027-06-06T06:00:00Z', 'watching')`, ids.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.NewInstruments(p).SweepUnusedGlances(); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := p.QueryRow("SELECT COUNT(*) FROM instruments WHERE id = ?", id).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatal("the sweep deleted an instrument a watchlist row still names")
	}
}

func TestALooseNameFindsItsInstrumentOnAnyExchange(t *testing.T) {
	p := pool(t)
	if _, err := repo.NewInstruments(p).CreateStock("SPICEJET.BSE", "SPICEJET"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.NewInstruments(p).Symbol("spicejet")
	if err != nil || got != "SPICEJET.BSE" {
		t.Fatalf("Symbol(spicejet) = %q, %v", got, err)
	}
	if got, err := repo.NewInstruments(p).Symbol("SPICEJET.BSE"); err != nil || got != "SPICEJET.BSE" {
		t.Fatalf("an exact name is itself, got %q, %v", got, err)
	}
}

func TestTheNSEListingWinsWhenTwoExchangesHoldTheName(t *testing.T) {
	p := pool(t)
	for _, sym := range []string{"SPICEJET.BSE", "SPICEJET.NS"} {
		if _, err := repo.NewInstruments(p).CreateStock(sym, "SPICEJET"); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := repo.NewInstruments(p).Symbol("SPICEJET"); err != nil || got != "SPICEJET.NS" {
		t.Fatalf("Symbol(SPICEJET) = %q, %v — the NSE listing is preferred", got, err)
	}
}

func TestASweepKeepsABareWatchRowOverAnExchangeInstrument(t *testing.T) {
	p := pool(t)
	id, err := repo.NewInstruments(p).CreateStock("SPICEJET.BSE", "SPICEJET")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(
		`INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
         VALUES (?, 'SPICEJET', 'SPICEJET', 'stock', 'model', '2026-12-08T06:00:00Z',
                 '2027-06-06T06:00:00Z', 'watching')`, ids.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.NewInstruments(p).SweepUnusedGlances(); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := p.QueryRow("SELECT COUNT(*) FROM instruments WHERE id = ?", id).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatal("a watch row naming the bare ticker must protect the listing it resolves to")
	}
}
