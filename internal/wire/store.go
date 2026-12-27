package wire

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/tstamp"
	"stock-predictor/internal/watchlist"
)

// SuggestionTTL is how long a low-confidence name waits for an answer.
const SuggestionTTL = 7 * 24 * time.Hour

// ReadTTL is how long a day's read is kept.
const ReadTTL = 30 * 24 * time.Hour

// SaveRead writes the day's read, replacing one already stored for that day.
func SaveRead(pool *sql.DB, r Read, now time.Time) (Read, error) {
	if r.Day == "" {
		return Read{}, fmt.Errorf("a read needs a day")
	}
	if r.ID == "" {
		r.ID = ids.New()
	}
	if r.CreatedAt == "" {
		r.CreatedAt = tstamp.From(now)
	}
	if err := repo.For(pool).WireReads.Save(repo.WireRead{
		ID: r.ID, Day: r.Day, Risk: r.Risk, Summary: r.Summary, ItemsJSON: r.ItemsJSON,
		Headlines: int64(r.Headlines), Articles: int64(r.Articles), Model: r.Model,
		CallID: r.CallID, CreatedAt: r.CreatedAt,
	}); err != nil {
		return Read{}, err
	}
	return LatestRead(pool)
}

// LatestRead is the newest read, or a zero Read when there is none.
func LatestRead(pool *sql.DB) (Read, error) {
	stored, ok, err := repo.For(pool).WireReads.Latest()
	if err != nil || !ok {
		return Read{}, err
	}
	r := Read{
		ID: stored.ID, Day: stored.Day, Risk: stored.Risk, Summary: stored.Summary,
		ItemsJSON: stored.ItemsJSON, Headlines: int(stored.Headlines), Articles: int(stored.Articles),
		Model: stored.Model, CallID: stored.CallID, CreatedAt: stored.CreatedAt,
	}
	_ = json.Unmarshal([]byte(r.ItemsJSON), &r.Items)
	return r, nil
}

// PendingSuggestions are the low-confidence names waiting for an answer, oldest first, one per
// symbol, leaving out names already in the watching room.
func PendingSuggestions(pool *sql.DB, now time.Time) ([]Suggestion, error) {
	repos := repo.For(pool)
	stored, err := repos.Suggestions.Pending(now)
	if err != nil {
		return nil, err
	}
	watchedSymbols, err := repos.Watchlist.Symbols()
	if err != nil {
		return nil, err
	}
	watched := map[string]bool{}
	for _, symbol := range watchedSymbols {
		watched[bareTicker(symbol)] = true
	}
	out := make([]Suggestion, 0, len(stored))
	at := map[string]int{}
	for _, s := range stored {
		bare := bareTicker(s.Symbol)
		if watched[bare] {
			continue
		}
		x := Suggestion{
			ID: s.ID, Symbol: s.Symbol, Name: s.Name, Reason: s.Reason, Confidence: s.Confidence,
			HeadlineID: s.HeadlineID, ReadID: s.ReadID, Status: s.Status,
			CreatedAt: s.CreatedAt, ExpiresAt: s.ExpiresAt,
		}
		if i, ok := at[bare]; ok {
			if rank(x.Confidence) >= rank(out[i].Confidence) {
				out[i] = x
			}
			continue
		}
		at[bare] = len(out)
		out = append(out, x)
	}
	return out, nil
}

func bareTicker(symbol string) string {
	s := models.NormalizeSymbol(symbol)
	if i := strings.Index(s, "."); i > 0 {
		return s[:i]
	}
	return s
}

// AddSuggestion stores a low-confidence name for approval, once per symbol and never for a name
// already in the watching room.
func AddSuggestion(pool *sql.DB, s Suggestion, now time.Time) error {
	repos := repo.For(pool)
	bare := bareTicker(s.Symbol)
	watchedSymbols, err := repos.Watchlist.Symbols()
	if err != nil {
		return err
	}
	for _, symbol := range watchedSymbols {
		if bareTicker(symbol) == bare {
			return nil
		}
	}
	pending, err := repos.Suggestions.Pending(now)
	if err != nil {
		return err
	}
	for _, p := range pending {
		if bareTicker(p.Symbol) == bare {
			return nil
		}
	}
	if s.ID == "" {
		s.ID = ids.New()
	}
	return repos.Suggestions.Add(repo.Suggestion{
		ID: s.ID, Symbol: s.Symbol, Name: s.Name, Reason: s.Reason, Confidence: s.Confidence,
		HeadlineID: s.HeadlineID, ReadID: s.ReadID,
	}, now, SuggestionTTL)
}

