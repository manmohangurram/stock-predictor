package repo

import (
	"database/sql"
	"errors"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

type NSEIssue struct {
	Symbol    string
	Name      string
	PriceLow  *float64
	PriceHigh *float64
	Board     string
	OpensAt   *string
	ClosesAt  *string
	Status    string
	SyncedAt  string
}

type NSEIssues struct{ db *sql.DB }

func NewNSEIssues(db *sql.DB) *NSEIssues { return &NSEIssues{db: db} }

func (n *NSEIssues) ReplaceAll(issues []NSEIssue, now time.Time) error {
	tx, err := n.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := tstamp.From(now)
	for _, issue := range issues {
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO nse_ipos
					 (symbol, name, price_low, price_high, board, opens_at, closes_at, status, synced_at)
					 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			issue.Symbol, issue.Name, issue.PriceLow, issue.PriceHigh, issue.Board,
			issue.OpensAt, issue.ClosesAt, issue.Status, at); err != nil {
			return err
		}
	}
	// NSE drops an issue once it lists; the recently closed ones stay so the listing day can be
	// found from the symbol's first price bar.
	cutoff := schedule.ISTDay(now.AddDate(0, 0, -21))
	if _, err := tx.Exec(
		`DELETE FROM nse_ipos
		  WHERE (closes_at IS NOT NULL AND closes_at < ?)
		     OR (closes_at IS NULL AND synced_at < ?)`,
		cutoff, tstamp.From(now.AddDate(0, 0, -21))); err != nil {
		return err
	}
	return tx.Commit()
}

