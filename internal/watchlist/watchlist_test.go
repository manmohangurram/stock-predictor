package watchlist

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/tstamp"
)

func setup(t *testing.T) *sql.DB {
	t.Helper()
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	return pool
}

func addInstrument(t *testing.T, pool *sql.DB, symbol, name string, active bool, archived bool) string {
	t.Helper()
	id := ids.New()
	var archivedAt any
	if archived {
		archivedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active, archived_at)
         VALUES (?, ?, 'stock', ?, 'INR', ?, ?)`, id, symbol, name, boolInt(active), archivedAt); err != nil {
		t.Fatal(err)
	}
	return id
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestAnActiveInstrumentCannotBeWatched(t *testing.T) {
	pool := setup(t)
	addInstrument(t, pool, "INFY.NS", "Infosys", true, false)
	_, err := Add(pool, Input{Symbol: "INFY.NS"}, "user", time.Now().UTC())
	if !errors.Is(err, ErrActive) {
		t.Fatalf("want ErrActive, got %v", err)
	}
}

func TestAnArchivedInstrumentCanBeWatched(t *testing.T) {
	pool := setup(t)
	addInstrument(t, pool, "OLD.NS", "Old Motors", false, true)
	row, err := Add(pool, Input{Symbol: "OLD.NS"}, "user", time.Now().UTC())
	if err != nil {
		t.Fatalf("an archived name was refused: %v", err)
	}
	if row.Symbol != "OLD.NS" || row.AddedBy != "user" {
		t.Fatalf("unexpected row %+v", row)
	}
}

func TestANewSymbolGetsAnInactiveInstrument(t *testing.T) {
	pool := setup(t)
	row, err := Add(pool, Input{Symbol: "NEW.NS", Name: "New Co"}, "user", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if row.Name != "New Co" || row.Class != "stock" {
		t.Fatalf("unexpected row %+v", row)
	}
	var active int64
	if err := pool.QueryRow("SELECT active FROM instruments WHERE symbol = 'NEW.NS'").Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatal("a watched name entered the ledger")
	}
}

func TestTheSameNameCannotBeWatchedTwice(t *testing.T) {
	pool := setup(t)
	if _, err := Add(pool, Input{Symbol: "NEW.NS"}, "user", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	_, err := Add(pool, Input{Symbol: "NEW.NS"}, "model", time.Now().UTC())
	if !errors.Is(err, ErrWatched) {
		t.Fatalf("want ErrWatched, got %v", err)
	}
}

func TestAFundCannotBeWatched(t *testing.T) {
	pool := setup(t)
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'FUND.GR', 'mutual_fund', 'A Fund', 'INR', 0)`, ids.New()); err != nil {
		t.Fatal(err)
	}
	_, err := Add(pool, Input{Symbol: "FUND.GR"}, "user", time.Now().UTC())
	if !errors.Is(err, ErrNotStock) {
		t.Fatalf("want ErrNotStock, got %v", err)
	}
}