// ApproveSuggestion admits the name with the read's note and settles every pending row for it.
func ApproveSuggestion(pool *sql.DB, id string, now time.Time) error {
	repos := repo.For(pool)
	s, err := suggestion(repos, id)
	if err != nil {
		return err
	}
	if s.Status != "pending" {
		return fmt.Errorf("this suggestion is already %s", s.Status)
	}
	row, err := watchlist.AddWith(pool, watchlist.Input{Symbol: s.Symbol, Name: s.Name}, "model", now, nil)
	if err != nil && !errors.Is(err, watchlist.ErrActive) && !errors.Is(err, watchlist.ErrWatched) {
		return err
	}
	if err := repos.Watchlist.SetNote(watchedSymbol(repos, row.Symbol, s.Symbol), s.Reason); err != nil {
		return err
	}
	return settlePending(repos, s.Symbol, "approved", now)
}

// RejectSuggestion keeps the row for the audit and adds nothing.
func RejectSuggestion(pool *sql.DB, id string, now time.Time) error {
	repos := repo.For(pool)
	s, err := suggestion(repos, id)
	if err != nil {
		return err
	}
	if s.Status != "pending" {
		return fmt.Errorf("this suggestion is already %s", s.Status)
	}
	return settlePending(repos, s.Symbol, "rejected", now)
}

func settlePending(repos *repo.Repos, symbol, status string, now time.Time) error {
	pending, err := repos.Suggestions.Pending(now)
	if err != nil {
		return err
	}
	bare := bareTicker(symbol)
	for _, p := range pending {
		if bareTicker(p.Symbol) != bare {
			continue
		}
		if err := repos.Suggestions.SetStatus(p.ID, status); err != nil {
			return err
		}
	}
	return nil
}

func suggestion(repos *repo.Repos, id string) (Suggestion, error) {
	stored, err := repos.Suggestions.ByID(id)
	if err != nil {
		return Suggestion{}, err
	}
	return Suggestion{
		ID: stored.ID, Symbol: stored.Symbol, Name: stored.Name, Reason: stored.Reason,
		Confidence: stored.Confidence, HeadlineID: stored.HeadlineID, ReadID: stored.ReadID,
		Status: stored.Status, CreatedAt: stored.CreatedAt, ExpiresAt: stored.ExpiresAt,
	}, nil
}

// AddWatch admits a medium- or high-confidence name with its note.
func AddWatch(pool *sql.DB, symbol, name, note string, now time.Time) error {
	repos := repo.For(pool)
	row, err := watchlist.AddWith(pool, watchlist.Input{Symbol: symbol, Name: name}, "model", now, nil)
	if err != nil && !errors.Is(err, watchlist.ErrActive) && !errors.Is(err, watchlist.ErrWatched) {
		return err
	}
	if err := repos.Watchlist.SetNote(watchedSymbol(repos, row.Symbol, symbol), note); err != nil {
		return err
	}
	return settlePending(repos, symbol, "approved", now)
}

func watchedSymbol(repos *repo.Repos, stored, asked string) string {
	if stored != "" {
		return stored
	}
	if resolved, err := repos.Instruments.Symbol(asked); err == nil {
		return resolved
	}
	return asked
}

// Note is the read's reason for a watched name, when it gave one.
func Note(pool *sql.DB, symbol string) (string, bool) {
	note, ok, err := repo.For(pool).Watchlist.Note(symbol)
	if err != nil {
		return "", false
	}
	return note, ok
}

// PruneSuggestions removes pending rows past their expiry and keeps the decided ones.
func PruneSuggestions(pool *sql.DB, now time.Time) (int64, error) {
	return repo.For(pool).Suggestions.PrunePending(now)
}

// PruneReads drops reads older than ReadTTL.
func PruneReads(pool *sql.DB, now time.Time) (int64, error) {
	return repo.For(pool).WireReads.PruneBefore(tstamp.From(now.Add(-ReadTTL))[:10])
}
