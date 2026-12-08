// Package scan walks the benchmark universe a batch at a time and admits the names that have
// turned into the watchlist. The screen is arithmetic; a batch whose turns are unconvincing is
// admitted as-is, and a batch that needs a second opinion costs one model call.
package scan

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/screen"
	"stock-predictor/internal/tstamp"
	"stock-predictor/internal/watchlist"
)

// Twenty symbols every fifteen minutes: a name is looked at within the hour it matters, and the
// exchange is never asked for a hundred charts in one burst.
const Batch = 20

const Every = 15 * time.Minute

const (
	markerKey = "watch_scan_last"
	cursorKey = "watch_scan_cursor"
)

// Gate is the model seam: the transport to call and the knobs the call is checked against.
type Gate struct {
	Transport llm.Transport
	Runtime   rules.Runtime
}

type Report struct {
	Examined  int
	Admitted  int
	Updated   int
	Removed   int
	Suggested int
	Monitored int
	Passed    int
	Gated     bool
}

type candidate struct {
	symbol string
	name   string
	series []float64
	m      watchlist.Metrics
}

// Run scans the next batch. A source whose Closes is available pays one request for the whole
// batch; anything else falls back to one chart per symbol.
func Run(pool *sql.DB, source market.MarketSource, now time.Time, gate *Gate) (Report, error) {
	report := Report{}
	last, err := markerTime(pool, markerKey)
	if err != nil {
		return report, err
	}
	if !last.IsZero() && now.Sub(last) < Every {
		return report, nil
	}
	constituents, err := universe(source)
	if err != nil {
		return report, err
	}
	if len(constituents) == 0 {
		return report, nil
	}
	if len(constituents) <= 100 {
		slog.Warn("scan universe is nifty 100 only", "symbols", len(constituents))
	}
	start := readCursor(pool, len(constituents))
	end := start + Batch
	if end > len(constituents) {
		end = len(constituents)
	}
	batch := constituents[start:end]

	closes, batchErr := batchCloses(source, batch)

	var turning []candidate
	for _, c := range batch {
		report.Examined++
		active, err := isActive(pool, c.Symbol)
		if err != nil {
			return report, err
		}
		if active {
			// It was bought: the waiting room is over.
			n, err := pool.Exec("DELETE FROM watchlist WHERE symbol = ?", c.Symbol)
			if err != nil {
				return report, err
			}
			if removed, _ := n.RowsAffected(); removed > 0 {
				report.Removed++
			}
			continue
		}
		series := closes[c.Symbol]
		if len(series) < 2 {
			continue
		}
		m := watchlist.MeasureMetrics(series)
		watched, err := isWatched(pool, c.Symbol)
		if err != nil {
			return report, err
		}
		if watched {
			if err := watchlist.SetMetrics(pool, c.Symbol, m); err != nil {
				return report, err
			}
			report.Updated++
			continue
		}
		if !m.Steady {
			continue
		}
		turning = append(turning, candidate{symbol: c.Symbol, name: c.Name, series: series, m: m})
	}

	if len(turning) > 0 {
		verdicts, gated := verdictsFor(pool, gate, turning, now)
		report.Gated = gated
		for _, c := range turning {
			verdict := verdicts[c.symbol]
			switch verdict {
			case "pass":
				report.Passed++
				continue
			case "monitor":
				c.m.State = "watching"
				report.Monitored++
			default:
				c.m.State = "turning"
				report.Suggested++
			}
			if _, err := watchlist.AddWith(pool,
				watchlist.Input{Symbol: c.symbol, Name: c.name}, "model", now, &c.m); err != nil {
				return report, err
			}
			report.Admitted++
			storeBars(pool, source, c.symbol)
		}
	}

	if err := putSetting(pool, cursorKey, strconv.Itoa(nextCursor(start, end, len(constituents)))); err != nil {
		return report, err
	}
	if err := putSetting(pool, markerKey, tstamp.From(now)); err != nil {
		return report, err
	}
	slog.Info("watch scan", "examined", report.Examined, "admitted", report.Admitted,
		"updated", report.Updated, "removed", report.Removed, "suggested", report.Suggested,
		"monitored", report.Monitored, "passed", report.Passed, "gated", report.Gated)
	return report, batchErr
}

func universe(source market.MarketSource) ([]market.Constituent, error) {
	if s, ok := source.(interface {
		ScanUniverse() ([]market.Constituent, error)
	}); ok {
		return s.ScanUniverse()
	}
	return source.Constituents()
}

func batchCloses(source market.MarketSource, batch []market.Constituent) (map[string][]float64, error) {
	if b, ok := source.(interface {
		Closes([]string) (map[string][]float64, error)
	}); ok {
		symbols := make([]string, len(batch))
		for i, c := range batch {
			symbols[i] = c.Symbol
		}
		return b.Closes(symbols)
	}
	closes := map[string][]float64{}
	for _, c := range batch {
		bars, err := source.Bars(c.Symbol)
		if err != nil {
			continue
		}
		series := make([]float64, len(bars))
		for i, bar := range bars {
			series[i] = bar.Close
		}
		closes[c.Symbol] = series
	}
	return closes, nil
}

