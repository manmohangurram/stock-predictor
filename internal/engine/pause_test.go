package engine

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/config"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/runs"
)

type capturingModel struct {
	calls  int
	bodies []string
}

func (m *capturingModel) Post(url, body string) (llm.HttpReply, error) {
	m.calls++
	m.bodies = append(m.bodies, body)
	return llm.HttpReply{
		Status: 200,
		Body: `{"choices":[{"message":{"content":"{\"pass_reason\":\"nothing worth doing today\"}"}}],` +
			`"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
	}, nil
}

func pauseForToday(t *testing.T, p *sql.DB, purses ...string) {
	t.Helper()
	today := time.Now().UTC().Add(330 * time.Minute).Format("2006-01-02")
	list := purses
	if len(list) == 0 {
		list = []string{rules.PurseStock}
	}
	patch := rules.PausePatch{Purses: map[string]rules.PauseSpanPatch{}}
	for _, purse := range list {
		patch.Purses[purse] = rules.PauseSpanPatch{From: &today, To: &today}
	}
	if err := rules.SetPause(p, patch); err != nil {
		t.Fatal(err)
	}
}

func TestAPausedMonthAsksForSelfFunding(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	id := ids.New()
	if _, err := p.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(
		`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, state, mode)
         VALUES (?, ?, 10, 100, ?, 'open', 'long')`,
		ids.New(), id, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	pauseForToday(t, p)

	model := &capturingModel{}
	deps := &EngineDeps{Pool: p, Runtime: rules.DefaultRuntime(), Transport: model}
	runID, err := runs.Start(p, runs.PlanStock, runs.TriggerManual, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := planBookWith(deps, time.Now().UTC(), llm.ScopeStock, &runID, "", true); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("paused with a book must still ask, so a sell can be proposed: got %d", model.calls)
	}
	if !strings.Contains(model.bodies[0], "self-funded") {
		t.Fatalf("the prompt does not state the rule: %s", model.bodies[0])
	}
	if strings.Contains(model.bodies[0], "You may spend at most") {
		t.Fatal("a self-funded month must not offer a cash cap")
	}
}

func TestAPurseTheWindowDoesNotNameKeepsBuying(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	id := ids.New()
	if _, err := p.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'SBIN.NS', 'stock', 'State Bank of India', 'INR', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(
		`INSERT INTO positions (id, instrument_id, qty, avg_cost, opened_at, state, mode)
         VALUES (?, ?, 20, 760, ?, 'open', 'trade')`,
		ids.New(), id, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	pauseForToday(t, p, rules.PurseStock, rules.PurseFund)

	model := &capturingModel{}
	deps := &EngineDeps{Pool: p, Runtime: rules.DefaultRuntime(), Transport: model}
	runID, err := runs.Start(p, runs.PlanTrade, runs.TriggerManual, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := planBookWith(deps, time.Now().UTC(), llm.ScopeTrade, &runID, "", true); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("the short-term purse was not paused, so it must ask: %d", model.calls)
	}
	if strings.Contains(model.bodies[0], "self-funded") {
		t.Fatal("the trade plan was told to self-fund although its purse is free")
	}
}

func TestAPausedMonthWithAnEmptyBookAsksNothing(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")
	if _, err := p.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, ids.New()); err != nil {
		t.Fatal(err)
	}
	pauseForToday(t, p)

	model := &capturingModel{}
	deps := &EngineDeps{Pool: p, Runtime: rules.DefaultRuntime(), Transport: model}
	runID, err := runs.Start(p, runs.PlanStock, runs.TriggerManual, nil)
	if err != nil {
		t.Fatal(err)
	}
	asked, note, err := planBookWith(deps, time.Now().UTC(), llm.ScopeStock, &runID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if asked || model.calls != 0 {
		t.Fatalf("an empty book has nothing to sell: asked=%v calls=%d", asked, model.calls)
	}
	if !strings.Contains(note, "self-funded") {
		t.Fatalf("the note does not say why: %q", note)
	}
}

// The purse the window does not name keeps its allowance and keeps asking.
