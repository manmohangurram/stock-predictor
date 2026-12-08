package repo

import "database/sql"

type Watchlist struct{ db *sql.DB }

func NewWatchlist(db *sql.DB) *Watchlist { return &Watchlist{db: db} }

// Symbols is every watched name, newest first.
func (w *Watchlist) Symbols() ([]string, error) {
	rows, err := w.db.Query("SELECT symbol FROM watchlist ORDER BY added_at DESC")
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

// Note is the read's reason for a watched name; the bool is false when it has none.
func (w *Watchlist) Note(symbol string) (string, bool, error) {
	var note sql.NullString
	err := w.db.QueryRow("SELECT note FROM watchlist WHERE symbol = ?", symbol).Scan(&note)
	if err != nil || !note.Valid || note.String == "" {
		return "", false, err
	}
	return note.String, true, nil
}

func (w *Watchlist) SetNote(symbol, note string) error {
	_, err := w.db.Exec("UPDATE watchlist SET note = ? WHERE symbol = ?", note, symbol)
	return err
}

type Holding struct {
	InstrumentID string
	Symbol       string
	Name         string
	Qty          float64
	AvgCost      float64
}

type Positions struct{ db *sql.DB }

func NewPositions(db *sql.DB) *Positions { return &Positions{db: db} }

// Open is every open position with its instrument, largest by cost first.
func (p *Positions) Open() ([]Holding, error) {
	rows, err := p.db.Query(
		`SELECT i.id, i.symbol, i.name, p.qty, p.avg_cost
           FROM positions p JOIN instruments i ON i.id = p.instrument_id
          WHERE p.state = 'open' ORDER BY p.qty * p.avg_cost DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Holding{}
	for rows.Next() {
		var h Holding
		if err := rows.Scan(&h.InstrumentID, &h.Symbol, &h.Name, &h.Qty, &h.AvgCost); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