// verdictsFor asks the model for one verdict per turning name. Anything that stands between the
// call and a readable answer falls back to suggest, which is the deterministic admission.
func verdictsFor(pool *sql.DB, gate *Gate, turning []candidate, now time.Time) (map[string]string, bool) {
	fallback := map[string]string{}
	for _, c := range turning {
		fallback[c.symbol] = "suggest"
	}
	if gate == nil || gate.Transport == nil {
		return fallback, false
	}
	calls, err := llm.DailyChatCalls(pool)
	if err != nil || calls >= int64(gate.Runtime.DailyCap) {
		return fallback, false
	}
	model, err := rules.ModelConfigFor(pool)
	if err != nil || strings.TrimSpace(model.APIKey) == "" {
		return fallback, false
	}
	tpl, err := llm.Template("watch_v1")
	if err != nil {
		return fallback, false
	}
	prompt := strings.Replace(tpl, "{{table}}", verdictTable(turning), 1)
	trigger := fmt.Sprintf("watch scan: %d turning names looked at together", len(turning))
	reply, err := llm.Chat(pool, &model, gate.Transport, llm.ChatRequest{
		ConversationID: fmt.Sprintf("watch-%d", now.UnixMilli()),
		Round:          1,
		Prompt:         prompt,
		PromptTemplate: "watch_v1",
		PromptHash:     fmt.Sprintf("%x", sha256.Sum256([]byte(prompt))),
		Trigger:        &trigger,
		Purpose:        "watch scan",
	})
	if err != nil {
		return fallback, false
	}
	parsed, err := parseVerdicts(reply.Content)
	if err != nil {
		return fallback, false
	}
	out := map[string]string{}
	for _, c := range turning {
		verdict := lookupVerdict(parsed, c.symbol)
		if verdict == "" {
			verdict = "suggest"
		}
		out[c.symbol] = verdict
	}
	return out, true
}

func verdictTable(turning []candidate) string {
	var b strings.Builder
	b.WriteString("SYMBOL | NAME | CLOSE | 6M% | VOL% | DRAWDOWN% | SESSIONS\n")
	for _, c := range turning {
		close := c.series[len(c.series)-1]
		ret6m, vol, drawdown := 0.0, 0.0, -c.m.Fell
		if r, ok := screen.Evaluate(c.series); ok {
			ret6m = r.Ret6m * 100
			vol = r.VolPct
			drawdown = r.Drawdown * 100
		}
		fmt.Fprintf(&b, "%s | %s | %.2f | %.1f | %.1f | %.1f | %d\n",
			c.symbol, c.name, close, ret6m, vol, drawdown, c.m.Sessions)
	}
	return strings.TrimRight(b.String(), "\n")
}

func parseVerdicts(reply string) (map[string]string, error) {
	start := strings.Index(reply, "{")
	end := strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("no JSON object in reply")
	}
	var body struct {
		Verdicts []struct {
			Symbol  string `json:"symbol"`
			Verdict string `json:"verdict"`
		} `json:"verdicts"`
	}
	if err := json.Unmarshal([]byte(reply[start:end+1]), &body); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, v := range body.Verdicts {
		symbol := strings.ToUpper(strings.TrimSpace(v.Symbol))
		if symbol == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(v.Verdict)) {
		case "monitor":
			out[symbol] = "monitor"
		case "pass":
			out[symbol] = "pass"
		default:
			out[symbol] = "suggest"
		}
	}
	return out, nil
}

func lookupVerdict(verdicts map[string]string, symbol string) string {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if v, ok := verdicts[sym]; ok {
		return v
	}
	if bare := strings.TrimSuffix(sym, ".NS"); bare != sym {
		if v, ok := verdicts[bare]; ok {
			return v
		}
	}
	return ""
}

func storeBars(pool *sql.DB, source market.MarketSource, symbol string) {
	// The overview page and the chart read stored bars; fetch the real series once for the few
	// names that mattered, rather than a synthetic one for every row.
	if instrumentID, err := instrumentIDOf(pool, symbol); err == nil {
		if bars, err := source.Bars(symbol); err == nil {
			if err := repo.NewBars(pool).Upsert(instrumentID, bars); err != nil {
				slog.Debug("watch bars not stored", "symbol", symbol, "error", err)
			}
		}
	}
}

func instrumentIDOf(pool *sql.DB, symbol string) (string, error) {
	var id string
	err := pool.QueryRow("SELECT id FROM instruments WHERE symbol = ?", symbol).Scan(&id)
	return id, err
}

func isWatched(pool *sql.DB, symbol string) (bool, error) {
	var id string
	err := pool.QueryRow("SELECT id FROM watchlist WHERE symbol = ?", symbol).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func isActive(pool *sql.DB, symbol string) (bool, error) {
	var active int64
	var archived sql.NullString
	err := pool.QueryRow("SELECT active, archived_at FROM instruments WHERE symbol = ?", symbol).
		Scan(&active, &archived)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return active == 1 && !archived.Valid, nil
}

func markerTime(pool *sql.DB, key string) (time.Time, error) {
	var v string
	err := pool.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, v)
}

func readCursor(pool *sql.DB, n int) int {
	var v string
	if err := pool.QueryRow("SELECT value FROM settings WHERE key = ?", cursorKey).Scan(&v); err != nil {
		return 0
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 || i >= n {
		return 0
	}
	return i
}

func nextCursor(start, end, n int) int {
	if end >= n {
		return 0
	}
	return end
}

func putSetting(pool *sql.DB, key, value string) error {
	_, err := pool.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, tstamp.Now(),
	)
	return err
}
