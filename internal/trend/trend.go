// Package trend is short-term mode's evidence: what moved today, and whether it keeps moving.
//
// The list itself is asked once per IST day from the exchange and stored in trend_candidates:
// the day's gainers and the Nifty 50's own movers, both direct NSE APIs. A tick reads that list
// rather than re-asking the exchange. Duplicates are one row — the first source that names a
// symbol keeps it, and the exchange's row wins because it carries a price.
package trend

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/httpx"
	"stock-predictor/internal/listing"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/schedule"
	tapelib "stock-predictor/internal/tape"
)

const TopN = 10

// How old a search result may be and still count as news. The API has no date filter — the only
// lever is the date on each result — so this is where "today's reason" is separated from a page
// that merely has the stock's name in its title.
const NewsWindowDays = 3

// The one query the daily scan searches. Broad on purpose — the model reads the results and picks.

type Report struct {
	Examined int
	Called   int
	Proposed int
	Passed   int
	Ideas    []string
	Notes    []string
	Notified int
}

// One name on today's list, from whichever of the three sources named it first.
type candidate struct {
	symbol        string
	source        string
	why           string
	ltp           *float64
	changePct     *float64
	previousClose *float64
	turnover      *float64
}

// What the scan may offer, before the model is asked anything. Three numbers from Settings: a
// price floor, a turnover floor, and the locked-band cut-off. Empty means the name is offered; a
// refusal says which numbers failed and what they were, because "left out" alone says nothing.
func whyNotOffered(c candidate, minPrice, minTurnover, lockedPct float64) string {
	if c.ltp == nil || c.turnover == nil || c.changePct == nil {
		return ""
	}
	reasons := []string{}
	if *c.ltp < minPrice {
		reasons = append(reasons, fmt.Sprintf("price %.2f is under the %.2f floor", *c.ltp, minPrice))
	}
	if *c.turnover < minTurnover {
		reasons = append(reasons, fmt.Sprintf("turnover %.1f crore is under the %.1f crore floor",
			*c.turnover/1e7, minTurnover/1e7))
	}
	if change := abs(*c.changePct); change >= lockedPct {
		reasons = append(reasons, fmt.Sprintf("the %.1f%% move is at or past the %.1f%% band",
			change, lockedPct))
	}
	return strings.Join(reasons, ", ")
}

func worthOffering(c candidate, minPrice, minTurnover, lockedPct float64) bool {
	return whyNotOffered(c, minPrice, minTurnover, lockedPct) == ""
}

func fromGainer(g market.Gainer, source string) candidate {
	turnover := g.Turnover
	return candidate{
		symbol: g.YahooSymbol(), source: source,
		ltp: &g.LTP, changePct: &g.PerChange, previousClose: &g.PreviousClose,
		turnover: turnover,
	}
}

// The bare NSE ticker: what NSE writes, and what a search query wants.
func (c candidate) shortName() string {
	if idx := strings.Index(c.symbol, "."); idx >= 0 {
		return c.symbol[:idx]
	}
	return c.symbol
}

// The one line the prompt opens with. Exchange names have prices; discovered ones do not.
func (c candidate) describe() string {
	if c.ltp != nil && c.changePct != nil && c.previousClose != nil {
		turnover := 0.0
		if c.turnover != nil {
			turnover = *c.turnover
		}
		return fmt.Sprintf("%.2f on the exchange feed, %+.2f%% today, previous close %.2f, turnover %.0f",
			*c.ltp, *c.changePct, *c.previousClose, turnover)
	}
	return "on today's scan; no exchange price for it, so the tape below is the price"
}

// True when the feed's price is not in the same world as our own last close. A stale snapshot and
// a genuine move look identical to a model reading two numbers, so the prompt says which of the
// two is suspect instead of letting it conclude the stock "is" that price.
func (c candidate) disagreesWith(lastClose *float64) string {
	if c.ltp == nil || lastClose == nil || *lastClose <= 0 {
		return ""
	}
	feed, close := *c.ltp, *lastClose
	gap := abs(feed-close) / close
	if gap <= 0.05 {
		return ""
	}
	return fmt.Sprintf(
		"the feed says %.2f while our last close was %.2f (%+.1f%%) — one of the two is stale; trust the tape, and pass if the setup depends on the feed's number",
		feed, close, (feed/close-1)*100)
}

// SweepGlances drops the names a plan call looked at and never used.
func SweepGlances(pool *sql.DB) (int64, error) {
	dropped, err := repo.For(pool).Instruments.SweepUnusedGlances()
	if err != nil {
		return dropped, err
	}
	if dropped > 0 {
		slog.Info("swept unused glances", "dropped", dropped)
	}
	return dropped, nil
}