func TestAStateChangeKeepsTheRowAnotherLease(t *testing.T) {
	pool := setup(t)
	now := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)
	if _, err := Add(pool, Input{Symbol: "NEW.NS"}, "user", now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(30 * 24 * time.Hour)
	if err := SetMetrics(pool, "NEW.NS", Metrics{Fell: -12, Sessions: 4, State: "falling"}, later); err != nil {
		t.Fatal(err)
	}
	if got, want := leaseOf(t, pool, "NEW.NS"), tstamp.From(later.Add(Lease)); got != want {
		t.Fatalf("lease after a state change = %q, want %q", got, want)
	}
	if err := SetMetrics(pool, "NEW.NS", Metrics{Fell: -13, Sessions: 5, State: "falling"},
		later.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, want := leaseOf(t, pool, "NEW.NS"), tstamp.From(later.Add(Lease)); got != want {
		t.Fatalf("lease moved without a state change: %q, want %q", got, want)
	}
}

func TestThePageCountsTheFilteredTotal(t *testing.T) {
	pool := setup(t)
	now := time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)
	if _, err := Add(pool, Input{Symbol: "ONE.NS"}, "user", now); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(pool, Input{Symbol: "TWO.NS"}, "model", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, total, err := Page(pool, now, 0, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(rows) != 1 || rows[0].Symbol != "TWO.NS" {
		t.Fatalf("first page %+v of %d, want TWO.NS of 2", rows, total)
	}
	rows, total, err = Page(pool, now, 0, 10, "user")
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Symbol != "ONE.NS" {
		t.Fatalf("filtered page %+v of %d, want ONE.NS of 1", rows, total)
	}
}

func leaseOf(t *testing.T, pool *sql.DB, symbol string) string {
	t.Helper()
	var until string
	if err := pool.QueryRow("SELECT lease_until FROM watchlist WHERE symbol = ?", symbol).
		Scan(&until); err != nil {
		t.Fatal(err)
	}
	return until
}

func TestTheLeaseIsOneWeek(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	row, err := Add(pool, Input{Symbol: "NEW.NS"}, "user", now)
	if err != nil {
		t.Fatal(err)
	}
	until, err := time.Parse(time.RFC3339Nano, row.LeaseUntil)
	if err != nil {
		t.Fatal(err)
	}
	days := until.Sub(now).Hours() / 24
	if days < 6.9 || days > 7.1 {
		t.Fatalf("lease is %.1f days, want about 7", days)
	}
}

func TestRemoveForgetsTheRowAndLeavesThePriceCache(t *testing.T) {
	pool := setup(t)
	row, err := Add(pool, Input{Symbol: "NEW.NS"}, "user", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := Remove(pool, row.Symbol); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow("SELECT COUNT(*) FROM watchlist").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("the row survived a remove")
	}
	var instruments int
	if err := pool.QueryRow("SELECT COUNT(*) FROM instruments WHERE symbol = 'NEW.NS'").Scan(&instruments); err != nil {
		t.Fatal(err)
	}
	if instruments != 1 {
		t.Fatal("the inactive instrument was removed with the row")
	}
}

func TestABareTickerResolvesToTheInstrumentThatExists(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	addInstrument(t, pool, "SPICEJET.BSE", "SpiceJet", false, false)
	row, err := Add(pool, Input{Symbol: "spicejet", Name: "SpiceJet"}, "user", now)
	if err != nil {
		t.Fatal(err)
	}
	if row.Symbol != "SPICEJET.BSE" {
		t.Fatalf("stored %q, want the instrument that exists", row.Symbol)
	}
	var n int
	if err := pool.QueryRow("SELECT COUNT(*) FROM instruments WHERE symbol LIKE 'SPICEJET%'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("a shadow instrument was created: %d rows", n)
	}
}

// The watchlist row outlives the instrument it was added with, so the page it still offers has to
// get the row back rather than answer "no instrument".
func TestAWatchRowGivesANameItsInstrumentBack(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	if _, err := Add(pool, Input{Symbol: "spicejet", Name: "SPICEJET"}, "model", now); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := pool.QueryRow("SELECT symbol FROM watchlist").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "SPICEJET.NS" {
		t.Fatalf("a bare stock name is stored with its exchange, got %q", stored)
	}
	if _, err := pool.Exec("DELETE FROM instruments WHERE symbol = 'SPICEJET.NS'"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureInstrument(pool, "spicejet"); err != nil {
		t.Fatal(err)
	}
	var id, name, class string
	var active int64
	if err := pool.QueryRow("SELECT id, name, class, active FROM instruments WHERE symbol = 'SPICEJET.NS'").
		Scan(&id, &name, &class, &active); err != nil {
		t.Fatal(err)
	}
	if name != "SPICEJET" || class != "stock" || active != 0 {
		t.Fatalf("rebuilt row: name %q class %q active %d", name, class, active)
	}
	if err := EnsureInstrument(pool, "NOTWATCHED"); err != nil {
		t.Fatal("a name nobody watches is not an error")
	}
}

func TestTheLeaseSaysExpiredOnlyAfterItEnds(t *testing.T) {
	now := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	if got := leaseLabel(tstamp.From(now.Add(12*time.Hour)), now); got != "12h" {
		t.Fatalf("twelve hours left shows %q", got)
	}
	if got := leaseLabel(tstamp.From(now.Add(-time.Minute)), now); got != "expired" {
		t.Fatalf("past the lease shows %q", got)
	}
	if got := leaseLabel(tstamp.From(now.Add(5*24*time.Hour)), now); got != "5d" {
		t.Fatalf("five days left shows %q", got)
	}
}

func TestAnExpiredWatchRowIsRemovedOnRead(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	if _, err := Add(pool, Input{Symbol: "OLD.NS"}, "user", now); err != nil {
		t.Fatal(err)
	}
	if err := repo.For(pool).Watchlist.SetLease("OLD.NS", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	rows, total, err := Page(pool, now, 0, 25, "")
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(rows) != 0 {
		t.Fatalf("an expired row still shows: %d rows of %d", len(rows), total)
	}
	var n int
	if err := pool.QueryRow("SELECT COUNT(*) FROM watchlist").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("an expired row was not removed")
	}
	if _, err := Add(pool, Input{Symbol: "OLD.NS"}, "user", now); err != nil {
		t.Fatalf("adding the name again after expiry: %v", err)
	}
}

func TestFoldedHistoryReachesAYear(t *testing.T) {
	daily := make([]models.Bar, models.DailyFloor)
	for i := range daily {
		daily[i] = models.Bar{Close: 100}
	}
	buckets := make([]models.Bucket, models.BucketKeep)
	for i := range buckets {
		buckets[i] = models.Bucket{Sessions: models.BucketSessions, Mean: 100}
	}
	closes := closesFrom(daily, buckets)
	want := models.DailyFloor + models.BucketKeep*models.BucketSessions
	if len(closes) != want {
		t.Fatalf("folded series has %d closes, want %d", len(closes), want)
	}
	if len(closes) < 252 {
		t.Fatalf("folded series is only %d closes — short of the year the screen needs", len(closes))
	}
}
