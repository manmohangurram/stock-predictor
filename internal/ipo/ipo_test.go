package ipo

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/glebarez/go-sqlite"

	"stock-predictor/internal/db"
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

func watchOnly(name string) Input {
	in := sample(name)
	in.AppliedQty = 0
	in.AppliedPrice = nil
	in.ListsAt = date(-1)
	return in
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
	if n := watchRows(t, pool); n != 0 {
		t.Fatalf("a rejection wrote %d watch rows", n)
	}
}

func TestAnUnsettledRowWhoseAllotmentHasPassedIsDue(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := sample("Due Limited")
	in.AllotsAt = date(-1)
	if _, err := Save(pool, "", in, now); err != nil {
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

func TestAWatchLeavesTheTrackerOnItsListingDay(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	if _, err := Save(pool, "", watchOnly("Matangi Rubber Limited"), now); err != nil {
		t.Fatalf("save: %v", err)
	}
	ran, note, err := SettleDue(pool, now)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if !ran {
		t.Fatal("nothing moved")
	}
	if note == "" {
		t.Fatal("the pass said nothing")
	}
	if n := iposCount(t, pool); n != 0 {
		t.Fatalf("the watch is still in the tracker")
	}
	if n := watchRows(t, pool); n != 1 {
		t.Fatalf("want one watch row, got %d", n)
	}
	var symbol, by string
	if err := pool.QueryRow("SELECT symbol, added_by FROM watchlist").Scan(&symbol, &by); err != nil {
		t.Fatalf("read watch: %v", err)
	}
	if symbol != "MATANGI.NS" || by != "user" {
		t.Fatalf("watch %q by %q", symbol, by)
	}
}

func TestAWatchBeforeItsListingDayStays(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := watchOnly("Matangi Rubber Limited")
	in.ListsAt = date(2)
	if _, err := Save(pool, "", in, now); err != nil {
		t.Fatalf("save: %v", err)
	}
	ran, _, err := SettleDue(pool, now)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if ran {
		t.Fatal("a row that has not listed moved")
	}
	if n := iposCount(t, pool); n != 1 {
		t.Fatalf("the row left before its listing day")
	}
	if n := watchRows(t, pool); n != 0 {
		t.Fatalf("a row that has not listed wrote %d watch rows", n)
	}
}

func TestAnAppliedIssueIsWatchedAndKept(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := sample("Matangi Rubber Limited")
	in.ListsAt = date(-1)
	if _, err := Save(pool, "", in, now); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, _, err := SettleDue(pool, now); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if n := watchRows(t, pool); n != 1 {
		t.Fatalf("want one watch row, got %d", n)
	}
	if n := iposCount(t, pool); n != 1 {
		t.Fatalf("an applied row was dropped, so a late allotment cannot be recorded")
	}
	reason, picked := reasonAndPicked(t, pool, "Matangi Rubber Limited")
	if reason == "" || picked == "" {
		t.Fatalf("the row was not marked: %q %q", reason, picked)
	}
	due, err := Due(pool, now)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("a settled row is still due")
	}
}

func TestANotAllottedIssueIsWatchedOnce(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := sample("Matangi Rubber Limited")
	in.ListsAt = date(-1)
	row, err := Save(pool, "", in, now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := Mark(pool, row.Name, "not_allotted", 0, now); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if _, _, err := SettleDue(pool, now); err != nil {
		t.Fatalf("settle: %v", err)
	}
	ran, _, err := SettleDue(pool, now)
	if err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if ran {
		t.Fatal("the same row was settled twice")
	}
	if n := watchRows(t, pool); n != 1 {
		t.Fatalf("want one watch row, got %d", n)
	}
	if n := iposCount(t, pool); n != 0 {
		t.Fatalf("a not-allotted issue stayed in the tracker")
	}
}

func TestANotAllottedClickAfterListingLeavesTheTracker(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	in := sample("Matangi Rubber Limited")
	in.ListsAt = date(-1)
	row, err := Save(pool, "", in, now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, _, err := SettleDue(pool, now); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if _, err := Mark(pool, row.Name, "not_allotted", 0, now); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if _, _, err := SettleDue(pool, now); err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if n := watchRows(t, pool); n != 1 {
		t.Fatalf("want one watch row, got %d", n)
	}
	if n := iposCount(t, pool); n != 0 {
		t.Fatalf("a not-allotted issue stayed in the tracker")
	}
}

func TestAnAllottedIssueIsLeftAlone(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	if _, err := pool.Exec(
		`INSERT INTO cash_ledger (id, ts, kind, amount, ref, mode, bucket)
		 VALUES ('cash-1', ?, 'deposit', 100000, 'test', 'trade', NULL)`,
		now.Format("2006-01-02T15:04:05Z")); err != nil {
		t.Fatalf("fund: %v", err)
	}
	in := sample("Matangi Rubber Limited")
	in.ListsAt = date(-1)
	row, err := Save(pool, "", in, now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := Mark(pool, row.Name, "allotted", 0, now); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if _, _, err := SettleDue(pool, now); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if n := watchRows(t, pool); n != 0 {
		t.Fatalf("an allotted issue wrote %d watch rows", n)
	}
	if n := iposCount(t, pool); n != 0 {
		t.Fatalf("an allotted issue stayed in the tracker")
	}
}

func TestALateAllottedClickAfterSettlingWritesTheFill(t *testing.T) {
	pool := pool(t)
	now := time.Now().UTC()
	if _, err := pool.Exec(
		`INSERT INTO cash_ledger (id, ts, kind, amount, ref, mode, bucket)
		 VALUES ('cash-1', ?, 'deposit', 100000, 'test', 'trade', NULL)`,
		now.Format("2006-01-02T15:04:05Z")); err != nil {
		t.Fatalf("fund: %v", err)
	}
	in := sample("Matangi Rubber Limited")
	in.ListsAt = date(-1)
	if _, err := Save(pool, "", in, now); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, _, err := SettleDue(pool, now); err != nil {
		t.Fatalf("settle: %v", err)
	}
	marked, err := Mark(pool, in.Name, "allotted", 0, now)
	if err != nil {
		t.Fatalf("the late click was refused: %v", err)
	}
	if marked.Status != StatusAllotted || marked.AllottedQty != 87 {
		t.Fatalf("status %q qty %v", marked.Status, marked.AllottedQty)
	}
	var fills int64
	if err := pool.QueryRow("SELECT COUNT(*) FROM trades").Scan(&fills); err != nil {
		t.Fatalf("fills: %v", err)
	}
	if fills != 1 {
		t.Fatalf("the late allotment wrote %d fills", fills)
	}
	if n := watchRows(t, pool); n != 0 {
		t.Fatalf("the watch survived an allotment")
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

func iposCount(t *testing.T, pool *sql.DB) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow("SELECT COUNT(*) FROM ipos").Scan(&n); err != nil {
		t.Fatalf("issue count: %v", err)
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

func TestPastIssuesParseWithTheDatesAndBandTheCacheNeeds(t *testing.T) {
	body := []byte(`[
		{"company":"Anjali Labtech Limited","symbol":"ANJALILAB","priceRange":"Rs.512 to Rs.539",
		 "ipoStartDate":"18-DEC-2026","ipoEndDate":"22-DEC-2026","listingDate":"28-DEC-2026","securityType":"Equity"}
	]`)
	past, err := parsePastIssues(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(past) != 1 {
		t.Fatalf("past issues %+v", past)
	}
	issue := past[0]
	if issue.Symbol != "ANJALILAB" || issue.CompanyName != "Anjali Labtech Limited" {
		t.Fatalf("%+v", issue)
	}
	if parseDay(issue.IssueEnd) != "2026-12-22" || parseDay(issue.IssueStart) != "2026-12-18" {
		t.Fatalf("dates %q %q", issue.IssueStart, issue.IssueEnd)
	}
	low, high := parseBand(issue.IssuePrice)
	if low != 512 || high != 539 {
		t.Fatalf("band %v %v", low, high)
	}
	if issue.Status != "Listed" {
		t.Fatalf("status %q", issue.Status)
	}
}

func TestPastIssuesCannotOverrideTheCurrentList(t *testing.T) {
	merged := mergeIssues(
		[]nseIssue{{Symbol: "OSWALCABLE", CompanyName: "Past", Status: "Listed"}},
		[]nseIssue{{Symbol: "OSWALCABLE", CompanyName: "Current", Status: "Active"}},
	)
	if len(merged) != 1 || merged[0].Status != "Active" || merged[0].CompanyName != "Current" {
		t.Fatalf("merged %+v", merged)
	}
}
