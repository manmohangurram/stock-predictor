package ipo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/glebarez/go-sqlite"

	"stock-predictor/internal/db"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/llm/provider"
)

func pool(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ipo.db")
	conn, err := db.ConnectAndMigrate(context.Background(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func date(offset int) string {
	return time.Now().UTC().AddDate(0, 0, offset).Format("2006-01-02")
}

func ptr(v float64) *float64 { return &v }

func sample(name string) Input {
	return Input{
		Name: name, Symbol: "MATANGI", PriceLow: ptr(163), PriceHigh: ptr(172), Lot: ptr(87),
		AppliedQty: 87, AppliedPrice: ptr(172), OpensAt: date(-5), ClosesAt: date(-3),
		AllotsAt: date(-2), ListsAt: date(2),
	}
}

func TestANameAddedTwiceKeepsOneRow(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	if _, err := Save(pool, "", sample("Matangi Rubber Limited"), now); err != nil {
		t.Fatalf("first: %v", err)
	}
	in := sample("matangi rubber limited")
	in.AppliedQty = 174
	if _, err := Save(pool, "", in, now); err != nil {
		t.Fatalf("second: %v", err)
	}
	rows, err := List(pool)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("want one row, got %d", len(rows))
	}
	if rows[0].AppliedQty != 174 {
		t.Fatalf("the second add did not update the quantity: %v", rows[0].AppliedQty)
	}
}

func TestAListingDateIsRequired(t *testing.T) {
	pool := pool(t)
	in := sample("No Date Limited")
	in.ListsAt = ""
	if _, err := Save(pool, "", in, time.Now().UTC()); err == nil {
		t.Fatal("a row with no listing date was saved")
	}
}

func TestThePriceDefaultsToTheTopOfTheBand(t *testing.T) {
	pool := pool(t)
	in := sample("Defaults Limited")
	in.AppliedPrice = nil
	row, err := Save(pool, "", in, time.Now().UTC())
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if row.AppliedPrice == nil || *row.AppliedPrice != 172 {
		t.Fatalf("want the band's high as the applied price, got %v", row.AppliedPrice)
	}
}

func TestAllottedWritesOneFillInTheTradeBook(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	if _, err := pool.Exec(
		`INSERT INTO cash_ledger (id, ts, kind, amount, ref, mode, bucket)
		 VALUES ('cash-1', ?, 'deposit', 100000, 'test', 'trade', NULL)`,
		now.Format("2006-01-02T15:04:05Z")); err != nil {
		t.Fatalf("fund: %v", err)
	}
	row, err := Save(pool, "", sample("Matangi Rubber Limited"), now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	marked, err := Mark(pool, row.Name, "allotted", 0, now)
	if err != nil {
		t.Fatalf("mark: %v", err)
	}
	if marked.Status != StatusAllotted || marked.AllottedQty != 87 {
		t.Fatalf("status %q qty %v", marked.Status, marked.AllottedQty)
	}
	var mode string
	var qty, price float64
	if err := pool.QueryRow(
		`SELECT t.mode, t.qty, t.price FROM trades t`).Scan(&mode, &qty, &price); err != nil {
		t.Fatalf("read fill: %v", err)
	}
	if mode != "trade" || qty != 87 || price != 172 {
		t.Fatalf("fill %q %v @ %v", mode, qty, price)
	}
	if _, err := Mark(pool, row.Name, "allotted", 0, now); err == nil {
		t.Fatal("a second outcome was accepted")
	}
}

func TestNotAllottedWritesNoFillAndNoWatch(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	row, err := Save(pool, "", sample("Matangi Rubber Limited"), now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	marked, err := Mark(pool, row.Name, "not_allotted", 0, now)
	if err != nil {
		t.Fatalf("mark: %v", err)
	}
	if marked.Status != StatusNotAllotted {
		t.Fatalf("status %q", marked.Status)
	}
	var fills int64
	_ = pool.QueryRow("SELECT COUNT(*) FROM trades").Scan(&fills)
	if fills != 0 {
		t.Fatalf("a rejection wrote %d fills", fills)
	}
	var watched int64
	_ = pool.QueryRow("SELECT COUNT(*) FROM watchlist").Scan(&watched)
	if watched != 0 {
		t.Fatalf("a rejection wrote %d watch rows", watched)
	}
}

func TestAnUnsettledRowWhoseAllotmentHasPassedIsDue(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := sample("Due Limited")
	in.AllotsAt = date(-1)
	input := in
	if _, err := Save(pool, "", input, now); err != nil {
		t.Fatalf("save: %v", err)
	}
	due, err := Due(pool, now)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 1 {
		t.Fatalf("want one due row, got %d", len(due))
	}
	if _, err := Mark(pool, in.Name, "not_allotted", 0, now); err != nil {
		t.Fatalf("mark: %v", err)
	}
	due, _ = Due(pool, now)
	if len(due) != 0 {
		t.Fatalf("a settled row is still due")
	}
}

// The band parser is the only place NSE's prose meets a number.
func TestTheBandParsesBothShapes(t *testing.T) {
	cases := []struct {
		raw       string
		low, high float64
	}{
		{"Rs.163 to Rs.172", 163, 172},
		{"Rs 625 to Rs.657", 625, 657},
		{"Rs.81", 81, 81},
		{"", 0, 0},
	}
	for _, c := range cases {
		low, high := parseBand(c.raw)
		if low != c.low || high != c.high {
			t.Errorf("%q → %v–%v, want %v–%v", c.raw, low, high, c.low, c.high)
		}
	}
}

func TestTheListDateNormalises(t *testing.T) {
	for raw, want := range map[string]string{
		"09-Dec-2026":         "2026-12-09",
		"2026-12-09 00:00:00": "2026-12-09",
		"2026-12-09":          "2026-12-09",
	} {
		if got := parseDay(raw); got != want {
			t.Errorf("%q → %q, want %q", raw, got, want)
		}
	}
}

// A review runs on the listing day, once, and never for a row whose outcome was never set.
func TestTheReviewWaitsForTheListingDay(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := sample("Reviewed Limited")
	in.ListsAt = date(2)
	row, err := Save(pool, "", in, now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := Mark(pool, row.Name, "not_allotted", 0, now); err != nil {
		t.Fatalf("mark: %v", err)
	}
	due, err := pickDueRows(pool, now)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("a row that has not listed was reviewed")
	}

	// A bar on the listing day is what makes it ready.
	var instrumentID string
	if err := pool.QueryRow("SELECT id FROM instruments WHERE symbol = ?", "MATANGI.NS").
		Scan(&instrumentID); err != nil {
		// The mark wrote no instrument; the test creates one the way the feed would.
		if _, err := pool.Exec(
			`INSERT INTO instruments (id, symbol, class, name, currency, active)
			 VALUES ('inst-1', 'MATANGI.NS', 'stock', 'Reviewed Limited', 'INR', 0)`); err != nil {
			t.Fatalf("instrument: %v", err)
		}
		instrumentID = "inst-1"
	}
	if _, err := pool.Exec(
		`INSERT INTO bars (instrument_id, ts, open, high, low, close, volume, resolution)
		 VALUES (?, ?, 200, 210, 195, 205, 1000, 'daily')`, instrumentID, in.ListsAt); err != nil {
		t.Fatalf("bar: %v", err)
	}
	due, err = pickDueRows(pool, now.AddDate(0, 0, 3))
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 1 {
		t.Fatalf("want one due review, got %d", len(due))
	}

	// The pick's block carries the issue, the subscription and the listing price.
	block, ok := evidence(pool, row)
	if !ok {
		t.Fatal("the evidence block was refused with a bar present")
	}
	for _, needle := range []string{"Reviewed Limited", "Subscribed", "First day"} {
		if !strings.Contains(block, needle) {
			t.Errorf("the block is missing %q:\n%s", needle, block)
		}
	}
}

type fakeModel struct {
	body string
	err  error
}

func (f fakeModel) Post(url, body string) (llm.HttpReply, error) {
	if f.err != nil {
		return llm.HttpReply{}, f.err
	}
	return llm.HttpReply{Status: 200, Body: f.body}, nil
}

func replying(content string) fakeModel {
	payload, err := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		"usage":   map[string]any{"prompt_tokens": 12, "completion_tokens": 6},
	})
	if err != nil {
		panic(err)
	}
	return fakeModel{body: string(payload)}
}

func deps(pool *sql.DB, transport llm.Transport) *PickDeps {
	return &PickDeps{
		Pool:      pool,
		Transport: transport,
		Model:     provider.ModelConfig{Provider: provider.Deepseek, Model: "deepseek-chat"},
		Now:       time.Now().UTC(),
	}
}

func watchRows(t *testing.T, pool *sql.DB) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow("SELECT COUNT(*) FROM watchlist").Scan(&n); err != nil {
		t.Fatalf("watch count: %v", err)
	}
	return n
}

func reasonAndPicked(t *testing.T, pool *sql.DB, name string) (string, string) {
	t.Helper()
	var reason, picked sql.NullString
	if err := pool.QueryRow("SELECT outcome_reason, picked_at FROM ipos WHERE name = ?", name).
		Scan(&reason, &picked); err != nil {
		t.Fatalf("read row: %v", err)
	}
	return reason.String, picked.String
}

// A missed issue that listed yesterday, with the one bar the review needs.
func listingRow(t *testing.T, pool *sql.DB) {
	t.Helper()
	now := time.Now().UTC()
	in := sample("Matangi Rubber Limited")
	in.ListsAt = date(-1)
	in.AllotsAt = date(-2)
	row, err := Save(pool, "", in, now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := Mark(pool, row.Name, "not_allotted", 0, now); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
		 VALUES ('inst-1', 'MATANGI.NS', 'stock', 'Matangi Rubber Limited', 'INR', 0)`); err != nil {
		t.Fatalf("instrument: %v", err)
	}
	if _, err := pool.Exec(
		`INSERT INTO bars (instrument_id, ts, open, high, low, close, volume, resolution)
		 VALUES ('inst-1', ?, 190, 210, 185, 205, 5000, 'daily')`, in.ListsAt); err != nil {
		t.Fatalf("bar: %v", err)
	}
}

func TestAWatchWritesOneRowAndOneReason(t *testing.T) {
	pool := pool(t)
	listingRow(t, pool)
	ok, note, err := PickDue(deps(pool, replying(
		`{"watch":true,"confidence":"high","reason":"it held above the issue price"}`)))
	if err != nil {
		t.Fatalf("pick: %v", err)
	}
	if !ok {
		t.Fatal("nothing was reviewed")
	}
	if !strings.Contains(note, "watching it") {
		t.Fatalf("the note does not say it watched: %q", note)
	}
	if n := watchRows(t, pool); n != 1 {
		t.Fatalf("want one watch row, got %d", n)
	}
	reason, picked := reasonAndPicked(t, pool, "Matangi Rubber Limited")
	if reason != "it held above the issue price" {
		t.Fatalf("reason %q", reason)
	}
	if picked == "" {
		t.Fatal("picked_at was not set on a model answer")
	}
}

func TestAPassWritesNoRowAndKeepsTheReason(t *testing.T) {
	pool := pool(t)
	listingRow(t, pool)
	ok, note, err := PickDue(deps(pool, replying(
		`{"watch":false,"confidence":"low","reason":"it faded below the band"}`)))
	if err != nil {
		t.Fatalf("pick: %v", err)
	}
	if !ok {
		t.Fatal("nothing was reviewed")
	}
	if !strings.Contains(note, "let it go") {
		t.Fatalf("the note does not say it passed: %q", note)
	}
	if n := watchRows(t, pool); n != 0 {
		t.Fatalf("a pass wrote %d watch rows", n)
	}
	reason, picked := reasonAndPicked(t, pool, "Matangi Rubber Limited")
	if reason != "it faded below the band" {
		t.Fatalf("reason %q", reason)
	}
	if picked == "" {
		t.Fatal("picked_at was not set on a pass")
	}
}

func TestAReviewThatCannotAnswerWatchesAnywayAndRetries(t *testing.T) {
	pool := pool(t)
	listingRow(t, pool)
	ok, note, err := PickDue(deps(pool, fakeModel{err: errors.New("the model is down")}))
	if err != nil {
		t.Fatalf("pick: %v", err)
	}
	if !ok {
		t.Fatal("nothing was reviewed")
	}
	if !strings.Contains(note, "watched by default") {
		t.Fatalf("note %q", note)
	}
	if n := watchRows(t, pool); n != 1 {
		t.Fatalf("a failed review should still watch, got %d rows", n)
	}
	reason, picked := reasonAndPicked(t, pool, "Matangi Rubber Limited")
	if !strings.Contains(reason, "the model is down") {
		t.Fatalf("reason %q", reason)
	}
	if picked != "" {
		t.Fatalf("picked_at should stay null so the next poll retries, got %q", picked)
	}
}
