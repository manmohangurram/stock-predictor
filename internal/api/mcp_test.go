package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"stock-predictor/internal/apikeys"
	"stock-predictor/internal/config"
	"stock-predictor/internal/ids"
	"stock-predictor/internal/models"
	"stock-predictor/internal/trades"
)

var readToolNames = []string{
	"get_dashboard", "list_positions", "list_decisions", "list_trades", "get_instrument",
	"list_archived", "get_market", "list_runs", "get_settings", "list_watchlist",
	"list_watch_symbols", "list_fresh_listings", "list_ipos", "lookup_ipo",
	"get_ipo_sheet", "list_news", "get_wire", "list_calls", "get_call",
	"list_call_facets", "list_mcp_calls", "search_instruments", "get_instrument_chart",
}

var writeToolNames = []string{
	"approve_decision", "reject_decision", "record_trade", "edit_trade", "add_instrument",
	"restore_instrument", "set_target_profit", "update_settings", "delete_trade",
	"delete_position", "archive_instrument", "delete_instrument", "refresh_instrument", "add_watch",
	"remove_watch", "add_ipo", "update_ipo", "remove_ipo", "sync_ipos", "link_news",
	"unlink_news", "approve_wire_suggestion", "reject_wire_suggestion", "start_run",
	"test_notify", "test_proxy",
}

// bearerTransport puts the key on every request, which is what a real client does with its header.
type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}

func mcpSession(t *testing.T, scope apikeys.Scope) (*mcp.ClientSession, func()) {
	t.Helper()
	pool, engine, id := setup(t)
	if err := trades.Record(pool, id, trades.SideBuy, 10, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	return mcpSessionOn(t, pool, engine, scope)
}

func mcpSessionOn(t *testing.T, pool *sql.DB, engine http.Handler, scope apikeys.Scope) (*mcp.ClientSession, func()) {
	t.Helper()
	token, _, err := apikeys.New(pool, "test client", scope, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	st := NewState(pool, &config.Config{PublicURL: "https://example.in", SecretKey: []byte("0123456789abcdef0123456789abcdef")})
	srv := httptest.NewServer(MCPHandler(st, engine))
	t.Cleanup(srv.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   srv.URL,
		HTTPClient: &http.Client{Transport: bearerTransport{token: token}},
	}, nil)
	if err != nil {
		cancel()
		t.Fatalf("connect: %v", err)
	}
	return session, func() {
		_ = session.Close()
		cancel()
	}
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	names := []string{}
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func TestAReadKeySeesTheBookAndNotTheWriteTools(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeRead)
	defer done()

	names := toolNames(t, session)
	for _, want := range readToolNames {
		if !containsName(names, want) {
			t.Fatalf("read catalogue is missing %s: %v", want, names)
		}
	}
	for _, forbidden := range writeToolNames {
		if containsName(names, forbidden) {
			t.Fatalf("a read key was offered %s: %v", forbidden, names)
		}
	}

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_dashboard"})
	if err != nil {
		t.Fatalf("get_dashboard: %v", err)
	}
	text := resultText(t, res)
	if !strings.Contains(text, "INFY.NS") || !strings.Contains(text, "positions") {
		t.Fatalf("the dashboard did not carry the book: %s", text)
	}
}

func TestEveryToolCarriesAnExampleForTheModel(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeWrite)
	defer done()

	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(res.Tools) != len(readToolNames)+len(writeToolNames) {
		t.Fatalf("%d tools registered, want %d", len(res.Tools), len(readToolNames)+len(writeToolNames))
	}
	writes := map[string]bool{}
	for _, name := range writeToolNames {
		writes[name] = true
	}
	destructive := map[string]bool{
		"approve_decision": true, "reject_decision": true, "record_trade": true, "edit_trade": true,
		"delete_trade": true, "delete_position": true, "archive_instrument": true, "delete_instrument": true,
		"remove_watch": true, "remove_ipo": true, "unlink_news": true, "reject_wire_suggestion": true,
	}
	for _, tool := range res.Tools {
		if tool.Title == "" {
			t.Errorf("%s has no title", tool.Name)
		}
		if !strings.Contains(tool.Description, "Example input:") {
			t.Errorf("%s has no example", tool.Name)
		}
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != !writes[tool.Name] {
			t.Errorf("%s has the wrong read-only hint", tool.Name)
		}
		if destructive[tool.Name] != (tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint) {
			t.Errorf("%s has the wrong destructive hint", tool.Name)
		}
	}
}

