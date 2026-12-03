// Package benchmark is the long-term book's candidate list: the Nifty 100, ranked by their last
// five sessions.
//
// NSE refuses equity-stockIndices to a non-browser client, so the index cannot be asked for its
// own performance. What is available is the constituent CSV and one daily chart per symbol — a
// hundred requests once an IST day, kept in plan_candidates so a retry costs nothing.
package benchmark

import (
	"database/sql"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"stock-predictor/internal/market"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

// The sessions the ranking is measured over. Five is a week of Indian trading, long enough that
// a single gap-up cannot carry a name into the list on its own.
const Sessions = 5

// How many names the plan is offered.
const Top = 10

// How many names that are barely moving are offered beside the movers.
const Steady = 5

// Within this much of the 200-day average is "not moving".
const SteadyBand = 0.03

type Pick struct {
	Symbol string
	Name   string
	Close  float64
	Ret5   float64
	DMA50  *float64
	DMA200 *float64
	Slice  string
}

// The one line the plan prompt reads. The averages are what the prompt's "confirmed trend"
// test needs; a series too short to have them is offered without them rather than with a zero.
func (p Pick) Line(currency string) string {
	line := fmt.Sprintf("%s %s at %.2f %s, %+.2f%% over %d sessions",
		p.Symbol, p.Name, p.Close, currency, p.Ret5*100.0, Sessions)
	if p.DMA50 != nil && *p.DMA50 > 0 && p.DMA200 != nil && *p.DMA200 > 0 {
		return line + fmt.Sprintf(", %+.1f%% against its 50-day and %+.1f%% against its 200-day",
			(p.Close-*p.DMA50) / *p.DMA50 * 100, (p.Close-*p.DMA200) / *p.DMA200 * 100)
	}
	if p.DMA200 != nil && *p.DMA200 > 0 {
		return line + fmt.Sprintf(", %+.1f%% against its 200-day",
			(p.Close-*p.DMA200) / *p.DMA200 * 100)
	}
	return line
}

// The same line at ask time, with the quote the order would actually deal at.
func (p Pick) LineAt(price, atr float64, at time.Time, currency string) string {
	ist := at.UTC().In(time.FixedZone("IST", 330*60))
	line := fmt.Sprintf("%s %s — now %.2f %s at %s", p.Symbol, p.Name, price, currency, ist.Format("15:04"))
	if atr > 0 && price > 0 {
		line += fmt.Sprintf(", ATR %.2f (%.1f%%)", atr, atr/price*100)
	} else {
		line += ", no live quote"
	}
	line += fmt.Sprintf(", %+.2f%% over %d sessions", p.Ret5*100, Sessions)
	if p.DMA50 != nil && *p.DMA50 > 0 && p.DMA200 != nil && *p.DMA200 > 0 {
		return line + fmt.Sprintf(", %+.1f%% against its 50-day and %+.1f%% against its 200-day",
			(price-*p.DMA50) / *p.DMA50 * 100, (price-*p.DMA200) / *p.DMA200 * 100)
	}
	if p.DMA200 != nil && *p.DMA200 > 0 {
		return line + fmt.Sprintf(", %+.1f%% against its 200-day",
			(price-*p.DMA200) / *p.DMA200 * 100)
	}
	return line
}

// Company Name,Industry,Symbol,Series,ISIN Code — the symbol is bare (ABB), Yahoo wants .NS.
func ParseConstituents(csv string) []market.Constituent {
	out := []market.Constituent{}
	lines := strings.Split(csv, "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		cells := strings.Split(line, ",")
		if len(cells) < 3 {
			continue
		}
		name := strings.TrimSpace(cells[0])
		symbol := strings.TrimSpace(cells[2])
		if symbol == "" || strings.EqualFold(symbol, "symbol") {
			continue
		}
		out = append(out, market.Constituent{Symbol: symbol + ".NS", Name: name})
	}
	return out
}

// Return over the last sessions closes, or false when there is not enough history. A name with
// four closes is not ranked on three of them and called a trend.
func ReturnOver(closes []float64, sessions int) (float64, bool) {
	if len(closes) <= sessions {
		return 0, false
	}
	last := closes[len(closes)-1]
	window := closes[len(closes)-1-sessions:]
	if isNaN(last) || isInf(last) {
		return 0, false
	}
	for _, c := range window {
		if isNaN(c) || isInf(c) || c <= 0 {
			return 0, false
		}
	}
	return last/window[0] - 1.0, true
}

// Fetch the closes and compute the return. A symbol whose chart fails is skipped, not fatal: one
// suspended name must not cost the whole day's list.
func Measure(m market.MarketSource, symbol, name string) (Pick, bool) {
	bars, err := m.Bars(symbol)
	if err != nil || len(bars) == 0 {
		return Pick{}, false
	}
	closes := make([]float64, len(bars))
	for i, b := range bars {
		closes[i] = b.Close
	}
	return pickFrom(symbol, name, closes)
}

// The mean of the last n closes, or false when the series does not reach that far.
func average(closes []float64, n int) (float64, bool) {
	if n <= 0 || len(closes) < n {
		return 0, false
	}
	sum := 0.0
	for _, c := range closes[len(closes)-n:] {
		if isNaN(c) || isInf(c) || c <= 0 {
			return 0, false
		}
		sum += c
	}
	return sum / float64(n), true
}

// One pick from a series: the five-session return and the two averages. Both averages come from
// closes already in hand, so they cost no extra request.
func pickFrom(symbol, name string, closes []float64) (Pick, bool) {
	ret, ok := ReturnOver(closes, Sessions)
	if !ok {
		return Pick{}, false
	}
	p := Pick{Symbol: symbol, Name: name, Close: closes[len(closes)-1], Ret5: ret}
	if v, ok := average(closes, 50); ok {
		p.DMA50 = &v
	}
	if v, ok := average(closes, 200); ok {
		p.DMA200 = &v
	}
	return p, true
}

// The names that are not extended: above the 50-day and within a few percent of the 200-day,
// closest to the line first. The long-term prompt demands a confirmed trend and refuses a vertical
// run, so a list made only of the week's movers leaves it nothing it is allowed to buy.
func SteadyList(measured []Pick, exclude map[string]bool, n int) []Pick {
	out := []Pick{}
	for _, p := range measured {
		if exclude[p.Symbol] || p.DMA50 == nil || p.DMA200 == nil || *p.DMA200 <= 0 {
			continue
		}
		if p.Close <= *p.DMA50 {
			continue
		}
		if gapFrom(p.Close, *p.DMA200) <= SteadyBand {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return gapFrom(out[i].Close, *out[i].DMA200) < gapFrom(out[j].Close, *out[j].DMA200)
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func gapFrom(price, level float64) float64 {
	if level <= 0 {
		return 1
	}
	d := (price - level) / level
	if d < 0 {
		return -d
	}
	return d
}

// Positive first, then ranked, then cut to top.
func Rank(picks []Pick, top int) []Pick {
	kept := []Pick{}
	for _, p := range picks {
		if p.Ret5 > 0 && p.Close > 0 {
			kept = append(kept, p)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Ret5 > kept[j].Ret5 })
	if len(kept) > top {
		kept = kept[:top]
	}
	return kept
}

// Today's list: from the table if it was built, otherwise built and stored.
//
// A pass where every symbol failed is not "the market fell": it is a data outage, and the day is
// retried rather than recorded as an empty list.
func DailyList(pool *sql.DB, m market.MarketSource, now time.Time) ([]Pick, error) {
	day := schedule.ISTDay(now)
	stored, err := load(pool, day)
	if err != nil {
		return nil, err
	}
	if len(stored) > 0 {
		slog.Debug("benchmark list from cache", "day", day, "picks", len(stored))
		return stored, nil
	}
	// The list was built today and legitimately came back empty; asking the exchange again
	// cannot improve on that.
	if marker := getMarker(pool); marker == day {
		slog.Debug("benchmark list already built today and empty", "day", day)
		return []Pick{}, nil
	}

	measured := []Pick{}
	constituents, err := m.Constituents()
	if err != nil {
		slog.Warn("nifty 100 constituents unavailable", "error", err)
		return nil, err
	}
	slog.Info("benchmark sweep starting", "constituents", len(constituents), "day", day)
	started := time.Now()
	if len(constituents) == 0 {
		return nil, fmt.Errorf("the benchmark list was empty — the exchange returned no constituents")
	}
	if batch, ok := m.(interface {
		Closes([]string) (map[string][]float64, error)
	}); ok {
		symbols := make([]string, len(constituents))
		for i, c := range constituents {
			symbols[i] = c.Symbol
		}
		closes, err := batch.Closes(symbols)
		if err != nil {
			return nil, err
		}
		for _, c := range constituents {
			if p, ok := pickFrom(c.Symbol, c.Name, closes[c.Symbol]); ok {
				measured = append(measured, p)
			}
		}
	} else {
		for i, c := range constituents {
			if i > 0 {
				// A hundred back-to-back charts is a burst; a small pause keeps the exchange from
				// treating the sweep as abuse.
				time.Sleep(120 * time.Millisecond)
			}
			if p, ok := Measure(m, c.Symbol, c.Name); ok {
				measured = append(measured, p)
			}
		}
	}
	if len(measured) == 0 {
		slog.Warn("benchmark sweep measured nothing", "constituents", len(constituents),
			"took", time.Since(started).Round(time.Millisecond))
		return nil, fmt.Errorf("no price history for any of the %d constituents — the price source is throttling or unavailable", len(constituents))
	}
	picks := Rank(measured, Top)
	taken := map[string]bool{}
	for i := range picks {
		picks[i].Slice = "momentum"
		taken[picks[i].Symbol] = true
	}
	for _, p := range SteadyList(measured, taken, Steady) {
		p.Slice = "steady"
		picks = append(picks, p)
	}
	for _, p := range picks {
		if err := store(pool, day, p, now); err != nil {
			return nil, err
		}
	}
	// Set even when empty: an empty day is an answer, and a retry must not pay for it again.
	if err := setMarker(pool, day, now); err != nil {
		return nil, err
	}
	slog.Info("benchmark list built", "day", day, "measured", len(measured), "picks", len(picks),
		"took", time.Since(started).Round(time.Millisecond))
	return picks, nil
}

func getMarker(pool *sql.DB) string {
	var v string
	if err := pool.QueryRow("SELECT value FROM settings WHERE key = 'plan_candidates_last'").Scan(&v); err != nil {
		return ""
	}
	return v
}

func load(pool *sql.DB, day string) ([]Pick, error) {
	rows, err := pool.Query(
		"SELECT symbol, name, close, ret5, dma50, dma200, slice FROM plan_candidates WHERE day = ? ORDER BY slice, ret5 DESC", day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pick{}
	for rows.Next() {
		var p Pick
		var dma50, dma200 sql.NullFloat64
		if err := rows.Scan(&p.Symbol, &p.Name, &p.Close, &p.Ret5, &dma50, &dma200, &p.Slice); err != nil {
			return nil, err
		}
		if dma50.Valid {
			p.DMA50 = &dma50.Float64
		}
		if dma200.Valid {
			p.DMA200 = &dma200.Float64
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func store(pool *sql.DB, day string, p Pick, now time.Time) error {
	_, err := pool.Exec(
		`INSERT INTO plan_candidates (day, symbol, name, close, ret5, dma50, dma200, slice, added_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(day, symbol) DO NOTHING`,
		day, p.Symbol, p.Name, p.Close, p.Ret5, p.DMA50, p.DMA200, sliceOf(p), tstamp.From(now),
	)
	return err
}

func sliceOf(p Pick) string {
	if p.Slice == "" {
		return "momentum"
	}
	return p.Slice
}

func setMarker(pool *sql.DB, day string, now time.Time) error {
	_, err := pool.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES ('plan_candidates_last', ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		day, tstamp.From(now),
	)
	return err
}

func isNaN(v float64) bool { return v != v }
func isInf(v float64) bool {
	return v > 1.7976931348623157e308 || v < -1.7976931348623157e308
}
