package news

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/glebarez/go-sqlite"

	"stock-predictor/internal/db"
	"stock-predictor/internal/ids"
)

func openPool(t *testing.T) *sql.DB {
	t.Helper()
	pool, err := db.ConnectAndMigrate(context.Background(), filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func instrument(t *testing.T, pool *sql.DB, symbol, name string) string {
	t.Helper()
	id := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
		 VALUES (?, ?, 'stock', ?, 'INR', 0)`, id, symbol, name); err != nil {
		t.Fatalf("instrument: %v", err)
	}
	return id
}

func story(t *testing.T, pool *sql.DB) string {
	t.Helper()
	id := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO news (id, published_at, title, publisher, url)
		 VALUES (?, '2026-12-07T04:00:00Z', 'Indigo Paints falls 4%', 'Mint', 'https://example.test/a')`,
		id); err != nil {
		t.Fatalf("news: %v", err)
	}
	return id
}

func column(t *testing.T, pool *sql.DB, newsID string) sql.NullString {
	t.Helper()
	var id sql.NullString
	if err := pool.QueryRow("SELECT instrument_id FROM news WHERE id = ?", newsID).Scan(&id); err != nil {
		t.Fatalf("column: %v", err)
	}
	return id
}

func TestOneLinkIsThePromptsColumn(t *testing.T) {
	pool := openPool(t)
	newsID := story(t, pool)
	paints := instrument(t, pool, "INDIGOPNTS.NS", "Indigo Paints")
	if err := AddLink(pool, newsID, paints, ByUser); err != nil {
		t.Fatalf("link: %v", err)
	}
	if got := column(t, pool, newsID); got.String != paints {
		t.Fatalf("one link should be the prompt's instrument, got %v", got)
	}
}

func TestTwoLinksLeaveTheColumnNull(t *testing.T) {
	pool := openPool(t)
	newsID := story(t, pool)
	paints := instrument(t, pool, "INDIGOPNTS.NS", "Indigo Paints")
	airline := instrument(t, pool, "INDIGO.NS", "InterGlobe Aviation")
	if err := AddLink(pool, newsID, paints, ByModel); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := AddLink(pool, newsID, airline, ByModel); err != nil {
		t.Fatalf("second: %v", err)
	}
	if got := column(t, pool, newsID); got.Valid {
		t.Fatalf("a story about two companies names neither, got %v", got)
	}
	if err := RemoveLink(pool, newsID, airline); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := column(t, pool, newsID); got.String != paints {
		t.Fatalf("back to one link, want the paints id, got %v", got)
	}
}

func TestAReadReplacesItsOwnLinksAndKeepsOurs(t *testing.T) {
	pool := openPool(t)
	newsID := story(t, pool)
	paints := instrument(t, pool, "INDIGOPNTS.NS", "Indigo Paints")
	airline := instrument(t, pool, "INDIGO.NS", "InterGlobe Aviation")
	if err := AddLink(pool, newsID, airline, ByUser); err != nil {
		t.Fatalf("user link: %v", err)
	}
	if err := ReplaceLinks(pool, newsID, []string{paints}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got, err := linksForTest(t, pool, newsID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want the owner's link and the read's, got %v", got)
	}
	if got[airline] != ByUser || got[paints] != ByModel {
		t.Fatalf("sources: %v", got)
	}
	if err := ReplaceLinks(pool, newsID, nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	got, _ = linksForTest(t, pool, newsID)
	if len(got) != 1 || got[airline] != ByUser {
		t.Fatalf("a read cannot drop the owner's link: %v", got)
	}
}

func linksForTest(t *testing.T, pool *sql.DB, newsID string) (map[string]string, error) {
	t.Helper()
	rows, err := pool.Query("SELECT instrument_id, added_by FROM news_links WHERE news_id = ?", newsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, by string
		if err := rows.Scan(&id, &by); err != nil {
			return nil, err
		}
		out[id] = by
	}
	return out, rows.Err()
}
