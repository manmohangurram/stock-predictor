package repo

import (
	"database/sql"
	"stock-predictor/internal/tstamp"
	"time"
)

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

// Stale lists watched names whose daily series has not been refreshed since the cutoff.
func (w *Watchlist) Stale(cutoff time.Time) ([]string, error) {
	rows, err := w.db.Query(
		"SELECT symbol FROM watchlist WHERE refreshed_at IS NULL OR refreshed_at < ?",
		tstamp.From(cutoff))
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

func (w *Watchlist) MarkRefreshed(symbol string, at time.Time) error {
	_, err := w.db.Exec("UPDATE watchlist SET refreshed_at = ? WHERE symbol = ?",
		tstamp.From(at), symbol)
	return err
}

func (w *Watchlist) DeleteExpired(at string) (int64, error) {
	res, err := w.db.Exec("DELETE FROM watchlist WHERE lease_until < ?", at)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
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

func (w *Watchlist) NameAndClass(symbol string) (string, string, bool, error) {
	var name, class string
	err := w.db.QueryRow("SELECT name, class FROM watchlist WHERE symbol = ?", symbol).
		Scan(&name, &class)
	if err == sql.ErrNoRows {
		return "", "", false, nil
	}
	return name, class, err == nil, err
}

type WatchRecord struct {
	ID, Symbol, Name, Class, AddedBy, AddedAt, LeaseUntil, State string
	FellPct                                                      *float64
	Sessions                                                     *int64
	Tape                                                         string
	InBook                                                       int64
}

func (w *Watchlist) Insert(id, symbol, name, class, addedBy string, addedAt, leaseUntil time.Time) error {
	_, err := w.db.Exec(
		`INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
         VALUES (?, ?, ?, ?, ?, ?, ?, 'watching')`,
		id, symbol, name, class, addedBy, tstamp.From(addedAt), tstamp.From(leaseUntil))
	return err
}

// List is every watched row, newest first.
func (w *Watchlist) List() ([]WatchRecord, error) {
	rows, err := w.db.Query(
		`SELECT w.id, w.symbol, w.name, w.class, w.added_by, w.added_at, w.lease_until, w.state,
                w.fell_pct, w.sessions, w.tape,
                (SELECT COUNT(*) FROM instruments i
                  WHERE i.symbol = w.symbol AND i.active = 1) AS in_book
         FROM watchlist w ORDER BY w.added_at DESC, w.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWatch(rows)
}

// Page is one screen of watched rows, newest first. by filters on who added the name; "" is both.
func (w *Watchlist) Page(offset, limit int64, by string) ([]WatchRecord, error) {
	rows, err := w.db.Query(
		`SELECT w.id, w.symbol, w.name, w.class, w.added_by, w.added_at, w.lease_until, w.state,
                w.fell_pct, w.sessions, w.tape,
                (SELECT COUNT(*) FROM instruments i
                  WHERE i.symbol = w.symbol AND i.active = 1) AS in_book
         FROM watchlist w
         WHERE (? = '' OR w.added_by = ?)
         ORDER BY w.added_at DESC, w.id DESC
         LIMIT ? OFFSET ?`, by, by, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWatch(rows)
}

// Count is how many rows the same filter holds.
func (w *Watchlist) Count(by string) (int64, error) {
	var n int64
	err := w.db.QueryRow(`SELECT COUNT(*) FROM watchlist WHERE (? = '' OR added_by = ?)`, by, by).
		Scan(&n)
	return n, err
}

func scanWatch(rows *sql.Rows) ([]WatchRecord, error) {
	out := []WatchRecord{}
	for rows.Next() {
		var r WatchRecord
		var fell sql.NullFloat64
		var sessions sql.NullInt64
		var tape sql.NullString
		if err := rows.Scan(&r.ID, &r.Symbol, &r.Name, &r.Class, &r.AddedBy, &r.AddedAt,
			&r.LeaseUntil, &r.State, &fell, &sessions, &tape, &r.InBook); err != nil {
			return nil, err
		}
		if fell.Valid {
			r.FellPct = &fell.Float64
		}
		if sessions.Valid {
			r.Sessions = &sessions.Int64
		}
		r.Tape = tape.String
		out = append(out, r)
	}
	return out, rows.Err()
}

func (w *Watchlist) State(symbol string) (string, error) {
	var state string
	err := w.db.QueryRow("SELECT state FROM watchlist WHERE symbol = ?", symbol).Scan(&state)
	return state, err
}

func (w *Watchlist) SetMetrics(symbol string, fell float64, sessions int64, state, tape string) error {
	_, err := w.db.Exec(
		`UPDATE watchlist SET fell_pct = ?, sessions = ?, state = ?, tape = ? WHERE symbol = ?`,
		fell, sessions, state, tape, symbol)
	return err
}

func (w *Watchlist) SetLease(symbol string, until time.Time) error {
	_, err := w.db.Exec("UPDATE watchlist SET lease_until = ? WHERE symbol = ?",
		tstamp.From(until), symbol)
	return err
}

func (r *Instruments) CreateInactive(id, symbol, class, name string) error {
	_, err := r.db.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, ?, ?, ?, 'INR', 0)`, id, symbol, class, name)
	return err
}

func (r *Instruments) IDClassAndName(symbol string) (string, string, string, error) {
	var id, class, name string
	err := r.db.QueryRow("SELECT id, class, name FROM instruments WHERE symbol = ?", symbol).
		Scan(&id, &class, &name)
	return id, class, name, err
}

func (r *Instruments) NameAndClass(symbol string) (string, string, error) {
	var name, class string
	err := r.db.QueryRow("SELECT name, class FROM instruments WHERE symbol = ?", symbol).
		Scan(&name, &class)
	return name, class, err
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
