package news

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/llm/provider"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/tstamp"
)

type fakeModel struct{ body string }

func (f fakeModel) Post(url, body string) (llm.HttpReply, error) {
	return llm.HttpReply{Status: 200, Body: f.body}, nil
}

func emptyAnswer() fakeModel {
	return fakeModel{body: `{"choices":[{"message":{"content":"{\"items\":[]}"}}],` +
		`"usage":{"prompt_tokens":10,"completion_tokens":2}}`}
}

func analysisDeps(t *testing.T) (*sql.DB, rules.Runtime) {
	t.Helper()
	pool := openPool(t)
	rt, err := rules.LoadRuntime(pool)
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	return pool, rt
}

func marker(t *testing.T, pool *sql.DB) string {
	t.Helper()
	v, err := settingValue(pool, analyseMarker)
	if err != nil {
		t.Fatalf("marker: %v", err)
	}
	return v
}

// The 08:30 catch-up must clear a weekend, not the first forty headlines of it.
func TestTheCatchUpDrainsTheBacklogAndAdvancesToWhatItRead(t *testing.T) {
	pool, rt := analysisDeps(t)
	base := time.Date(2026, 12, 7, 4, 30, 0, 0, time.UTC)
	for i := 0; i < 45; i++ {
		at := tstamp.From(base.Add(time.Duration(i) * time.Minute))
		if _, err := pool.Exec(
			`INSERT INTO news (id, published_at, title, publisher, url) VALUES (?, ?, ?, 'Mint', ?)`,
			ids.New(), at, fmt.Sprintf("Story %d", i), fmt.Sprintf("https://example.test/%d", i)); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.FixedZone("IST", 5*3600+1800)).UTC()
	res, err := Analyse(pool, emptyAnswer(),
		provider.ModelConfig{Provider: provider.Deepseek, Model: "deepseek-chat", APIKey: "test"}, &rt, now)
	if err != nil {
		t.Fatalf("analyse: %v", err)
	}
	if res.Headlines != 45 {
		t.Fatalf("a 45-headline backlog read %d", res.Headlines)
	}
	want := tstamp.From(base.Add(44 * time.Minute))
	if got := marker(t, pool); got != want {
		t.Fatalf("marker %q, want the last headline read %q", got, want)
	}
}

func TestNothingIsAskedBeforeThePreOpen(t *testing.T) {
	pool, rt := analysisDeps(t)
	if _, err := pool.Exec(
		`INSERT INTO news (id, published_at, title, publisher, url)
		 VALUES (?, ?, 'Story', 'Mint', 'https://example.test/a')`,
		ids.New(), tstamp.From(time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC))); err != nil {
		t.Fatalf("insert: %v", err)
	}
	early := time.Date(2026, 12, 7, 8, 0, 0, 0, time.FixedZone("IST", 5*3600+1800)).UTC()
	res, err := Analyse(pool, emptyAnswer(),
		provider.ModelConfig{Provider: provider.Deepseek, Model: "deepseek-chat", APIKey: "test"}, &rt, early)
	if err != nil {
		t.Fatalf("analyse: %v", err)
	}
	if res.Headlines != 0 {
		t.Fatalf("08:00 read %d headlines", res.Headlines)
	}
	if got := marker(t, pool); got != "" {
		t.Fatalf("the marker moved before the window: %q", got)
	}
}
