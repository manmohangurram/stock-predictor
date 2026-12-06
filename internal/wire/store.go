package wire

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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
	_, err := pool.Exec(
		`INSERT INTO news_reads
         (id, day, risk, summary, items_json, headlines, articles, model, call_id, created_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(day) DO UPDATE SET
             risk = excluded.risk, summary = excluded.summary, items_json = excluded.items_json,
             headlines = excluded.headlines, articles = excluded.articles,
             model = excluded.model, call_id = excluded.call_id, created_at = excluded.created_at`,
		r.ID, r.Day, r.Risk, r.Summary, r.ItemsJSON, r.Headlines, r.Articles, r.Model, r.CallID,
		r.CreatedAt)
	if err != nil {
		return Read{}, err
	}
	return LatestRead(pool)
}

// LatestRead is the newest read, or a zero Read when there is none.
func LatestRead(pool *sql.DB) (Read, error) {
	var r Read
	var model sql.NullString
	err := pool.QueryRow(
		`SELECT id, day, risk, summary, items_json, headlines, articles, model, call_id, created_at
           FROM news_reads ORDER BY day DESC LIMIT 1`).
		Scan(&r.ID, &r.Day, &r.Risk, &r.Summary, &r.ItemsJSON, &r.Headlines, &r.Articles,
			&model, &r.CallID, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Read{}, nil
	}
	if err != nil {
		return Read{}, err
	}
	r.Model = model.String
	_ = json.Unmarshal([]byte(r.ItemsJSON), &r.Items)
	return r, nil
}

// PendingSuggestions are the low-confidence names waiting for an answer, oldest first.
func PendingSuggestions(pool *sql.DB) ([]Suggestion, error) {
	rows, err := pool.Query(
		`SELECT id, symbol, name, reason, confidence, COALESCE(headline_id, ''),
                COALESCE(read_id, ''), status, created_at, expires_at
           FROM watch_suggestions WHERE status = 'pending' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suggestion{}
	for rows.Next() {
		var s Suggestion
		if err := rows.Scan(&s.ID, &s.Symbol, &s.Name, &s.Reason, &s.Confidence, &s.HeadlineID,
			&s.ReadID, &s.Status, &s.CreatedAt, &s.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AddSuggestion stores a low-confidence name for approval.
func AddSuggestion(pool *sql.DB, s Suggestion, now time.Time) error {
	if s.ID == "" {
		s.ID = ids.New()
	}
	_, err := pool.Exec(
		`INSERT INTO watch_suggestions
         (id, symbol, name, reason, confidence, headline_id, read_id, status, created_at, expires_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
		s.ID, s.Symbol, s.Name, s.Reason, s.Confidence, nullable(s.HeadlineID), nullable(s.ReadID),
		tstamp.From(now), tstamp.From(now.Add(SuggestionTTL)))
	return err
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
	if err := setNote(pool, s.Symbol, s.Reason); err != nil {
		return err
	}
	_, err = pool.Exec("UPDATE watch_suggestions SET status = 'approved' WHERE id = ?", id)
	return err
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
	_, err = pool.Exec("UPDATE watch_suggestions SET status = 'rejected' WHERE id = ?", id)
	return err
}

func suggestion(pool *sql.DB, id string) (Suggestion, error) {
	var s Suggestion
	err := pool.QueryRow(
		`SELECT id, symbol, name, reason, confidence, COALESCE(headline_id, ''), read_id, status,
                created_at, expires_at
           FROM watch_suggestions WHERE id = ?`, id).
		Scan(&s.ID, &s.Symbol, &s.Name, &s.Reason, &s.Confidence, &s.HeadlineID, &s.ReadID,
			&s.Status, &s.CreatedAt, &s.ExpiresAt)
	return s, err
}

// AddWatch admits a medium- or high-confidence name with its note.
func AddWatch(pool *sql.DB, symbol, name, note string, now time.Time) error {
	_, err := watchlist.AddWith(pool, watchlist.Input{Symbol: symbol, Name: name}, "model", now, nil)
	if err != nil && !errors.Is(err, watchlist.ErrActive) && !errors.Is(err, watchlist.ErrWatched) {
		return err
	}
	return setNote(pool, symbol, note)
}

func setNote(pool *sql.DB, symbol, note string) error {
	_, err := pool.Exec("UPDATE watchlist SET note = ? WHERE symbol = ?", note, symbol)
	return err
}

// Note is the read's reason for a watched name, when it gave one.
func Note(pool *sql.DB, symbol string) (string, bool) {
	var note sql.NullString
	err := pool.QueryRow("SELECT note FROM watchlist WHERE symbol = ?", symbol).Scan(&note)
	if err != nil || !note.Valid || note.String == "" {
		return "", false
	}
	return note.String, true
}

// PruneSuggestions removes pending rows past their expiry and keeps the decided ones.
func PruneSuggestions(pool *sql.DB, now time.Time) (int64, error) {
	res, err := pool.Exec(
		"DELETE FROM watch_suggestions WHERE status = 'pending' AND expires_at < ?", tstamp.From(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneReads drops reads older than ReadTTL.
func PruneReads(pool *sql.DB, now time.Time) (int64, error) {
	res, err := pool.Exec("DELETE FROM news_reads WHERE day < ?",
		tstamp.From(now.Add(-ReadTTL))[:10])
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
