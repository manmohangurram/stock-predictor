// Package ipo holds one issue from the application to the listing day. The row is the owner's
// record — what was applied for, and what the registrar answered — while the NSE list it is found
// from is a cache in `nse_ipos`.
package ipo

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/trades"
	"stock-predictor/internal/tstamp"
)

const (
	StatusApplied     = "applied"
	StatusAllotted    = "allotted"
	StatusNotAllotted = "not_allotted"
)

var (
	ErrRouted     = errors.New("this issue has already been routed")
	ErrNoApply    = errors.New("nothing was applied for, so there is nothing to allot")
	ErrNoSymbol   = errors.New("this issue has no symbol yet — add one before marking it allotted")
	ErrNoPrice    = errors.New("an allotted issue needs the price that was applied for")
	ErrNotFound   = errors.New("no such issue")
	ErrBadOutcome = errors.New("outcome must be allotted or not_allotted")
)

type Row struct {
	ID            string   `json:"id"`
	Symbol        *string  `json:"symbol"`
	Name          string   `json:"name"`
	PriceLow      *float64 `json:"price_low"`
	PriceHigh     *float64 `json:"price_high"`
	Lot           *float64 `json:"lot"`
	AppliedQty    float64  `json:"applied_qty"`
	AppliedPrice  *float64 `json:"applied_price"`
	AllottedQty   float64  `json:"allotted_qty"`
	Subscription  *float64 `json:"subscription"`
	OpensAt       *string  `json:"opens_at"`
	ClosesAt      *string  `json:"closes_at"`
	AllotsAt      *string  `json:"allots_at"`
	ListsAt       string   `json:"lists_at"`
	Status        string   `json:"status"`
	OutcomeReason *string  `json:"outcome_reason"`
	PickedAt      *string  `json:"picked_at"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

type Input struct {
	Symbol       string   `json:"symbol"`
	Name         string   `json:"name"`
	PriceLow     *float64 `json:"price_low"`
	PriceHigh    *float64 `json:"price_high"`
	Lot          *float64 `json:"lot"`
	AppliedQty   float64  `json:"applied_qty"`
	AppliedPrice *float64 `json:"applied_price"`
	OpensAt      string   `json:"opens_at"`
	ClosesAt     string   `json:"closes_at"`
	AllotsAt     string   `json:"allots_at"`
	ListsAt      string   `json:"lists_at"`
}

type fields struct {
	symbol       sql.NullString
	name         string
	priceLow     sql.NullFloat64
	priceHigh    sql.NullFloat64
	lot          sql.NullFloat64
	appliedQty   float64
	appliedPrice sql.NullFloat64
	opensAt      sql.NullString
	closesAt     sql.NullString
	allotsAt     sql.NullString
	listsAt      string
}

// Save writes an issue keyed by name. An empty key adds by the name in the input; a key edits that
// row, and renaming it moves the key with it. A row that is already settled refuses to be edited,
// because its fill or its review is written.
func Save(pool *sql.DB, key string, in Input, now time.Time) (Row, error) {
	f, err := validate(in)
	if err != nil {
		return Row{}, err
	}
	existing, err := Get(pool, pick(key, f.name))
	switch {
	case err == nil && existing.Status != StatusApplied:
		return Row{}, ErrRouted
	case err == nil:
		if _, err := pool.Exec(
			`UPDATE ipos SET symbol = ?, name = ?, price_low = ?, price_high = ?, lot = ?,
			     applied_qty = ?, applied_price = ?, opens_at = ?, closes_at = ?, allots_at = ?,
			     lists_at = ?, updated_at = ?
			 WHERE id = ?`,
			f.symbol, f.name, f.priceLow, f.priceHigh, f.lot, f.appliedQty, f.appliedPrice,
			f.opensAt, f.closesAt, f.allotsAt, f.listsAt, tstamp.From(now), existing.ID); err != nil {
			return Row{}, err
		}
		return Get(pool, f.name)
	case !errors.Is(err, sql.ErrNoRows):
		return Row{}, err
	}
	id := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO ipos (id, symbol, name, price_low, price_high, lot, applied_qty,
		     applied_price, allotted_qty, opens_at, closes_at, allots_at, lists_at, status,
		     created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
		id, f.symbol, f.name, f.priceLow, f.priceHigh, f.lot, f.appliedQty, f.appliedPrice,
		f.opensAt, f.closesAt, f.allotsAt, f.listsAt, StatusApplied,
		tstamp.From(now), tstamp.From(now)); err != nil {
		return Row{}, err
	}
	return Get(pool, f.name)
}

// Mark records what the registrar answered. An allotment writes one fill at the price that was
// applied for, in the short-term purse, and takes the name out of Watching, all in one transaction,
// so a fill refused for cash leaves the row untouched. A rejection writes the outcome and nothing
// else: the review runs on the listing day, with a price to judge.
func Mark(pool *sql.DB, key, outcome string, qty float64, now time.Time) (Row, error) {
	row, err := Get(pool, key)
	if err != nil {
		return Row{}, err
	}
	if Terminal(row.Status) {
		return Row{}, ErrRouted
	}
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case StatusAllotted:
		if qty <= 0 {
			qty = row.AppliedQty
		}
		if qty <= 0 {
			return Row{}, ErrNoApply
		}
		if err := allot(pool, row, qty, now); err != nil {
			return Row{}, err
		}
	case StatusNotAllotted:
		if _, err := pool.Exec(
			`UPDATE ipos SET allotted_qty = 0, status = ?, updated_at = ? WHERE id = ?`,
			StatusNotAllotted, tstamp.From(now), row.ID); err != nil {
			return Row{}, err
		}
	default:
		return Row{}, ErrBadOutcome
	}
	return GetByID(pool, row.ID)
}

func allot(pool *sql.DB, row Row, qty float64, now time.Time) error {
	if row.Symbol == nil || strings.TrimSpace(*row.Symbol) == "" {
		return ErrNoSymbol
	}
	price := 0.0
	if row.AppliedPrice != nil {
		price = *row.AppliedPrice
	}
	if price <= 0 && row.PriceHigh != nil {
		price = *row.PriceHigh
	}
	if price <= 0 {
		return ErrNoPrice
	}
	tx, err := pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	symbol := yahoo(*row.Symbol)
	var instrumentID string
	err = tx.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&instrumentID)
	if errors.Is(err, sql.ErrNoRows) {
		instrumentID = ids.New()
		_, err = tx.Exec(
			`INSERT INTO instruments (id, symbol, class, name, currency, active)
             VALUES (?, ?, ?, ?, 'INR', 0)`,
			instrumentID, symbol, string(models.ClassStock), row.Name)
	}
	if err != nil {
		return err
	}
	note := "IPO allotment at the applied price"
	if err := trades.RecordOn(tx, instrumentID, trades.SideBuy, qty, price, &note,
		&now, models.ModeTrade); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE ipos SET allotted_qty = ?, applied_price = ?, status = ?, updated_at = ?
		 WHERE id = ?`,
		qty, price, StatusAllotted, tstamp.From(now), row.ID); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM watchlist WHERE symbol = ?", symbol); err != nil {
		return err
	}
	return tx.Commit()
}

