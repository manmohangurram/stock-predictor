package engine

import (
	"database/sql"
	"testing"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
)

func tradeBookAt(t *testing.T, close float64, decay time.Duration) (*sql.DB, time.Time) {
	t.Helper()
	p := pool(t)
	id := ids.New()
	now := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	mustExec(t, p, `INSERT INTO instruments (id, symbol, class, name, currency, active)
        VALUES (?, 'TRADE.NS', 'stock', 'Trade Co', 'INR', 1)`, id)
	mustExec(t, p, `INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, stop, target, state, mode)
        VALUES (?, ?, 10, 100, ?, 95, 110, 'open', 'trade')`, ids.New(), id, tstamp.From(now))
	mustExec(t, p, `INSERT INTO bars (instrument_id, ts, open, high, low, close, volume, resolution)
        VALUES (?, ?, ?, ?, ?, ?, 1000, 'daily')`,
		id, tstamp.From(now), close, close, close, close)
	mustExec(t, p, `INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
        created_at, mode, kind, status)
        VALUES (?, ?, 'BUY', 10, 100, ?, '{}', ?, 'trade', 'plan', 'approved')`,
		ids.New(), id, tstamp.From(now.Add(decay)), tstamp.From(now))
	return p, now
}

func TestATradePositionBelowItsStopIsSold(t *testing.T) {
	p, now := tradeBookAt(t, 90, 24*time.Hour)
	lines, err := ExitTradePositions(p, now)
	if err != nil || len(lines) != 1 {
		t.Fatalf("expected one exit, got %v, %v", lines, err)
	}
	var kind, mode, status string
	if err := p.QueryRow(
		"SELECT kind, mode, status FROM signals WHERE action = 'SELL'").Scan(&kind, &mode, &status); err != nil {
		t.Fatal(err)
	}
	if kind != "stop" || mode != "trade" || status != "pending" {
		t.Fatalf("signal = %s/%s/%s", kind, mode, status)
	}
}

func TestATradePositionAtItsTargetIsSold(t *testing.T) {
	p, now := tradeBookAt(t, 112, 24*time.Hour)
	lines, err := ExitTradePositions(p, now)
	if err != nil || len(lines) != 1 {
		t.Fatalf("expected one exit, got %v, %v", lines, err)
	}
	var kind string
	if err := p.QueryRow("SELECT kind FROM signals WHERE action = 'SELL'").Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "target" {
		t.Fatalf("kind = %q, want target", kind)
	}
}

func TestAnExpiredTradePositionIsSoldOnce(t *testing.T) {
	p, now := tradeBookAt(t, 100, -time.Hour)
	if lines, err := ExitTradePositions(p, now); err != nil || len(lines) != 1 {
		t.Fatalf("expected one exit, got %v, %v", lines, err)
	}
	if lines, err := ExitTradePositions(p, now); err != nil || len(lines) != 0 {
		t.Fatalf("a pending sell must not be duplicated: %v, %v", lines, err)
	}
}

func TestATradePositionBetweenStopAndTargetHolds(t *testing.T) {
	p, now := tradeBookAt(t, 101, 24*time.Hour)
	if lines, err := ExitTradePositions(p, now); err != nil || len(lines) != 0 {
		t.Fatalf("a quiet trade exited: %v, %v", lines, err)
	}
}

func TestAFreshListingBelowItsTenDayMeanIsSold(t *testing.T) {
	p, now := tradeBookAt(t, 100, 24*time.Hour)
	var id string
	if err := p.QueryRow("SELECT id FROM instruments WHERE symbol = 'TRADE.NS'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec("DELETE FROM bars WHERE instrument_id = ?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec("UPDATE positions SET stop = 50, target = 200 WHERE instrument_id = ?", id); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 24; i++ {
		close := 120.0 - 1.2*float64(i)
		if i == 23 {
			close = 80
		}
		mustExec(t, p, `INSERT INTO bars (instrument_id, ts, open, high, low, close, volume, resolution)
            VALUES (?, ?, ?, ?, ?, ?, 1000, 'daily')`,
			id, tstamp.From(now.AddDate(0, 0, i-23)), close, close, close, close)
	}
	lines, err := ExitTradePositions(p, now)
	if err != nil || len(lines) != 1 {
		t.Fatalf("expected one trend exit, got %v, %v", lines, err)
	}
	var kind string
	if err := p.QueryRow("SELECT kind FROM signals WHERE action = 'SELL'").Scan(&kind); err != nil {
		t.Fatal(err)
	}
	if kind != "trend" {
		t.Fatalf("kind = %q, want trend", kind)
	}
}
