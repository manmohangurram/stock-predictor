// Package listing tracks the IPO stocks in their first week of trading: discovered from the
// exchange's IPO list and the symbol's first daily bar, priced live every minute, and offered to
// the short-term plan once they move at least ten rupees.
package listing

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/models"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

const (
	FreshDays     = 7
	MoveStep      = 10.0
	tapePoints    = 120
	discoverEvery = 2 * time.Minute
	discoverKey   = "listing_discover_at"
	candidateDays = 14
)

type Market interface {
	Bars(symbol string) ([]models.Bar, error)
	Intraday(symbol, interval, rangeStr string) ([]models.Bar, error)
}

type Row struct {
	Symbol    string    `json:"symbol"`
	Name      string    `json:"name"`
	BandLow   *float64  `json:"band_low"`
	BandHigh  *float64  `json:"band_high"`
	ListedOn  string    `json:"listed_on"`
	Open      float64   `json:"open_price"`
	Price     float64   `json:"price"`
	PriceAt   string    `json:"price_at"`
	Change    float64   `json:"change"`
	ChangePct float64   `json:"change_pct"`
	Days      int       `json:"days"`
	Tape      []float64 `json:"tape"`
	ATR       float64   `json:"-"`
}

type Result struct {
	Updated   int
	Triggered []string
}

// Sync prices every fresh listing from its one-minute bars and flags a row whose price is at least
// MoveStep above the price the app last looked at. It discovers new listings when the window is due.
func Sync(pool *sql.DB, m Market, now time.Time) (Result, error) {
	result := Result{}
	if m == nil {
		return result, nil
	}
	repos := repo.For(pool)
	today := schedule.ISTDay(now)
	start := windowStart(now)
	if _, err := repos.FreshListings.DeleteBefore(
		schedule.ISTDay(now.AddDate(0, 0, -(candidateDays + FreshDays)))); err != nil {
		return result, err
	}
	if due(repos, now) {
		if _, err := Discover(pool, m, now); err != nil {
			return result, err
		}
		if err := repos.Settings.Put(discoverKey, tstamp.From(now), now); err != nil {
			return result, err
		}
	}
	if !schedule.InStockWindow(now) {
		return result, nil
	}
	stored, err := repos.FreshListings.All()
	if err != nil {
		return result, err
	}
	for i := range stored {
		r := &stored[i]
		if r.ListedOn < start || r.ListedOn > today {
			continue
		}
		if bars, ierr := m.Intraday(r.Symbol, "1m", "1d"); ierr == nil && len(bars) > 0 {
			closes := make([]float64, 0, len(bars))
			for _, b := range bars {
				closes = append(closes, b.Close)
			}
			if len(closes) > tapePoints {
				closes = closes[len(closes)-tapePoints:]
			}
			price := closes[len(closes)-1]
			at := tstamp.From(now)
			if err := repos.FreshListings.SetPrice(r.Symbol, price, at, encodeTape(closes), at); err != nil {
				return result, err
			}
			r.Price = price
			result.Updated++
		}
		if r.TriggeredAt == nil && r.Price-r.LastLooked >= MoveStep {
			at := tstamp.From(now)
			if err := repos.FreshListings.SetTriggered(r.Symbol, at); err != nil {
				return result, err
			}
			triggered := at
			r.TriggeredAt = &triggered
		}
		if r.TriggeredAt != nil {
			result.Triggered = append(result.Triggered, r.Symbol)
		}
	}
	return result, nil
}

// Discover finds the listings among the recently closed IPOs: a symbol whose earliest daily bar is
// inside the fresh window is a stock that just started trading. An older listing is remembered as
// resolved so it is not asked again.
func Discover(pool *sql.DB, m Market, now time.Time) (int, error) {
	if m == nil {
		return 0, nil
	}
	repos := repo.For(pool)
	today := schedule.ISTDay(now)
	start := windowStart(now)
	since := schedule.ISTDay(now.AddDate(0, 0, -candidateDays))
	issues, err := repos.NSEIssues.ClosedSince(since, today)
	if err != nil {
		return 0, err
	}
	known, err := repos.FreshListings.All()
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, r := range known {
		seen[r.Symbol] = true
	}
	at := tstamp.From(now)
	added := 0
	for _, issue := range issues {
		symbol := models.ExchangeSymbol(models.NormalizeSymbol(issue.Symbol))
		if symbol == "" || seen[symbol] {
			continue
		}
		bars, berr := m.Bars(symbol)
		if berr != nil || len(bars) == 0 {
			continue
		}
		listed := dayOf(bars[0].Ts)
		if listed > today {
			continue
		}
		open := bars[0].Open
		if open <= 0 {
			open = bars[0].Close
		}
		price := bars[len(bars)-1].Close
		row := repo.FreshListing{
			Symbol: symbol, Name: issue.Name, BandLow: issue.PriceLow, BandHigh: issue.PriceHigh,
			ListedOn: listed, Open: open, Price: price, PriceAt: at, LastLooked: open,
			Tape: encodeTape([]float64{open}), UpdatedAt: at,
		}
		seen[symbol] = true
		inWindow := listed >= start
		if inWindow {
			id, err := ensureInstrument(repos, symbol, issue.Name)
			if err != nil {
				return added, err
			}
			if err := repos.Bars.Upsert(id, bars); err != nil {
				return added, err
			}
		}
		if err := repos.FreshListings.Insert(row); err != nil {
			return added, err
		}
		if inWindow {
			added++
		}
	}
	if added > 0 {
		slog.Info("fresh listings found", "count", added, "day", today)
	}
	return added, nil
}

