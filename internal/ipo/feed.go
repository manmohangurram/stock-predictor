package ipo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"stock-predictor/internal/db/repo"
	"stock-predictor/internal/httpx"
	"stock-predictor/internal/rules"
)

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"

// Hit is one candidate the search offers: everything the cache holds, for the form to prefill.
type Hit struct {
	Symbol    string   `json:"symbol"`
	Name      string   `json:"name"`
	PriceLow  *float64 `json:"price_low"`
	PriceHigh *float64 `json:"price_high"`
	Board     string   `json:"board"`
	OpensAt   *string  `json:"opens_at"`
	ClosesAt  *string  `json:"closes_at"`
	Status    string   `json:"status"`
	SyncedAt  string   `json:"synced_at"`
}

// Detail is what only the issue's own page carries: the bid lot, which is the smallest
// application and therefore the quantity's starting value.
type Detail struct {
	Symbol    string   `json:"symbol"`
	Name      string   `json:"name"`
	Lot       *float64 `json:"lot"`
	MinOrder  *float64 `json:"min_order"`
	FaceValue string   `json:"face_value"`
}

type nseIssue struct {
	CompanyName string `json:"companyName"`
	Symbol      string `json:"symbol"`
	IssuePrice  string `json:"issuePrice"`
	IssueStart  string `json:"issueStartDate"`
	IssueEnd    string `json:"issueEndDate"`
	Series      string `json:"series"`
	Segment     string `json:"segment"`
	Status      string `json:"status"`
}

type pastIssue struct {
	CompanyName  string `json:"company"`
	Symbol       string `json:"symbol"`
	IssuePrice   string `json:"priceRange"`
	IssueStart   string `json:"ipoStartDate"`
	IssueEnd     string `json:"ipoEndDate"`
	SecurityType string `json:"securityType"`
	ListingDate  string `json:"listingDate"`
}

// Sync replaces the cache with today's list, plus recent past issues so a listing day can be found
// after NSE drops the issue from its current list. A failure rolls it back, so the cache never
// half-lists the exchange.
func Sync(pool *sql.DB, rt *rules.Runtime, now time.Time) (int, error) {
	client, err := httpx.ClientWith(rt, 25, userAgent)
	if err != nil {
		return 0, err
	}
	upcoming, err := fetchList(client, "/api/all-upcoming-issues?category=ipo")
	if err != nil {
		return 0, err
	}
	current, err := fetchList(client, "/api/ipo-current-issue")
	if err != nil {
		return 0, err
	}
	past, err := fetchPast(client)
	if err != nil {
		return 0, err
	}
	merged := mergeIssues(past, upcoming, current)
	if len(merged) == 0 {
		return 0, fmt.Errorf("NSE answered with no issues — the list is left as it was")
	}

	issues := make([]repo.NSEIssue, 0, len(merged))
	for _, issue := range merged {
		low, high := parseBand(issue.IssuePrice)
		issues = append(issues, repo.NSEIssue{
			Symbol:    strings.TrimSpace(issue.Symbol),
			Name:      strings.TrimSpace(issue.CompanyName),
			PriceLow:  nullable(low),
			PriceHigh: nullable(high),
			Board:     board(issue),
			OpensAt:   nullableStringValue(parseDay(issue.IssueStart)),
			ClosesAt:  nullableStringValue(parseDay(issue.IssueEnd)),
			Status:    issue.Status,
		})
	}
	if err := repo.For(pool).NSEIssues.ReplaceAll(issues, now); err != nil {
		return 0, err
	}
	return len(merged), nil
}

// Lookup answers from the cache, by name or symbol. It never touches the network.
func Lookup(pool *sql.DB, query string, limit int) ([]Hit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []Hit{}, nil
	}
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	like := "%" + strings.ToLower(q) + "%"
	stored, err := repo.For(pool).NSEIssues.Lookup(like, strings.ToLower(q), limit)
	if err != nil {
		return nil, err
	}
	out := make([]Hit, 0, len(stored))
	for _, s := range stored {
		out = append(out, Hit{
			Symbol: s.Symbol, Name: s.Name, PriceLow: s.PriceLow, PriceHigh: s.PriceHigh,
			Board: s.Board, OpensAt: s.OpensAt, ClosesAt: s.ClosesAt, Status: s.Status,
			SyncedAt: s.SyncedAt,
		})
	}
	return out, nil
}

// Sheet reads the issue's own page for the bid lot. One request, on the one call that matters.
// Sheet reads the issue's own page for the bid lot. NSE answers this in ~5 s and the same issue is
// opened more than once, so the parsed answer is kept briefly.
func Sheet(rt *rules.Runtime, symbol string) (Detail, error) {
	key := strings.ToUpper(strings.TrimSpace(symbol))
	if cached, ok := sheetCache.Load(key); ok {
		if entry := cached.(sheetEntry); time.Since(entry.at) < sheetTTL {
			return entry.detail, nil
		}
	}
	detail, err := fetchSheet(rt, symbol)
	if err != nil {
		return Detail{}, err
	}
	sheetCache.Store(key, sheetEntry{detail: detail, at: time.Now()})
	return detail, nil
}

type sheetEntry struct {
	detail Detail
	at     time.Time
}

var sheetCache sync.Map

const sheetTTL = 10 * time.Minute