func TestAWriteKeyCanRecordAFillOverMCP(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeWrite)
	defer done()

	names := toolNames(t, session)
	for _, want := range append(append([]string{}, readToolNames...), writeToolNames...) {
		if !containsName(names, want) {
			t.Fatalf("write catalogue is missing %s: %v", want, names)
		}
	}

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "record_trade",
		Arguments: map[string]any{"symbol": "INFY.NS", "side": "buy", "qty": 3, "price": 120.0},
	})
	if err != nil {
		t.Fatalf("record_trade: %v", err)
	}
	if res.IsError {
		t.Fatalf("record_trade refused: %s", resultText(t, res))
	}

	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_positions"})
	if err != nil {
		t.Fatalf("list_positions: %v", err)
	}
	if !strings.Contains(resultText(t, res), `"qty":13`) {
		t.Fatalf("the fill did not move the position: %s", resultText(t, res))
	}
}

func TestListDecisionsReturnsTheQueueOverMCP(t *testing.T) {
	pool, engine, id := setup(t)
	if _, err := pool.Exec(
		`INSERT INTO signals (id, instrument_id, action, qty, entry, valid_until, reason_json,
            created_at, status, mode)
         VALUES (?, ?, 'BUY', 10, 100, '2030-01-01T00:00:00Z', '{}', ?, 'pending', 'long')`,
		ids.New(), id, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	session, done := mcpSessionOn(t, pool, engine, apikeys.ScopeRead)
	defer done()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_decisions"})
	if err != nil {
		t.Fatalf("list_decisions: %v", err)
	}
	text := resultText(t, res)
	if res.IsError || !strings.Contains(text, `"rows"`) || !strings.Contains(text, "INFY.NS") {
		t.Fatalf("the queue did not carry the pending decision: %s", text)
	}
}

func TestSettingsAndWatchRoomOverMCP(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeWrite)
	defer done()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_settings"})
	if err != nil || res.IsError || !strings.Contains(resultText(t, res), `"currency"`) {
		t.Fatalf("get_settings: %v %s", err, resultText(t, res))
	}

	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "add_watch",
		Arguments: map[string]any{"symbol": "TCS.NS", "name": "Tata Consultancy Services"},
	})
	if err != nil || res.IsError {
		t.Fatalf("add_watch: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_watchlist"})
	if err != nil || res.IsError || !strings.Contains(resultText(t, res), "TCS.NS") {
		t.Fatalf("list_watchlist: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_watch_symbols"})
	if err != nil || res.IsError || !strings.Contains(resultText(t, res), "TCS.NS") {
		t.Fatalf("list_watch_symbols: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "remove_watch", Arguments: map[string]any{"symbol": "TCS.NS"},
	})
	if err != nil || res.IsError {
		t.Fatalf("remove_watch: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_watch_symbols"})
	if err != nil || res.IsError || strings.Contains(resultText(t, res), "TCS.NS") {
		t.Fatalf("the watch row stayed: %v %s", err, resultText(t, res))
	}
}

func TestIPOTrackerOverMCP(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeWrite)
	defer done()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "add_ipo",
		Arguments: map[string]any{
			"name": "Test IPO Limited", "lists_at": "2026-12-30", "applied_qty": 1,
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("add_ipo: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_ipos"})
	if err != nil || res.IsError || !strings.Contains(resultText(t, res), "Test IPO Limited") {
		t.Fatalf("list_ipos: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "update_ipo",
		Arguments: map[string]any{"issue": "Test IPO Limited", "outcome": "not_allotted"},
	})
	if err != nil || res.IsError {
		t.Fatalf("update_ipo: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "remove_ipo", Arguments: map[string]any{"name": "Test IPO Limited"},
	})
	if err != nil || res.IsError {
		t.Fatalf("remove_ipo: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_ipos"})
	if err != nil || res.IsError || strings.Contains(resultText(t, res), "Test IPO Limited") {
		t.Fatalf("the IPO row stayed: %v %s", err, resultText(t, res))
	}
}

