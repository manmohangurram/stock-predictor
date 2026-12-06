package news

import (
	"database/sql"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
)

// Sources a link can have. Only an automatic one is ever replaced by a later read.
const (
	ByMatch = "match"
	ByModel = "model"
	ByUser  = "user"
)

// AddLink records that a story is about an instrument, keeping the source of the first one.
func AddLink(pool *sql.DB, newsID, instrumentID, by string) error {
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`INSERT OR IGNORE INTO news_links (news_id, instrument_id, added_by) VALUES (?, ?, ?)`,
		newsID, instrumentID, by); err != nil {
		return err
	}
	if err := recompute(tx, newsID); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveLink forgets one link, whatever wrote it.
func RemoveLink(pool *sql.DB, newsID, instrumentID string) error {
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`DELETE FROM news_links WHERE news_id = ? AND instrument_id = ?`,
		newsID, instrumentID); err != nil {
		return err
	}
	if err := recompute(tx, newsID); err != nil {
		return err
	}
	return tx.Commit()
}

// ReplaceLinks swaps the automatic links of one story for what a read answered, leaving the owner's
// own links alone. An empty list leaves the story unlinked.
func ReplaceLinks(pool *sql.DB, newsID string, instrumentIDs []string) error {
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`DELETE FROM news_links WHERE news_id = ? AND added_by <> ?`, newsID, ByUser); err != nil {
		return err
	}
	for _, id := range instrumentIDs {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO news_links (news_id, instrument_id, added_by) VALUES (?, ?, ?)`,
			newsID, id, ByModel); err != nil {
			return err
		}
	}
	if err := recompute(tx, newsID); err != nil {
		return err
	}
	return tx.Commit()
}

// InstrumentFor finds the tracked instrument a symbol names, inventing an inactive row when the
// symbol is quoted but nobody holds it.
func InstrumentFor(pool *sql.DB, symbol, name string) (string, error) {
	symbol = models.NormalizeSymbol(symbol)
	var id string
	err := pool.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	if name == "" {
		name = symbol
	}
	id = ids.New()
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
		 VALUES (?, ?, ?, ?, 'INR', 0)`, id, symbol, string(models.ClassStock), name); err != nil {
		return "", err
	}
	return id, nil
}

// recompute re-derives the single-instrument column the per-stock prompt reads. Two links leave it
// null, because a story about two companies is not a story about either one alone.
func recompute(tx *sql.Tx, newsID string) error {
	_, err := tx.Exec(
		`UPDATE news SET instrument_id = CASE
		     WHEN (SELECT COUNT(*) FROM news_links WHERE news_id = ?) = 1
		     THEN (SELECT instrument_id FROM news_links WHERE news_id = ?)
		     ELSE NULL END
		 WHERE id = ?`, newsID, newsID, newsID)
	return err
}
