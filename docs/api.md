# API

Every endpoint, what it is for, and whether the UI uses it. `—` means API-only: kept because it is
part of the surface (a script or a curl can use it), not because a page calls it.

**Authentication:** every `/api/...` route except `/api/health` and `/api/auth/*` requires a bearer
access token (`Authorization: Bearer …`) minted by `/api/auth/login` or `/api/auth/refresh`. `/mcp`
uses an MCP access key instead (`spk_…`). `401` is returned when the token is missing or expired.

| Method | Path                                                     | Used by UI | Purpose                                                                                                                                                  |
| ------ | -------------------------------------------------------- | ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| GET    | `/api/health`                                            | —          | Liveness: `{"ok":true}`                                                                                                                                  |
| GET    | `/api/auth/status`                                       | yes        | Setup needed? signed in? the name at the door                                                                                                            |
| POST   | `/api/auth/setup`                                        | yes        | Create the one admin; `409` once one exists                                                                                                              |
| POST   | `/api/auth/login`                                        | yes        | Name and password; returns the access token and sets the refresh cookie                                                                                  |
| POST   | `/api/auth/refresh`                                      | yes        | Rotate the refresh cookie into a new access token                                                                                                        |
| POST   | `/api/auth/logout`                                       | yes        | End this browser's session                                                                                                                               |
| POST   | `/api/auth/password`                                     | yes        | Change the password; ends every session                                                                                                                  |
| POST   | `/api/auth/username`                                     | yes        | Rename the admin; asks for the current password                                                                                                          |
| GET    | `/api/auth/me`                                           | yes        | The signed-in name                                                                                                                                       |
| GET    | `/api/sessions`                                          | yes        | Live browsers behind the refresh tokens, this one marked `current`                                                                                       |
| POST   | `/api/sessions/revoke-all`                               | yes        | End every session and clear this browser's cookie                                                                                                        |
| GET    | `/api/dashboard?mode=`                                   | yes        | The book in one request: budget, positions, recent fills, ETag (`304` when unchanged)                                                                    |
| GET    | `/api/decisions?status=&mode=&limit=&cursor=&focus=`     | yes        | The review queue, grouped by `plan_id`; counts and free cash travel with the page                                                                        |
| GET    | `/api/settings`                                          | yes        | Every settings row                                                                                                                                       |
| PUT    | `/api/settings`                                          | yes        | Write only the keys present; returns the whole settings object. Accepts `plan_times`                                                                     |
| POST   | `/api/settings/proxy/test`                               | yes        | One real request through the stored proxy                                                                                                                |
| POST   | `/api/instruments`                                       | yes        | Add by code (AMFI scheme or an Indian Yahoo symbol)                                                                                                      |
| GET    | `/api/instruments/{symbol}`                              | yes        | Instrument row with headlines and signals                                                                                                                |
| GET    | `/api/instruments/{symbol}/analysis`                     | yes        | The overview page in one request: bars, indicators, checks, decisions, fills                                                                             |
| GET    | `/api/instruments/{symbol}/chart?range=&from=&to=`       | yes        | Price series; `1d`/`1w` live, longer ranges from stored tiers, or a custom `from`/`to`                                                                   |
| POST   | `/api/instruments/{symbol}/refresh`                      | yes        | Fetch bars and headlines now                                                                                                                             |
| PUT    | `/api/instruments/{symbol}/target-profit`                | yes        | That stock's profit floor, inside the pot's band; `null` clears it                                                                                       |
| DELETE | `/api/instruments/{symbol}`                              | yes        | Archive: clears prices and headlines, keeps the fills; refuses while held                                                                                |
| POST   | `/api/instruments/{symbol}/restore`                      | yes        | Bring an archived instrument back into the book                                                                                                          |
| DELETE | `/api/instruments/{symbol}/records`                      | yes        | Delete the instrument and every record against it; the cash its fills moved returns to the pot; refuses while held                                       |
| GET    | `/api/instruments/{symbol}/trades`                       | yes        | Fills for one symbol                                                                                                                                     |
| POST   | `/api/instruments/{symbol}/trades`                       | yes        | Record a fill (backdatable, pot-aware)                                                                                                                   |
| PATCH  | `/api/trades/{id}`                                       | yes        | Correct a fill; the position and cash move by the difference                                                                                             |
| DELETE | `/api/trades/{id}`                                       | yes        | Delete a fill and reverse its position and cash movement                                                                                                 |
| GET    | `/api/archived`                                          | yes        | Instruments a person archived, with realised totals                                                                                                      |
| GET    | `/api/trades`                                            | yes        | The last 200 fills, all instruments                                                                                                                      |
| POST   | `/api/positions`                                         | —          | Add a position without a ledger entry (import path)                                                                                                      |
| PATCH  | `/api/positions/{id}`                                    | —          | Adjust a position quantity or state (import path); changes post to the cash ledger                                                                       |
| DELETE | `/api/positions/{id}`                                    | —          | Delete a closed, zero-unit position row; an open position is refused                                                                                     |
| POST   | `/api/ipo`                                               | —          | Legacy: reserve cash for an IPO application; the IPO tracker uses `/api/ipos`                                                                            |
| GET    | `/api/ipos`                                              | yes        | Issues applied for or watched, with whether an outcome is due                                                                                            |
| POST   | `/api/ipos`                                              | yes        | Track an issue                                                                                                                                           |
| GET    | `/api/ipos/lookup?q=`                                    | yes        | Search the cached NSE issue list                                                                                                                         |
| POST   | `/api/ipos/sheet`                                        | yes        | Fetch bid lot, minimum order and face value for one issue from NSE                                                                                       |
| POST   | `/api/ipos/sync`                                         | yes        | Pull NSE's issue list through the poll loop                                                                                                              |
| PATCH  | `/api/ipos/{name}`                                       | yes        | Edit an issue or record its outcome (`allotted`/`not_allotted`)                                                                                          |
| DELETE | `/api/ipos/{name}`                                       | yes        | Remove an issue from the tracker; recorded fills stay                                                                                                    |
| POST   | `/api/signals/{id}/approve`                              | yes        | Record the fill you got; approves the whole group (both legs of a rotation, every move of a plan). A plan takes `fills: [{id, qty, price}]`, one per leg |
| POST   | `/api/signals/{id}/reject`                               | yes        | Reject with an optional reason; a plan is rejected whole; no money moves                                                                                 |
| GET    | `/api/runs?limit=&prompt=&latest=true`                   | yes        | Runs: state (`running`/`done`/`failed`), trigger, duration, result; `latest=true` returns the latest per prompt                                          |
| POST   | `/api/runs`                                              | yes        | Start a run now: `{"prompt": "poll"\|"plan_stock"\|"plan_fund"\|"plan_trade"\|"decide"\|"wire"\|"ipo", "symbol": "INFY.NS"}`                             |
| POST   | `/api/notify/test`                                       | yes        | Send one push                                                                                                                                            |
| GET    | `/api/search?q=`                                         | yes        | Yahoo + AMFI search — feeds the add-instrument dialog (⌘K on the ledger)                                                                                 |
| GET    | `/api/schedule`                                          | yes        | Each prompt's last run and when it is next due (daily markers, NSE window, poll cadence, `plan_times`)                                                   |
| GET    | `/api/market`                                            | yes        | Whether the exchange is trading, when it next opens, last bar time                                                                                       |
| GET    | `/api/news?filter=&limit=&offset=`                       | yes        | The India wire, newest first, with linked symbols; total in `x-total-count`                                                                              |
| POST   | `/api/news/{id}/links`                                   | yes        | Link a symbol to a story                                                                                                                                 |
| DELETE | `/api/news/{id}/links/{symbol}`                          | yes        | Remove a symbol from a story                                                                                                                             |
| GET    | `/api/wire`                                              | yes        | The latest daily wire read and pending suggestions                                                                                                       |
| POST   | `/api/wire/suggestions/{id}/approve`                     | yes        | Accept a low-confidence suggested name                                                                                                                   |
| POST   | `/api/wire/suggestions/{id}/reject`                      | yes        | Decline a suggested name                                                                                                                                 |
| GET    | `/api/watchlist?limit=&offset=&by=`                      | yes        | Watched names paged, newest first; `by=model\|user`                                                                                                      |
| GET    | `/api/watchlist/symbols`                                 | yes        | Every watched symbol as a flat list                                                                                                                      |
| POST   | `/api/watchlist`                                         | yes        | Put a stock in the watch room                                                                                                                            |
| DELETE | `/api/watchlist/{symbol}`                                | yes        | Remove one watched name                                                                                                                                  |
| GET    | `/api/fresh-listings`                                    | yes        | IPO stocks in their first week with live price and tape                                                                                                  |
| GET    | `/api/calls/facets`                                      | yes        | The distinct prompt verbs, endpoints and templates the filters offer                                                                                     |
| GET    | `/api/calls?offset=&limit=&prompt=&call=&model=&review=` | yes        | One window of the audit list; total in `x-total-count` (also accepts `page`/`per_page`)                                                                  |
| GET    | `/api/calls/{id}`                                        | yes        | One call with its prompt and raw reply                                                                                                                   |
| GET    | `/api/keys`                                              | yes        | Access keys, never their plaintext                                                                                                                       |
| POST   | `/api/keys`                                              | yes        | Mint a key; the only response that carries the token                                                                                                     |
| DELETE | `/api/keys/{id}`                                         | yes        | Revoke a key (a timestamp, not a delete)                                                                                                                 |
| GET    | `/api/mcp/calls?limit=`                                  | yes        | Recent MCP tool calls, newest first                                                                                                                      |
| POST   | `/mcp`                                                   | —          | MCP over Streamable HTTP; `Authorization: Bearer` with an MCP key, `401` otherwise                                                                       |

**Contract rules**

- Bodies are JSON. Send `content-type: application/json`; a malformed or unreadable body answers
  `400` with `{"error": "invalid body"}`.
- Errors: `400` bad input or a refused fill, `401` sign in, `404` no such row, `409` for conflicts
  (already decided, already watched, setup already done), `500` internal. The JSON shape is
  `{"error": "..."}`.
- `mode` accepts `long` or `trade` (`long_term` and `trading` are also accepted by the mode parser;
  the dashboard query accepts `long`/`trade` and the decisions queue additionally accepts `all`). A
  stray `?` in a hand-written query is ignored rather than 400-ing.
- The dashboard answers `304` when its ETag is unchanged. The tag covers the book, positions,
  bars, signals, fills and ledger, so approving or rejecting always refreshes the page.
- List endpoints paginate: `limit` is capped (200 for calls/news/watchlist, 100 for decisions) and
  the filtered total is returned in `x-total-count` where the table needs it.