func ensureInstrument(repos *repo.Repos, symbol, name string) (string, error) {
	id, err := repos.Instruments.IDBySymbolExact(symbol)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		name = symbol
	}
	return repos.Instruments.CreateStock(symbol, name)
}

// Fresh is every listing from the last FreshDays, newest listing first, as the Watching page shows it.
func Fresh(pool *sql.DB, now time.Time) ([]Row, error) {
	stored, err := repo.For(pool).FreshListings.All()
	if err != nil {
		return nil, err
	}
	today := schedule.ISTDay(now)
	start := windowStart(now)
	out := []Row{}
	for _, r := range stored {
		if r.ListedOn < start || r.ListedOn > today {
			continue
		}
		out = append(out, rowOf(r, today))
	}
	return out, nil
}

// Triggered is the rows that crossed MoveStep and still wait for the plan's answer.
func Triggered(pool *sql.DB, now time.Time) ([]Row, error) {
	stored, err := repo.For(pool).FreshListings.All()
	if err != nil {
		return nil, err
	}
	today := schedule.ISTDay(now)
	start := windowStart(now)
	out := []Row{}
	for _, r := range stored {
		if r.TriggeredAt == nil || r.ListedOn < start || r.ListedOn > today {
			continue
		}
		out = append(out, rowOf(r, today))
	}
	return out, nil
}

// ClearTriggers finishes the moves the plan just answered: the trigger closes and the price it
// looked at becomes the reference for the next ten-rupee step.
func ClearTriggers(pool *sql.DB, symbols []string, now time.Time) error {
	at := tstamp.From(now)
	for _, symbol := range symbols {
		if err := repo.For(pool).FreshListings.ClearTrigger(symbol, at); err != nil {
			return err
		}
	}
	return nil
}

// Active reports whether the loop has a reason to wake every minute: a fresh listing is being
// priced, or a recently closed IPO is waiting to list.
func Active(pool *sql.DB, now time.Time) bool {
	repos := repo.For(pool)
	today := schedule.ISTDay(now)
	if n, err := repos.FreshListings.CountBetween(windowStart(now), today); err == nil && n > 0 {
		return true
	}
	since := schedule.ISTDay(now.AddDate(0, 0, -candidateDays))
	issues, err := repos.NSEIssues.ClosedSince(since, today)
	if err != nil || len(issues) == 0 {
		return false
	}
	known, err := repos.FreshListings.All()
	if err != nil {
		return false
	}
	seen := map[string]bool{}
	for _, r := range known {
		seen[r.Symbol] = true
	}
	for _, issue := range issues {
		if !seen[models.ExchangeSymbol(models.NormalizeSymbol(issue.Symbol))] {
			return true
		}
	}
	return false
}

func rowOf(r repo.FreshListing, today string) Row {
	row := Row{
		Symbol: r.Symbol, Name: r.Name, BandLow: r.BandLow, BandHigh: r.BandHigh,
		ListedOn: r.ListedOn, Open: r.Open, Price: r.Price, PriceAt: r.PriceAt,
		Days: daysSince(r.ListedOn, today),
	}
	if r.Open > 0 {
		row.Change = r.Price - r.Open
		row.ChangePct = (r.Price/r.Open - 1) * 100
	}
	if r.Tape != "" {
		_ = json.Unmarshal([]byte(r.Tape), &row.Tape)
	}
	row.ATR = atrOf(row.Tape)
	return row
}

func atrOf(tape []float64) float64 {
	if len(tape) < 2 {
		return 0
	}
	sum := 0.0
	for i := 1; i < len(tape); i++ {
		sum += math.Abs(tape[i] - tape[i-1])
	}
	return sum / float64(len(tape)-1)
}

func due(repos *repo.Repos, now time.Time) bool {
	raw, err := repos.Settings.Get(discoverKey)
	if err != nil || raw == nil || strings.TrimSpace(*raw) == "" {
		return true
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*raw))
	if err != nil {
		return true
	}
	return now.Sub(at) >= discoverEvery
}

func windowStart(now time.Time) string {
	return schedule.ISTDay(now.AddDate(0, 0, -(FreshDays - 1)))
}

func daysSince(listed, today string) int {
	from, err1 := time.Parse("2006-01-02", listed)
	to, err2 := time.Parse("2006-01-02", today)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(to.Sub(from).Hours() / 24)
}

func dayOf(ts string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		if len(ts) >= 10 {
			return ts[:10]
		}
		return ts
	}
	return t.UTC().Add(330 * time.Minute).Format("2006-01-02")
}

func encodeTape(closes []float64) string {
	b, err := json.Marshal(closes)
	if err != nil {
		return ""
	}
	return string(b)
}
