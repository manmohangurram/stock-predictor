package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"stock-predictor/internal/apikeys"
)

// paged wraps a list answer with the filtered total the endpoint carries in x-total-count.
func (c restCaller) paged(path string) (json.RawMessage, error) {
	out, header, err := c.callWithHeaders(http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	totalText := strings.TrimSpace(header.Get("x-total-count"))
	if totalText == "" {
		return out, nil
	}
	var total any = totalText
	if n, perr := strconv.ParseInt(totalText, 10, 64); perr == nil {
		total = n
	}
	return json.Marshal(map[string]any{"rows": out, "total": total})
}

func limitOr(value, def, max int) int {
	if value < 1 || value > max {
		return def
	}
	return value
}

func offsetOr(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

func registerExtraReadTools(server *mcp.Server, st *AppState, key *apikeys.Key, rest restCaller) {
	mcp.AddTool(server, tool("get_settings", "Read settings",
		"Budgets, limits, cadence, provider and model, notification and proxy configuration, pause windows and plan times. Secrets are reported as configured or not, never returned.",
		`{}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "get_settings", args, func() (json.RawMessage, error) {
				return rest.get("/api/settings")
			})
		})

	mcp.AddTool(server, tool("list_watchlist", "List the watch room",
		"Stocks waiting in the watch room: name, symbol, sessions, how far it fell, state, who added it and the lease left. Paged, newest first.",
		`{"limit":25}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Offset int    `json:"offset,omitempty" jsonschema:"default 0"`
			Limit  int    `json:"limit,omitempty" jsonschema:"default 25, at most 200"`
			By     string `json:"by,omitempty" jsonschema:"model or user; blank for both"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_watchlist", args, func() (json.RawMessage, error) {
				q := url.Values{
					"offset": {strconv.Itoa(offsetOr(args.Offset))},
					"limit":  {strconv.Itoa(limitOr(args.Limit, 25, 200))},
				}
				if by := strings.ToLower(strings.TrimSpace(args.By)); by == "model" || by == "user" {
					q.Set("by", by)
				}
				return rest.paged("/api/watchlist?" + q.Encode())
			})
		})

	mcp.AddTool(server, tool("list_watch_symbols", "List watched symbols",
		"Every symbol in the watch room as a flat list, for a membership check.",
		`{}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_watch_symbols", args, func() (json.RawMessage, error) {
				return rest.get("/api/watchlist/symbols")
			})
		})

	mcp.AddTool(server, tool("list_fresh_listings", "List freshly listed IPOs",
		"IPO stocks in their first week: IPO band, listing day, live price, change and the one-minute tape, newest listing first.",
		`{}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_fresh_listings", args, func() (json.RawMessage, error) {
				return rest.get("/api/fresh-listings")
			})
		})

	mcp.AddTool(server, tool("list_ipos", "List tracked IPOs",
		"Applications and watches in the IPO tracker, with their band, dates, quantity and outcome.",
		`{}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_ipos", args, func() (json.RawMessage, error) {
				return rest.get("/api/ipos")
			})
		})

	mcp.AddTool(server, tool("lookup_ipo", "Look up an IPO",
		"Search the cached NSE issue list by name or symbol. No network call is made.",
		`{"q":"Oswal"}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Q string `json:"q" jsonschema:"issue name or symbol"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "lookup_ipo", args, func() (json.RawMessage, error) {
				return rest.get("/api/ipos/lookup?q=" + url.QueryEscape(strings.TrimSpace(args.Q)))
			})
		})

	mcp.AddTool(server, tool("get_ipo_sheet", "Fetch IPO issue detail",
		"Fetch the bid lot, minimum order and face value of one issue from NSE. One live request.",
		`{"symbol":"OSWALCABLE"}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string `json:"symbol" jsonschema:"NSE issue symbol"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "get_ipo_sheet", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/ipos/sheet", map[string]any{"symbol": args.Symbol})
			})
		})

	mcp.AddTool(server, tool("list_news", "Read the news wire",
		"India market stories, newest first, with the symbols each story is linked to. Filter by all, book or watching.",
		`{"filter":"all","limit":40}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Filter string `json:"filter,omitempty" jsonschema:"all, book or watching; default all"`
			Offset int    `json:"offset,omitempty" jsonschema:"default 0"`
			Limit  int    `json:"limit,omitempty" jsonschema:"default 40, at most 200"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_news", args, func() (json.RawMessage, error) {
				filter := strings.ToLower(strings.TrimSpace(args.Filter))
				if filter != "book" && filter != "watching" {
					filter = "all"
				}
				q := url.Values{
					"filter": {filter},
					"offset": {strconv.Itoa(offsetOr(args.Offset))},
					"limit":  {strconv.Itoa(limitOr(args.Limit, 40, 200))},
				}
				return rest.paged("/api/news?" + q.Encode())
			})
		})

	mcp.AddTool(server, tool("get_wire", "Read the wire and its suggestions",
		"The latest daily wire read and the low-confidence names waiting for an answer.",
		`{}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "get_wire", args, func() (json.RawMessage, error) {
				return rest.get("/api/wire")
			})
		})

	mcp.AddTool(server, tool("list_calls", "List model calls",
		"Audit rows for model and plan calls, newest first, with filters. A row carries the tokens, model, purpose, decision and any error.",
		`{"limit":25,"prompt":"plan_trade"}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Offset       int    `json:"offset,omitempty" jsonschema:"default 0"`
			Limit        int    `json:"limit,omitempty" jsonschema:"default 25, at most 200"`
			Prompt       string `json:"prompt,omitempty" jsonschema:"prompt or channel filter"`
			Call         string `json:"call,omitempty" jsonschema:"endpoint filter"`
			Model        string `json:"model,omitempty" jsonschema:"model or template filter"`
			Review       string `json:"review,omitempty" jsonschema:"validator verdict filter"`
			Conversation string `json:"conversation,omitempty" jsonschema:"conversation id filter"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_calls", args, func() (json.RawMessage, error) {
				q := url.Values{
					"offset": {strconv.Itoa(offsetOr(args.Offset))},
					"limit":  {strconv.Itoa(limitOr(args.Limit, 25, 200))},
				}
				for name, value := range map[string]string{
					"prompt": args.Prompt, "call": args.Call, "model": args.Model,
					"review": args.Review, "conversation": args.Conversation,
				} {
					if v := strings.TrimSpace(value); v != "" {
						q.Set(name, v)
					}
				}
				return rest.paged("/api/calls?" + q.Encode())
			})
		})

	mcp.AddTool(server, tool("get_call", "Read one model call",
		"One audit row in full: prompt, reply, verdict, tokens, decision and error.",
		`{"id":"<call id from list_calls>"}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			ID string `json:"id" jsonschema:"the call id from list_calls"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "get_call", args, func() (json.RawMessage, error) {
				return rest.get("/api/calls/" + percentEscape(args.ID))
			})
		})

	mcp.AddTool(server, tool("list_call_facets", "List call filter values",
		"The prompts, endpoints and models the audit filters offer.",
		`{}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_call_facets", args, func() (json.RawMessage, error) {
				return rest.get("/api/calls/facets")
			})
		})

	mcp.AddTool(server, tool("list_mcp_calls", "List MCP tool calls",
		"Recent MCP tool calls, their arguments, outcome and duration, newest first.",
		`{"limit":50}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Limit int `json:"limit,omitempty" jsonschema:"default 50, at most 500"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "list_mcp_calls", args, func() (json.RawMessage, error) {
				return rest.get("/api/mcp/calls?limit=" + strconv.Itoa(limitOr(args.Limit, 50, 500)))
			})
		})

	mcp.AddTool(server, tool("search_instruments", "Search instruments",
		"Search stocks and funds by name or code, with the venue each listing belongs to.",
		`{"q":"Infosys"}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Q string `json:"q" jsonschema:"at least two characters"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "search_instruments", args, func() (json.RawMessage, error) {
				return rest.get("/api/search?q=" + url.QueryEscape(strings.TrimSpace(args.Q)))
			})
		})

	mcp.AddTool(server, tool("get_instrument_chart", "Read an instrument chart",
		"Price history for one symbol. A day or week asks the exchange live; longer ranges read stored bars. Custom ranges need from and to as YYYY-MM-DD.",
		`{"symbol":"INFY.NS","range":"1d"}`, true, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string `json:"symbol" jsonschema:"e.g. INFY.NS"`
			Range  string `json:"range,omitempty" jsonschema:"1d, 1w, 1m, 3m, 6m or 1y; default 3m"`
			From   string `json:"from,omitempty" jsonschema:"start date YYYY-MM-DD for a custom range"`
			To     string `json:"to,omitempty" jsonschema:"end date YYYY-MM-DD for a custom range"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "get_instrument_chart", args, func() (json.RawMessage, error) {
				q := url.Values{}
				if rng := strings.TrimSpace(args.Range); rng != "" {
					q.Set("range", rng)
				}
				if from := strings.TrimSpace(args.From); from != "" {
					q.Set("from", from)
				}
				if to := strings.TrimSpace(args.To); to != "" {
					q.Set("to", to)
				}
				path := "/api/instruments/" + percentEscape(args.Symbol) + "/chart"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return rest.get(path)
			})
		})
}

type ipoAddArgs struct {
	Symbol       string   `json:"symbol,omitempty" jsonschema:"NSE issue symbol when known"`
	Name         string   `json:"name" jsonschema:"issue name"`
	PriceLow     *float64 `json:"price_low,omitempty" jsonschema:"price band low"`
	PriceHigh    *float64 `json:"price_high,omitempty" jsonschema:"price band high"`
	Lot          *float64 `json:"lot,omitempty" jsonschema:"bid lot"`
	AppliedQty   float64  `json:"applied_qty,omitempty" jsonschema:"units applied for; 0 for a watch"`
	AppliedPrice *float64 `json:"applied_price,omitempty" jsonschema:"price applied at"`
	OpensAt      string   `json:"opens_at,omitempty" jsonschema:"bidding opens YYYY-MM-DD"`
	ClosesAt     string   `json:"closes_at,omitempty" jsonschema:"bidding closes YYYY-MM-DD"`
	AllotsAt     string   `json:"allots_at,omitempty" jsonschema:"allotment date YYYY-MM-DD"`
	ListsAt      string   `json:"lists_at" jsonschema:"listing date YYYY-MM-DD; required"`
}

type ipoUpdateArgs struct {
	Issue        string   `json:"issue" jsonschema:"the issue currently in the tracker"`
	Outcome      *string  `json:"outcome,omitempty" jsonschema:"allotted or not_allotted; settles the issue"`
	AllottedQty  *float64 `json:"allotted_qty,omitempty" jsonschema:"allotted units when marking allotted"`
	Symbol       *string  `json:"symbol,omitempty" jsonschema:"change the symbol"`
	Name         *string  `json:"name,omitempty" jsonschema:"change the issue name"`
	PriceLow     *float64 `json:"price_low,omitempty" jsonschema:"change the band low"`
	PriceHigh    *float64 `json:"price_high,omitempty" jsonschema:"change the band high"`
	Lot          *float64 `json:"lot,omitempty" jsonschema:"change the bid lot"`
	AppliedQty   *float64 `json:"applied_qty,omitempty" jsonschema:"change the applied quantity"`
	AppliedPrice *float64 `json:"applied_price,omitempty" jsonschema:"change the applied price"`
	OpensAt      *string  `json:"opens_at,omitempty" jsonschema:"change the opens date"`
	ClosesAt     *string  `json:"closes_at,omitempty" jsonschema:"change the closes date"`
	AllotsAt     *string  `json:"allots_at,omitempty" jsonschema:"change the allotment date"`
	ListsAt      *string  `json:"lists_at,omitempty" jsonschema:"change the listing date"`
}

func registerExtraWriteTools(server *mcp.Server, st *AppState, key *apikeys.Key, rest restCaller) {
	mcp.AddTool(server, tool("delete_trade", "Delete a fill",
		"Delete a recorded fill. The position, the fill row and the cash ledger reverse together; a fill that settled a decision puts it back in the queue.",
		`{"id":"<fill uuid from list_trades>"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			ID string `json:"id" jsonschema:"the fill uuid from list_trades"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "delete_trade", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete, "/api/trades/"+percentEscape(args.ID), nil)
			})
		})

	mcp.AddTool(server, tool("delete_position", "Delete a closed position",
		"Remove a closed, zero-unit position row left behind after a full exit. An open or still-held position is refused — sell it or correct its fills instead.",
		`{"id":"<position uuid from list_positions>"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			ID string `json:"id" jsonschema:"the position uuid from list_positions"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "delete_position", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete, "/api/positions/"+percentEscape(args.ID), nil)
			})
		})

	mcp.AddTool(server, tool("archive_instrument", "Archive an instrument",
		"Move an instrument with history out of the book while keeping its fills and decisions. A held instrument is refused.",
		`{"symbol":"INFY.NS"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string `json:"symbol" jsonschema:"e.g. INFY.NS"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "archive_instrument", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete, "/api/instruments/"+percentEscape(args.Symbol), nil)
			})
		})

	mcp.AddTool(server, tool("delete_instrument", "Delete an instrument",
		"Erase an instrument and everything recorded against it, returning its cash to the purse. A held instrument is refused.",
		`{"symbol":"INFY.NS"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string `json:"symbol" jsonschema:"e.g. INFY.NS"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "delete_instrument", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete, "/api/instruments/"+percentEscape(args.Symbol)+"/records", nil)
			})
		})

	mcp.AddTool(server, tool("refresh_instrument", "Refresh an instrument",
		"Fetch its daily bars and headlines now instead of waiting for the next tick.",
		`{"symbol":"INFY.NS"}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string `json:"symbol" jsonschema:"e.g. INFY.NS"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "refresh_instrument", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/instruments/"+percentEscape(args.Symbol)+"/refresh", nil)
			})
		})

	mcp.AddTool(server, tool("add_watch", "Add a stock to the watch room",
		"Put a stock in the watch room so its fall, state and turn are refreshed.",
		`{"symbol":"TCS.NS","name":"Tata Consultancy Services"}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string  `json:"symbol" jsonschema:"e.g. TCS.NS"`
			Name   *string `json:"name,omitempty" jsonschema:"company name when known"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "add_watch", args, func() (json.RawMessage, error) {
				body := map[string]any{"symbol": args.Symbol}
				if args.Name != nil {
					body["name"] = *args.Name
				}
				return rest.call(http.MethodPost, "/api/watchlist", body)
			})
		})

	mcp.AddTool(server, tool("remove_watch", "Remove a stock from the watch room",
		"Remove one watched name. Its instrument and history stay.",
		`{"symbol":"TCS.NS"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Symbol string `json:"symbol" jsonschema:"e.g. TCS.NS"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "remove_watch", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete, "/api/watchlist/"+percentEscape(args.Symbol), nil)
			})
		})

	mcp.AddTool(server, tool("add_ipo", "Add an IPO to the tracker",
		"Track an IPO application or a watch: name, listing date and the band, lot and applied quantity when known.",
		`{"name":"Oswal Cables Limited","symbol":"OSWALCABLE","lists_at":"2026-12-30","applied_qty":1}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args ipoAddArgs) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "add_ipo", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/ipos", args)
			})
		})

	mcp.AddTool(server, tool("update_ipo", "Update a tracked IPO",
		"Change a tracked issue's fields, or record its outcome (allotted or not_allotted) with allotted_qty. Only the fields passed change.",
		`{"issue":"Oswal Cables Limited","outcome":"allotted","allotted_qty":1}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args ipoUpdateArgs) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "update_ipo", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPatch, "/api/ipos/"+percentEscape(args.Issue), args)
			})
		})

	mcp.AddTool(server, tool("remove_ipo", "Remove a tracked IPO",
		"Delete an issue from the IPO tracker. A fill already recorded stays in the ledger.",
		`{"name":"Oswal Cables Limited"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Name string `json:"name" jsonschema:"the issue name in the tracker"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "remove_ipo", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete, "/api/ipos/"+percentEscape(args.Name), nil)
			})
		})

	mcp.AddTool(server, tool("sync_ipos", "Sync the NSE IPO list",
		"Start the daily pull of NSE's issue list through the poll loop.",
		`{}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "sync_ipos", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/ipos/sync", nil)
			})
		})

	mcp.AddTool(server, tool("link_news", "Link a story to a symbol",
		"Attach a symbol to a news story so it shows as a chip on the News page and counts for that instrument.",
		`{"news_id":"<story id from list_news>","symbol":"INFY.NS","name":"Infosys"}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			NewsID string  `json:"news_id" jsonschema:"the story id from list_news"`
			Symbol string  `json:"symbol" jsonschema:"e.g. INFY.NS"`
			Name   *string `json:"name,omitempty" jsonschema:"company name when creating the instrument"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "link_news", args, func() (json.RawMessage, error) {
				body := map[string]any{"symbol": args.Symbol}
				if args.Name != nil {
					body["name"] = *args.Name
				}
				return rest.call(http.MethodPost, "/api/news/"+percentEscape(args.NewsID)+"/links", body)
			})
		})

	mcp.AddTool(server, tool("unlink_news", "Unlink a story from a symbol",
		"Remove one symbol's chip from a news story.",
		`{"news_id":"<story id>","symbol":"INFY.NS"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			NewsID string `json:"news_id" jsonschema:"the story id"`
			Symbol string `json:"symbol" jsonschema:"e.g. INFY.NS"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "unlink_news", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodDelete,
					"/api/news/"+percentEscape(args.NewsID)+"/links/"+percentEscape(args.Symbol), nil)
			})
		})

	mcp.AddTool(server, tool("approve_wire_suggestion", "Approve a wire suggestion",
		"Accept a low-confidence name the wire read proposed.",
		`{"id":"<suggestion id from get_wire>"}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			ID string `json:"id" jsonschema:"the suggestion id from get_wire"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "approve_wire_suggestion", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/wire/suggestions/"+percentEscape(args.ID)+"/approve", nil)
			})
		})

	mcp.AddTool(server, tool("reject_wire_suggestion", "Reject a wire suggestion",
		"Decline a low-confidence name the wire read proposed.",
		`{"id":"<suggestion id from get_wire>"}`, false, true),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			ID string `json:"id" jsonschema:"the suggestion id from get_wire"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "reject_wire_suggestion", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/wire/suggestions/"+percentEscape(args.ID)+"/reject", nil)
			})
		})

	mcp.AddTool(server, tool("start_run", "Start a scheduler run",
		"Run a poll, plan, decide, wire read or IPO sync now through the poll loop. Plans and decide cost a model call; decide needs a symbol.",
		`{"prompt":"poll"}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct {
			Prompt string  `json:"prompt" jsonschema:"poll, plan_stock, plan_fund, plan_trade, decide, wire or ipo"`
			Symbol *string `json:"symbol,omitempty" jsonschema:"instrument for decide; optional filter for a poll"`
		}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "start_run", args, func() (json.RawMessage, error) {
				body := map[string]any{"prompt": args.Prompt}
				if args.Symbol != nil {
					body["symbol"] = *args.Symbol
				}
				return rest.call(http.MethodPost, "/api/runs", body)
			})
		})

	mcp.AddTool(server, tool("test_notify", "Send a test notification",
		"Send one test push through the enabled notification service.",
		`{}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "test_notify", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/notify/test", nil)
			})
		})

	mcp.AddTool(server, tool("test_proxy", "Test the configured proxy",
		"Send one request through the saved proxy and report the HTTP status or error; returns a small request to the proxy, not a model call.",
		`{}`, false, false),
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
			return audited(st, key, "test_proxy", args, func() (json.RawMessage, error) {
				return rest.call(http.MethodPost, "/api/settings/proxy/test", nil)
			})
		})
}
