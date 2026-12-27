package wire

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"stock-predictor/internal/db"
	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/watchlist"
)

func suggestionsPool(t *testing.T) *sql.DB {
	t.Helper()
	p, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "wire.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func TestASuggestionIsStoredOncePerSymbol(t *testing.T) {
	p := suggestionsPool(t)
	now := time.Now().UTC()
	for _, s := range []Suggestion{
		{Symbol: "INFY", Name: "Infosys", Reason: "first", Confidence: "low"},
		{Symbol: "INFY.NS", Name: "Infosys", Reason: "second", Confidence: "medium"},
	} {
		if err := AddSuggestion(p, s, now); err != nil {
			t.Fatal(err)
		}
	}
	got, err := PendingSuggestions(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Reason != "first" {
		t.Fatalf("pending: %+v", got)
	}
}

func TestASuggestionForAWatchedNameIsNotShown(t *testing.T) {
	p := suggestionsPool(t)
	now := time.Now().UTC()
	if _, err := watchlist.Add(p, watchlist.Input{Symbol: "SPICEJET.NS", Name: "SpiceJet"}, "user", now); err != nil {
		t.Fatal(err)
	}
	if err := AddSuggestion(p, Suggestion{
		Symbol: "SPICEJET", Name: "SpiceJet", Reason: "news", Confidence: "low",
	}, now); err != nil {
		t.Fatal(err)
	}
	got, err := PendingSuggestions(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a watched name is still suggested: %+v", got)
	}
}

func TestAPendingSuggestionHidesOnceItsNameIsWatched(t *testing.T) {
	p := suggestionsPool(t)
	now := time.Now().UTC()
	repos := repo.For(p)
	if err := repos.Suggestions.Add(repo.Suggestion{
		ID: ids.New(), Symbol: "TATA", Name: "Tata", Reason: "news", Confidence: "low",
	}, now, SuggestionTTL); err != nil {
		t.Fatal(err)
	}
	if _, err := watchlist.Add(p, watchlist.Input{Symbol: "TATA.NS", Name: "Tata"}, "user", now); err != nil {
		t.Fatal(err)
	}
	got, err := PendingSuggestions(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a suggestion for a watched name is still shown: %+v", got)
	}
}

func TestAnExpiredSuggestionIsNotShown(t *testing.T) {
	p := suggestionsPool(t)
	now := time.Now().UTC()
	if err := AddSuggestion(p, Suggestion{
		Symbol: "OLDCO", Name: "Old Co", Reason: "news", Confidence: "low",
	}, now.Add(-8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := PendingSuggestions(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("an expired suggestion is still shown: %+v", got)
	}
}

func TestApprovingOneSuggestionSettlesItsDuplicates(t *testing.T) {
	p := suggestionsPool(t)
	now := time.Now().UTC()
	repos := repo.For(p)
	for _, s := range []repo.Suggestion{
		{ID: ids.New(), Symbol: "DUP", Name: "Dup", Reason: "a", Confidence: "low"},
		{ID: ids.New(), Symbol: "DUP.NS", Name: "Dup", Reason: "b", Confidence: "low"},
	} {
		if err := repos.Suggestions.Add(s, now, SuggestionTTL); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := repos.Suggestions.Pending(now)
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending %+v, %v", pending, err)
	}
	if err := ApproveSuggestion(p, pending[0].ID, now); err != nil {
		t.Fatal(err)
	}
	left, err := repos.Suggestions.Pending(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("duplicates still pending: %+v", left)
	}
	rows, err := watchlist.List(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Symbol != "DUP.NS" {
		t.Fatalf("watchlist: %+v", rows)
	}
	if note, ok, err := repos.Watchlist.Note("DUP.NS"); err != nil || !ok || note != pending[0].Reason {
		t.Fatalf("note %q %v %v, want %q", note, ok, err, pending[0].Reason)
	}
}

func TestRejectingOneSuggestionSettlesItsDuplicates(t *testing.T) {
	p := suggestionsPool(t)
	now := time.Now().UTC()
	repos := repo.For(p)
	for _, s := range []repo.Suggestion{
		{ID: ids.New(), Symbol: "NOPE", Name: "Nope", Reason: "a", Confidence: "low"},
		{ID: ids.New(), Symbol: "NOPE.NS", Name: "Nope", Reason: "b", Confidence: "low"},
	} {
		if err := repos.Suggestions.Add(s, now, SuggestionTTL); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := repos.Suggestions.Pending(now)
	if err != nil || len(pending) != 2 {
		t.Fatalf("pending %+v, %v", pending, err)
	}
	if err := RejectSuggestion(p, pending[0].ID, now); err != nil {
		t.Fatal(err)
	}
	left, err := repos.Suggestions.Pending(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("duplicates still pending: %+v", left)
	}
}
