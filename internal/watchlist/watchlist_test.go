package watchlist

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/ids"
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

func TestTheLeaseIsSixMonths(t *testing.T) {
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
	if days < 179 || days > 181 {
		t.Fatalf("lease is %.1f days, want about 180", days)
	}
}

func TestRemoveForgetsTheRowAndLeavesThePriceCache(t *testing.T) {
	pool := setup(t)
	row, err := Add(pool, Input{Symbol: "NEW.NS"}, "user", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := Remove(pool, row.ID); err != nil {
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

// The watchlist row outlives the instrument it was added with, so the page it still offers has to
// get the row back rather than answer "no instrument".
func TestAWatchRowGivesANameItsInstrumentBack(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	if _, err := Add(pool, Input{Symbol: "spicejet", Name: "SPICEJET", Class: "stock"}, "model", now); err != nil {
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
