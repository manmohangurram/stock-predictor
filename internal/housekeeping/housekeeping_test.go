package housekeeping

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
)

func setup(t *testing.T) *sql.DB {
	t.Helper()
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	instrument := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, instrument); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestItRemovesExactlyTheWindows(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	old := tstamp.From(now.Add(-10 * 24 * time.Hour))
	recent := tstamp.From(now.Add(-1 * 24 * time.Hour))
	veryOld := tstamp.From(now.Add(-100 * 24 * time.Hour))

	var instrument string
	if err := pool.QueryRow("SELECT id FROM instruments LIMIT 1").Scan(&instrument); err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	must(`INSERT INTO news (id, instrument_id, published_at, title, url)
	      VALUES (?, ?, ?, 'old', 'u1')`, ids.New(), instrument, old)
	must(`INSERT INTO news (id, instrument_id, published_at, title, url)
	      VALUES (?, ?, ?, 'new', 'u2')`, ids.New(), instrument, recent)
	must(`INSERT INTO api_calls (ts, endpoint) VALUES (?, '/x')`, veryOld)
	must(`INSERT INTO api_calls (ts, endpoint) VALUES (?, '/y')`, recent)
	must(`INSERT INTO runs (prompt, trigger, status, started_at) VALUES ('poll','schedule','done',?)`, veryOld)
	must(`INSERT INTO runs (prompt, trigger, status, started_at) VALUES ('poll','schedule','done',?)`, recent)

	rejectedOld, rejectedNew, approved := ids.New(), ids.New(), ids.New()
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status) VALUES (?, ?, 'BUY', ?, 'rejected')`,
		rejectedOld, instrument, old)
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status) VALUES (?, ?, 'BUY', ?, 'rejected')`,
		rejectedNew, instrument, recent)
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status) VALUES (?, ?, 'BUY', ?, 'approved')`,
		approved, instrument, old)
	must(`UPDATE signals SET pair_id = ? WHERE id = ?`, rejectedOld, approved)
	must(`INSERT INTO notifications (id, signal_id, sent_at, channel, dedupe_key)
	      VALUES (?, ?, ?, 'ntfy', 'k1')`, ids.New(), rejectedOld, old)

	must(`INSERT INTO watchlist (id, symbol, name, added_at, lease_until)
	      VALUES (?, 'GONE.NS', 'Gone', ?, ?)`, ids.New(), old, old)
	must(`INSERT INTO watchlist (id, symbol, name, added_at, lease_until)
	      VALUES (?, 'HELD.NS', 'Held', ?, ?)`, ids.New(), recent, tstamp.From(now.Add(30*24*time.Hour)))

	if _, err := Run(pool, now); err != nil {
		t.Fatal(err)
	}

	check := func(label, q string, want int) {
		t.Helper()
		var n int
		if err := pool.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("%s: got %d, want %d", label, n, want)
		}
	}
	check("news", "SELECT COUNT(*) FROM news", 1)
	check("api_calls", "SELECT COUNT(*) FROM api_calls", 1)
	check("runs", "SELECT COUNT(*) FROM runs WHERE prompt <> 'review'", 1)
	check("signals", "SELECT COUNT(*) FROM signals", 2)
	check("notifications", "SELECT COUNT(*) FROM notifications", 0)
	check("watchlist", "SELECT COUNT(*) FROM watchlist", 1)
	var pair sql.NullString
	if err := pool.QueryRow("SELECT pair_id FROM signals WHERE id = ?", approved).Scan(&pair); err != nil {
		t.Fatal(err)
	}
	if pair.Valid {
		t.Fatalf("a pair still points at a pruned rejection: %v", pair.String)
	}
}

func TestItRunsOncePerISTDay(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	if _, err := Run(pool, now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(`INSERT INTO api_calls (ts, endpoint)
	                        VALUES (?, '/x')`, tstamp.From(now.Add(-100*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(pool, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow("SELECT COUNT(*) FROM api_calls").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("a second run the same day pruned again")
	}
}

func TestWeeklyReviewIsWrittenBeforeRejectionsArePruned(t *testing.T) {
	pool := setup(t)
	now := time.Now().UTC()
	old := tstamp.From(now.Add(-10 * 24 * time.Hour))
	recent := tstamp.From(now.Add(-2 * 24 * time.Hour))

	var instrument string
	if err := pool.QueryRow("SELECT id FROM instruments LIMIT 1").Scan(&instrument); err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status, status_reason)
	      VALUES (?, ?, 'BUY', ?, 'rejected', 'too expensive')`, ids.New(), instrument, recent)
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status, status_reason)
	      VALUES (?, ?, 'BUY', ?, 'rejected', 'too expensive')`, ids.New(), instrument, recent)
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status)
	      VALUES (?, ?, 'BUY', ?, 'approved')`, ids.New(), instrument, recent)
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status, status_reason)
	      VALUES (?, ?, 'BUY', ?, 'rejected', 'too expensive')`, ids.New(), instrument, old)
	must(`INSERT INTO signals (id, instrument_id, action, created_at, status, status_reason)
	      VALUES (?, ?, 'BUY', ?, 'rejected', 'too expensive')`, ids.New(), instrument, old)

	if _, err := Run(pool, now); err != nil {
		t.Fatal(err)
	}

	var reviews int
	if err := pool.QueryRow(
		"SELECT COUNT(*) FROM runs WHERE prompt = 'review'").Scan(&reviews); err != nil {
		t.Fatal(err)
	}
	if reviews != 1 {
		t.Fatalf("got %d review runs, want 1", reviews)
	}
	var summary string
	if err := pool.QueryRow(
		"SELECT summary FROM runs WHERE prompt = 'review'").Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "3 decisions in the last 7 days") ||
		!strings.Contains(summary, "2 rejected") ||
		!strings.Contains(summary, "2 rejected decisions older than a week are pruned") {
		t.Fatalf("review summary does not describe the window and the prune: %q", summary)
	}

	var rejected int
	if err := pool.QueryRow(
		"SELECT COUNT(*) FROM signals WHERE status = 'rejected'").Scan(&rejected); err != nil {
		t.Fatal(err)
	}
	if rejected != 2 {
		t.Fatalf("got %d rejected signals after the prune, want the two recent ones", rejected)
	}
	var remaining int
	if err := pool.QueryRow("SELECT COUNT(*) FROM signals").Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 3 {
		t.Fatalf("got %d signals after the prune, want the three recent ones", remaining)
	}
}
