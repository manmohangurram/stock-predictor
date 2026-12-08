package repo

import (
	"database/sql"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
)

type NewsTarget struct {
	InstrumentID string
	Symbol       string
	Name         string
}

type NewsInstruments struct{ db *sql.DB }

func NewNewsInstruments(db *sql.DB) *NewsInstruments { return &NewsInstruments{db: db} }

func (n *NewsInstruments) Targets() ([]NewsTarget, error) {
	rows, err := n.db.Query(
		`SELECT i.id, i.symbol, i.name FROM instruments i WHERE i.active = 1
         UNION
         SELECT i.id, i.symbol, i.name FROM watchlist w
           JOIN instruments i ON i.symbol = w.symbol
         ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsTarget{}
	for rows.Next() {
		var t NewsTarget
		if err := rows.Scan(&t.InstrumentID, &t.Symbol, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (n *NewsInstruments) Watched() ([]NewsTarget, error) {
	rows, err := n.db.Query(
		`SELECT i.id, i.symbol, i.name FROM watchlist w
           JOIN instruments i ON i.symbol = w.symbol
         ORDER BY i.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsTarget{}
	for rows.Next() {
		var t NewsTarget
		if err := rows.Scan(&t.InstrumentID, &t.Symbol, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (n *NewsInstruments) TrackedStockSymbols() ([]string, error) {
	rows, err := n.db.Query(
		`SELECT symbol FROM instruments WHERE active = 1 AND class = 'stock'
		 UNION SELECT symbol FROM watchlist
		   JOIN instruments i ON i.symbol = watchlist.symbol
		  WHERE i.class = 'stock'
		 ORDER BY symbol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (n *NewsInstruments) SymbolAndName(symbol string) (string, string, error) {
	var id, name string
	err := n.db.QueryRow("SELECT id, name FROM instruments WHERE symbol = ?",
		models.NormalizeSymbol(symbol)).Scan(&id, &name)
	return id, name, err
}

func (n *NewsInstruments) EnsureStock(symbol, name string) (string, error) {
	symbol = models.NormalizeSymbol(symbol)
	var id string
	err := n.db.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&id)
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
	if _, err := n.db.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
		 VALUES (?, ?, ?, ?, 'INR', 0)`, id, symbol, string(models.ClassStock), name); err != nil {
		return "", err
	}
	return id, nil
}

type NewsPending struct {
	ID          string
	Title       string
	PublishedAt string
}

type NewsStories struct{ db *sql.DB }

func NewNewsStories(db *sql.DB) *NewsStories { return &NewsStories{db: db} }

func (n *NewsStories) Pending(since string, limit int) ([]NewsPending, error) {
	rows, err := n.db.Query(
		`SELECT id, title, published_at FROM news WHERE published_at > ?
		  ORDER BY published_at LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsPending{}
	for rows.Next() {
		var p NewsPending
		if err := rows.Scan(&p.ID, &p.Title, &p.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (n *NewsStories) Save(h models.Headline, single string, links []string) (int, error) {
	tx, err := n.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(
		`INSERT OR IGNORE INTO news (id, instrument_id, published_at, title, publisher, url)
	 VALUES (?, ?, ?, ?, ?, ?)`,
		ids.New(), nullable(single), h.PublishedAt, h.Title, h.Publisher, h.URL)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	var newsID string
	if err := tx.QueryRow("SELECT id FROM news WHERE url = ?", h.URL).Scan(&newsID); err != nil {
		return 0, err
	}
	for _, id := range links {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO news_links (news_id, instrument_id) VALUES (?, ?)`,
			newsID, id); err != nil {
			return int(affected), err
		}
	}
	if err := tx.Commit(); err != nil {
		return int(affected), err
	}
	return int(affected), nil
}

type NewsLinks struct{ db *sql.DB }

func NewNewsLinks(db *sql.DB) *NewsLinks { return &NewsLinks{db: db} }

func (l *NewsLinks) Add(newsID, instrumentID, addedBy string) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`INSERT OR IGNORE INTO news_links (news_id, instrument_id, added_by) VALUES (?, ?, ?)`,
		newsID, instrumentID, addedBy); err != nil {
		return err
	}
	if err := setSingleInstrument(tx, newsID); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *NewsLinks) Remove(newsID, instrumentID string) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`DELETE FROM news_links WHERE news_id = ? AND instrument_id = ?`,
		newsID, instrumentID); err != nil {
		return err
	}
	if err := setSingleInstrument(tx, newsID); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *NewsLinks) Replace(newsID string, instrumentIDs []string, keepBy, addBy string) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`DELETE FROM news_links WHERE news_id = ? AND added_by <> ?`, newsID, keepBy); err != nil {
		return err
	}
	for _, id := range instrumentIDs {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO news_links (news_id, instrument_id, added_by) VALUES (?, ?, ?)`,
			newsID, id, addBy); err != nil {
			return err
		}
	}
	if err := setSingleInstrument(tx, newsID); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *NewsLinks) For(newsID string) (map[string]string, error) {
	rows, err := l.db.Query("SELECT instrument_id, added_by FROM news_links WHERE news_id = ?", newsID)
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

// instrument_id is the only link's id, and NULL once a story names two companies.
func setSingleInstrument(tx *sql.Tx, newsID string) error {
	_, err := tx.Exec(
		`UPDATE news SET instrument_id = CASE
		     WHEN (SELECT COUNT(*) FROM news_links WHERE news_id = ?) = 1
		     THEN (SELECT instrument_id FROM news_links WHERE news_id = ?)
		     ELSE NULL END
		 WHERE id = ?`, newsID, newsID, newsID)
	return err
}