// The trade plan's list: what moved today, with the tape and today's dated web evidence for the
// few names worth a look. One call, one book — the shape in which "sell A to buy B" is possible.
//
// Evidence for four names, not twenty: the model can only act on two moves.
func CandidateBlock(pool *sql.DB, m market.MarketSource, transport llm.Transport, now time.Time) (string, map[string]llm.Quote) {
	const evidence = 4
	quotes := map[string]llm.Quote{}
	freshOut, freshQuotes := freshCandidates(pool, now)
	fresh := map[string]bool{}
	for symbol, q := range freshQuotes {
		quotes[symbol] = q
		fresh[symbol] = true
	}
	rt, err := rules.LoadRuntime(pool)
	if err != nil {
		rt = rules.DefaultRuntime()
	}
	client, err := httpx.ClientWith(&rt, 20, "Mozilla/5.0 stock-predictor")
	if err != nil {
		if freshOut != "" {
			return freshOut, quotes
		}
		return "no list today — the exchange could not be reached\n", quotes
	}
	report := Report{}
	filters := rt
	list, err := dailyList(pool, client, now, &report)
	if err != nil {
		list = nil
	}
	kept := []candidate{}
	held := tradeState(pool)
	for _, c := range list {
		if why := whyNotOffered(c, filters.ScanMinPrice, filters.ScanMinTurnover, filters.ScanLockedPct); why != "" {
			report.Notes = append(report.Notes, c.symbol+" left out: "+why)
			continue
		}
		// A name already held, or already waiting to be bought, is not a new idea. Offering it
		// again is how one up-move becomes three buys at higher entries and unreachable targets.
		if held[c.symbol] {
			report.Notes = append(report.Notes, c.symbol+" left out: already held or under review")
			continue
		}
		if fresh[c.symbol] {
			continue
		}
		kept = append(kept, c)
	}
	if len(kept) == 0 {
		if freshOut != "" {
			return freshOut, quotes
		}
		notes := ""
		if len(report.Notes) > 0 {
			notes = " (" + strings.Join(report.Notes, "; ") + ")"
		}
		slog.Info("trade candidates: none", "listed", len(list), "notes", notes)
		return "no candidates today" + notes + "\n", quotes
	}
	offers := int(rt.ScanMaxOffers)
	if offers <= 0 {
		offers = 10
	}
	if len(kept) > offers {
		kept = kept[:offers]
	}
	slog.Info("trade candidates", "listed", len(list), "kept", len(kept), "notes", len(report.Notes))
	out := ""
	printed := 0
	for _, g := range kept {
		id, ok, err := ensureInstrument(pool, g.symbol, g.shortName())
		if err != nil || !ok {
			slog.Debug("trade candidate skipped: no instrument", "symbol", g.symbol)
			continue
		}
		// Every ask re-reads the price: a plan written at 10:05 must not quote the 09:05 scan.
		bars, err := m.Bars(g.symbol)
		if err != nil || len(bars) == 0 {
			slog.Debug("trade candidate skipped: no quote", "symbol", g.symbol, "error", err)
			continue
		}
		if err := repo.For(pool).Bars.Upsert(id, bars); err != nil {
			continue
		}
		last := bars[len(bars)-1].Close
		q := llm.Quote{Price: last, At: now}
		if ind, ierr := rules.ComputeIndicators(bars); ierr == nil && ind.ATR14 > 0 {
			q.ATR = ind.ATR14
		}
		quotes[g.symbol] = q
		printed++
		clock := now.UTC().In(time.FixedZone("IST", 330*60)).Format("15:04")
		if move, ok := sessionChange(bars, now); ok {
			out += fmt.Sprintf("%d. %s · %.2f live at %s, %s · %s\n", printed, g.symbol, last, clock,
				move, scanNote(g.why))
		} else {
			out += fmt.Sprintf("%d. %s · %.2f live at %s · %s\n", printed, g.symbol, last, clock,
				scanNote(g.why))
		}
		if note := tapelib.VolumeNote(bars); note != "" {
			out += "   " + note + "\n"
		}
		if printed > evidence {
			continue
		}
		if news, err := m.News(g.symbol); err == nil && len(news) > 0 {
			_ = repo.For(pool).News.Store(id, news)
		}
		var knownName *string
		if name, err := repo.For(pool).Instruments.NameByID(id); err == nil {
			if strings.TrimSpace(name) != "" && !strings.EqualFold(g.shortName(), strings.TrimSpace(name)) {
				knownName = &name
			}
		}
		out += fmt.Sprintf("   tape: %s\n", strings.ReplaceAll(tape(bars), "\n", "; "))
		lastClose := last
		if warn := g.disagreesWith(&lastClose); warn != "" {
			out += fmt.Sprintf("   feed vs tape: %s\n", warn)
		}
		if hist, err := m.Intraday(g.symbol, "60m", "7d"); err == nil && len(hist) > 0 {
			out += "   week, hourly: " + strings.ReplaceAll(llm.FormatSeries(hist, false), "\n", "; ") + "\n"
		}
		news, _ := recentHeadlines(pool, id, now)
		if len(news) > 0 {
			out += fmt.Sprintf("   headlines: %s\n", strings.ReplaceAll(renderHeadlines(news), "\n", " | "))
			if age := tapelib.EventAgeText(bars, news[0][1], now); age != "" {
				out += "   " + age + "\n"
			}
		} else if knownName != nil {
			// A search hit needs a name to be checked against: a bare ticker matches another
			// exchange's listing.
			if model, err := rules.ModelConfigFor(pool); err == nil {
				query := datedQuery(newsQuery(g.shortName(), knownName), now)
				if hits, err := llm.SearchFor(pool, model.BaseURL, transport, query, "search "+g.symbol); err == nil {
					recent := relevant(recentHits(hits, now), knownName)
					if len(recent) > 0 {
						out += fmt.Sprintf("   web: %s\n", strings.ReplaceAll(llm.RenderWebHits(recent), "\n", " "))
					}
				}
			}
		}
	}
	if freshOut != "" {
		out += "\n" + freshOut
	}
	out += fmt.Sprintf("\n(evidence supplied for the first %d; every name above carries a live quote)\n", evidence)
	return out, quotes
}