// ClosedSince is the issues that closed inside a window, newest first: the ones that can list now.
func (n *NSEIssues) ClosedSince(from, to string) ([]NSEIssue, error) {
	rows, err := n.db.Query(
		`SELECT symbol, name, price_low, price_high, board, opens_at, closes_at, status, synced_at
		   FROM nse_ipos
		  WHERE closes_at IS NOT NULL AND closes_at >= ? AND closes_at <= ?
		  ORDER BY closes_at DESC, symbol`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NSEIssue{}
	for rows.Next() {
		var r NSEIssue
		var low, high sql.NullFloat64
		var opens, closes sql.NullString
		if err := rows.Scan(&r.Symbol, &r.Name, &low, &high, &r.Board, &opens, &closes,
			&r.Status, &r.SyncedAt); err != nil {
			return nil, err
		}
		r.PriceLow = nullableFloatPtr(low)
		r.PriceHigh = nullableFloatPtr(high)
		r.OpensAt = nullableStringPtr(opens)
		r.ClosesAt = nullableStringPtr(closes)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (n *NSEIssues) Lookup(like, exact string, limit int) ([]NSEIssue, error) {
	rows, err := n.db.Query(
		`SELECT symbol, name, price_low, price_high, board, opens_at, closes_at, status, synced_at
		   FROM nse_ipos
		  WHERE lower(name) LIKE ? OR lower(symbol) LIKE ?
		  ORDER BY (lower(name) = ?) DESC, opens_at DESC, name
		  LIMIT ?`, like, like, exact, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NSEIssue{}
	for rows.Next() {
		var r NSEIssue
		var low, high sql.NullFloat64
		var opens, closes sql.NullString
		if err := rows.Scan(&r.Symbol, &r.Name, &low, &high, &r.Board, &opens, &closes,
			&r.Status, &r.SyncedAt); err != nil {
			return nil, err
		}
		r.PriceLow = nullableFloatPtr(low)
		r.PriceHigh = nullableFloatPtr(high)
		r.OpensAt = nullableStringPtr(opens)
		r.ClosesAt = nullableStringPtr(closes)
		out = append(out, r)
	}
	return out, rows.Err()
}

type IPO struct {
	ID            string
	Symbol        *string
	Name          string
	PriceLow      *float64
	PriceHigh     *float64
	Lot           *float64
	AppliedQty    float64
	AppliedPrice  *float64
	AllottedQty   float64
	OpensAt       *string
	ClosesAt      *string
	AllotsAt      *string
	ListsAt       string
	Status        string
	OutcomeReason *string
	PickedAt      *string
	CreatedAt     string
	UpdatedAt     string
}

type IPOs struct{ db *sql.DB }

func NewIPOs(db *sql.DB) *IPOs { return &IPOs{db: db} }

const ipoColumns = `id, symbol, name, price_low, price_high, lot, applied_qty, applied_price,
    allotted_qty, opens_at, closes_at, allots_at, lists_at, status,
    outcome_reason, picked_at, created_at, updated_at`

type ipoScanner interface {
	Scan(dest ...any) error
}

func scanIPO(s ipoScanner) (IPO, error) {
	var r IPO
	var symbol, opensAt, closesAt, allotsAt, reason, pickedAt sql.NullString
	var low, high, lot, applied sql.NullFloat64
	err := s.Scan(&r.ID, &symbol, &r.Name, &low, &high, &lot, &r.AppliedQty, &applied,
		&r.AllottedQty, &opensAt, &closesAt, &allotsAt, &r.ListsAt, &r.Status,
		&reason, &pickedAt, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return IPO{}, err
	}
	r.Symbol = nullableStringPtr(symbol)
	r.OpensAt = nullableStringPtr(opensAt)
	r.ClosesAt = nullableStringPtr(closesAt)
	r.AllotsAt = nullableStringPtr(allotsAt)
	r.OutcomeReason = nullableStringPtr(reason)
	r.PickedAt = nullableStringPtr(pickedAt)
	r.PriceLow = nullableFloatPtr(low)
	r.PriceHigh = nullableFloatPtr(high)
	r.Lot = nullableFloatPtr(lot)
	r.AppliedPrice = nullableFloatPtr(applied)
	return r, nil
}

func (p *IPOs) Insert(r IPO, now time.Time) error {
	_, err := p.db.Exec(
		`INSERT INTO ipos (id, symbol, name, price_low, price_high, lot, applied_qty,
			     applied_price, allotted_qty, opens_at, closes_at, allots_at, lists_at, status,
			     created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Symbol, r.Name, r.PriceLow, r.PriceHigh, r.Lot, r.AppliedQty, r.AppliedPrice,
		r.OpensAt, r.ClosesAt, r.AllotsAt, r.ListsAt, r.Status, tstamp.From(now), tstamp.From(now))
	return err
}

func (p *IPOs) Update(r IPO, now time.Time) error {
	_, err := p.db.Exec(
		`UPDATE ipos SET symbol = ?, name = ?, price_low = ?, price_high = ?, lot = ?,
			     applied_qty = ?, applied_price = ?, opens_at = ?, closes_at = ?, allots_at = ?,
			     lists_at = ?, updated_at = ?
			 WHERE id = ?`,
		r.Symbol, r.Name, r.PriceLow, r.PriceHigh, r.Lot, r.AppliedQty, r.AppliedPrice,
		r.OpensAt, r.ClosesAt, r.AllotsAt, r.ListsAt, tstamp.From(now), r.ID)
	return err
}

func (p *IPOs) MarkNotAllotted(id, status string, now time.Time) error {
	_, err := p.db.Exec(
		`UPDATE ipos SET allotted_qty = 0, status = ?, updated_at = ? WHERE id = ?`,
		status, tstamp.From(now), id)
	return err
}

func (p *IPOs) GetByName(name string) (IPO, error) {
	return scanIPO(p.db.QueryRow(`SELECT `+ipoColumns+` FROM ipos WHERE name = ? COLLATE NOCASE`, name))
}

func (p *IPOs) GetByID(id string) (IPO, error) {
	return scanIPO(p.db.QueryRow(`SELECT `+ipoColumns+` FROM ipos WHERE id = ?`, id))
}

func (p *IPOs) List() ([]IPO, error) {
	rows, err := p.db.Query(`SELECT ` + ipoColumns + ` FROM ipos ORDER BY lists_at, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IPO{}
	for rows.Next() {
		r, err := scanIPO(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *IPOs) RemoveByName(name string) (int64, error) {
	res, err := p.db.Exec("DELETE FROM ipos WHERE name = ? COLLATE NOCASE", name)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (p *IPOs) DeleteByID(id string) (int64, error) {
	res, err := p.db.Exec("DELETE FROM ipos WHERE id = ?", id)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type AllotInput struct {
	IPOID  string
	Symbol string
	Name   string
	Qty    float64
	Price  float64
	Status string
	Now    time.Time
}

func (p *IPOs) Allot(in AllotInput, record func(tx *sql.Tx, instrumentID string) error) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	instrumentID, err := instrumentInTx(tx, in.Symbol, in.Name)
	if err != nil {
		return err
	}
	if err := record(tx, instrumentID); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE ipos SET allotted_qty = ?, applied_price = ?, status = ?, updated_at = ?
		 WHERE id = ?`,
		in.Qty, in.Price, in.Status, tstamp.From(in.Now), in.IPOID); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM watchlist WHERE symbol = ?", in.Symbol); err != nil {
		return err
	}
	return tx.Commit()
}

type SettleInput struct {
	IPOID      string
	Symbol     string
	Name       string
	Remove     bool
	Reason     string
	LeaseUntil time.Time
	Now        time.Time
}

func (p *IPOs) Settle(in SettleInput) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := instrumentInTx(tx, in.Symbol, in.Name); err != nil {
		return err
	}
	if err := watchInTx(tx, in.Symbol, in.Name, in.Now, in.LeaseUntil); err != nil {
		return err
	}
	if in.Remove {
		if _, err := tx.Exec("DELETE FROM ipos WHERE id = ?", in.IPOID); err != nil {
			return err
		}
		return tx.Commit()
	}
	ts := tstamp.From(in.Now)
	if _, err := tx.Exec(
		`UPDATE ipos SET outcome_reason = ?, picked_at = ?, updated_at = ? WHERE id = ?`,
		in.Reason, ts, ts, in.IPOID); err != nil {
		return err
	}
	return tx.Commit()
}

func instrumentInTx(tx *sql.Tx, symbol, name string) (string, error) {
	symbol = models.ExchangeSymbol(symbol)
	var id string
	err := tx.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = ids.New()
		_, err = tx.Exec(
			`INSERT INTO instruments (id, symbol, class, name, currency, active)
             VALUES (?, ?, ?, ?, 'INR', 0)`,
			id, symbol, string(models.ClassStock), name)
	}
	return id, err
}

func watchInTx(tx *sql.Tx, symbol, name string, addedAt, leaseUntil time.Time) error {
	symbol = models.ExchangeSymbol(symbol)
	var watched string
	err := tx.QueryRow("SELECT id FROM watchlist WHERE symbol = ?", symbol).Scan(&watched)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.Exec(
			`INSERT INTO watchlist (id, symbol, name, class, added_by, added_at, lease_until, state)
				 VALUES (?, ?, ?, ?, 'user', ?, ?, 'watching')`,
			ids.New(), symbol, name, string(models.ClassStock), tstamp.From(addedAt), tstamp.From(leaseUntil))
		return err
	default:
		return err
	}
}

func nullableStringPtr(v sql.NullString) *string {
	if !v.Valid || v.String == "" {
		return nil
	}
	s := v.String
	return &s
}

func nullableFloatPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}
