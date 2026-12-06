// Command scenario renders one prompt per scenario in a JSON file, asks the model, and writes the
// answers beside what actually happened. It is a manual local tool: no database, and the model call
// is real. Use -dry to render the prompts without spending a call.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"stock-predictor/internal/config"
	"stock-predictor/internal/httpx"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/llm/provider"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/tape"
)

type file struct {
	Scenarios []scenario `json:"scenarios"`
}

type indicators struct {
	SMA50  float64 `json:"sma50"`
	SMA200 float64 `json:"sma200"`
	RSI14  float64 `json:"rsi14"`
	ATR14  float64 `json:"atr14"`
	Low52  float64 `json:"low52"`
	High52 float64 `json:"high52"`
}

type headline struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Publisher   string `json:"publisher"`
	PublishedAt string `json:"published_at"`
	URL         string `json:"url"`
}

type expect struct {
	Action      string   `json:"action"`
	MustMention []string `json:"must_mention"`
	MustNot     []string `json:"must_not"`
}

type scenario struct {
	Name           string     `json:"name"`
	Prompt         string     `json:"prompt"`
	Fetch          string     `json:"fetch"`
	Company        string     `json:"company"`
	NewsDays       int        `json:"news_days"`
	NewsWindow     int        `json:"news_window_days"`
	Symbol         string     `json:"symbol"`
	Date           string     `json:"date"`
	Class          string     `json:"class"`
	Currency       string     `json:"currency"`
	LastClose      float64    `json:"last_close"`
	Cash           float64    `json:"cash"`
	Indicators     indicators `json:"indicators"`
	TargetProfit   *float64   `json:"target_profit_pct"`
	DailySummary   string     `json:"daily_summary"`
	MarketContext  string     `json:"market_context"`
	PriceWindow    string     `json:"price_window"`
	PriceHistory   string     `json:"price_history"`
	HistoryCaption string     `json:"history_caption"`
	Features       string     `json:"features"`
	Fundamentals   string     `json:"fundamentals"`
	ShortContext   string     `json:"short_context"`
	Positions      string     `json:"positions"`
	RecentTrades   string     `json:"recent_trades"`
	LastDecision   string     `json:"last_decision"`
	Headlines      []headline `json:"headlines"`
	Realised       string     `json:"realised"`
	Expect         expect     `json:"expect"`
}

type result struct {
	Name      string   `json:"name"`
	Symbol    string   `json:"symbol"`
	Date      string   `json:"date"`
	Prompt    string   `json:"prompt"`
	Answer    string   `json:"answer"`
	Realised  string   `json:"realised"`
	Pass      bool     `json:"pass"`
	Missing   []string `json:"missing"`
	Forbidden []string `json:"forbidden"`
	Error     string   `json:"error,omitempty"`
}