func Get(pool *sql.DB, key string) (Row, error) {
	row := pool.QueryRow(
		`SELECT `+columns+` FROM ipos WHERE name = ? COLLATE NOCASE`, strings.TrimSpace(key))
	return scan(row)
}

func GetByID(pool *sql.DB, id string) (Row, error) {
	return scan(pool.QueryRow(`SELECT `+columns+` FROM ipos WHERE id = ?`, id))
}

// List is every issue, soonest listing first, because the listing is the deadline that matters.
func List(pool *sql.DB) ([]Row, error) {
	rows, err := pool.Query(`SELECT ` + columns + ` FROM ipos ORDER BY lists_at, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Due is the rows whose outcome should have been recorded and has not: the allotment day, or the
// day after the close when the owner did not type one, has gone by.
func Due(pool *sql.DB, now time.Time) ([]Row, error) {
	rows, err := List(pool)
	if err != nil {
		return nil, err
	}
	today := schedule.ISTDay(now)
	out := []Row{}
	for _, r := range rows {
		if r.Status != StatusApplied {
			continue
		}
		if OutcomeDue(r, today) {
			out = append(out, r)
		}
	}
	return out, nil
}

// OutcomeDue is the amber marker's rule, shared with the page so the two agree.
func OutcomeDue(r Row, today string) bool {
	if r.Status != StatusApplied {
		return false
	}
	at := ""
	switch {
	case r.AllotsAt != nil && *r.AllotsAt != "":
		at = *r.AllotsAt
	case r.ClosesAt != nil && *r.ClosesAt != "":
		d, err := time.Parse("2006-01-02", *r.ClosesAt)
		if err != nil {
			return false
		}
		at = d.AddDate(0, 0, 1).Format("2006-01-02")
	}
	return at != "" && at < today
}

func Remove(pool *sql.DB, key string) error {
	res, err := pool.Exec("DELETE FROM ipos WHERE name = ? COLLATE NOCASE", strings.TrimSpace(key))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func Terminal(status string) bool {
	return status == StatusAllotted || status == StatusNotAllotted
}

// The symbol the market client will know: an NSE issue is quoted with its exchange suffix.
func yahoo(symbol string) string {
	s := models.NormalizeSymbol(symbol)
	if s == "" || strings.Contains(s, ".") {
		return s
	}
	return s + ".NS"
}

const columns = `id, symbol, name, price_low, price_high, lot, applied_qty, applied_price,
    allotted_qty, subscription, opens_at, closes_at, allots_at, lists_at, status,
    outcome_reason, picked_at, created_at, updated_at`

type scanner interface {
	Scan(dest ...any) error
}

func scan(s scanner) (Row, error) {
	var r Row
	var symbol, opensAt, closesAt, allotsAt, reason, pickedAt sql.NullString
	var low, high, lot, applied, sub sql.NullFloat64
	err := s.Scan(&r.ID, &symbol, &r.Name, &low, &high, &lot, &r.AppliedQty, &applied,
		&r.AllottedQty, &sub, &opensAt, &closesAt, &allotsAt, &r.ListsAt, &r.Status,
		&reason, &pickedAt, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return Row{}, err
	}
	r.Symbol = nullableString(symbol)
	r.OpensAt = nullableString(opensAt)
	r.ClosesAt = nullableString(closesAt)
	r.AllotsAt = nullableString(allotsAt)
	r.OutcomeReason = nullableString(reason)
	r.PickedAt = nullableString(pickedAt)
	r.PriceLow = nullableFloat(low)
	r.PriceHigh = nullableFloat(high)
	r.Lot = nullableFloat(lot)
	r.AppliedPrice = nullableFloat(applied)
	r.Subscription = nullableFloat(sub)
	return r, nil
}

func nullableString(v sql.NullString) *string {
	if !v.Valid || strings.TrimSpace(v.String) == "" {
		return nil
	}
	s := v.String
	return &s
}

func nullableFloat(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

func validate(in Input) (fields, error) {
	var f fields
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return f, fmt.Errorf("a name is required")
	}
	f.name = name
	if s := strings.TrimSpace(in.Symbol); s != "" {
		f.symbol = sql.NullString{String: models.NormalizeSymbol(s), Valid: true}
	}
	if in.AppliedQty < 0 {
		return f, fmt.Errorf("the applied quantity cannot be negative")
	}
	f.appliedQty = in.AppliedQty
	if in.PriceLow != nil && in.PriceHigh != nil && *in.PriceLow > *in.PriceHigh {
		return f, fmt.Errorf("the band's low price is above its high price")
	}
	if in.PriceLow != nil {
		if *in.PriceLow <= 0 {
			return f, fmt.Errorf("the low price must be positive")
		}
		f.priceLow = sql.NullFloat64{Float64: *in.PriceLow, Valid: true}
	}
	if in.PriceHigh != nil {
		if *in.PriceHigh <= 0 {
			return f, fmt.Errorf("the high price must be positive")
		}
		f.priceHigh = sql.NullFloat64{Float64: *in.PriceHigh, Valid: true}
	}
	if in.Lot != nil {
		if *in.Lot <= 0 {
			return f, fmt.Errorf("the lot must be positive")
		}
		f.lot = sql.NullFloat64{Float64: *in.Lot, Valid: true}
	}
	switch {
	case in.AppliedPrice != nil && *in.AppliedPrice > 0:
		f.appliedPrice = sql.NullFloat64{Float64: *in.AppliedPrice, Valid: true}
	case in.PriceHigh != nil && *in.PriceHigh > 0:
		f.appliedPrice = sql.NullFloat64{Float64: *in.PriceHigh, Valid: true}
	}
	lists, err := day(in.ListsAt, true)
	if err != nil {
		return f, err
	}
	f.listsAt = lists
	for _, part := range []struct {
		raw  string
		dest *sql.NullString
	}{
		{in.OpensAt, &f.opensAt},
		{in.ClosesAt, &f.closesAt},
		{in.AllotsAt, &f.allotsAt},
	} {
		value, err := day(part.raw, false)
		if err != nil {
			return f, err
		}
		*part.dest = sql.NullString{String: value, Valid: value != ""}
	}
	return f, nil
}

func pick(key, name string) string {
	if strings.TrimSpace(key) != "" {
		return key
	}
	return name
}

func day(raw string, required bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if required {
			return "", fmt.Errorf("the listing date is required")
		}
		return "", nil
	}
	if parsed, err := time.Parse("2006-01-02", raw); err == nil {
		return parsed.Format("2006-01-02"), nil
	}
	if parsed, err := time.Parse("02 Jan 2006", raw); err == nil {
		return parsed.Format("2006-01-02"), nil
	}
	return "", fmt.Errorf("a date must be 2026-12-08 or 08 Dec 2026, got %q", raw)
}

// SyncMarker is the settings key the daily sync writes, so the schedule strip and the scheduler
// read one answer about when the list last moved.
const SyncMarker = "ipo_sync_last"
