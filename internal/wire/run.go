package wire

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/llm/provider"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

// Deps is everything one run needs; the loop or the API supplies it.
type Deps struct {
	Pool      *sql.DB
	Runtime   rules.Runtime
	Transport llm.Transport
	Model     provider.ModelConfig
	Now       time.Time
	Window    time.Duration
}

const (
	maxHeadlines = 50
	maxArticles  = 5
)

// A Google News RSS item links to Google's own splash page, not to the publisher: it is an opaque
// id that only a browser resolves, so there is no body to fetch. The headline is all there is.
const unfetchableBody = "(the publisher's page could not be opened; judge this on the headline alone)"

func googleRedirect(url string) bool {
	return strings.Contains(url, "news.google.com/")
}

// Run does one read of the wire and stores it. A day with nothing material costs one call.
func Run(d *Deps) (Read, error) {
	now := d.Now
	repos := repo.For(d.Pool)
	held, watched, portfolio, err := bookLines(repos)
	if err != nil {
		return Read{}, err
	}
	heads, err := Headlines(d.Pool, now.Add(-d.Window), held, watched)
	if err != nil {
		return Read{}, err
	}
	day := schedule.ISTDay(now)
	if len(heads) == 0 {
		read := Read{Day: day, Risk: "calm", Headlines: 0, Articles: 0,
			Summary:   fmt.Sprintf("Wire read for %s (calm):\n- nothing else touches the book today", day),
			ItemsJSON: "[]"}
		return SaveRead(d.Pool, read, now)
	}
	keep, err := triage(d, heads, portfolio, watched)
	if err != nil {
		return Read{}, err
	}
	if len(keep) == 0 {
		read := Read{Day: day, Risk: "calm", Headlines: len(heads),
			Summary:   fmt.Sprintf("Wire read for %s (calm):\n- nothing else touches the book today", day),
			ItemsJSON: "[]", Model: d.Model.Model}
		return SaveRead(d.Pool, read, now)
	}

	allowed := map[string]bool{}
	for _, s := range held {
		allowed[s] = true
	}
	for _, s := range watched {
		allowed[s] = true
	}
	var items []Item
	var watches []Watch
	lines := []string{}
	risk := "calm"
	articles := 0
	for _, k := range keep {
		if k.Ref < 1 || k.Ref > len(heads) {
			continue
		}
		h := heads[k.Ref-1]
		body := unfetchableBody
		if !googleRedirect(h.URL) {
			fetched, ferr := llm.FetchPage(d.Pool, d.Model.BaseURL, d.Transport, h.URL)
			if ferr != nil {
				slog.Warn("wire fetch failed", "url", h.URL, "error", ferr)
				continue
			}
			body = fetched
		}
		articles++
		result, rerr := readArticle(d, h, body, portfolio, allowed)
		if rerr != nil {
			slog.Warn("wire read failed", "url", h.URL, "error", rerr)
			continue
		}
		kept := result.Items[:0]
		for _, it := range result.Items {
			if allowed[normalize(it.Symbol)] {
				kept = append(kept, it)
			}
		}
		result.Items = kept
		items = mergeItems(items, result.Items)
		for _, w := range result.ShouldWatch {
			w.Symbol = normalize(w.Symbol)
			if allowed[w.Symbol] {
				continue
			}
			var idx int
			watches, idx = mergeWatch(watches, w)
			watches[idx].HeadlineID = h.ID
		}
		if len(result.Items) > 0 {
			lines = append(lines, summaryLine(result))
		}
		risk = maxRisk(risk, result.Risk)
	}
	summary := fmt.Sprintf("Wire read for %s (%s):", day, risk)
	if len(lines) == 0 {
		summary += "\n- nothing else touches the book today"
	} else {
		summary += "\n" + strings.Join(lines, "\n") + "\n- nothing else touches the book today"
	}
	itemsJSON, _ := json.Marshal(items)
	read, err := SaveRead(d.Pool, Read{
		Day: day, Risk: risk, Summary: summary, ItemsJSON: string(itemsJSON),
		Headlines: len(heads), Articles: articles, Model: d.Model.Model,
	}, now)
	if err != nil {
		return Read{}, err
	}
	for _, w := range watches {
		name := instrumentName(repos, w.Symbol)
		if w.Confidence == "medium" || w.Confidence == "high" {
			if err := AddWatch(d.Pool, w.Symbol, name, w.Note, now); err != nil {
				slog.Warn("wire watch add failed", "symbol", w.Symbol, "error", err)
			}
			continue
		}
		if err := AddSuggestion(d.Pool, Suggestion{
			Symbol: w.Symbol, Name: name, Reason: w.Note, Confidence: w.Confidence,
			HeadlineID: w.HeadlineID, ReadID: read.ID,
		}, now); err != nil {
			slog.Warn("wire suggestion failed", "symbol", w.Symbol, "error", err)
		}
	}
	return read, nil
}