// freshCandidates are the freshly listed IPO stocks that just crossed a ten-rupee move and are not
// already held or under review. They carry their IPO band and first-hour tape — all a listing can
// be judged on before it has daily history.
func freshCandidates(pool *sql.DB, now time.Time) (string, map[string]llm.Quote) {
	quotes := map[string]llm.Quote{}
	rows, err := listing.Triggered(pool, now)
	if err != nil || len(rows) == 0 {
		return "", quotes
	}
	held := tradeState(pool)
	lines := []string{}
	for _, r := range rows {
		if held[r.Symbol] {
			continue
		}
		quotes[r.Symbol] = llm.Quote{Price: r.Price, ATR: r.ATR, At: now}
		band := "IPO band not on record"
		if r.BandLow != nil && r.BandHigh != nil {
			band = fmt.Sprintf("IPO band %.2f–%.2f", *r.BandLow, *r.BandHigh)
		}
		line := fmt.Sprintf("%s · %s · %.2f live · %+.2f since listing open %.2f · %s · listed %s",
			r.Symbol, r.Name, r.Price, r.Change, r.Open, band, r.ListedOn)
		if len(r.Tape) > 1 {
			line += "\n   tape (1m): " + tapeLine(r.Tape)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "", quotes
	}
	return "Freshly listed — moved at least ₹10 since the app last looked:\n" +
		strings.Join(lines, "\n") + "\n", quotes
}

func tapeLine(tape []float64) string {
	if len(tape) > 40 {
		tape = tape[len(tape)-40:]
	}
	parts := make([]string, len(tape))
	for i, v := range tape {
		parts[i] = fmt.Sprintf("%.2f", v)
	}
	return strings.Join(parts, ", ")
}

// Today's list: read from the table if it was asked, otherwise asked and stored.
//
// Once per IST day, and only once: two exchange calls, and a tick every fifteen minutes must not
// pay that repeatedly. A failed source is a note, never a reason to lose the whole list.
func dailyList(pool *sql.DB, client *http.Client, now time.Time, report *Report) ([]candidate, error) {
	today := schedule.ISTDay(now)
	stored, err := loadCandidates(pool, today)
	if err != nil {
		return nil, err
	}
	if len(stored) > 0 {
		return dedupe(stored), nil
	}

	out := []candidate{}
	if gainers, index, err := market.FetchToday(client, TopN); err == nil {
		slog.Info("exchange movers fetched", "gainers", len(gainers), "nifty50", len(index))
		for _, g := range gainers {
			out = append(out, fromGainer(g, "gainers"))
		}
		for _, g := range index {
			out = append(out, fromGainer(g, "nifty50"))
		}
	} else {
		slog.Warn("exchange lists unavailable", "error", err)
		report.Notes = append(report.Notes, fmt.Sprintf("exchange lists unavailable: %v", err))
	}

	out = dedupe(out)
	slog.Info("daily trade list built", "day", today, "candidates", len(out))
	for _, c := range out {
		if err := storeCandidate(pool, today, c, now); err != nil {
			return nil, err
		}
	}
	if err := setMarker(pool, "trend_list_last", today); err != nil {
		return nil, err
	}
	return out, nil
}

// One row per symbol, first source wins: the exchange's rows carry a price, so they are pushed
// first, and a search hit that the exchange already named adds nothing.
func dedupe(rows []candidate) []candidate {
	seen := map[string]bool{}
	out := []candidate{}
	for _, c := range rows {
		if seen[c.symbol] {
			continue
		}
		seen[c.symbol] = true
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return rupeesMoved(out[i]) > rupeesMoved(out[j])
	})
	if len(out) > TopN*3 {
		out = out[:TopN*3]
	}
	return out
}

