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
)

// How long a name nobody acts on is kept.
const Lease = 6 * 30 * 24 * time.Hour

// The sessions a row's tape draws.
const tapePoints = 60

var (
	ErrWatched = errors.New("already watching this name")
	ErrActive  = errors.New("this name is in the book")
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

// Input is what a search result gives the page: a symbol, and the name and class Yahoo answered.
type Input struct {
	Symbol string
	Name   string
	Class  string
}

// Add refuses a name that is an active instrument and names already watched. An archived instrument
// and a symbol nobody holds are both allowed. A symbol with no instrument gets an inactive one so
// its bars, chart and overview page exist without it entering the ledger.
func Add(pool *sql.DB, in Input, by string, now time.Time) (Row, error) {
	return AddWith(pool, in, by, now, nil)
}

// AddWith is Add with the numbers a scan already computed.
func AddWith(pool *sql.DB, in Input, by string, now time.Time, m *Metrics) (Row, error) {
	symbol := models.NormalizeSymbol(in.Symbol)
	if symbol == "" {
		return Row{}, fmt.Errorf("symbol is required")
	}
	if by != "model" {
		by = "user"
	}
	var id string
	var active int64
	var archived sql.NullString
	state, err := repo.NewInstruments(pool).StateBySymbol(symbol)
	id, active, archived = state.ID, state.Active, state.Archived
	switch {
	case err == nil && active == 1 && !archived.Valid:
		return Row{}, ErrActive
	case err == sql.ErrNoRows:
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = symbol
		}
		class := in.Class
		if class == "" {
			class = string(models.ClassStock)
		}
		id = ids.New()
		if err := repo.NewInstruments(pool).CreateInactive(id, symbol, class, name); err != nil {
			return Row{}, err
		}
	case err != nil:
		return Row{}, err
	}

	if _, err := repo.NewWatchlist(pool).IDBySymbol(symbol); err == nil {
		return Row{}, ErrWatched
	} else if err != sql.ErrNoRows {
		return Row{}, err
	}
	name, class, err := repo.NewInstruments(pool).NameAndClass(symbol)
	if err != nil {
		return Row{}, err
	}
	rowID := ids.New()
	if err := repo.NewWatchlist(pool).Insert(rowID, symbol, name, class, by, now, now.Add(Lease)); err != nil {
		return Row{}, err
	}
	if m != nil {
		if err := SetMetrics(pool, symbol, *m); err != nil {
			return Row{}, err
		}
	} else if err := RefreshMetrics(pool, symbol); err != nil {
		return Row{}, err
	}
	rows, err := List(pool)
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

// Remove forgets a watched name. The inactive instrument stays: it is the price cache, not the row.
func Remove(pool *sql.DB, id string) error {
	n, err := repo.NewWatchlist(pool).RemoveID(id)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no watched name with that id")
	}
	return nil
}

// List reads every watched row, newest first, with the tape decoded.
func List(pool *sql.DB) ([]Row, error) {
	stored, err := repo.NewWatchlist(pool).List()
	if err != nil {
		return nil, err
	}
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
		row.Lease = leaseLabel(r.LeaseUntil)
		out = append(out, row)
	}
	return out, nil
}

// RefreshMetrics recomputes a row's fall, sessions, tape and state from the stored bars. A name
// without bars keeps whatever it had.
func RefreshMetrics(pool *sql.DB, symbol string) error {
	id, err := repo.NewInstruments(pool).IDBySymbolExact(symbol)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	bars, err := repo.NewBars(pool).ChartSeries(id, "daily", 400)
	if err != nil || len(bars) < 2 {
		return nil
	}
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	return SetMetrics(pool, symbol, MeasureMetrics(closes))
}

// SetMetrics writes a row's numbers.
func SetMetrics(pool *sql.DB, symbol string, m Metrics) error {
	tape, _ := json.Marshal(m.Tape)
	return repo.NewWatchlist(pool).SetMetrics(symbol, m.Fell, int64(m.Sessions), m.State, string(tape))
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

func leaseLabel(until string) string {
	at, err := time.Parse(time.RFC3339Nano, until)
	if err != nil {
		return "—"
	}
	days := int(time.Until(at).Hours() / 24)
	if days <= 0 {
		return "expired"
	}
	if days < 31 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dm", days/30)
}
