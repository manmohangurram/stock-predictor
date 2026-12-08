package wire

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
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
	if err := repo.NewWireReads(pool).Save(repo.WireRead{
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
	stored, ok, err := repo.NewWireReads(pool).Latest()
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

// PendingSuggestions are the low-confidence names waiting for an answer, oldest first.
func PendingSuggestions(pool *sql.DB) ([]Suggestion, error) {
	stored, err := repo.NewSuggestions(pool).Pending()
	if err != nil {
		return nil, err
	}
	out := make([]Suggestion, len(stored))
	for i, s := range stored {
		out[i] = Suggestion{
			ID: s.ID, Symbol: s.Symbol, Name: s.Name, Reason: s.Reason, Confidence: s.Confidence,
			HeadlineID: s.HeadlineID, ReadID: s.ReadID, Status: s.Status,
			CreatedAt: s.CreatedAt, ExpiresAt: s.ExpiresAt,
		}
	}
	return out, nil
}

// AddSuggestion stores a low-confidence name for approval.
func AddSuggestion(pool *sql.DB, s Suggestion, now time.Time) error {
	if s.ID == "" {
		s.ID = ids.New()
	}
	return repo.NewSuggestions(pool).Add(repo.Suggestion{
		ID: s.ID, Symbol: s.Symbol, Name: s.Name, Reason: s.Reason, Confidence: s.Confidence,
		HeadlineID: s.HeadlineID, ReadID: s.ReadID,
	}, now, SuggestionTTL)
}

// ApproveSuggestion admits the name with the read's note and marks the suggestion approved.
func ApproveSuggestion(pool *sql.DB, id string, now time.Time) error {
	s, err := suggestion(pool, id)
	if err != nil {
		return err
	}
	if s.Status != "pending" {
		return fmt.Errorf("this suggestion is already %s", s.Status)
	}
	_, err = watchlist.AddWith(pool, watchlist.Input{Symbol: s.Symbol, Name: s.Name}, "model", now, nil)
	if err != nil && !errors.Is(err, watchlist.ErrActive) && !errors.Is(err, watchlist.ErrWatched) {
		return err
	}
	if err := repo.NewWatchlist(pool).SetNote(s.Symbol, s.Reason); err != nil {
		return err
	}
	return repo.NewSuggestions(pool).SetStatus(id, "approved")
}

// RejectSuggestion keeps the row for the audit and adds nothing.
func RejectSuggestion(pool *sql.DB, id string) error {
	s, err := suggestion(pool, id)
	if err != nil {
		return err
	}
	if s.Status != "pending" {
		return fmt.Errorf("this suggestion is already %s", s.Status)
	}
	return repo.NewSuggestions(pool).SetStatus(id, "rejected")
}

func suggestion(pool *sql.DB, id string) (Suggestion, error) {
	stored, err := repo.NewSuggestions(pool).ByID(id)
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
	_, err := watchlist.AddWith(pool, watchlist.Input{Symbol: symbol, Name: name}, "model", now, nil)
	if err != nil && !errors.Is(err, watchlist.ErrActive) && !errors.Is(err, watchlist.ErrWatched) {
		return err
	}
	return repo.NewWatchlist(pool).SetNote(symbol, note)
}

// Note is the read's reason for a watched name, when it gave one.
func Note(pool *sql.DB, symbol string) (string, bool) {
	note, ok, err := repo.NewWatchlist(pool).Note(symbol)
	if err != nil {
		return "", false
	}
	return note, ok
}

// PruneSuggestions removes pending rows past their expiry and keeps the decided ones.
func PruneSuggestions(pool *sql.DB, now time.Time) (int64, error) {
	return repo.NewSuggestions(pool).PrunePending(now)
}

// PruneReads drops reads older than ReadTTL.
func PruneReads(pool *sql.DB, now time.Time) (int64, error) {
	return repo.NewWireReads(pool).PruneBefore(tstamp.From(now.Add(-ReadTTL))[:10])
}
