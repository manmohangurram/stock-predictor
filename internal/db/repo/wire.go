package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/tstamp"
)

type WireRead struct {
	ID        string
	Day       string
	Risk      string
	Summary   string
	ItemsJSON string
	Headlines int64
	Articles  int64
	Model     string
	CallID    int64
	CreatedAt string
}

type WireReads struct{ db *sql.DB }

func NewWireReads(db *sql.DB) *WireReads { return &WireReads{db: db} }

func (w *WireReads) Save(r WireRead) error {
	_, err := w.db.Exec(
		`INSERT INTO news_reads
         (id, day, risk, summary, items_json, headlines, articles, model, call_id, created_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(day) DO UPDATE SET
             risk = excluded.risk, summary = excluded.summary, items_json = excluded.items_json,
             headlines = excluded.headlines, articles = excluded.articles,
             model = excluded.model, call_id = excluded.call_id, created_at = excluded.created_at`,
		r.ID, r.Day, r.Risk, r.Summary, r.ItemsJSON, r.Headlines, r.Articles, nullable(r.Model),
		r.CallID, r.CreatedAt)
	return err
}

// Latest is the newest read; the bool is false when no day has been read yet.
func (w *WireReads) Latest() (WireRead, bool, error) {
	var r WireRead
	var model sql.NullString
	err := w.db.QueryRow(
		`SELECT id, day, risk, summary, items_json, headlines, articles, model, call_id, created_at
           FROM news_reads ORDER BY day DESC LIMIT 1`).
		Scan(&r.ID, &r.Day, &r.Risk, &r.Summary, &r.ItemsJSON, &r.Headlines, &r.Articles,
			&model, &r.CallID, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return WireRead{}, false, nil
	}
	if err != nil {
		return WireRead{}, false, err
	}
	r.Model = model.String
	return r, true, nil
}

func (w *WireReads) PruneBefore(day string) (int64, error) {
	res, err := w.db.Exec("DELETE FROM news_reads WHERE day < ?", day)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type Suggestion struct {
	ID         string
	Symbol     string
	Name       string
	Reason     string
	Confidence string
	HeadlineID string
	ReadID     string
	Status     string
	CreatedAt  string
	ExpiresAt  string
}

type Suggestions struct{ db *sql.DB }

func NewSuggestions(db *sql.DB) *Suggestions { return &Suggestions{db: db} }

// Pending is the names waiting for an answer, oldest first.
func (s *Suggestions) Pending(now time.Time) ([]Suggestion, error) {
	rows, err := s.db.Query(
		`SELECT id, symbol, name, reason, confidence, COALESCE(headline_id, ''),
                COALESCE(read_id, ''), status, created_at, expires_at
           FROM watch_suggestions WHERE status = 'pending' AND expires_at > ? ORDER BY created_at`,
		tstamp.From(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suggestion{}
	for rows.Next() {
		var sug Suggestion
		if err := rows.Scan(&sug.ID, &sug.Symbol, &sug.Name, &sug.Reason, &sug.Confidence,
			&sug.HeadlineID, &sug.ReadID, &sug.Status, &sug.CreatedAt, &sug.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, sug)
	}
	return out, rows.Err()
}

func (s *Suggestions) ByID(id string) (Suggestion, error) {
	var sug Suggestion
	err := s.db.QueryRow(
		`SELECT id, symbol, name, reason, confidence, COALESCE(headline_id, ''), COALESCE(read_id, ''),
                status, created_at, expires_at
           FROM watch_suggestions WHERE id = ?`, id).
		Scan(&sug.ID, &sug.Symbol, &sug.Name, &sug.Reason, &sug.Confidence, &sug.HeadlineID,
			&sug.ReadID, &sug.Status, &sug.CreatedAt, &sug.ExpiresAt)
	return sug, err
}

func (s *Suggestions) Add(sug Suggestion, now time.Time, ttl time.Duration) error {
	_, err := s.db.Exec(
		`INSERT INTO watch_suggestions
         (id, symbol, name, reason, confidence, headline_id, read_id, status, created_at, expires_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
		sug.ID, sug.Symbol, sug.Name, sug.Reason, sug.Confidence, nullable(sug.HeadlineID),
		nullable(sug.ReadID), tstamp.From(now), tstamp.From(now.Add(ttl)))
	return err
}

func (s *Suggestions) SetStatus(id, status string) error {
	_, err := s.db.Exec("UPDATE watch_suggestions SET status = ? WHERE id = ?", status, id)
	return err
}

func (s *Suggestions) PrunePending(now time.Time) (int64, error) {
	res, err := s.db.Exec(
		"DELETE FROM watch_suggestions WHERE status = 'pending' AND expires_at < ?", tstamp.From(now))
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