// Headlines is the seven-day wire, held and watched names first, deduped by title, capped at 50.
func Headlines(pool *sql.DB, since time.Time, held, watched []string) ([]Headline, error) {
	repos := repo.For(pool)
	all, err := repos.News.Since(since)
	if err != nil {
		return nil, err
	}
	linked, err := repos.News.LinkedIDs(since, append(append([]string{}, held...), watched...))
	if err != nil {
		linked = map[string]bool{}
	}
	var hot, rest []Headline
	seen := map[string]bool{}
	for _, h := range all {
		key := strings.ToLower(strings.TrimSpace(h.Title))
		if seen[key] {
			continue
		}
		seen[key] = true
		shadow := Headline{ID: h.ID, Title: h.Title, Publisher: h.Publisher,
			PublishedAt: h.PublishedAt, URL: h.URL}
		if linked[h.ID] {
			hot = append(hot, shadow)
		} else {
			rest = append(rest, shadow)
		}
	}
	out := append(hot, rest...)
	if len(out) > maxHeadlines {
		out = out[:maxHeadlines]
	}
	return out, nil
}

func triage(d *Deps, heads []Headline, portfolio string, watched []string) ([]Keep, error) {
	var b strings.Builder
	for i, h := range heads {
		fmt.Fprintf(&b, "[%d] %s — %s, %s\n", i+1, h.Title, orDefault(h.Publisher, "—"), dayOf(h.PublishedAt))
	}
	text, err := render("wire_triage_v1", map[string]string{
		"headlines": b.String(),
		"portfolio": portfolio,
		"watchlist": strings.Join(watched, ", "),
		"now":       llm.ClockLine(d.Now),
	})
	if err != nil {
		return nil, err
	}
	reply, err := llm.Chat(d.Pool, &d.Model, d.Transport, llm.ChatRequest{
		ConversationID: fmt.Sprintf("wire-triage-%d", d.Now.UnixMilli()),
		Prompt:         text,
		PromptTemplate: "wire_triage_v1",
		PromptHash:     templateHash("wire_triage_v1"),
		Purpose:        "wire triage",
	})
	if err != nil {
		return nil, err
	}
	var v struct {
		Keep []Keep `json:"keep"`
	}
	if err := json.Unmarshal([]byte(jsonBlock(reply.Content)), &v); err != nil {
		return nil, fmt.Errorf("wire triage: %w", err)
	}
	if len(v.Keep) > maxArticles {
		v.Keep = v.Keep[:maxArticles]
	}
	return v.Keep, nil
}

func readArticle(d *Deps, h Headline, body, portfolio string, allowed map[string]bool) (ReadResult, error) {
	symbols := make([]string, 0, len(allowed))
	for s := range allowed {
		symbols = append(symbols, s)
	}
	text, err := render("wire_read_v1", map[string]string{
		"headline":  h.Title,
		"publisher": h.Publisher,
		"date":      h.PublishedAt,
		"body":      truncate(body, 12000),
		"portfolio": portfolio,
		"symbols":   strings.Join(symbols, ", "),
		"now":       llm.ClockLine(d.Now),
	})
	if err != nil {
		return ReadResult{}, err
	}
	reply, err := llm.Chat(d.Pool, &d.Model, d.Transport, llm.ChatRequest{
		ConversationID: fmt.Sprintf("wire-read-%d", d.Now.UnixMilli()),
		Prompt:         text,
		PromptTemplate: "wire_read_v1",
		PromptHash:     templateHash("wire_read_v1"),
		Purpose:        "wire read",
	})
	if err != nil {
		return ReadResult{}, err
	}
	var r ReadResult
	if err := json.Unmarshal([]byte(jsonBlock(reply.Content)), &r); err != nil {
		return ReadResult{}, fmt.Errorf("wire read: %w", err)
	}
	return r, nil
}

