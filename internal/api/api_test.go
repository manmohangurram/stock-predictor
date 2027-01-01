package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/auth"
	"stock-predictor/internal/config"
	"stock-predictor/internal/db"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/rules"
	"stock-predictor/internal/trades"
)

// testToken is the access token setup signs in with, so every existing test exercises the route
// it was written for rather than the gate.
var testToken string

func withAuth(req *http.Request) *http.Request {
	if testToken != "" {
		req.Header.Set("Authorization", "Bearer "+testToken)
	}
	return req
}

func setup(t *testing.T) (*sql.DB, *gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	pool, err := db.ConnectAndMigrate(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	id := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO instruments (id, symbol, class, name, currency, active)
         VALUES (?, 'INFY.NS', 'stock', 'Infosys', 'INR', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.EnsureMonth(pool, models.ModeLong, "", 100_000, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{PublicURL: "https://example.in", SecretKey: []byte("0123456789abcdef0123456789abcdef")}
	st := NewState(pool, cfg)
	st.Manual = make(chan ManualRequest, 8)
	if _, err := auth.Create(pool, "admin", "a-long-test-password", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	admin, err := auth.Current(pool)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := auth.Issue(pool, auth.SigningKey(string(cfg.SecretKey)), admin, "test", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	testToken = tokens.Access
	return pool, Router(st), id
}

func do(t *testing.T, r *gin.Engine, method, path string, body any, headers map[string]string) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if testToken != "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+testToken)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func TestTheInstrumentPagePathIsTheOneTheUiCalls(t *testing.T) {
	_, r, _ := setup(t)
	code, body := do(t, r, http.MethodGet, "/api/instruments/INFY.NS/analysis", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var v map[string]any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if _, ok := v["instrument"]; !ok {
		t.Fatalf("%v", v)
	}
	// No bars means no indicators: null, never an empty object the page treats as present.
	if v["indicators"] != nil {
		t.Fatalf("indicators without bars must be null: %v", v["indicators"])
	}
}

func TestHealth(t *testing.T) {
	_, r, _ := setup(t)
	code, _ := do(t, r, http.MethodGet, "/api/health", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
}

func TestTheDashboardCarriesTheBookAndAnswers304(t *testing.T) {
	pool, r, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	pending := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, status, mode)
         VALUES (?, ?, 'BUY', 5, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long')`,
		pending, id, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodGet, "/api/dashboard?mode=long", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var dash Dashboard
	if err := json.Unmarshal(body, &dash); err != nil {
		t.Fatal(err)
	}
	if len(dash.Positions) != 1 || dash.Positions[0].Qty != 10 {
		t.Fatalf("%+v", dash.Positions)
	}
	if dash.Budget != 100_000 || dash.Available != 99_000 {
		t.Fatalf("budget %v available %v", dash.Budget, dash.Available)
	}
	// The queue moved to its own endpoint; the dashboard carries the book and the last fills.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, carried := raw["signals"]; carried {
		t.Fatal("the dashboard still carries the decision queue")
	}

	code, body = do(t, r, http.MethodGet, "/api/decisions?status=pending&mode=all", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var page DecisionPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 1 || page.Rows[0].ID != pending {
		t.Fatalf("the pending decision did not come back by its uuid: %+v", page.Rows)
	}
	if page.Counts["pending"] != 1 {
		t.Fatalf("counts: %+v", page.Counts)
	}
	if page.Available["stock"] != 99_000 {
		t.Fatalf("the stock purse did not come back: %+v", page.Available)
	}

	req := withAuth(httptest.NewRequest(http.MethodGet, "/api/dashboard?mode=long", nil))
	req.Header.Set("If-None-Match", "")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no etag")
	}
	code, body = do(t, r, http.MethodGet, "/api/dashboard?mode=long", nil,
		map[string]string{"If-None-Match": etag})
	if code != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("%d %q", code, body)
	}
	// An in-place change must move the tag: an edit changes no id.
	if err := trades.Record(pool, id, trades.SideBuy, 1, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	code, _ = do(t, r, http.MethodGet, "/api/dashboard?mode=long", nil,
		map[string]string{"If-None-Match": etag})
	if code != http.StatusOK {
		t.Fatalf("a changed book answered %d", code)
	}
}

func TestApprovingASignalRecordsTheFillAndItAppearsImmediately(t *testing.T) {
	pool, r, id := setup(t)
	signalUUID := ids.New()
	_, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, stop, target, valid_until,
            reason_json, created_at, status, mode)
         VALUES (?, ?, 'BUY', 10, 100, 95, 110, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long')`,
		signalUUID, id, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodPost, "/api/signals/"+signalUUID+"/approve",
		map[string]any{"qty": 10, "price": 100}, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	_, body = do(t, r, http.MethodGet, "/api/trades", nil, nil)
	var rows []trades.Trade
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Qty != 10 {
		t.Fatalf("%+v", rows)
	}
	var stop sql.NullFloat64
	var target sql.NullFloat64
	if err := pool.QueryRow("SELECT stop, target FROM positions").Scan(&stop, &target); err != nil {
		t.Fatal(err)
	}
	if !stop.Valid || stop.Float64 != 95 || !target.Valid || target.Float64 != 110 {
		t.Fatalf("the exit plan did not follow the fill: %+v %+v", stop, target)
	}
}

// Discovery writes a symbol it has only met as an inactive instrument, which the ledger does not
// show. Buying it must put it back in the book, or the fill appears in the fills and the holding
// appears nowhere.
func TestBuyingADiscoveredSymbolPutsItInTheBook(t *testing.T) {
	pool, r, id := setup(t)
	if _, err := pool.Exec("UPDATE instruments SET active = 0 WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.EnsureMonth(pool, models.ModeTrade, "", 100_000, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	signalUUID := ids.New()
	_, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, status, mode)
         VALUES (?, ?, 'BUY', 10, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'trade')`,
		signalUUID, id, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodPost, "/api/signals/"+signalUUID+"/approve",
		map[string]any{"qty": 10, "price": 100}, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	code, body = do(t, r, http.MethodGet, "/api/dashboard?mode=trade", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var d struct {
		Positions []struct {
			Qty float64 `json:"qty"`
		} `json:"positions"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Positions) != 1 || d.Positions[0].Qty != 10 {
		t.Fatalf("the holding is not in the book: %s", body)
	}
}

func TestAFullySoldHoldingStaysVisibleUntilArchived(t *testing.T) {
	pool, r, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	if err := trades.Record(pool, id, trades.SideSell, 10, 120, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	_, body := do(t, r, http.MethodGet, "/api/dashboard?mode=long", nil, nil)
	var dash Dashboard
	_ = json.Unmarshal(body, &dash)
	if len(dash.Positions) != 1 || dash.Positions[0].Qty != 0 {
		t.Fatalf("the sold-out row must stay: %+v", dash.Positions)
	}
	code, body := do(t, r, http.MethodDelete, "/api/instruments/INFY.NS", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	_, body = do(t, r, http.MethodGet, "/api/dashboard?mode=long", nil, nil)
	_ = json.Unmarshal(body, &dash)
	if len(dash.Positions) != 0 {
		t.Fatalf("archiving is what removes it: %+v", dash.Positions)
	}
	_, body = do(t, r, http.MethodGet, "/api/archived", nil, nil)
	var archived []ArchivedRow
	_ = json.Unmarshal(body, &archived)
	if len(archived) != 1 || archived[0].Symbol != "INFY.NS" {
		t.Fatalf("%+v", archived)
	}
}

func TestArchivingAHeldInstrumentIsRefused(t *testing.T) {
	pool, r, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	code, body := do(t, r, http.MethodDelete, "/api/instruments/INFY.NS", nil, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("%d %s", code, body)
	}
}

func TestRejectingOneLegRejectsThePlan(t *testing.T) {
	pool, r, id := setup(t)
	insert := func(action string, planID string) (string, string) {
		uid := ids.New()
		_, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode, plan_id)
             VALUES (?, ?, ?, 1, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long', ?)`,
			uid, id, action, time.Now().UTC().Format(time.RFC3339), planID)
		if err != nil {
			t.Fatal(err)
		}
		return uid, uid
	}
	first, firstUUID := insert("SELL", "")
	if _, err := pool.Exec("UPDATE signals SET plan_id = ? WHERE id = ?", firstUUID, first); err != nil {
		t.Fatal(err)
	}
	_, secondUUID := insert("BUY", firstUUID)
	code, body := do(t, r, http.MethodPost, "/api/signals/"+secondUUID+"/reject",
		map[string]any{"reason": "not today"}, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var pending int
	if err := pool.QueryRow("SELECT COUNT(*) FROM signals WHERE status = 'pending'").Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("%d legs still pending", pending)
	}
}

func itoa(v int64) string {
	return fmt.Sprint(v)
}

func TestTheDashboardETagMovesWhenOnlyAPriceChanges(t *testing.T) {
	pool, r, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	req := withAuth(httptest.NewRequest(http.MethodGet, "/api/dashboard?mode=long", nil))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	etag := w.Header().Get("ETag")
	if etag == "" || w.Code != http.StatusOK {
		t.Fatalf("etag %q code %d", etag, w.Code)
	}
	if _, err := pool.Exec(
		`INSERT INTO bars (instrument_id, ts, open, high, low, close, resolution)
         VALUES (?, '2026-12-28T00:00:00Z', 100, 110, 99, 109, 'daily')`, id); err != nil {
		t.Fatal(err)
	}
	code, _ := do(t, r, http.MethodGet, "/api/dashboard?mode=long", nil,
		map[string]string{"If-None-Match": etag})
	if code != http.StatusOK {
		t.Fatalf("a new price answered %d", code)
	}
}

func TestTheDecisionsETagCoversTheCursorAndLimit(t *testing.T) {
	pool, r, id := setup(t)
	if _, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, created_at, status, mode)
         VALUES (?, ?, 'BUY', 1, 100, '2026-12-28T04:00:00Z', 'pending', 'long')`,
		ids.New(), id); err != nil {
		t.Fatal(err)
	}
	req := withAuth(httptest.NewRequest(http.MethodGet, "/api/decisions?status=pending&mode=long&limit=1", nil))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	etag := w.Header().Get("ETag")
	if etag == "" || w.Code != http.StatusOK {
		t.Fatalf("etag %q code %d", etag, w.Code)
	}
	code, _ := do(t, r, http.MethodGet, "/api/decisions?status=pending&mode=long&limit=2", nil,
		map[string]string{"If-None-Match": etag})
	if code != http.StatusOK {
		t.Fatalf("a different limit answered %d", code)
	}
}