// The rupees the session actually moved: a large name up 3% moves more money than a micro cap up
// 11%, and the evidence budget should follow the money rather than the percentage.
func rupeesMoved(c candidate) float64 {
	if c.turnover == nil || c.changePct == nil {
		return -1
	}
	return *c.turnover * *c.changePct / 100
}

// tradeState is the set of symbols the trade book already holds, or already has a pending BUY
// decision for. Neither is a new idea, and offering it again invites a second entry at a worse
// price.
func tradeState(pool *sql.DB) map[string]bool {
	out := map[string]bool{}
	symbols, err := repo.For(pool).Instruments.TradeBook()
	if err != nil {
		return out
	}
	for _, s := range symbols {
		out[s] = true
	}
	return out
}

// Keep only results dated inside the window. Undated pages go too: a quote page or a filings
// index has no date because it is not an article, and a blank date reads as "current".
func recentHits(hits []llm.SearchHit, now time.Time) []llm.SearchHit {
	cutoff := now.AddDate(0, 0, -int(NewsWindowDays)).Format("2006-01-02")
	out := []llm.SearchHit{}
	for _, h := range hits {
		if h.Date == nil {
			continue
		}
		day := dayOf(*h.Date)
		if day != "" && day >= cutoff {
			out = append(out, h)
		}
	}
	return out
}

// What to search for, given a ticker and (when known) the company's name.
//
// The ticker alone is not enough: search engines split ANTGRAPHIC into "ant" and hand back
// Anthropic's IPO. The name, quoted, is what a news page actually writes.
func newsQuery(ticker string, name *string) string {
	if name != nil && strings.TrimSpace(*name) != "" {
		return fmt.Sprintf("%q OR %s share news", strings.TrimSpace(*name), ticker)
	}
	return ticker + " share news"
}

// Keep only the hits that are about this company: one of its name words must appear in the title or
// the snippet. A hit that only repeats the ticker is not evidence — a three-letter code is shared
// across exchanges, and LSE:BBOX is not BBOX.NS.
func relevant(hits []llm.SearchHit, name *string) []llm.SearchHit {
	words := nameWords(name)
	if len(words) == 0 {
		return nil
	}
	needle := func(haystack string) bool {
		lower := strings.ToLower(haystack)
		for _, word := range words {
			if strings.Contains(lower, word) {
				return true
			}
		}
		return false
	}
	out := []llm.SearchHit{}
	for _, h := range hits {
		if needle(h.Title) || needle(h.Snippet) {
			out = append(out, h)
		}
	}
	return out
}

// The words of a company name that identify it: the first few that are not a corporate suffix, so
// "SPICEJET LTD." is checked on SPICEJET and a page about any other limited company does not match.
func nameWords(name *string) []string {
	if name == nil {
		return nil
	}
	generic := map[string]bool{
		"ltd": true, "limited": true, "india": true, "indian": true, "corp": true,
		"corporation": true, "company": true, "pvt": true, "private": true,
		"industries": true, "enterprises": true, "holdings": true,
	}
	out := []string{}
	for _, word := range strings.Fields(*name) {
		if len(out) == 3 {
			break
		}
		lower := strings.ToLower(strings.Trim(word, ".,&()'\""))
		if len(lower) < 4 || generic[lower] {
			continue
		}
		out = append(out, lower)
	}
	return out
}

// The window, pushed into the query itself: after: and before: are real operators. lang:en because
// a source that is not in English is not one this book can read.
func datedQuery(query string, now time.Time) string {
	from := now.AddDate(0, 0, -int(NewsWindowDays)).Format("2006-01-02")
	return query + " after:" + from + " lang:en"
}

