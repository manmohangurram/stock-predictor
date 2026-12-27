// Package watchlist is the waiting room the Book's third segment shows: names that ran well and
// then fell, kept until they turn, until their lease ends, or until they are bought.
package watchlist

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/screen"
	"stock-predictor/internal/tstamp"
)

// How long a name that does not change state is kept; a change renews it for another week.
const Lease = 7 * 24 * time.Hour

// The sessions a row's tape draws.
const tapePoints = 60

var (
	ErrWatched  = errors.New("already watching this name")
	ErrActive   = errors.New("this name is in the book")
	ErrNotStock = errors.New("only a stock can be watched")
)

// Row is one watched name as the Book renders it.
type Row struct {
	ID         string    `json:"id"`
	Symbol     string    `json:"symbol"`
	Name       string    `json:"name"`
	Class      string    `json:"class"`
	AddedBy    string    `json:"added_by"`
	AddedAt    string    `json:"added_at"`
	LeaseUntil string    `json:"lease_until"`
	State      string    `json:"state"`
	FellPct    *float64  `json:"fell_pct"`
	Sessions   *int      `json:"sessions"`
	Tape       []float64 `json:"tape"`
	Lease      string    `json:"lease"`
	InBook     bool      `json:"in_book"`
}

// Metrics is what a scan measured for one name, so admitting it needs no second read.
type Metrics struct {
	Fell     float64   `json:"fell"`
	Sessions int       `json:"sessions"`
	State    string    `json:"state"`
	Tape     []float64 `json:"tape"`
	Steady   bool      `json:"steady"`
}

// Input is what a search result gives the page: a symbol, and the name it answered.
type Input struct {
	Symbol string
	Name   string
}

// Add refuses a name that is an active instrument and names already watched. An archived instrument
// and a symbol nobody holds are both allowed. A symbol with no instrument gets an inactive one so
// its bars, chart and overview page exist without it entering the ledger. A fund is refused: watching
// is the room a stock waits in, and a fund has no stop to wait for.
func Add(pool *sql.DB, in Input, by string, now time.Time) (Row, error) {
	return AddWith(pool, in, by, now, nil)
}

// AddWith is Add with the numbers a scan already computed.
func AddWith(pool *sql.DB, in Input, by string, now time.Time, m *Metrics) (Row, error) {
	class := string(models.ClassStock)
	symbol := models.NormalizeSymbol(in.Symbol)
	if symbol == "" {
		return Row{}, fmt.Errorf("symbol is required")
	}
	if by != "model" {
		by = "user"
	}
	r := repo.For(pool)
	if resolved, err := r.Instruments.Symbol(symbol); err == nil {
		symbol = resolved
	} else {
		symbol = models.ExchangeSymbol(symbol)
	}
	if _, err := r.Watchlist.DeleteExpired(tstamp.From(now)); err != nil {
		return Row{}, err
	}
	var id string
	var active int64
	var archived sql.NullString
	state, err := r.Instruments.StateBySymbol(symbol)
	id, active, archived = state.ID, state.Active, state.Archived
	switch {
	case err == nil && active == 1 && !archived.Valid:
		return Row{}, ErrActive
	case err == sql.ErrNoRows:
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = symbol
		}
		id = ids.New()
		if err := r.Instruments.CreateInactive(id, symbol, class, name); err != nil {
			return Row{}, err
		}
	case err != nil:
		return Row{}, err
	}

	if _, err := r.Watchlist.IDBySymbol(symbol); err == nil {
		return Row{}, ErrWatched
	} else if err != sql.ErrNoRows {
		return Row{}, err
	}
	name, class, err := r.Instruments.NameAndClass(symbol)
	if err != nil {
		return Row{}, err
	}
	if class != string(models.ClassStock) {
		return Row{}, ErrNotStock
	}
	rowID := ids.New()
	if err := r.Watchlist.Insert(rowID, symbol, name, class, by, now, now.Add(Lease)); err != nil {
		return Row{}, err
	}
	if m != nil {
		if err := SetMetrics(pool, symbol, *m, now); err != nil {
			return Row{}, err
		}
	} else if err := RefreshMetrics(pool, symbol, now); err != nil {
		return Row{}, err
	}
	rows, err := List(pool, now)
	if err != nil {
		return Row{}, err
	}
	for _, r := range rows {
		if r.ID == rowID {
			return r, nil
		}
	}
	return Row{}, fmt.Errorf("watchlist row vanished after insert")
}

// EnsureInstrument gives a watched name its instrument row back. The glance sweep removed inactive
// instruments that no fill, signal or position held, and a watchlist row did not protect one, so a
// name the page still offered answered "no instrument".
func EnsureInstrument(pool *sql.DB, symbol string) error {
	r := repo.For(pool)
	if resolved, err := r.Instruments.Symbol(symbol); err == nil {
		symbol = resolved
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	} else {
		symbol = models.ExchangeSymbol(symbol)
	}
	if _, err := r.Instruments.IDBySymbolExact(symbol); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	name, class, ok, err := r.Watchlist.NameAndClass(symbol)
	if err != nil || !ok {
		return err
	}
	return r.Instruments.CreateInactive(ids.New(), symbol, class, name)
}

