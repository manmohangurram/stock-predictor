package engine

import (
	"math"
	"testing"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
	"stock-predictor/internal/watchlist"
)

func TestABareWatchRowQuotesTheInstrumentsOwnSymbol(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
		VALUES (?, 'SPICEJET.BSE', 'stock', 'SpiceJet', 'INR', 0)`, ids.New())
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state, tape)
		VALUES (?, 'SPICEJET', 'SpiceJet', 'stock', 'user', ?, ?, 'turning', ?)`,
		ids.New(), tstamp.From(now), tstamp.From(now.Add(watchlist.Lease)), `[100,101,102,110]`)
	picks, err := watchPicks(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(picks) != 1 || picks[0].Symbol != "SPICEJET.BSE" {
		t.Fatalf("picks = %+v", picks)
	}
}

func TestWatchPicksKeepsOnlyTurningNames(t *testing.T) {
	p := pool(t)
	now := time.Date(2026, 12, 4, 5, 0, 0, 0, time.UTC)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
		VALUES (?, 'TURN.NS', 'stock', 'Turning Co', 'INR', 1)`, ids.New())
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state, tape)
		VALUES (?, 'TURN.NS', 'Turning Co', 'stock', 'user', ?, ?, 'turning', ?)`,
		ids.New(), tstamp.From(now), tstamp.From(now.Add(watchlist.Lease)),
		`[100,101,102,103,104,110]`)
	mustExec(t, p, `INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state, tape)
		VALUES (?, 'FALL.NS', 'Falling Co', 'stock', 'user', ?, ?, 'falling', ?)`,
		ids.New(), tstamp.From(now.Add(-time.Hour)), tstamp.From(now.Add(watchlist.Lease)),
		`[200,190,180]`)

	picks, err := watchPicks(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(picks) != 1 {
		t.Fatalf("picks = %+v", picks)
	}
	got := picks[0]
	if got.Symbol != "TURN.NS" || got.Name != "Turning Co" || got.Slice != "watching" {
		t.Fatalf("pick = %+v", got)
	}
	if math.Abs(got.Close-110) > 1e-9 {
		t.Fatalf("close = %v, want 110", got.Close)
	}
	if math.Abs(got.Ret5-0.10) > 1e-9 {
		t.Fatalf("ret5 = %v, want 0.10", got.Ret5)
	}
}
