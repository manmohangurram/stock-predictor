package repo

import "database/sql"

type FreshListing struct {
	Symbol      string
	Name        string
	BandLow     *float64
	BandHigh    *float64
	ListedOn    string
	Open        float64
	Price       float64
	PriceAt     string
	LastLooked  float64
	TriggeredAt *string
	Tape        string
	UpdatedAt   string
}

type FreshListings struct{ db *sql.DB }

func NewFreshListings(db *sql.DB) *FreshListings { return &FreshListings{db: db} }

const freshColumns = `symbol, name, band_low, band_high, listed_on, open_price, last_price,
    price_at, last_looked, triggered_at, tape, updated_at`

func (f *FreshListings) All() ([]FreshListing, error) {
	rows, err := f.db.Query(
		`SELECT ` + freshColumns + ` FROM fresh_listings ORDER BY listed_on DESC, symbol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FreshListing{}
	for rows.Next() {
		var r FreshListing
		var low, high sql.NullFloat64
		var triggered, tape sql.NullString
		if err := rows.Scan(&r.Symbol, &r.Name, &low, &high, &r.ListedOn, &r.Open, &r.Price,
			&r.PriceAt, &r.LastLooked, &triggered, &tape, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.BandLow = nullableFloatPtr(low)
		r.BandHigh = nullableFloatPtr(high)
		r.TriggeredAt = nullableStringPtr(triggered)
		r.Tape = tape.String
		out = append(out, r)
	}
	return out, rows.Err()
}

func (f *FreshListings) Insert(r FreshListing) error {
	_, err := f.db.Exec(
		`INSERT INTO fresh_listings (`+freshColumns+`)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Symbol, r.Name, r.BandLow, r.BandHigh, r.ListedOn, r.Open, r.Price, r.PriceAt,
		r.LastLooked, r.TriggeredAt, r.Tape, r.UpdatedAt)
	return err
}

func (f *FreshListings) SetPrice(symbol string, price float64, at, tape, updatedAt string) error {
	_, err := f.db.Exec(
		`UPDATE fresh_listings SET last_price = ?, price_at = ?, tape = ?, updated_at = ?
          WHERE symbol = ?`, price, at, tape, updatedAt, symbol)
	return err
}

func (f *FreshListings) SetTriggered(symbol, at string) error {
	_, err := f.db.Exec(
		`UPDATE fresh_listings SET triggered_at = ?, updated_at = ? WHERE symbol = ?`,
		at, at, symbol)
	return err
}

func (f *FreshListings) ClearTrigger(symbol, updatedAt string) error {
	_, err := f.db.Exec(
		`UPDATE fresh_listings SET last_looked = last_price, triggered_at = NULL, updated_at = ?
          WHERE symbol = ?`, updatedAt, symbol)
	return err
}

func (f *FreshListings) DeleteBefore(day string) (int64, error) {
	res, err := f.db.Exec("DELETE FROM fresh_listings WHERE listed_on < ?", day)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (f *FreshListings) CountBetween(from, to string) (int, error) {
	var n int
	err := f.db.QueryRow(
		`SELECT COUNT(*) FROM fresh_listings WHERE listed_on >= ? AND listed_on <= ?`,
		from, to).Scan(&n)
	return n, err
}
