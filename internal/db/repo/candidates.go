package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/tstamp"
)

type Candidate struct {
	Symbol        string
	Source        string
	Why           string
	LTP           *float64
	ChangePct     *float64
	PreviousClose *float64
	Turnover      *float64
}

type Candidates struct{ db *sql.DB }

func NewCandidates(db *sql.DB) *Candidates { return &Candidates{db: db} }

func (c *Candidates) List(day string) ([]Candidate, error) {
	rows, err := c.db.Query(
		`SELECT symbol, source, why, ltp, change_pct, previous_close, turnover
         FROM trend_candidates WHERE day = ?
         ORDER BY symbol`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Candidate{}
	for rows.Next() {
		var cand Candidate
		var ltp, change, prev, turnover sql.NullFloat64
		if err := rows.Scan(&cand.Symbol, &cand.Source, &cand.Why,
			&ltp, &change, &prev, &turnover); err != nil {
			return nil, err
		}
		if ltp.Valid {
			cand.LTP = &ltp.Float64
		}
		if change.Valid {
			cand.ChangePct = &change.Float64
		}
		if prev.Valid {
			cand.PreviousClose = &prev.Float64
		}
		if turnover.Valid {
			cand.Turnover = &turnover.Float64
		}
		out = append(out, cand)
	}
	return out, rows.Err()
}

func (c *Candidates) Store(day string, cand Candidate, now time.Time) error {
	_, err := c.db.Exec(
		`INSERT INTO trend_candidates (day, symbol, source, why, ltp, change_pct, previous_close, turnover, added_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(day, symbol) DO NOTHING`,
		day, cand.Symbol, cand.Source, cand.Why, cand.LTP, cand.ChangePct, cand.PreviousClose,
		cand.Turnover, tstamp.From(now))
	return err
}
