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

// A story that moves two companies carries two chips; the second item must not erase the first.
func TestOneHeadlineCanLinkTwoCompanies(t *testing.T) {
	pool, rt := analysisDeps(t)
	infy := instrument(t, pool, "INFY.NS", "Infosys")
	tcs := instrument(t, pool, "TCS.NS", "Tata Consultancy Services")
	newsID := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO news (id, published_at, title, publisher, url)
		 VALUES (?, ?, 'IT springs back as AI fears ease', 'Mint', 'https://example.test/it')`,
		newsID, tstamp.From(time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC))); err != nil {
		t.Fatalf("insert: %v", err)
	}
	body := `{"choices":[{"message":{"content":"{\"items\":[` +
		`{\"i\":1,\"symbol\":\"INFY.NS\",\"name\":\"Infosys\",\"direction\":\"up\",\"confidence\":\"high\",\"why\":\"deal wins\"},` +
		`{\"i\":1,\"symbol\":\"TCS.NS\",\"name\":\"Tata Consultancy Services\",\"direction\":\"up\",\"confidence\":\"high\",\"why\":\"deal wins\"}` +
		`]}"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("IST", 5*3600+1800)).UTC()
	res, err := Analyse(pool, fakeModel{body: body},
		provider.ModelConfig{Provider: provider.Deepseek, Model: "deepseek-chat", APIKey: "test"}, &rt, now)
	if err != nil {
		t.Fatalf("analyse: %v", err)
	}
	links, err := linksForTest(t, pool, newsID)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[infy] != ByModel || links[tcs] != ByModel {
		t.Fatalf("want both companies linked, got %v", links)
	}
	if res.Linked != 2 {
		t.Fatalf("linked count %d", res.Linked)
	}
	if got := column(t, pool, newsID); got.Valid {
		t.Fatalf("two companies name neither in the prompt column, got %v", got)
	}
}