func main() {
	in := flag.String("file", "cmd/scenario/scenarios.json", "scenario file")
	out := flag.String("out", "Temp/scenario-results.json", "where the answers are written")
	dry := flag.Bool("dry", false, "render only; do not call the model")
	flag.Parse()
	config.LoadDotenv()

	raw, err := os.ReadFile(*in)
	if err != nil {
		fatal(err)
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		fatal(err)
	}
	if len(f.Scenarios) == 0 {
		fatal(fmt.Errorf("no scenarios in %s", *in))
	}

	var transport llm.Transport
	var model provider.ModelConfig
	if !*dry {
		model, transport, err = modelFor()
		if err != nil {
			fatal(err)
		}
	}

	results := []result{}
	for _, s := range f.Scenarios {
		r := run(s, transport, model, *dry)
		results = append(results, r)
		mark := "ok"
		if r.Error != "" {
			mark = "ERR"
		} else if !r.Pass {
			mark = "MISS"
		}
		fmt.Printf("%-4s %-24s %s %s\n", mark, r.Name, r.Symbol, r.Date)
		if len(r.Missing) > 0 {
			fmt.Printf("     missing:   %s\n", strings.Join(r.Missing, ", "))
		}
		if len(r.Forbidden) > 0 {
			fmt.Printf("     appeared:  %s\n", strings.Join(r.Forbidden, ", "))
		}
	}

	body, _ := json.MarshalIndent(results, "", "  ")
	if err := os.WriteFile(*out, body, 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("\nwrote %d results to %s\n", len(results), *out)
}

func run(s scenario, transport llm.Transport, model provider.ModelConfig, dry bool) result {
	class := s.Class
	if class == "" {
		class = "stock"
	}
	currency := s.Currency
	if currency == "" {
		currency = "INR"
	}
	prompt := s.Prompt
	if prompt == "" {
		prompt = "decide_v1"
	}
	cash := s.Cash
	if cash == 0 {
		cash = 100_000
	}
	now := time.Now().UTC()
	if t, err := time.Parse("2006-01-02", s.Date); err == nil {
		now = time.Date(t.Year(), t.Month(), t.Day(), 15, 30, 0, 0,
			time.FixedZone("IST", 330*60)).UTC()
	}
	ac, _ := models.ParseAssetClass(class)
	heads := make([]models.Headline, len(s.Headlines))
	for i, h := range s.Headlines {
		heads[i] = models.Headline{
			ID: h.ID, Title: h.Title, Publisher: h.Publisher,
			PublishedAt: h.PublishedAt, URL: h.URL,
		}
	}
	if strings.TrimSpace(s.Company) != "" {
		from := windowFrom(s.Date, s.NewsWindow)
		if fetched := companyNews(s.Company, from, s.Date); len(fetched) > 0 {
			heads = recent(fetched, from, s.Date, 10)
		}
	}
	ind := rules.Indicators{
		SMA50: s.Indicators.SMA50, SMA200: s.Indicators.SMA200, RSI14: s.Indicators.RSI14,
		ATR14: s.Indicators.ATR14, Low52: s.Indicators.Low52, High52: s.Indicators.High52,
	}
	realised := s.Realised
	if strings.EqualFold(s.Fetch, "yahoo") {
		full, ferr := fetchYahoo(s.Symbol, s.Date)
		if ferr != nil {
			return result{Name: s.Name, Symbol: s.Symbol, Date: s.Date, Prompt: prompt, Error: ferr.Error()}
		}
		bars := trimBars(full, s.Date)
		if len(bars) == 0 {
			return result{Name: s.Name, Symbol: s.Symbol, Date: s.Date, Prompt: prompt,
				Error: "yahoo returned no bars on or before " + s.Date}
		}
		computed, cerr := rules.ComputeIndicators(bars)
		if cerr != nil {
			computed = rules.Indicators{Bars: len(bars)}
		}
		ind = computed
		s.LastClose = bars[len(bars)-1].Close
		s.DailySummary = tape.FormatDaily(bars, 20)
		if strings.TrimSpace(s.MarketContext) == "" {
			s.MarketContext = tape.MarketContext(bars, heads, now)
		}
		if realised == "" {
			realised = realisedAt(full, s.Date)
		}
	}
	if !dry && ind.Bars == 0 && ind.SMA50 == 0 && ind.ATR14 == 0 {
		return result{Name: s.Name, Symbol: s.Symbol, Date: s.Date, Prompt: prompt,
			Error: "indicators not supplied — paste them from the instrument page before scoring"}
	}
	ctx := &llm.PromptContext{
		Instrument: &models.Instrument{
			Symbol: s.Symbol, Class: ac, Currency: currency, Name: orDefault(s.Company, s.Symbol),
			Active: true,
		},
		Ind: &ind, LastClose: s.LastClose, CashAvailable: cash,
		TargetProfitPct: s.TargetProfit, Limits: "scenario — no live limits",
		Headlines: heads, WindowHours: 4,
		PriceWindow:    orDefault(s.PriceWindow, "(no intraday tape in a replay)"),
		DailyDays:      20,
		DailySummary:   orDefault(s.DailySummary, "(no daily bars in this scenario)"),
		MarketContext:  s.MarketContext,
		Tax:            rules.TaxNote(rules.DefaultRuntime()),
		Fundamentals:   orDefault(s.Fundamentals, "unavailable"),
		ShortContext:   s.ShortContext,
		Positions:      orDefault(s.Positions, "(book not modelled in a replay)"),
		RecentTrades:   orDefault(s.RecentTrades, "none"),
		LastDecision:   orDefault(s.LastDecision, "none"),
		Now:            now,
		PriceHistory:   s.PriceHistory,
		HistoryCaption: s.HistoryCaption,
		Features:       s.Features,
	}
	rendered, err := llm.Render(prompt, ctx)
	if err != nil {
		return result{Name: s.Name, Symbol: s.Symbol, Date: s.Date, Prompt: prompt, Error: err.Error()}
	}
	r := result{Name: s.Name, Symbol: s.Symbol, Date: s.Date, Prompt: prompt, Realised: realised}
	if dry {
		r.Answer = "(dry run — prompt rendered, model not called)\n" + rendered.Text
		r.Pass = true
		return r
	}
	answer, err := ask(model, transport, rendered.Text)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	r.Answer = answer
	r.Missing, r.Forbidden = judge(answer, s.Expect)
	r.Pass = len(r.Missing) == 0 && len(r.Forbidden) == 0
	return r
}

func judge(answer string, e expect) (missing, forbidden []string) {
	low := strings.ToLower(answer)
	for _, want := range e.MustMention {
		if !strings.Contains(low, strings.ToLower(want)) {
			missing = append(missing, want)
		}
	}
	for _, bad := range e.MustNot {
		if strings.Contains(low, strings.ToLower(bad)) {
			forbidden = append(forbidden, bad)
		}
	}
	return missing, forbidden
}

func ask(model provider.ModelConfig, transport llm.Transport, prompt string) (string, error) {
	reply, err := transport.Post(model.ChatURL(), string(model.RequestBody(prompt)))
	if err != nil {
		return "", err
	}
	if reply.Status < 200 || reply.Status > 299 {
		return "", fmt.Errorf("model answered %d: %s", reply.Status, firstLine(reply.Body))
	}
	var v struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(reply.Body), &v); err != nil {
		return "", fmt.Errorf("unreadable reply: %w", err)
	}
	if len(v.Choices) == 0 {
		return "", fmt.Errorf("empty reply: %s", firstLine(reply.Body))
	}
	return strings.TrimSpace(v.Choices[0].Message.Content), nil
}

