package scan

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"stock-predictor/internal/db"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/market"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"strings"
	"testing"
	"time"
)

func TestParseVerdictsReadsJSONFromProse(t *testing.T) {
	reply := "Here are the verdicts:\n```json\n" +
		`{"verdicts":[` +
		`{"symbol":"TCS.NS","verdict":"monitor"},` +
		`{"symbol":"IDEA.NS","verdict":"pass"},` +
		`{"symbol":"SBIN.NS","verdict":"sideways"}]}` +
		"\n```\nThat is all."
	got, err := parseVerdicts(reply)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got["TCS.NS"] != "monitor" {
		t.Errorf("TCS.NS = %q, want monitor", got["TCS.NS"])
	}
	if got["IDEA.NS"] != "pass" {
		t.Errorf("IDEA.NS = %q, want pass", got["IDEA.NS"])
	}
	if got["SBIN.NS"] != "suggest" {
		t.Errorf("unknown verdict = %q, want suggest", got["SBIN.NS"])
	}
}

func TestParseVerdictsRejectsProseWithoutJSON(t *testing.T) {
	if _, err := parseVerdicts("nothing to see here"); err == nil {
		t.Fatal("expected an error when the reply carries no JSON object")
	}
}

func TestLookupVerdictAcceptsTheBareTicker(t *testing.T) {
	verdicts := map[string]string{"TCS": "pass"}
	if got := lookupVerdict(verdicts, "TCS.NS"); got != "pass" {
		t.Fatalf("lookup = %q, want pass", got)
	}
	if got := lookupVerdict(verdicts, "SBIN.NS"); got != "" {
		t.Fatalf("missing symbol = %q, want empty", got)
	}
}

// steadySeries rises for 192 sessions and then plateaus: the screen's idea of a turn.
func steadySeries() []float64 {
	out := make([]float64, 0, 252)
	for i := 0; i < 192; i++ {
		out = append(out, 100+28*float64(i)/191)
	}
	for i := 0; i < 60; i++ {
		out = append(out, 128+0.01*float64(i%2))
	}
	return out
}

type scanSource struct {
	series []float64
}

func (s scanSource) Bars(string) ([]models.Bar, error) { return nil, nil }
func (s scanSource) Intraday(string, string, string) ([]models.Bar, error) {
	return nil, nil
}
func (s scanSource) News(string) ([]models.Headline, error) { return nil, nil }
func (s scanSource) Constituents() ([]market.Constituent, error) {
	return []market.Constituent{{Symbol: "AAA.NS", Name: "Alpha Auto"}}, nil
}
func (s scanSource) Closes([]string) (map[string][]float64, error) {
	return map[string][]float64{"AAA.NS": s.series}, nil
}

type recordedTransport struct {
	reply string
	body  string
	ts    int64
}

func (r *recordedTransport) Post(url, body string) (llm.HttpReply, error) {
	r.body = body
	r.ts++
	return llm.HttpReply{Status: 200, Body: r.reply}, nil
}

func chatReply(content string) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 2},
	})
	return string(b)
}

func scanDB(t *testing.T) *sql.DB {
	t.Helper()
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "scan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	t.Setenv("DEEPSEEK_API_KEY", "test-key")
	return pool
}

// The prompt must carry the numbers table and the reply must put the name on the watchlist.
func TestSuggestFillsThePromptAndAddsTheStock(t *testing.T) {
	pool := scanDB(t)
	tr := &recordedTransport{reply: chatReply(`{"verdicts":[{"symbol":"AAA.NS","verdict":"suggest"}]}`)}
	report, err := Run(pool, scanSource{series: steadySeries()}, time.Now().UTC(),
		&Gate{Transport: tr, Runtime: rules.DefaultRuntime()})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Gated || report.Suggested != 1 || report.Admitted != 1 {
		t.Fatalf("report = %+v, want one gated suggestion admitted", report)
	}
	if tr.ts != 1 {
		t.Fatalf("transport calls = %d, want 1", tr.ts)
	}
	for _, want := range []string{"SYMBOL | NAME", "6M%", "AAA.NS", "Alpha Auto", "128.01"} {
		if !strings.Contains(tr.body, want) {
			t.Fatalf("request body is missing %q", want)
		}
	}
	if strings.Contains(tr.body, "{{table}}") {
		t.Fatal("the template placeholder reached the model unfilled")
	}
	var addedBy, state, name string
	if err := pool.QueryRow(
		"SELECT added_by, state, name FROM watchlist WHERE symbol = 'AAA.NS'").
		Scan(&addedBy, &state, &name); err != nil {
		t.Fatalf("the suggestion was not written to the watchlist: %v", err)
	}
	if addedBy != "model" || state != "turning" || name != "Alpha Auto" {
		t.Fatalf("row = %s/%s/%s, want model/turning/Alpha Auto", addedBy, state, name)
	}
	var calls int
	if err := pool.QueryRow(
		"SELECT COUNT(*) FROM api_calls WHERE prompt_template = 'watch_v1'").Scan(&calls); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("watch_v1 audit rows = %d, want 1", calls)
	}
}

func TestPassAddsNothing(t *testing.T) {
	pool := scanDB(t)
	tr := &recordedTransport{reply: chatReply(`{"verdicts":[{"symbol":"AAA.NS","verdict":"pass"}]}`)}
	report, err := Run(pool, scanSource{series: steadySeries()}, time.Now().UTC(),
		&Gate{Transport: tr, Runtime: rules.DefaultRuntime()})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Gated || report.Passed != 1 || report.Admitted != 0 {
		t.Fatalf("report = %+v, want one pass and no admission", report)
	}
	var n int
	if err := pool.QueryRow("SELECT COUNT(*) FROM watchlist").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("pass wrote %d rows", n)
	}
}

func TestMonitorAddsItAsWatching(t *testing.T) {
	pool := scanDB(t)
	tr := &recordedTransport{reply: chatReply(`{"verdicts":[{"symbol":"AAA.NS","verdict":"monitor"}]}`)}
	report, err := Run(pool, scanSource{series: steadySeries()}, time.Now().UTC(),
		&Gate{Transport: tr, Runtime: rules.DefaultRuntime()})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Gated || report.Monitored != 1 || report.Admitted != 1 {
		t.Fatalf("report = %+v, want one monitor admitted", report)
	}
	var state string
	if err := pool.QueryRow("SELECT state FROM watchlist WHERE symbol = 'AAA.NS'").Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "watching" {
		t.Fatalf("state = %q, want watching", state)
	}
}
