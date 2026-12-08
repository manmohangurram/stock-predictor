package news

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"stock-predictor/internal/httpx"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/llm/provider"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/schedule"
	"stock-predictor/internal/tstamp"
)

const (
	analysePrompt = "news_analyse_v1"
	analyseMarker = "news_analyse_last"
	analyseBatch  = 40
	analyseCalls  = 4
)

// Suggestion is a name the wire made worth looking at that the book does not track yet.
type Suggestion struct {
	Symbol     string
	Name       string
	Reason     string
	Direction  string
	Confidence string
}

// Analysis is what one pass did, for the note the run leaves behind.
type Analysis struct {
	Headlines int
	Linked    int
	Suggested []Suggestion
}

// Answer is one headline's verdict.
type Answer struct {
	I          int    `json:"i"`
	Symbol     string `json:"symbol"`
	Name       string `json:"name"`
	Direction  string `json:"direction"`
	Confidence string `json:"confidence"`
	Why        string `json:"why"`
}

type answerSet struct {
	Items []Answer `json:"items"`
}

// Analyse asks one question per run: which listed company does each new headline move? The answer
// replaces the automatic links, and a name nobody tracks becomes a suggestion rather than a new
// instrument — the owner decides what enters the book.
func Analyse(pool *sql.DB, transport llm.Transport, model provider.ModelConfig, rt *rules.Runtime,
	now time.Time) (Analysis, error) {
	out := Analysis{}
	if !schedule.AnalyseWindow(now) {
		return out, nil
	}
	since, err := markerTime(pool, analyseMarker)
	if err != nil {
		return out, err
	}
	if since.IsZero() {
		since = now.Add(-24 * time.Hour)
	}
	rows, err := pending(pool, tstamp.From(since))
	if err != nil {
		return out, err
	}
	if len(rows) == 0 {
		return out, nil
	}
	client, err := httpx.ClientWith(rt, 25, "Mozilla/5.0 stock-predictor")
	if err != nil {
		return out, err
	}
	template, err := llm.Template(analysePrompt)
	if err != nil {
		return out, err
	}
	trigger := "schedule"
	last := tstamp.From(since)
	for call := 0; call < analyseCalls; call++ {
		rows, err := pending(pool, last)
		if err != nil {
			return out, err
		}
		if len(rows) == 0 {
			break
		}
		text := strings.NewReplacer(
			"{{now}}", llm.ClockLine(now),
			"{{book}}", book(pool),
			"{{headlines}}", lines(rows),
		).Replace(template)
		reply, err := llm.Chat(pool, &model, transport, llm.ChatRequest{
			ConversationID: fmt.Sprintf("news-analyse-%d-%d", now.UnixMilli(), call),
			Prompt:         text,
			PromptTemplate: analysePrompt,
			PromptHash:     hashOf(analysePrompt),
			Purpose:        "news analyser",
			Trigger:        &trigger,
		})
		if err != nil {
			return out, err
		}
		var answer answerSet
		if err := json.Unmarshal([]byte(jsonBlock(reply.Content)), &answer); err != nil {
			return out, fmt.Errorf("the analyser's answer did not parse: %w", err)
		}
		out.Headlines += len(rows)
		// A headline may name two companies: one story, and one item per company in the answer. The
		// links are written once per story, or the second item would erase the first.
		links := map[int][]string{}
		clear := map[int]bool{}
		for _, a := range answer.Items {
			if a.I < 1 || a.I > len(rows) {
				continue
			}
			found, err := resolve(pool, client, a)
			if err != nil {
				slog.Warn("news analyser could not resolve a name", "symbol", a.Symbol, "error", err)
				continue
			}
			if found.symbol == "" {
				slog.Warn("news analyser dropped a name", "symbol", a.Symbol, "name", a.Name)
				continue
			}
			if found.instrumentID != "" {
				links[a.I] = append(links[a.I], found.instrumentID)
				continue
			}
			if strings.ToLower(a.Confidence) != "low" {
				clear[a.I] = true
			}
			out.Suggested = append(out.Suggested, Suggestion{
				Symbol: found.symbol, Name: found.name, Reason: a.Why,
				Direction: strings.ToLower(a.Direction), Confidence: strings.ToLower(a.Confidence),
			})
		}
		for at := 1; at <= len(rows); at++ {
			ids := links[at]
			if len(ids) == 0 && !clear[at] {
				continue
			}
			if err := ReplaceLinks(pool, rows[at-1].ID, ids); err != nil {
				return out, err
			}
			out.Linked += len(ids)
		}
		last = rows[len(rows)-1].PublishedAt
		if err := putSetting(pool, analyseMarker, last, now); err != nil {
			return out, err
		}
		if len(rows) < analyseBatch {
			break
		}
	}
	return out, nil
}