func fetchSheet(rt *rules.Runtime, symbol string) (Detail, error) {
	client, err := httpx.ClientWith(rt, 25, userAgent)
	if err != nil {
		return Detail{}, err
	}
	series := "EQ"
	body, err := get(client, "/api/ipo-detail?symbol="+url.QueryEscape(symbol)+"&series="+series)
	if err != nil {
		return Detail{}, err
	}
	var payload struct {
		CompanyName string `json:"companyName"`
		IssueInfo   struct {
			DataList []struct {
				Title string `json:"title"`
				Value string `json:"value"`
			} `json:"dataList"`
		} `json:"issueInfo"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Detail{}, fmt.Errorf("the issue sheet did not parse: %w", err)
	}
	sheet := Detail{Symbol: strings.TrimSpace(symbol)}
	for _, field := range payload.IssueInfo.DataList {
		switch strings.ToLower(strings.TrimSpace(field.Title)) {
		case "bid lot":
			sheet.Lot = firstNumber(field.Value)
		case "minimum order quantity":
			sheet.MinOrder = firstNumber(field.Value)
		case "face value":
			sheet.FaceValue = strings.TrimSpace(field.Value)
		case "title":
			sheet.Name = strings.TrimSpace(field.Value)
		}
	}
	if sheet.Name == "" {
		sheet.Name = strings.TrimSpace(payload.CompanyName)
	}
	return sheet, nil
}

func fetchList(client *http.Client, path string) ([]nseIssue, error) {
	body, err := get(client, path)
	if err != nil {
		return nil, err
	}
	var issues []nseIssue
	if err := json.Unmarshal(body, &issues); err != nil {
		return nil, fmt.Errorf("NSE's list did not parse: %w", err)
	}
	return issues, nil
}

func fetchPast(client *http.Client) ([]nseIssue, error) {
	body, err := get(client, "/api/past-issues?category=ipo&type=ipo")
	if err != nil {
		return nil, err
	}
	return parsePastIssues(body)
}

func parsePastIssues(body []byte) ([]nseIssue, error) {
	var raw []pastIssue
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("NSE's past issue list did not parse: %w", err)
	}
	out := make([]nseIssue, 0, len(raw))
	for _, p := range raw {
		status := "Past"
		if parseDay(p.ListingDate) != "" {
			status = "Listed"
		}
		out = append(out, nseIssue{
			CompanyName: strings.TrimSpace(p.CompanyName),
			Symbol:      strings.TrimSpace(p.Symbol),
			IssuePrice:  strings.TrimSpace(p.IssuePrice),
			IssueStart:  p.IssueStart,
			IssueEnd:    p.IssueEnd,
			Series:      p.SecurityType,
			Status:      status,
		})
	}
	return out, nil
}

func get(client *http.Client, path string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, "https://www.nseindia.com"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Referer", "https://www.nseindia.com/market-data/all-upcoming-issues-ipo")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("NSE did not answer: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("NSE answered %d for %s", resp.StatusCode, path)
	}
	return body, nil
}

// Every list in one, later lists winning.
func mergeIssues(lists ...[]nseIssue) []nseIssue {
	bySymbol := map[string]nseIssue{}
	order := []string{}
	add := func(list []nseIssue) {
		for _, issue := range list {
			symbol := strings.TrimSpace(issue.Symbol)
			if symbol == "" {
				continue
			}
			if _, seen := bySymbol[symbol]; !seen {
				order = append(order, symbol)
			}
			bySymbol[symbol] = issue
		}
	}
	for _, list := range lists {
		add(list)
	}
	out := make([]nseIssue, 0, len(order))
	for _, symbol := range order {
		out = append(out, bySymbol[symbol])
	}
	return out
}

var bandPattern = regexp.MustCompile(`(?i)rs\.?\s*([0-9]+(?:\.[0-9]+)?)(?:\s*(?:to|-|–)\s*(?:rs\.?\s*)?([0-9]+(?:\.[0-9]+)?))?`)

// `"Rs.142 to Rs.152"` → 142, 152; `"Rs.81"` → 81, 81.
func parseBand(raw string) (float64, float64) {
	m := bandPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return 0, 0
	}
	low, _ := strconv.ParseFloat(m[1], 64)
	high := low
	if m[2] != "" {
		high, _ = strconv.ParseFloat(m[2], 64)
	}
	return low, high
}

var numberPattern = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)

func firstNumber(raw string) *float64 {
	m := numberPattern.FindString(strings.ReplaceAll(raw, ",", ""))
	if m == "" {
		return nil
	}
	v, err := strconv.ParseFloat(m, 64)
	if err != nil || v <= 0 {
		return nil
	}
	return &v
}

// `02-Dec-2026` → `2026-12-02`, and the current list's `2026-12-03 00:00:00` too.
func parseDay(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{"02-Jan-2006", "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.Format("2006-01-02")
		}
	}
	return ""
}

func board(issue nseIssue) string {
	if strings.EqualFold(strings.TrimSpace(issue.Series), "SME") ||
		strings.EqualFold(strings.TrimSpace(issue.Segment), "SME") {
		return "SME"
	}
	return "Equity"
}

func nullable(v float64) *float64 {
	if v <= 0 {
		return nil
	}
	return &v
}

func nullableStringValue(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
