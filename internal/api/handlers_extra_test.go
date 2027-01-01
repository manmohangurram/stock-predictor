package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/rules"
)

func TestTheMarketReadsTheDataNotACalendar(t *testing.T) {
	state, reason := marketStateFor(false, 600, true)
	if state != "closed" || reason != "Weekend" {
		t.Fatalf("%s %s", state, reason)
	}
	state, _ = marketStateFor(true, 9*60, true)
	if state != "closed" {
		t.Fatal("before the open")
	}
	state, _ = marketStateFor(true, 10*60, true)
	if state != "open" {
		t.Fatal("in session with prices")
	}
	state, _ = marketStateFor(true, 10*60, false)
	if state != "holiday" {
		t.Fatal("in session with no prices is a holiday reading")
	}
	state, reason = marketStateFor(true, 9*60+30, false)
	if state != "open" || reason == "" {
		t.Fatal("the first price has not landed yet")
	}
}

func TestTheMarketEndpointAnswersWithTheAgreedShape(t *testing.T) {
	_, r, _ := setup(t)
	code, body := do(t, r, http.MethodGet, "/api/market", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var v map[string]any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if v["session"] != "09:15–15:30 IST, Mon–Fri" || v["holiday_calendar"] != false {
		t.Fatalf("%v", v)
	}
	if _, ok := v["state"]; !ok {
		t.Fatal("no state")
	}
}

func TestTheScheduleComesFromTheScheduler(t *testing.T) {
	_, r, _ := setup(t)
	code, body := do(t, r, http.MethodGet, "/api/schedule", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var v struct {
		Prompts []map[string]any `json:"prompts"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Prompts) != 6 {
		t.Fatalf("%+v", v.Prompts)
	}
	want := []string{"plan_stock", "plan_fund", "plan_trade", "poll", "wire", "ipo"}
	for i, p := range want {
		if v.Prompts[i]["prompt"] != p {
			t.Fatalf("%d: want %q, got %+v", i, p, v.Prompts[i])
		}
		if v.Prompts[i]["next_due_at"] == nil {
			t.Fatalf("%s has no next due time: %+v", p, v.Prompts[i])
		}
	}
}

func TestTheScheduleNamesTheConfiguredTimes(t *testing.T) {
	pool, r, _ := setup(t)
	if err := rules.PutPlanSchedule(pool, rules.DefaultPlanSchedule()); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodGet, "/api/schedule", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var v struct {
		Prompts []struct {
			Prompt string  `json:"prompt"`
			Rule   string  `json:"rule"`
			Next   *string `json:"next_due_at"`
		} `json:"prompts"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Prompts) != 6 {
		t.Fatalf("%+v", v.Prompts)
	}
	if v.Prompts[0].Rule != "once a day, at the open" {
		t.Fatalf("stock rule: %q", v.Prompts[0].Rule)
	}
	if !strings.Contains(v.Prompts[2].Rule, "09:05–10:00 every 15 min") ||
		!strings.Contains(v.Prompts[2].Rule, "14:45–15:15 every 15 min") {
		t.Fatalf("trade rule: %q", v.Prompts[2].Rule)
	}
	if v.Prompts[2].Next == nil {
		t.Fatal("a trade attempt is always ahead inside five weekdays")
	}
	if !strings.Contains(v.Prompts[3].Rule, "in session") {
		t.Fatalf("poll rule: %q", v.Prompts[3].Rule)
	}
	if !strings.Contains(v.Prompts[4].Rule, "08:30") {
		t.Fatalf("wire rule: %q", v.Prompts[4].Rule)
	}
}

func TestTheCallsPagerCountsTheFilteredTotal(t *testing.T) {
	pool, r, id := setup(t)
	for i := 0; i < 3; i++ {
		if _, err := pool.Exec(
			`INSERT INTO api_calls (id, ts, endpoint, purpose, prompt_template)
             VALUES (?, ?, 'chat', 'decide INFY.NS', 'decide_v1')`,
			ids.New(), time.Now().UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(
		`INSERT INTO api_calls (id, ts, endpoint, purpose) VALUES (?, ?, 'search', 'search INFY.NS')`,
		ids.New(), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	_ = id
	req := withAuth(httptest.NewRequest(http.MethodGet, "/api/calls?call=chat&limit=2", nil))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("x-total-count"); got != "3" {
		t.Fatalf("filtered total %q", got)
	}
	var rows []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("page size %d", len(rows))
	}
}

func TestTheFacetsComeFromTheData(t *testing.T) {
	pool, r, _ := setup(t)
	if _, err := pool.Exec(
		`INSERT INTO api_calls (id, ts, endpoint, purpose, prompt_template)
         VALUES (?, ?, 'chat', 'decide INFY.NS', 'decide_v1')`, ids.New(), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodGet, "/api/calls/facets", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var v map[string][]string
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if len(v["calls"]) != 1 || v["calls"][0] != "chat" {
		t.Fatalf("%v", v)
	}
}

func TestAnInstrumentCanStillBeAdded(t *testing.T) {
	pool, r, _ := setup(t)
	for i := 0; i < 2; i++ {
		code, body := do(t, r, http.MethodPost, "/api/instruments", map[string]any{
			"code": "TCS.NS", "name": "Tata Consultancy Services", "class": "stock",
		}, nil)
		if code != http.StatusOK {
			t.Fatalf("add %d: %d %s", i, code, body)
		}
		var row struct{ ID, Symbol string }
		if err := json.Unmarshal(body, &row); err != nil {
			t.Fatal(err)
		}
		if row.ID == "" || row.Symbol != "TCS.NS" {
			t.Fatalf("add %d answered %s", i, body)
		}
	}
	var n int
	if err := pool.QueryRow("SELECT COUNT(*) FROM instruments WHERE symbol = 'TCS.NS'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("adding twice made %d rows", n)
	}
}

func TestAMutualFundFromSearchGetsItsInstrumentRow(t *testing.T) {
	pool, r, _ := setup(t)
	dead := "http://127.0.0.1:9"
	if err := rules.SetSettings(pool, rules.SettingsPatch{Proxy: &dead}); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodPost, "/api/instruments", map[string]any{
		"code": "0P0000XW77.BO", "name": "Anjali Mutual Fund Direct Growth", "class": "mutual_fund",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("add fund: %d %s", code, body)
	}
	code, body = do(t, r, http.MethodGet, "/api/instruments/0P0000XW77.BO/analysis", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("analysis: %d %s", code, body)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	inst, _ := got["instrument"].(map[string]any)
	if inst["symbol"] != "0P0000XW77.BO" || inst["class"] != "mutual_fund" {
		t.Fatalf("instrument %v", inst)
	}
}

func TestInstrumentAnalysisKeepsItsOwnOlderSignals(t *testing.T) {
	pool, r, id := setup(t)
	other := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'TCS.NS', 'stock', 'TCS', 'INR', 1)`, other); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < 55; i++ {
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, created_at, status, mode)
             VALUES (?, ?, 'BUY', 1, 100, ?, 'approved', 'long')`,
			ids.New(), other, now.Add(-time.Duration(i)*time.Minute).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, created_at, status, mode)
             VALUES (?, ?, 'BUY', 1, 100, ?, 'approved', 'long')`,
			ids.New(), id, now.AddDate(0, 0, -10-i).Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	code, body := do(t, r, http.MethodGet, "/api/instruments/INFY.NS/analysis", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var got struct {
		Signals []SignalRow `json:"signals"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Signals) != 5 {
		t.Fatalf("expected the instrument's own five signals, got %d", len(got.Signals))
	}
}