func modelFor() (provider.ModelConfig, llm.Transport, error) {
	prov, _ := provider.ParseProvider(os.Getenv("LLM_PROVIDER"))
	if prov == "" {
		prov = provider.Deepseek
	}
	key := os.Getenv(config.KeyEnvName(string(prov)))
	if strings.TrimSpace(key) == "" {
		return provider.ModelConfig{}, nil, fmt.Errorf(
			"no model key: put %s in .env at the repo root", config.KeyEnvName(string(prov)))
	}
	model := provider.ModelConfig{
		Provider: prov,
		Model:    orDefault(os.Getenv("LLM_MODEL"), prov.DefaultModel()),
		BaseURL:  orDefault(os.Getenv("LLM_BASE_URL"), prov.DefaultBaseURL()),
		APIKey:   key,
	}
	rt := rules.DefaultRuntime()
	transport, err := llm.NewHTTPTransport(key, &rt)
	if err != nil {
		return provider.ModelConfig{}, nil, err
	}
	return model, transport, nil
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

var newsCache = map[string][]models.Headline{}

// One Google News call per (company, window). The window is applied by the index as after:/before:,
// so a rolling replay asks for exactly the seven days before its date instead of the feed's last
// hundred items.
func companyNews(company, from, to string) []models.Headline {
	key := company + "|" + from + "|" + to
	if v, ok := newsCache[key]; ok {
		return v
	}
	f, ferr := time.Parse("2006-01-02", from)
	t, terr := time.Parse("2006-01-02", to)
	if ferr != nil || terr != nil {
		return nil
	}
	rt := rules.DefaultRuntime()
	client, err := httpx.ClientWith(&rt, 20, "Mozilla/5.0 stock-predictor")
	if err != nil {
		return nil
	}
	fetched, err := market.FetchGoogleNewsBetween(client, company, f, t.AddDate(0, 0, 1))
	if err != nil {
		time.Sleep(800 * time.Millisecond)
		fetched, err = market.FetchGoogleNewsBetween(client, company, f, t.AddDate(0, 0, 1))
		if err != nil {
			return nil
		}
	}
	newsCache[key] = fetched
	time.Sleep(400 * time.Millisecond)
	return fetched
}

func recent(in []models.Headline, from, to string, limit int) []models.Headline {
	out := make([]models.Headline, 0, len(in))
	for _, h := range in {
		d := dayOf(h.PublishedAt)
		if from != "" && d < from {
			continue
		}
		if to != "" && d > to {
			continue
		}
		out = append(out, h)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PublishedAt > out[j].PublishedAt })
	if len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].ID = int64(i + 1)
	}
	return out
}

func windowFrom(date string, days int) string {
	if days <= 0 {
		days = 7
	}
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, -days).Format("2006-01-02")
}

func fetchYahoo(symbol, date string) ([]models.Bar, error) {
	rt := rules.DefaultRuntime()
	src, err := market.NewYahooSource(&rt)
	if err != nil {
		return nil, err
	}
	if t, perr := time.Parse("2006-01-02", date); perr == nil {
		if bars, berr := src.Between(symbol, "1d", t.AddDate(-2, 0, 0), t.AddDate(0, 0, 1)); berr == nil && len(bars) > 0 {
			return bars, nil
		}
	}
	return src.Bars(symbol)
}

func trimBars(bars []models.Bar, date string) []models.Bar {
	if date == "" {
		return bars
	}
	kept := make([]models.Bar, 0, len(bars))
	for _, b := range bars {
		if dayOf(b.Ts) <= date {
			kept = append(kept, b)
		}
	}
	return kept
}

func realisedAt(all []models.Bar, date string) string {
	idx := len(all) - 1
	for idx >= 0 && dayOf(all[idx].Ts) > date {
		idx--
	}
	if idx < 0 {
		return "(no bar on or before the date)"
	}
	base := all[idx].Close
	parts := []string{}
	for _, k := range []int{1, 3, 5, 20} {
		if idx+k < len(all) {
			parts = append(parts, fmt.Sprintf("+%dd %+.1f%%", k, (all[idx+k].Close/base-1)*100))
		}
	}
	if len(parts) == 0 {
		return "(no sessions after the decision)"
	}
	return strings.Join(parts, ", ")
}

func dayOf(ts string) string {
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "scenario:", err)
	os.Exit(1)
}
