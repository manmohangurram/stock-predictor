package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"stock-predictor/internal/ids"
	"stock-predictor/internal/rules"
)

func decisionRows(t *testing.T, r *gin.Engine, path string) DecisionPage {
	t.Helper()
	code, body := do(t, r, http.MethodGet, path, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var page DecisionPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestTheQueuePagesOnItsOwnCursor(t *testing.T) {
	pool, r, id := setup(t)
	at := []string{
		"2026-11-20T09:00:00.000000000+00:00",
		"2026-11-21T09:00:00.000000000+00:00",
		"2026-11-22T09:00:00.000000000+00:00",
	}
	for i, ts := range at {
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode)
             VALUES (?, ?, 'BUY', ?, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long')`,
			ids.New(), id, float64(10+i), ts); err != nil {
			t.Fatal(err)
		}
	}

	first := decisionRows(t, r, "/api/decisions?mode=all&status=pending&limit=2")
	if len(first.Rows) != 2 || first.Rows[0].CreatedAt != at[2] {
		t.Fatalf("first page: %+v", first.Rows)
	}
	if first.NextCursor == nil {
		t.Logf("cursor=%q", *first.NextCursor)
		t.Fatal("a full page must offer a cursor")
	}
	second := decisionRows(t, r, "/api/decisions?mode=all&status=pending&limit=2&cursor="+url.QueryEscape(*first.NextCursor))
	if len(second.Rows) != 1 || second.Rows[0].CreatedAt != at[0] {
		t.Fatalf("second page: %+v", second.Rows)
	}
	if second.NextCursor != nil {
		t.Fatal("a short page must not offer a cursor")
	}
}

func TestTheQueueStartsAtTheFocusedSuggestion(t *testing.T) {
	pool, r, id := setup(t)
	insert := func(at string) string {
		rowID := ids.New()
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode)
             VALUES (?, ?, 'BUY', 10, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long')`,
			rowID, id, at); err != nil {
			t.Fatal(err)
		}
		return rowID
	}
	insert("2026-11-20T09:00:00.000000000+00:00")
	target := insert("2026-11-21T09:00:00.000000000+00:00")
	insert("2026-11-22T09:00:00.000000000+00:00")

	page := decisionRows(t, r, "/api/decisions?mode=all&status=pending&focus="+url.QueryEscape(target))
	if len(page.Rows) != 2 || page.Rows[0].ID != target {
		t.Fatalf("focused page: %+v", page.Rows)
	}
	if page.Rows[1].CreatedAt != "2026-11-20T09:00:00.000000000+00:00" {
		t.Fatalf("the page must continue below the focus: %+v", page.Rows)
	}

	_, _, headers := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending")
	plain := headers.Get("ETag")
	code, _, focused := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending&focus="+url.QueryEscape(target),
		map[string]string{"If-None-Match": plain})
	if code != http.StatusOK || focused.Get("ETag") == plain {
		t.Fatalf("a focused page must not reuse the unfocused tag: %d %q %q", code, focused.Get("ETag"), plain)
	}

	code, body := do(t, r, http.MethodGet, "/api/decisions?mode=all&status=pending&focus=nope", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("an unknown focus answered %d %s", code, body)
	}
}

func TestAFocusedPlanStartsAtItsNewestLeg(t *testing.T) {
	pool, r, id := setup(t)
	plan := "00000000-0000-4000-8000-000000000008"
	insert := func(rowID, action, at string, planID *string) {
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode, plan_id)
             VALUES (?, ?, ?, 10, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long', ?)`,
			rowID, id, action, at, planID); err != nil {
			t.Fatal(err)
		}
	}
	insert("00000000-0000-4000-8000-000000000009", "BUY", "2026-11-20T09:03:00.000000000+00:00", nil)
	newest := "00000000-0000-4000-8000-000000000008"
	older := "00000000-0000-4000-8000-000000000007"
	insert(newest, "SELL", "2026-11-20T09:02:00.000000000+00:00", &plan)
	insert(older, "BUY", "2026-11-20T09:01:00.000000000+00:00", &plan)
	insert("00000000-0000-4000-8000-000000000006", "BUY", "2026-11-20T09:00:00.000000000+00:00", nil)

	page := decisionRows(t, r, "/api/decisions?mode=long&status=pending&focus="+url.QueryEscape(older))
	if len(page.Rows) != 3 || page.Rows[0].ID != newest || page.Rows[1].ID != older {
		t.Fatalf("a focused plan must open on its newest leg: %+v", page.Rows)
	}
}

