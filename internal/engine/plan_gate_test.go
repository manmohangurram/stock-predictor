package engine

import (
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/config"
	"stock-predictor/internal/llm"
	"stock-predictor/internal/rules"
)

func TestTheStockPlanWaitsItsDays(t *testing.T) {
	p := pool(t)
	if err := rules.Seed(p); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.KeyEnvName("deepseek"), "test-key")

	sched := rules.DefaultPlanSchedule()
	sched.Stock.Days = 3
	if err := rules.PutPlanSchedule(p, sched); err != nil {
		t.Fatal(err)
	}
	// 10:00 IST, after the open, on a day the plan already ran.
	now := time.Date(2026, 12, 3, 4, 30, 0, 0, time.UTC)
	mustExec(t, p,
		`INSERT INTO settings (key, value, updated_at) VALUES ('stock_plan_last', '2026-12-03', '')`)

	model := &capturingModel{}
	deps := &EngineDeps{Pool: p, Runtime: rules.DefaultRuntime(), Transport: model}
	asked, note, err := planBookWith(deps, now, llm.ScopeStock, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if asked || model.calls != 0 {
		t.Fatalf("asked inside the interval: asked=%v calls=%d", asked, model.calls)
	}
	if !strings.Contains(note, "3-day") {
		t.Fatalf("the note does not say why: %q", note)
	}

	// Three days later the same marker no longer holds it back: the call is made.
	later := now.AddDate(0, 0, 3)
	mustExec(t, p, `UPDATE settings SET value = '2026-11-30' WHERE key = 'stock_plan_last'`)
	if _, _, err := planBookWith(deps, later, llm.ScopeStock, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("three days have passed, so the plan is due: calls=%d", model.calls)
	}
}
