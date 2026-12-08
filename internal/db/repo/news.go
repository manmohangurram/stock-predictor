package repo

import (
	"database/sql"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/tstamp"
)

type News struct{ db *sql.DB }

func NewNews(db *sql.DB) *News { return &News{db: db} }

// Recent is the headlines that reach one instrument, newest first, through the link table: a story
// that names two companies is one row per company.
func (n *News) Recent(instrumentID string, since time.Time, limit int) ([]models.Headline, error) {
	rows, err := n.db.Query(
		`SELECT n.title, n.publisher, n.published_at, n.url FROM news n
           JOIN news_links l ON l.news_id = n.id
          WHERE l.instrument_id = ? AND n.published_at >= ?
          ORDER BY n.published_at DESC LIMIT ?`, instrumentID, tstamp.From(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Headline{}
	for rows.Next() {
		var h models.Headline
		var publisher, url sql.NullString
		if err := rows.Scan(&h.Title, &publisher, &h.PublishedAt, &url); err != nil {
			return nil, err
		}
		h.Publisher, h.URL = publisher.String, url.String
		out = append(out, h)
	}
	return out, rows.Err()
}

// Store keeps headlines once per url and links each to the instrument, in one transaction. The body
// is never fetched here — only on escalation.
func (n *News) Store(instrumentID string, items []models.Headline) error {
	tx, err := n.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, h := range items {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO news (id, instrument_id, published_at, title, publisher, url)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			ids.New(), instrumentID, h.PublishedAt, h.Title, h.Publisher, h.URL,
		); err != nil {
			return err
		}
		var newsID string
		if err := tx.QueryRow("SELECT id FROM news WHERE url = ?", h.URL).Scan(&newsID); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO news_links (news_id, instrument_id) VALUES (?, ?)`,
			newsID, instrumentID,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}