func TestTheQueueFiltersStatusAndPurse(t *testing.T) {
	pool, r, id := setup(t)
	ts := "2026-11-20T09:00:00.000000000+00:00"
	for _, row := range []struct {
		status, mode string
	}{
		{"pending", "long"},
		{"approved", "long"},
		{"pending", "trade"},
	} {
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode)
             VALUES (?, ?, 'BUY', 10, 100, '2030-01-01T00:00:00Z', '{}', ?, ?, ?)`,
			ids.New(), id, ts, row.status, row.mode); err != nil {
			t.Fatal(err)
		}
	}

	page := decisionRows(t, r, "/api/decisions?mode=trade&status=pending")
	if len(page.Rows) != 1 || page.Rows[0].Status != "pending" {
		t.Fatalf("trade pending: %+v", page.Rows)
	}
	if page.Counts["pending"] != 1 || page.Counts["approved"] != 0 {
		t.Fatalf("counts must follow the purse: %+v", page.Counts)
	}
	both := decisionRows(t, r, "/api/decisions?mode=all&status=approved")
	if len(both.Rows) != 1 || both.Rows[0].Status != "approved" {
		t.Fatalf("approved across purses: %+v", both.Rows)
	}
	if both.Counts["pending"] != 2 {
		t.Fatalf("all-purse counts: %+v", both.Counts)
	}
}

func TestAPageDoesNotCutAPlanInHalf(t *testing.T) {
	pool, r, id := setup(t)
	insert := func(rowID, action string, at string, planID *string) {
		if _, err := pool.Exec(
			`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
                created_at, status, mode, plan_id)
             VALUES (?, ?, ?, 10, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long', ?)`,
			rowID, id, action, at, planID); err != nil {
			t.Fatal(err)
		}
	}
	plan := "00000000-0000-4000-8000-000000000008"
	insert("00000000-0000-4000-8000-000000000009", "BUY", "2026-11-20T09:03:00.000000000+00:00", nil)
	insert(plan, "SELL", "2026-11-20T09:02:00.000000000+00:00", &plan)
	insert("00000000-0000-4000-8000-000000000007", "BUY", "2026-11-20T09:02:00.000000000+00:00", &plan)
	insert("00000000-0000-4000-8000-000000000006", "BUY", "2026-11-20T09:01:00.000000000+00:00", nil)

	first := decisionRows(t, r, "/api/decisions?mode=long&status=pending&limit=2")
	if len(first.Rows) != 1 || first.Rows[0].ID != "00000000-0000-4000-8000-000000000009" {
		t.Fatalf("the half plan must move to the next page: %+v", first.Rows)
	}
	if first.NextCursor == nil {
		t.Fatal("a trimmed page still needs a cursor")
	}
	second := decisionRows(t, r, "/api/decisions?mode=long&status=pending&limit=2&cursor="+url.QueryEscape(*first.NextCursor))
	if len(second.Rows) != 2 {
		t.Fatalf("both legs must land together: %+v", second.Rows)
	}
	for _, row := range second.Rows {
		if row.PlanID == nil || *row.PlanID != plan {
			t.Fatalf("a plan leg went missing: %+v", second.Rows)
		}
	}
}

func TestTheQueueAnswers304UntilSomethingChanges(t *testing.T) {
	pool, r, id := setup(t)
	signalID := ids.New()
	if _, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, status, mode)
         VALUES (?, ?, 'BUY', 10, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long')`,
		signalID, id, time.Now().UTC().Format("2006-01-02T15:04:05.000000000+00:00")); err != nil {
		t.Fatal(err)
	}

	first, _, headers := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending")
	if first != http.StatusOK {
		t.Fatalf("%d", first)
	}
	etag := headers.Get("ETag")
	if etag == "" {
		t.Fatal("no etag")
	}
	second, body, _ := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending",
		map[string]string{"If-None-Match": etag})
	if second != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("%d %q", second, body)
	}

	if _, err := pool.Exec("UPDATE signals SET status = 'approved' WHERE id = ?", signalID); err != nil {
		t.Fatal(err)
	}
	third, _, _ := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending",
		map[string]string{"If-None-Match": etag})
	if third != http.StatusOK {
		t.Fatalf("a status change must move the tag, got %d", third)
	}
}

func TestASavedPauseMovesTheQueueTag(t *testing.T) {
	pool, r, _ := setup(t)
	code, _, headers := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending")
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	etag := headers.Get("ETag")
	if etag == "" {
		t.Fatal("no etag")
	}
	from := time.Now().UTC().Add(330*time.Minute).AddDate(0, 0, -7).Format("2006-01-02")
	to := time.Now().UTC().Add(330 * time.Minute).Format("2006-01-02")
	if err := rules.SetPause(pool, rules.PausePatch{Purses: map[string]rules.PauseSpanPatch{
		rules.PurseStock: {From: &from, To: &to},
	}}); err != nil {
		t.Fatal(err)
	}
	code, body, _ := getWithHeaders(t, r, "/api/decisions?mode=all&status=pending",
		map[string]string{"If-None-Match": etag})
	if code != http.StatusOK {
		t.Fatalf("a saved pause must move the tag, got %d", code)
	}
	var page DecisionPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if !page.Pause.Purses["stock"].Active {
		t.Fatalf("the body it re-sent does not carry the pause: %+v", page.Pause)
	}
}

func TestTheQueueReportsAnActivePause(t *testing.T) {
	pool, r, _ := setup(t)
	today := time.Now().UTC().Add(330 * time.Minute).Format("2006-01-02")
	if _, err := pool.Exec(
		"INSERT INTO settings (key, value, updated_at) VALUES ('pause_stock_from', ?, ''), ('pause_stock_to', ?, '')",
		today, today); err != nil {
		t.Fatal(err)
	}
	page := decisionRows(t, r, "/api/decisions?mode=all&status=pending")
	if !page.Pause.Active || !page.Pause.Purses["stock"].Active {
		t.Fatalf("pause: %+v", page.Pause)
	}
	if len(page.Pause.Purses) != 3 {
		t.Fatalf("every purse must come back with its own span: %+v", page.Pause)
	}
}

func getWithHeaders(t *testing.T, r *gin.Engine, path string, headers ...map[string]string) (int, []byte, http.Header) {
	t.Helper()
	req := withAuth(httptest.NewRequest(http.MethodGet, path, nil))
	for _, h := range headers {
		for k, v := range h {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes(), w.Header()
}