func bookLines(repos *repo.Repos) (held, watched []string, portfolio string, err error) {
	open, err := repos.Positions.Open()
	if err != nil {
		return nil, nil, "", err
	}
	var total float64
	type row struct {
		symbol, name string
		qty, avg     float64
		id           string
	}
	var rs []row
	for _, h := range open {
		held = append(held, h.Symbol)
		rs = append(rs, row{symbol: h.Symbol, name: h.Name, qty: h.Qty, avg: h.AvgCost, id: h.InstrumentID})
		total += h.Qty * h.AvgCost
	}
	watched, _ = repos.Watchlist.Symbols()
	var b strings.Builder
	if len(rs) == 0 {
		b.WriteString("book is empty\n")
	} else {
		for _, r := range rs {
			last, ok := lastClose(repos, r.id)
			if !ok {
				last = r.avg
			}
			value := r.qty * last
			weight := 0.0
			if total > 0 {
				weight = r.qty * r.avg / total * 100
			}
			fmt.Fprintf(&b, "%s %s: %.0f @ %.2f, last %.2f, value %.0f, unrealised %+.0f, %.1f%% of book, ATR %.1f%%\n",
				r.symbol, r.name, r.qty, r.avg, last, value,
				value-r.qty*r.avg, weight, atrPct(repos, r.id))
		}
	}
	if len(watched) > 0 {
		fmt.Fprintf(&b, "watching: %s\n", strings.Join(watched, ", "))
	}
	return held, watched, b.String(), nil
}

func summaryLine(r ReadResult) string {
	moves := []string{}
	lo, hi := 0, 0
	for _, it := range r.Items {
		moves = append(moves, fmt.Sprintf("%s %s", it.Symbol, it.Direction))
		if it.EffectSessions <= 0 {
			continue
		}
		if lo == 0 || it.EffectSessions < lo {
			lo = it.EffectSessions
		}
		if it.EffectSessions > hi {
			hi = it.EffectSessions
		}
	}
	if lo == 0 {
		lo, hi = 1, 1
	}
	where := orDefault(r.Disrupted, "the read")
	return fmt.Sprintf("- %s: %s — %d to %d sessions; %s", where,
		strings.Join(moves, ", "), lo, hi, orDefault(r.EventClass, "event"))
}

func mergeItems(dst, add []Item) []Item {
	at := map[string]int{}
	for i, it := range dst {
		at[it.Symbol] = i
	}
	for _, it := range add {
		if i, ok := at[it.Symbol]; ok {
			if abs(it.MovePct) > abs(dst[i].MovePct) {
				dst[i] = it
			}
			continue
		}
		at[it.Symbol] = len(dst)
		dst = append(dst, it)
	}
	return dst
}

func mergeWatch(dst []Watch, w Watch) ([]Watch, int) {
	for i := range dst {
		if dst[i].Symbol == w.Symbol {
			if rank(w.Confidence) > rank(dst[i].Confidence) {
				dst[i] = w
			}
			return dst, i
		}
	}
	return append(dst, w), len(dst)
}

func maxRisk(a, b string) string {
	if rankRisk(b) > rankRisk(a) {
		return b
	}
	return a
}

func rankRisk(s string) int {
	switch s {
	case "severe":
		return 4
	case "elevated":
		return 3
	case "watch":
		return 2
	}
	return 1
}

func rank(conf string) int {
	switch conf {
	case "high":
		return 3
	case "medium":
		return 2
	}
	return 1
}

func instrumentName(repos *repo.Repos, symbol string) string {
	if name, ok := repos.Instruments.NameBySymbol(symbol); ok {
		return name
	}
	return symbol
}

func lastClose(repos *repo.Repos, instrumentID string) (float64, bool) {
	return repos.Bars.Latest(instrumentID)
}

func atrPct(repos *repo.Repos, instrumentID string) float64 {
	bars, err := repos.Bars.LastN(instrumentID, 15)
	if err != nil {
		return 0
	}
	var sum, closes float64
	n := 0
	for _, b := range bars {
		sum += b.High - b.Low
		closes += b.Close
		n++
	}
	if n == 0 || closes == 0 {
		return 0
	}
	return (sum / float64(n)) / (closes / float64(n)) * 100
}

func render(name string, vars map[string]string) (string, error) {
	t, err := llm.Template(name)
	if err != nil {
		return "", err
	}
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "{{"+k+"}}", v)
	}
	return strings.NewReplacer(pairs...).Replace(t), nil
}

func templateHash(name string) string {
	h, _ := llm.TemplateHash(name)
	return h
}

func jsonBlock(s string) string {
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return s
	}
	return s[start : end+1]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func normalize(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func orDefaultFloat(v float64, fallback float64) float64 {
	if v == 0 {
		return fallback
	}
	return v
}

func dayOf(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func tstampSince(t time.Time) string {
	return tstamp.From(t)
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
