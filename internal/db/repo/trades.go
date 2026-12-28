package repo

import (
	"database/sql"
	"strings"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/tstamp"
)

type Fills struct{ db *sql.DB }

func NewFills(db *sql.DB) *Fills { return &Fills{db: db} }

type FillTx struct{ tx *sql.Tx }

func NewFillTx(tx *sql.Tx) *FillTx { return &FillTx{tx: tx} }

func (f *Fills) Record(run func(*sql.Tx) error) error { return f.inTx(run) }

func (f *Fills) Edit(run func(*sql.Tx) error) error { return f.inTx(run) }

func (f *Fills) Delete(run func(*sql.Tx) error) error { return f.inTx(run) }

func (f *Fills) inTx(run func(*sql.Tx) error) error {
	tx, err := f.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type FillRecord struct {
	ID          string
	Symbol      string
	Name        string
	Side        string
	Qty         float64
	Price       float64
	Realised    sql.NullFloat64
	TradedAt    string
	Note        sql.NullString
	Mode        string
	MarketClose sql.NullFloat64
}

type FillForEdit struct {
	InstrumentID string
	Side         string
	Qty          float64
	Price        float64
	TradedAt     string
	Mode         string
}

type FillForDelete struct {
	InstrumentID string
	Side         string
	Qty          float64
	Price        float64
	Note         sql.NullString
	Mode         string
}

type OpenFillPosition struct {
	ID       string
	Qty      sql.NullFloat64
	Cost     sql.NullFloat64
	OpenedAt sql.NullString
}

type FillPosition struct {
	ID   string
	Qty  sql.NullFloat64
	Cost sql.NullFloat64
}

func (t *FillTx) Class(instrumentID string) (string, error) {
	var class string
	err := t.tx.QueryRow("SELECT class FROM instruments WHERE id = ?", instrumentID).Scan(&class)
	return class, err
}

func (t *FillTx) OpenPosition(instrumentID, mode string) (OpenFillPosition, bool, error) {
	var p OpenFillPosition
	err := t.tx.QueryRow(
		`SELECT id, qty, avg_cost, opened_at FROM positions
		 WHERE instrument_id = ? AND state = 'open' AND mode = ?
		 ORDER BY id DESC LIMIT 1`, instrumentID, mode,
	).Scan(&p.ID, &p.Qty, &p.Cost, &p.OpenedAt)
	if err == sql.ErrNoRows {
		return OpenFillPosition{}, false, nil
	}
	return p, err == nil, err
}

func (t *FillTx) ClosedPosition(instrumentID, mode string) (string, bool, error) {
	var id string
	err := t.tx.QueryRow(
		`SELECT id FROM positions
		 WHERE instrument_id = ? AND state = 'closed' AND mode = ?
		 ORDER BY id DESC LIMIT 1`, instrumentID, mode,
	).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return id, err == nil, err
}

func (t *FillTx) ReopenPosition(id string, qty, avgCost float64, openedAt time.Time) error {
	_, err := t.tx.Exec(
		`UPDATE positions SET qty = ?, avg_cost = ?, opened_at = ?, state = 'open',
		 stop = NULL, target = NULL WHERE id = ?`,
		qty, avgCost, tstamp.From(openedAt), id,
	)
	return err
}

func (t *FillTx) PositionForFill(instrumentID, mode string) (FillPosition, error) {
	var p FillPosition
	err := t.tx.QueryRow(
		`SELECT id, qty, avg_cost FROM positions
		 WHERE instrument_id = ? AND mode = ? ORDER BY state = 'open' DESC, id DESC LIMIT 1`,
		instrumentID, mode,
	).Scan(&p.ID, &p.Qty, &p.Cost)
	if err == sql.ErrNoRows {
		return FillPosition{}, nil
	}
	return p, err
}

func (t *FillTx) AddToPosition(id string, qty, avgCost float64, openedAt time.Time) error {
	_, err := t.tx.Exec(
		"UPDATE positions SET qty = ?, avg_cost = ?, opened_at = ? WHERE id = ?",
		qty, avgCost, tstamp.From(openedAt), id,
	)
	return err
}

func (t *FillTx) CreatePosition(instrumentID string, qty, avgCost float64, openedAt time.Time, mode string) error {
	_, err := t.tx.Exec(
		`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, state, mode)
				 VALUES (?, ?, ?, ?, ?, 'open', ?)`,
		ids.New(), instrumentID, qty, avgCost, tstamp.From(openedAt), mode,
	)
	return err
}

func (t *FillTx) SetPositionTotals(id string, qty, avgCost float64, state string) error {
	_, err := t.tx.Exec(
		"UPDATE positions SET qty = ?, avg_cost = ?, state = ? WHERE id = ?",
		qty, avgCost, state, id,
	)
	return err
}

func (t *FillTx) ClosePosition(id string) error {
	_, err := t.tx.Exec("UPDATE positions SET qty = 0, state = 'closed' WHERE id = ?", id)
	return err
}

func (t *FillTx) SetPositionQty(id string, qty float64) error {
	_, err := t.tx.Exec("UPDATE positions SET qty = ? WHERE id = ?", qty, id)
	return err
}

func (t *FillTx) ActivateInstrument(instrumentID string) error {
	_, err := t.tx.Exec(
		"UPDATE instruments SET active = 1, archived_at = NULL WHERE id = ? AND active = 0",
		instrumentID,
	)
	return err
}

func (t *FillTx) RestoreInstrument(instrumentID string) error {
	_, err := t.tx.Exec(
		"UPDATE instruments SET active = 1, archived_at = NULL WHERE id = ? AND archived_at IS NOT NULL",
		instrumentID,
	)
	return err
}

func (t *FillTx) InsertFill(instrumentID, side string, qty, price float64, realised sql.NullFloat64, tradedAt time.Time, note sql.NullString, mode string) error {
	_, err := t.tx.Exec(
		`INSERT INTO trades (id, instrument_id, side, qty, price, realised, traded_at, note, mode)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ids.New(), instrumentID, side, qty, price, realised, tstamp.From(tradedAt), note, mode,
	)
	return err
}

func (t *FillTx) FillForEdit(id string) (FillForEdit, error) {
	var f FillForEdit
	err := t.tx.QueryRow(
		"SELECT instrument_id, side, qty, price, traded_at, mode FROM trades WHERE id = ?", id,
	).Scan(&f.InstrumentID, &f.Side, &f.Qty, &f.Price, &f.TradedAt, &f.Mode)
	return f, err
}

func (t *FillTx) CorrectFill(id string, qty, price float64, realised sql.NullFloat64, tradedAt time.Time) error {
	_, err := t.tx.Exec(
		"UPDATE trades SET qty = ?, price = ?, realised = ?, traded_at = ? WHERE id = ?",
		qty, price, realised, tstamp.From(tradedAt), id,
	)
	return err
}

func (t *FillTx) FillForDelete(id string) (FillForDelete, error) {
	var f FillForDelete
	err := t.tx.QueryRow(
		"SELECT instrument_id, side, qty, price, note, mode FROM trades WHERE id = ?", id,
	).Scan(&f.InstrumentID, &f.Side, &f.Qty, &f.Price, &f.Note, &f.Mode)
	return f, err
}

func (t *FillTx) DeleteFill(id string) error {
	_, err := t.tx.Exec("DELETE FROM trades WHERE id = ?", id)
	return err
}

func (t *FillTx) ReopenSignal(id string) error {
	_, err := t.tx.Exec(
		`UPDATE signals SET status = 'pending', status_at = NULL, filled_qty = NULL,
                        filled_price = NULL WHERE id = ?`, id,
	)
	return err
}

func (f *Fills) History(instrumentID, mode *string, limit int64) ([]FillRecord, error) {
	const selectSQL = `SELECT t.id AS id, i.symbol AS symbol, i.name AS name, t.side AS side,
            t.qty AS qty, t.price AS price, t.realised AS realised, t.traded_at AS traded_at,
            t.note AS note, t.mode AS mode,
            (SELECT b.close FROM bars b
             WHERE b.instrument_id = t.instrument_id
               AND substr(b.ts, 1, 10) = substr(t.traded_at, 1, 10)
             ORDER BY b.ts DESC LIMIT 1) AS market_close
        FROM trades t JOIN instruments i ON i.id = t.instrument_id`

	where := []string{}
	args := []any{}
	if instrumentID != nil {
		where = append(where, "t.instrument_id = ?")
		args = append(args, *instrumentID)
	}
	if mode != nil {
		where = append(where, "t.mode = ?")
		args = append(args, *mode)
	}
	query := selectSQL
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	args = append(args, limit)
	rows, err := f.db.Query(query+" ORDER BY t.traded_at DESC LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FillRecord{}
	for rows.Next() {
		var r FillRecord
		if err := rows.Scan(&r.ID, &r.Symbol, &r.Name, &r.Side, &r.Qty, &r.Price, &r.Realised,
			&r.TradedAt, &r.Note, &r.Mode, &r.MarketClose); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (f *Fills) RealisedTotal(mode string) (float64, error) {
	var sum sql.NullFloat64
	err := f.db.QueryRow(
		"SELECT SUM(realised) FROM trades WHERE side = 'sell' AND mode = ?", mode,
	).Scan(&sum)
	if err != nil {
		return 0, err
	}
	return sum.Float64, nil
}
