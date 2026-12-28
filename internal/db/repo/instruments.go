package repo

import (
	"database/sql"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
)

type Instruments struct{ db *sql.DB }

func NewInstruments(db *sql.DB) *Instruments { return &Instruments{db: db} }

// IDBySymbol returns sql.ErrNoRows when the symbol is unknown.
func (r *Instruments) IDBySymbol(symbol string) (string, error) {
	var id string
	err := r.db.QueryRow("SELECT id FROM instruments WHERE symbol = ?",
		models.NormalizeSymbol(symbol)).Scan(&id)
	return id, err
}

func (r *Instruments) NameBySymbol(symbol string) (string, bool) {
	var name string
	err := r.db.QueryRow("SELECT name FROM instruments WHERE symbol = ?",
		models.NormalizeSymbol(symbol)).Scan(&name)
	return name, err == nil && name != ""
}

func (r *Instruments) NameByID(id string) (string, error) {
	var name string
	err := r.db.QueryRow("SELECT name FROM instruments WHERE id = ?", id).Scan(&name)
	return name, err
}

// CreateStock inserts a stock that is discovered rather than added by hand: inactive, INR, named
// with whatever the caller knows. It is not traded unless a plan fills it.
func (r *Instruments) CreateStock(symbol, name string) (string, error) {
	var id string
	err := r.db.QueryRow(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, ?, 'stock', ?, 'INR', 0) RETURNING id`,
		ids.New(), models.NormalizeSymbol(symbol), name).Scan(&id)
	return id, err
}

func (r *Instruments) TradeHeldQty(id string) (float64, error) {
	var held float64
	err := r.db.QueryRow(
		`SELECT CAST(COALESCE(SUM(qty), 0) AS REAL) FROM positions
         WHERE instrument_id = ? AND state <> 'closed' AND mode = 'trade'`, id).Scan(&held)
	return held, err
}

// TradeBook is every symbol the trade pot holds or has a pending BUY for.
func (r *Instruments) TradeBook() ([]string, error) {
	rows, err := r.db.Query(
		`SELECT i.symbol FROM positions p JOIN instruments i ON i.id = p.instrument_id
         WHERE p.mode = 'trade' AND p.state = 'open'
         UNION
         SELECT i.symbol FROM signals s JOIN instruments i ON i.id = s.instrument_id
         WHERE s.mode = 'trade' AND s.action = 'BUY' AND s.status = 'pending'`)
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

// SweepUnusedGlances removes the names a plan call looked at and never used: inactive, never
// archived, with no decision, no fill and no position.
func (r *Instruments) SweepUnusedGlances() (int64, error) {
	rows, err := r.db.Query(
		`SELECT i.id FROM instruments i
          WHERE i.active = 0
            AND i.archived_at IS NULL
            AND NOT EXISTS (SELECT 1 FROM signals   s WHERE s.instrument_id = i.id)
            AND NOT EXISTS (SELECT 1 FROM trades    t WHERE t.instrument_id = i.id)
            AND NOT EXISTS (SELECT 1 FROM positions p WHERE p.instrument_id = i.id)
            AND NOT EXISTS (SELECT 1 FROM watchlist w
                             WHERE w.symbol = i.symbol
                                OR (instr(w.symbol, '.') = 0
                                    AND substr(i.symbol, 1, length(w.symbol) + 1) = w.symbol || '.'))
            AND NOT EXISTS (SELECT 1 FROM fresh_listings f WHERE f.symbol = i.symbol)`)
	if err != nil {
		return 0, err
	}
	unused := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		unused = append(unused, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	dropped := int64(0)
	for _, id := range unused {
		tx, err := r.db.Begin()
		if err != nil {
			return dropped, err
		}
		for _, q := range []string{
			"DELETE FROM bars WHERE instrument_id = ?",
			"DELETE FROM news WHERE instrument_id = ?",
			"DELETE FROM llm_memos WHERE instrument_id = ?",
			"DELETE FROM trend_candidates WHERE symbol = (SELECT symbol FROM instruments WHERE id = ?)",
			"DELETE FROM instruments WHERE id = ?",
		} {
			if _, err := tx.Exec(q, id); err != nil {
				tx.Rollback()
				return dropped, err
			}
		}
		if err := tx.Commit(); err != nil {
			return dropped, err
		}
		dropped++
	}
	return dropped, nil
}
