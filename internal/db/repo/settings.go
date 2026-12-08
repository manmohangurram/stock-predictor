package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/tstamp"
)

type Settings struct{ db *sql.DB }

func NewSettings(db *sql.DB) *Settings { return &Settings{db: db} }

// Get returns nil when the key was never written.
func (s *Settings) Get(key string) (*string, error) {
	var v string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *Settings) Put(key, value string, now time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, tstamp.From(now))
	return err
}

// Time reads a marker stored as a timestamp: the zero time when the key was never written.
func (s *Settings) Time(key string) (time.Time, error) {
	v, err := s.Get(key)
	if err != nil || v == nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, *v)
}

func (s *Settings) Delete(key string) error {
	_, err := s.db.Exec("DELETE FROM settings WHERE key = ?", key)
	return err
}