// 2026-11-08T16:00:00+00:00 → 2026-11-08. The time of day is not the question; the day is.
func dayOf(raw string) string {
	if len(raw) < 10 {
		return ""
	}
	if _, err := time.Parse("2006-01-02", raw[:10]); err != nil {
		return ""
	}
	return raw[:10]
}

// The scan's line, marked as what it is: a reading of the web by another model, which may quote a
// price that is days old. The tape below it is ours and is the only price that counts.
func scanNote(why string) string {
	if strings.TrimSpace(why) == "" {
		return "no note from the scan"
	}
	return "scan's note, unverified — do not take a price from it: " + why
}

// The move the quote is making, measured against the previous session's close and labelled with the
// day it belongs to. The scan's own percentage is hours old by the time the plan is asked, and
// printing it beside a fresh price is worse than printing none.
func sessionChange(bars []models.Bar, now time.Time) (string, bool) {
	if len(bars) < 2 || bars[len(bars)-2].Close <= 0 {
		return "", false
	}
	last := bars[len(bars)-1]
	change := (last.Close - bars[len(bars)-2].Close) / bars[len(bars)-2].Close * 100
	label := "last session"
	if dayOf(last.Ts) == now.UTC().Add(330*time.Minute).Format("2006-01-02") {
		label = "today"
	}
	return fmt.Sprintf("%+.2f%% vs the previous close, %s", change, label), true
}

func derefPct(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// loadCandidates reads the day's list once it has been asked: the names are fixed for the day, the
// prices are not, and the evidence block re-reads those on every ask.
func loadCandidates(pool *sql.DB, day string) ([]candidate, error) {
	stored, err := repo.For(pool).Candidates.List(day)
	if err != nil {
		return nil, err
	}
	out := make([]candidate, len(stored))
	for i, c := range stored {
		out[i] = candidate{
			symbol: c.Symbol, source: c.Source, why: c.Why,
			ltp: c.LTP, changePct: c.ChangePct, previousClose: c.PreviousClose, turnover: c.Turnover,
		}
	}
	return out, nil
}

func storeCandidate(pool *sql.DB, day string, c candidate, now time.Time) error {
	return repo.For(pool).Candidates.Store(day, repo.Candidate{
		Symbol: c.symbol, Source: c.source, Why: c.why,
		LTP: c.ltp, ChangePct: c.changePct, PreviousClose: c.previousClose, Turnover: c.turnover,
	}, now)
}

func setMarker(pool *sql.DB, key, value string) error {
	return repo.For(pool).Settings.Put(key, value, time.Now())
}

// The instrument for a discovered symbol: found, or created for this tick only. The bool says the
// row is available to use; a symbol already held in the trade pot returns false.
func ensureInstrument(pool *sql.DB, yahooSymbol, shortName string) (string, bool, error) {
	instruments := repo.For(pool).Instruments
	id, err := instruments.IDBySymbol(yahooSymbol)
	if err == nil {
		held, herr := instruments.TradeHeldQty(id)
		if herr != nil {
			return "", false, herr
		}
		return id, held <= 0, nil
	}
	if err != sql.ErrNoRows {
		return "", false, err
	}
	id, err = instruments.CreateStock(yahooSymbol, shortName)
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

func loadBars(pool *sql.DB, instrumentID string) ([]models.Bar, error) {
	return repo.For(pool).Bars.Recent(instrumentID, 60)
}

func recentHeadlines(pool *sql.DB, instrumentID string, now time.Time) ([][2]string, error) {
	since := now.AddDate(0, 0, -int(NewsWindowDays))
	rows, err := repo.For(pool).News.Recent(instrumentID, since, 4)
	if err != nil {
		return nil, err
	}
	out := make([][2]string, len(rows))
	for i, h := range rows {
		out[i] = [2]string{h.Title, h.PublishedAt}
	}
	return out, nil
}

func renderHeadlines(rows [][2]string) string {
	if len(rows) == 0 {
		return "(no headlines)"
	}
	parts := make([]string, len(rows))
	for i, row := range rows {
		at := row[1]
		if len(at) > 10 {
			at = at[:10]
		}
		parts[i] = "[" + at + "] " + row[0]
	}
	return strings.Join(parts, "\n")
}

// Newest first, at most eight daily closes.
func tape(bars []models.Bar) string {
	parts := []string{}
	for i := len(bars) - 1; i >= 0 && len(parts) < 8; i-- {
		day := bars[i].Ts
		if len(day) > 10 {
			day = day[:10]
		}
		parts = append(parts, fmt.Sprintf("%s close %.2f", day, bars[i].Close))
	}
	return strings.Join(parts, "\n")
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
