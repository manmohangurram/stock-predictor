// Package news keeps the India wire the News page reads: Google News' business topic plus one
// query per watched name, stored once per url and linked to every stock the headline names.
package news

import (
	"database/sql"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"stock-predictor/internal/httpx"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

// Kept a week, the same window the per-stock prompt reads.
const Keep = 7 * 24 * time.Hour

// Target is one stock a story can be attributed to.
type Target struct {
	InstrumentID string
	Symbol       string
	Name         string
}

const pollMarker = "news_poll_last"

const (
	fetchDayKey   = "news_fetch_day"
	fetchCountKey = "news_fetch_count"
	namesDayKey   = "news_names_day"
)

// Poll fetches the business topic and one query per watched name, then stores what it does not
// already have. It is called from the poll loop and answers without error when the marker says
// the wire is still fresh.
func Poll(pool *sql.DB, rt *rules.Runtime, now time.Time) (stored int, err error) {
	last, err := markerTime(pool, pollMarker)
	if err != nil {
		return 0, err
	}
	if !last.IsZero() && now.Sub(last) < time.Duration(pollMinutes(rt))*time.Minute {
		return 0, nil
	}
	client, err := httpx.ClientWith(rt, 20, "Mozilla/5.0 stock-predictor")
	if err != nil {
		return 0, err
	}
	targets, err := loadTargets(pool)
	if err != nil {
		return 0, err
	}

	today := schedule.ISTDay(now)
	day, err := settingValue(pool, fetchDayKey)
	if err != nil {
		return 0, err
	}
	raw, err := settingValue(pool, fetchCountKey)
	if err != nil {
		return 0, err
	}
	count, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	count = effectiveCount(day, count, today)
	limit := int64(rt.DailyCap)

	// Persisted on every return, including the save-error paths, so a failed tick still spends the day's budget.
	defer func() {
		if perr := saveCount(pool, today, count, now); perr != nil && err == nil {
			err = perr
		}
	}()

	if underCap(count, limit) {
		count++
		topic, terr := market.FetchGoogleNewsMarket(client)
		if terr != nil {
			slog.Warn("news topic unavailable", "error", terr)
		} else {
			for _, h := range topic {
				n, err := save(pool, h, Match(h.Title, targets))
				if err != nil {
					return stored, err
				}
				stored += n
			}
		}
	} else {
		slog.Debug("news fetch cap reached", "count", count, "cap", limit)
	}

	// Only watched names get their own query, once an IST day. The active book is covered by the
	// daily per-stock search the prompt already runs; asking again on every ten-minute tick would
	// spend the day's request budget before noon.
	namesDay, err := settingValue(pool, namesDayKey)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(namesDay) != today {
		for _, t := range watchOnly(pool) {
			if !underCap(count, limit) {
				slog.Debug("news fetch cap reached", "name", t.Name, "count", count, "cap", limit)
				break
			}
			count++
			items, err := market.FetchGoogleNews(client, t.Name, 3)
			if err != nil {
				slog.Debug("news query failed", "name", t.Name, "error", err)
				continue
			}
			for _, h := range items {
				if !names(h.Title, t) {
					continue
				}
				n, err := save(pool, h, []string{t.InstrumentID})
				if err != nil {
					return stored, err
				}
				stored += n
			}
		}
		if err := putSetting(pool, namesDayKey, today, now); err != nil {
			return stored, err
		}
	}
	if err := putMarker(pool, pollMarker, now); err != nil {
		return stored, err
	}
	slog.Info("news poll stored", "stored", stored, "targets", len(targets))
	return stored, nil
}

func pollMinutes(rt *rules.Runtime) uint32 {
	if rt == nil || rt.NewsPollMins == 0 {
		return 10
	}
	return rt.NewsPollMins
}

func effectiveCount(storedDay string, storedCount int64, today string) int64 {
	if storedDay != today {
		return 0
	}
	return storedCount
}

func underCap(count, cap int64) bool {
	return count < cap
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

func settingValue(pool *sql.DB, key string) (string, error) {
	var v string
	err := pool.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return v, nil
}

func saveCount(pool *sql.DB, day string, count int64, now time.Time) error {
	if err := putSetting(pool, fetchDayKey, day, now); err != nil {
		return err
	}
	return putSetting(pool, fetchCountKey, strconv.FormatInt(count, 10), now)
}

func putMarker(pool *sql.DB, key string, now time.Time) error {
	return putSetting(pool, key, tstamp.From(now), now)
}

func putSetting(pool *sql.DB, key, value string, now time.Time) error {
	_, err := pool.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, tstamp.From(now),
	)
	return err
}

// The active book and every watched name, one target per stock.
func loadTargets(pool *sql.DB) ([]Target, error) {
	return queryTargets(pool,
		`SELECT i.id, i.symbol, i.name FROM instruments i WHERE i.active = 1
         UNION
         SELECT i.id, i.symbol, i.name FROM watchlist w
           JOIN instruments i ON i.symbol = w.symbol
         ORDER BY name`)
}

func watchOnly(pool *sql.DB) []Target {
	out, err := queryTargets(pool,
		`SELECT i.id, i.symbol, i.name FROM watchlist w
           JOIN instruments i ON i.symbol = w.symbol
         ORDER BY i.name`)
	if err != nil {
		slog.Debug("news watch targets unavailable", "error", err)
		return nil
	}
	return out
}

func queryTargets(pool *sql.DB, q string) ([]Target, error) {
	rows, err := pool.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.InstrumentID, &t.Symbol, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

const insertNews = `INSERT OR IGNORE INTO news (id, instrument_id, published_at, title, publisher, url)
	 VALUES (?, ?, ?, ?, ?, ?)`

const insertLink = `INSERT OR IGNORE INTO news_links (news_id, instrument_id) VALUES (?, ?)`

// save writes one headline and its links, returning 1 when the url was new. The instrument_id
// column is still written when exactly one stock was named, so the per-stock prompt keeps working.
func save(pool *sql.DB, h models.Headline, links []string) (int, error) {
	if len(links) > 2 {
		links = links[:2]
	}
	var single any
	if len(links) == 1 {
		single = links[0]
	}
	res, err := pool.Exec(insertNews, ids.New(), single, h.PublishedAt, h.Title, h.Publisher, h.URL)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	var newsID string
	if err := pool.QueryRow("SELECT id FROM news WHERE url = ?", h.URL).Scan(&newsID); err != nil {
		return 0, err
	}
	for _, id := range links {
		if _, err := pool.Exec(insertLink, newsID, id); err != nil {
			return int(n), err
		}
	}
	return int(n), nil
}

// Words that appear in half the market's names. A headline that says "Bank" names no bank.
var stop = map[string]bool{
	"india": true, "indian": true, "limited": true, "ltd": true, "the": true, "of": true,
	"and": true, "bank": true, "banks": true, "finance": true, "financial": true,
	"industries": true, "industrial": true, "group": true, "holdings": true, "services": true,
	"power": true, "steel": true, "cement": true, "motors": true, "auto": true,
	"technologies": true, "technology": true, "systems": true, "solutions": true,
	"enterprises": true, "company": true, "corporation": true, "labs": true, "pharma": true,
	"state": true, "national": true, "general": true, "united": true, "new": true,
}

// Match returns the instrument ids a headline names. The full name or a distinctive first word is
// enough; a word that another tracked name or ticker also claims is not, because that word no longer
// says which company is meant.
func Match(title string, targets []Target) []string {
	lowered := strings.ToLower(title)
	c := newCorpus(targets)
	out := []string{}
	for _, t := range targets {
		if namesIn(lowered, title, t, c) {
			out = append(out, t.InstrumentID)
		}
	}
	return out
}

func names(title string, t Target) bool {
	return namesIn(strings.ToLower(title), title, t, newCorpus([]Target{t}))
}

// Matches is the one-name form of Match, for a caller that already knows which stock a headline
// should be checked against.
func Matches(title, name, symbol string) bool {
	return names(title, Target{Symbol: symbol, Name: name})
}

// corpus is the whole tracked set narrowed to the words a link may turn on: each target's first name
// word and its bare ticker, and which targets claim each.
type corpus struct {
	claims map[string]map[string]bool
}

func newCorpus(targets []Target) corpus {
	c := corpus{claims: map[string]map[string]bool{}}
	for _, t := range targets {
		for _, word := range []string{firstWord(t.Name), bareSymbol(t.Symbol)} {
			if word == "" {
				continue
			}
			if c.claims[word] == nil {
				c.claims[word] = map[string]bool{}
			}
			c.claims[word][t.InstrumentID] = true
		}
	}
	return c
}

func (c corpus) shared(word, id string) bool {
	for other := range c.claims[word] {
		if other != id {
			return true
		}
	}
	return false
}

func namesIn(lowered, title string, t Target, c corpus) bool {
	full := strings.ToLower(strings.TrimSpace(t.Name))
	if len(full) >= 4 && strings.Contains(lowered, full) {
		return true
	}
	if bare := bareName(t.Name); bare != full && len(bare) >= 4 && strings.Contains(lowered, bare) {
		return true
	}
	fw := firstWord(t.Name)
	if len(fw) >= 5 && !stop[fw] && !c.shared(fw, t.InstrumentID) && hasWord(lowered, fw) {
		return true
	}
	sym := bareSymbol(t.Symbol)
	if len(sym) >= 3 && !c.shared(sym, t.InstrumentID) && hasWord(title, sym) {
		return true
	}
	return false
}

// bareName drops the company suffix, which a headline leaves out: "Monomark Engineering Limited"
// is the "Monomark Engineering" of the story.
func bareName(name string) string {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(name)))
	for len(tokens) > 1 && stop[tokens[len(tokens)-1]] {
		tokens = tokens[:len(tokens)-1]
	}
	return strings.Join(tokens, " ")
}

func bareSymbol(symbol string) string {
	s := strings.NewReplacer(".NS", "", ".BO", "").Replace(strings.ToUpper(symbol))
	return strings.ToLower(s)
}

func firstWord(s string) string {
	fields := strings.Fields(strings.ToLower(s))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// hasWord reports whether word appears in s as its own token, so "ITC" is not found inside
// "switch".
func hasWord(s, word string) bool {
	for i := 0; i+len(word) <= len(s); i++ {
		if !strings.EqualFold(s[i:i+len(word)], word) {
			continue
		}
		before := i == 0 || !isLetter(s[i-1])
		after := i+len(word) == len(s) || !isLetter(s[i+len(word)])
		if before && after {
			return true
		}
	}
	return false
}

func isLetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
}