func TestATradeCanBeDeletedOverMCP(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeWrite)
	defer done()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "record_trade",
		Arguments: map[string]any{"symbol": "INFY.NS", "side": "buy", "qty": 2, "price": 110.0},
	})
	if err != nil || res.IsError {
		t.Fatalf("record_trade: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_trades"})
	if err != nil || res.IsError {
		t.Fatalf("list_trades: %v %s", err, resultText(t, res))
	}
	var rows []struct {
		ID    string  `json:"id"`
		Qty   float64 `json:"qty"`
		Price float64 `json:"price"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &rows); err != nil {
		t.Fatalf("list_trades json: %v", err)
	}
	id := ""
	for _, r := range rows {
		if r.Qty == 2 && r.Price == 110 {
			id = r.ID
			break
		}
	}
	if id == "" {
		t.Fatalf("the recorded fill is missing: %s", resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "delete_trade", Arguments: map[string]any{"id": id},
	})
	if err != nil || res.IsError {
		t.Fatalf("delete_trade: %v %s", err, resultText(t, res))
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_trades"})
	if err != nil || res.IsError || strings.Contains(resultText(t, res), id) {
		t.Fatalf("the fill stayed: %v %s", err, resultText(t, res))
	}
}

func TestAClosedPositionCanBeDeletedOverMCP(t *testing.T) {
	pool, engine, id := setup(t)
	session, done := mcpSessionOn(t, pool, engine, apikeys.ScopeWrite)
	defer done()

	if err := trades.Record(pool, id, trades.SideBuy, 5, 100, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	var posID string
	if err := pool.QueryRow(
		"SELECT id FROM positions WHERE instrument_id = ? AND state = 'open'", id).Scan(&posID); err != nil {
		t.Fatal(err)
	}
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "delete_position", Arguments: map[string]any{"id": posID},
	})
	if err == nil && !res.IsError {
		t.Fatal("an open position was deleted over MCP")
	}
	if err := trades.Record(pool, id, trades.SideSell, 5, 110, nil, nil, models.ModeLong); err != nil {
		t.Fatal(err)
	}
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "delete_position", Arguments: map[string]any{"id": posID},
	})
	if err != nil || res.IsError {
		t.Fatalf("delete_position: %v %s", err, resultText(t, res))
	}
	var left int
	if err := pool.QueryRow("SELECT COUNT(*) FROM positions WHERE id = ?", posID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatal("the closed position stayed")
	}
}

func TestAReadKeyCannotCallAWriteToolEvenIfItAsks(t *testing.T) {
	session, done := mcpSession(t, apikeys.ScopeRead)
	defer done()

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "record_trade",
		Arguments: map[string]any{"symbol": "INFY.NS", "side": "buy", "qty": 1, "price": 100.0},
	})
	if err == nil && !res.IsError {
		t.Fatal("a read key recorded a fill")
	}
}

func TestARevokedKeyCannotConnect(t *testing.T) {
	pool, engine, _ := setup(t)
	token, key, err := apikeys.New(pool, "gone", apikeys.ScopeRead, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apikeys.Revoke(pool, key.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	st := NewState(pool, &config.Config{PublicURL: "https://example.in", SecretKey: []byte("0123456789abcdef0123456789abcdef")})
	srv := httptest.NewServer(MCPHandler(st, engine))
	defer srv.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transport := &mcp.StreamableClientTransport{
		Endpoint:   srv.URL,
		HTTPClient: &http.Client{Transport: bearerTransport{token: token}},
	}
	if _, err := client.Connect(ctx, transport, nil); err == nil {
		t.Fatal("a revoked key connected")
	}
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil {
		return ""
	}
	out := strings.Builder{}
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			out.WriteString(text.Text)
		}
	}
	return out.String()
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

func TestMCPAuditRedactsProviderKeys(t *testing.T) {
	got := redact(map[string]any{
		"deepseek_key": "sk-live", "openai_key": "sk-openai", "gemini_key": "gm",
		"custom_key": "ck", "some_new_token": "tok", "proxy_password": "pw", "poll_secs": 300,
	})
	fields, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("redact returned %T", got)
	}
	for key, value := range fields {
		if key == "poll_secs" {
			if value != float64(300) {
				t.Fatalf("non-secret changed: %v", fields)
			}
			continue
		}
		if value != "redacted" {
			t.Fatalf("%s leaked as %v", key, value)
		}
	}
}