type resolved struct {
	instrumentID string
	symbol       string
	name         string
	tracked      bool
}

// resolve maps the answer onto an instrument. A symbol the book already knows needs no lookup; a new
// one must be found in the market before it is believed, so an invented ticker is dropped.
func resolve(pool *sql.DB, client *http.Client, a Answer) (resolved, error) {
	if symbol := models.NormalizeSymbol(a.Symbol); symbol != "" {
		var id, name string
		err := pool.QueryRow("SELECT id, name FROM instruments WHERE symbol = ?", symbol).
			Scan(&id, &name)
		switch {
		case err == nil:
			return resolved{instrumentID: id, symbol: bare(symbol), name: name, tracked: true}, nil
		case err != sql.ErrNoRows:
			return resolved{}, err
		}
	}
	query := strings.TrimSpace(a.Name)
	if query == "" {
		return resolved{}, nil
	}
	hits, err := market.Search(client, query, nil)
	if err != nil {
		return resolved{}, err
	}
	for _, h := range hits {
		if h.Class != models.ClassStock || !indian(h) {
			continue
		}
		return resolved{symbol: bare(h.Code), name: h.Name}, nil
	}
	return resolved{}, nil
}

func indian(h market.Hit) bool {
	return h.Venue == "NSE" || h.Venue == "Bombay" ||
		strings.HasSuffix(h.Code, ".NS") || strings.HasSuffix(h.Code, ".BO")
}

func bare(symbol string) string {
	return strings.NewReplacer(".NS", "", ".BO", "").Replace(strings.ToUpper(symbol))
}

type pendingRow struct {
	ID          string
	Title       string
	PublishedAt string
}

func pending(pool *sql.DB, since string) ([]pendingRow, error) {
	rows, err := pool.Query(
		`SELECT id, title, published_at FROM news WHERE published_at > ?
		  ORDER BY published_at LIMIT ?`, since, analyseBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []pendingRow{}
	for rows.Next() {
		var r pendingRow
		if err := rows.Scan(&r.ID, &r.Title, &r.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func lines(rows []pendingRow) string {
	var b strings.Builder
	for i, r := range rows {
		fmt.Fprintf(&b, "%d. %s\n", i+1, r.Title)
	}
	return b.String()
}

// book is the one-line summary of what the analyser must not suggest: what is already tracked. A fund
// has no ticker to suggest, so only stocks are named.
func book(pool *sql.DB) string {
	rows, err := pool.Query(
		`SELECT symbol FROM instruments WHERE active = 1 AND class = 'stock'
		 UNION SELECT symbol FROM watchlist
		   JOIN instruments i ON i.symbol = watchlist.symbol
		  WHERE i.class = 'stock'
		 ORDER BY symbol`)
	if err != nil {
		return "(unavailable)"
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err == nil {
			out = append(out, bare(s))
		}
	}
	if len(out) == 0 {
		return "(nothing tracked yet)"
	}
	return strings.Join(out, ", ")
}

func hashOf(name string) string {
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