// Remove forgets a watched name. The inactive instrument stays: it is the price cache, not the row.
func Remove(pool *sql.DB, symbol string) error {
	r := repo.For(pool)
	n, err := r.Watchlist.DeleteBySymbol(symbol)
	if err != nil {
		return err
	}
	if n == 0 {
		if resolved, rerr := r.Instruments.Symbol(symbol); rerr == nil && resolved != symbol {
			if n, err = r.Watchlist.DeleteBySymbol(resolved); err != nil {
				return err
			}
		}
	}
	if n == 0 {
		return fmt.Errorf("no watched name with that symbol")
	}
	return nil
}

// List reads every watched row, newest first, with the tape decoded.
func List(pool *sql.DB, now time.Time) ([]Row, error) {
	if _, err := repo.For(pool).Watchlist.DeleteExpired(tstamp.From(now)); err != nil {
		return nil, err
	}
	stored, err := repo.For(pool).Watchlist.List()
	if err != nil {
		return nil, err
	}
	return rowsOf(stored, now), nil
}

// Page is one screen of watched rows and how many the filter holds. by is who added the name, and
// "" is both.
func Page(pool *sql.DB, now time.Time, offset, limit int64, by string) ([]Row, int64, error) {
	r := repo.For(pool)
	if _, err := r.Watchlist.DeleteExpired(tstamp.From(now)); err != nil {
		return nil, 0, err
	}
	total, err := r.Watchlist.Count(by)
	if err != nil {
		return nil, 0, err
	}
	stored, err := r.Watchlist.Page(offset, limit, by)
	if err != nil {
		return nil, 0, err
	}
	return rowsOf(stored, now), total, nil
}

func rowsOf(stored []repo.WatchRecord, now time.Time) []Row {
	out := make([]Row, 0, len(stored))
	for _, r := range stored {
		row := Row{
			ID: r.ID, Symbol: r.Symbol, Name: r.Name, Class: r.Class, AddedBy: r.AddedBy,
			AddedAt: r.AddedAt, LeaseUntil: r.LeaseUntil, State: r.State,
			FellPct: r.FellPct, InBook: r.InBook > 0,
		}
		if r.Sessions != nil {
			sessions := int(*r.Sessions)
			row.Sessions = &sessions
		}
		if r.Tape != "" {
			_ = json.Unmarshal([]byte(r.Tape), &row.Tape)
		}
		row.Lease = leaseLabel(r.LeaseUntil, now)
		out = append(out, row)
	}
	return out
}

// RefreshMetrics recomputes a row's fall, sessions, tape and state from the stored bars. A name
// without bars keeps whatever it had.
func RefreshMetrics(pool *sql.DB, symbol string, now time.Time) error {
	r := repo.For(pool)
	resolved, err := r.Instruments.Symbol(symbol)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	id, err := r.Instruments.IDBySymbolExact(resolved)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	daily, buckets, err := r.Bars.DailyWithBuckets(id, models.DailyFloor, models.BucketKeep)
	if err != nil {
		return err
	}
	closes := closesFrom(daily, buckets)
	if len(closes) < 2 {
		return nil
	}
	return SetMetrics(pool, symbol, MeasureMetrics(closes), now)
}

func closesFrom(daily []models.Bar, buckets []models.Bucket) []float64 {
	out := make([]float64, 0, len(daily)+len(buckets)*models.BucketSessions)
	for _, b := range buckets {
		n := b.Sessions
		if n < 1 {
			n = 1
		}
		for i := 0; i < n; i++ {
			out = append(out, b.Mean)
		}
	}
	for _, bar := range daily {
		out = append(out, bar.Close)
	}
	return out
}

// SetMetrics writes a row's numbers. A row whose state changed is a name the screen just learned
// something about, so it keeps another lease; one that only carries the same numbers does not.
func SetMetrics(pool *sql.DB, symbol string, m Metrics, now time.Time) error {
	r := repo.For(pool)
	before, err := r.Watchlist.State(symbol)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	tape, _ := json.Marshal(m.Tape)
	if err := r.Watchlist.SetMetrics(symbol, m.Fell, int64(m.Sessions), m.State, string(tape)); err != nil {
		return err
	}
	if before != "" && before != m.State {
		return r.Watchlist.SetLease(symbol, now.Add(Lease))
	}
	return nil
}

// MeasureMetrics is the fall from the year's high, how long ago it was, the state a row shows and
// the tape it draws.
func MeasureMetrics(closes []float64) Metrics {
	m := Metrics{State: "watching", Tape: closes}
	if len(closes) > tapePoints {
		m.Tape = closes[len(closes)-tapePoints:]
	}
	if len(closes) == 0 {
		return m
	}
	window := closes
	if len(window) > 252 {
		window = window[len(window)-252:]
	}
	high := 0.0
	at := len(window) - 1
	for i, c := range window {
		if c > high {
			high = c
			at = i
		}
	}
	last := closes[len(closes)-1]
	if high > 0 {
		m.Fell = (last/high - 1) * 100
		m.Sessions = len(window) - 1 - at
	}
	if r, ok := screen.Evaluate(closes); ok {
		m.Steady = r.Steady
		if r.Steady {
			m.State = "turning"
		}
	}
	if !m.Steady && m.Fell <= -10 {
		m.State = "falling"
	}
	return m
}

func leaseLabel(until string, now time.Time) string {
	at, err := time.Parse(time.RFC3339Nano, until)
	if err != nil {
		return "—"
	}
	left := at.Sub(now)
	if left <= 0 {
		return "expired"
	}
	if left < 24*time.Hour {
		hours := int(left.Hours())
		if hours < 1 {
			return "<1h"
		}
		return fmt.Sprintf("%dh", hours)
	}
	days := int(left.Hours() / 24)
	if days < 31 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dm", days/30)
}
