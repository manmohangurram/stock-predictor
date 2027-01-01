## v1.11.0

A codebase audit hardens approvals, positions, bars, trade exits and plan validation; the UI fixes escaping, keyboard access, paging and mobile fills; architecture decisions are recorded as ADRs; and the docs now match the current auth, settings and release process.

### Added

- **Architecture decision records** in `docs/decisions/` (0001–0016) covering the Go rewrite, SQLite and migrations, repository-owned SQL, transactional money writes, UUIDv7 ids, secrets at rest, DB-only proxy, three purses, the approval queue, auth and MCP keys, provider-agnostic LLM calls, DB settings, scheduled markers, Vue/design tokens and the PR release process.
- **`GET /api/schedule`** now also returns the configured `plan_times`.

### Changed

- **CI runs `govulncheck ./...`** in the backend job after `go vet`.
- **Go directive and dependencies bumped** — Go 1.27.5, `golang.org/x/net` v0.65.0, `github.com/quic-go/quic-go` v0.67.0, `golang.org/x/crypto` v0.61.0 — so the vulnerability scan is clean.
- **Documentation drift corrected** — the API table lists every route and its real query/body contract, the auth requirement is stated where docs previously claimed no authentication, configuration/deployment/how-it-works/flows/AGENTS match the four env vars, six settings tabs plus Access and Logs, three purses, arm64 image, `.env` reading and POST `/mcp` key scope.
- **Dead helpers removed** (`internal/api` placeholder vars, unused `api.dashboard` frontend wrapper) and `api.recordTrade` return type / `addWatch` arity aligned with the server.

### Fixed

- **Concurrent approvals of one decision could post two fills.** `Signals.ApproveTx` now requires `status = 'pending'` inside the fill transaction, so the loser receives a `400` and no money moves twice.
- **`PATCH /api/positions/{id}` trusted any quantity/state and only posted cash on decreases.** It now validates a positive quantity and `open`/`closed`, and posts a buy or sell cash adjustment for the difference in either direction.
- **MCP redaction missed provider keys.** Secret-key suffix redaction now covers `*_key`, `*_token`, `*_password` and `*_pass`; storing the DeepSeek key now uses the encrypted secret path immediately rather than waiting for reboot migration.
- **Bars, indicators and charts mixed tiers.** `Bars.Stored` is daily-only, `Fold` waits for whole bucket groups, `ChartSeries("bucket")` returns the newest buckets, analysis computes indicators from daily+buckets, a flat RSI is neutral 50, ATR uses the prior close on the first bar, and the short card ranges only the newest 252 sessions.
- **Trade exits missed stop/target and could read the wrong purse.** The trade exit sweep now emits pending trade-mode SELLs for stop, target, fresh-listing SMA10 break and expiry, and the long-book poll filters positions by mode instead of taking a trade position as a long holding.
- **Plan validation skipped the profit band and limits.** Plan buys are checked against `CheckProfit` and per-trade limits; fund plans no longer hit the stock trade-size ceiling; sells are no longer truncated by the buy exposure cap.
- **Today's first tape bar lost its volume** when merged into the daily candle; second-round plan failures now close their runs; failed news searches leave the daily marker unset; trade-plan error/refusal paths sweep glances; engine signals use per-instrument history in analysis.
- **Auth and API edges:** refresh rotation is atomic, login rate limiting uses the real remote address rather than a spoofable trusted header, instrument promote updates name/class, archive/refresh resolve loose symbols, and a fund add cannot bypass the Indian-listing rule.
- **Dashboard and decisions caching:** the dashboard ETag now covers bars, fingerprints and totals, and the decisions ETag includes cursor/limit so paging cannot answer a stale 304.
- **Frontend:** stamps/pills/confidence/verdict attributes escape interpolated text; watch rows use a real link instead of a clickable row with a nested button; decision cards fetch live prices in parallel; fill edits preserve the original timestamp unless the date changed; out-of-order responses no longer corrupt decisions/news/ledger paging; Settings keeps per-tab drafts and reports test-notification errors; mobile fill editing is available; news polling no longer resets Load more pages; loading and empty states are distinct; search fields keep focus outlines; the search dialog/combobox has an accessible name and active option; a skip link reaches `#main`; the dashboard uses its ETag and skips fetching while Watching.
- **Selecting a mutual fund from search answered 404.** A stock picked from search was added to the watch room, which created its instrument row; a fund was not, so its page asked `/api/instruments/{symbol}/analysis` for an instrument that did not exist. The search dialog now adds the fund instrument before opening its page, and `POST /api/instruments` accepts the supplied name for a fund instead of re-querying AMFI or Yahoo.
- **Deleting an instrument left its Watching-tab rows behind.** Deleting a freshly listed or watched stock removed the instrument but not its `fresh_listings` or `watchlist` row, so the panel still linked to a missing instrument.

---

## v1.10.4

Freshly listed IPOs whose issue closed before the app's first cache pull are discovered again, including after market hours.

### Fixed

- **Fresh listings missed IPOs that had already closed.** `ipo.Sync` now also reads NSE's past-issue list, so a listing day can still be found after the issue leaves NSE's current list. `listing.Sync` discovers listings outside the session too; pricing still waits for market hours.

---

## v1.10.3

A re-buy after a full exit reopens the same position row instead of adding a second one, and a closed row can be deleted over the API and MCP.

### Added

- **`delete_position` MCP tool and `DELETE /api/positions/{id}`.** Removes a closed, zero-unit position row; an open position is refused.

### Fixed

- **Re-buying a fully sold instrument created a second position row.** The old closed row stayed beside the new open one, so the ledger showed the same symbol twice. `trades.Record` now reopens the closed row (clearing stale stop and target), manual adds merge into the existing row, and `0044_positions_one_per_purse.sql` folds existing duplicates into one row per instrument and purse.

---

## v1.10.2

MCP now reaches every book page: the decision queue returns its rows, and the watch room, fresh listings, IPO tracker, news, wire, audit, settings, runs and remaining instrument/trade actions are available as tools.

### Added

- **MCP tools for the remaining pages.** `read` now also sees `get_settings`, `list_watchlist`, `list_watch_symbols`, `list_fresh_listings`, `list_ipos`, `lookup_ipo`, `get_ipo_sheet`, `list_news`, `get_wire`, `list_calls`, `get_call`, `list_call_facets`, `list_mcp_calls`, `search_instruments` and `get_instrument_chart`. `write` also gets `delete_trade`, `archive_instrument`, `delete_instrument`, `refresh_instrument`, `add_watch`, `remove_watch`, `add_ipo`, `update_ipo`, `remove_ipo`, `sync_ipos`, `link_news`, `unlink_news`, `approve_wire_suggestion`, `reject_wire_suggestion`, `start_run`, `test_notify` and `test_proxy`.
- **Plan approvals can record per-leg fills.** `approve_decision` takes an optional `fills` list (leg id, qty, price) so a plan's legs can be approved with the actual fills, the same shape the decision card sends.

### Fixed

- **`list_decisions` returned an empty answer.** It read `signals` from `/api/dashboard`, which no longer carries the queue; it now calls `/api/decisions` and supports purse (`long`/`trade`/`all`), status, paging and the cursor.
- **`get_dashboard` promised decisions it does not carry.** The description now points at `list_decisions` for the queue.

---

## v1.10.1

Freshly listed IPOs are tracked from their first bar, priced every minute and offered to the short-term plan on a ten-rupee move; removing or editing a sell keeps a fund's cost basis and purse.

### Added

- **Freshly listed IPOs.** `internal/listing` discovers recently closed NSE issues whose first daily bar is inside a seven-day window, keeps them in `fresh_listings` (`0043_fresh_listings.sql`), and prices them from the one-minute tape on every minute tick. A rise of at least ₹10 since the app last looked triggers the short-term plan out of its slot, with the IPO band and tape in `plan_trade_v1`. `GET /api/fresh-listings` backs a **Freshly listed** panel on the Watching tab — name, days since listing, live price, change and IPO band — refreshed every 60 seconds.
- **Recently closed issues stay in the NSE cache.** `NSEIssues.ReplaceAll` keeps issues closed within 21 days so their listing day can still be found, and `ClosedSince` feeds discovery.

### Fixed

- **Removing or editing a sell moved a fund's average cost.** Sell fills no longer recompute the position's cost basis, and the cash adjustment is posted to the instrument's own bucket (`mf` for a fund) instead of the stock purse.
- **A fresh listing was swept as an unused glance.** `SweepUnusedGlances` now keeps instruments named in `fresh_listings`, so the listing keeps its instrument and bars and can store a signal.
- **Off-hours polling used the market-hours interval.** The loop uses `off_hours_secs` outside the session and `poll_secs` inside it for both the wait and the full-cycle gate.
- **A fresh listing that was also on the day's gainers list was offered twice** — the normal candidate loop now skips fresh-triggered symbols and keeps their one-minute quote.
- **A forced plan inside a live slot did not record the slot**, and a held or pending fresh listing forced a paid plan; both are fixed.
- **One failed fresh-listings request blanked the Watching page**; the table now keeps its last rows.

---

## v1.10.0

Suggestions come only from the model, the watch room works end to end, names read in one case and money fields in three decimals, and listing-day issues settle cleanly.

### Added

- **A watched name can turn and be offered.** The refresh recomputed a name's fall, tape and state from the 70 stored daily rows — short of the 252 closes the turn screen needs — so the state never became `turning` and nothing joined the stock plan. Metrics now come from the full two-year series the refresh just fetched, and stored metrics are rebuilt from the newest daily rows plus the folded buckets. `plan_stock_v1` gains a **Watching** group of names that fell and turned, which a buy may choose even though the name is not held.
- **Watch suggestions are deduped and answerable.** Pending suggestions expire after seven days, a symbol already in Watching is never suggested, and `AddSuggestion` skips a duplicate of an allowed bare ticker; a legacy duplicate set shows one row per ticker (the higher confidence). Approving or rejecting a suggestion settles every pending duplicate for that symbol, and the note is written on the watch row's real symbol.
- **Expired watch rows prune themselves.** The poll and every watch read delete rows whose `lease_until` has passed, and the lease label counts hours (`<1h`, `12h`) before days.
- **Stored bars carry OHLC into the analysis payload.** `BarPoint` now includes open, high, low and volume, so the instrument page falls back to stored candles when the live chart answers 404.

### Changed

- **No suggestion without a model call.** The rules layer still prices a candidate for the model to judge, but it no longer writes a buy of its own: a missing DeepSeek key, a spent daily cap, a phase-one failure or a refused model answer records nothing (the note reads `no DeepSeek key — no decision`). A breached stop, a reached target, a trend break, the short-series exit and an expired trade idea still record their SELL.
- **The fund scan ranks and stores, it does not propose.** `kind=fundscan` BUY proposals and the inactive instruments they created are gone; the daily scan still ranks the curated funds and refreshes the NAV series of a fund you hold. The unused runtime argument is dropped from `fundscan.Run`.
- **A bare ticker resolves to the instrument that exists.** `watchlist.AddWith` looks an existing instrument up before adding `.NS`, so a BSE-only listing no longer grows a shadow `XYZ.NS` row; `watchPicks` resolves a watch row to the instrument's own symbol so the plan can quote and store it.
- **Names are title case everywhere.** `prettyName` title-cases an all-caps name with its acronyms kept (`HDFC Bank Limited`, `M&M Financial Services`) and leaves a mixed-case name alone; holdings, decisions, plans, IPO, news, archived, ledger, calls, search, the instrument page and the call viewer all use it.
- **NAV, amount, quantity and price fields are three decimals.** `round3`/`fieldNum` cap the prefilled inputs on both decision cards, and plan legs, reason JSON and fund amounts are rounded before they are stored.

### Fixed

- **The lease said `expired` a day early.** The label compared whole days (`int(23h/24) == 0`), so a row with up to a day left read `expired`; it now says `expired` only after `lease_until`.
- **An IPO row stayed in the tracker after its listing day.** On the listing day an allotted issue (already in the book with its fill) is deleted, a watch or not-allotted issue moves to Watching and its row is deleted, and an applied issue with no outcome moves to Watching and stays so a late allotment click still writes its fill. `SettleDue` reports tracker removals separately from watch moves.

---

## v1.9.6

The proxy test asks a URL that answers without a key.

### Fixed

- **The Network tab test read a working proxy as a 401.** The probe fetched
  `https://api.deepseek.com`, which returns 401 to an unauthenticated GET, so a healthy tunnel
  looked like an auth failure. It now fetches `https://example.com/` and reports
  `Proxy works · target answered HTTP N · N ms`. A CONNECT test asserts the credentials of a
  pasted proxy URL (including a percent-encoded password) reach the proxy.

---

## v1.9.5

Watched names stay fresh, PushGo joins ntfy, the proxy takes one complete URL, and a suggestion
row opens its card in the queue.

### Added

- **PushGo beside ntfy.** Settings → Notifications now has a section per service, each with its
  own On / Off switch (`ntfy_enabled`, `pushgo_enabled`); a service refuses to turn on without
  the fields it needs. PushGo posts `channel_id`, the channel password and the message to
  `{gateway}/message`, with an optional gateway bearer token. One notification goes to every
  enabled service, a failing service is logged without stopping the other, and the
  `notifications.channel` row records who sent it. **Send test** and `--test-notify` go through
  the same factory.
- **A complete proxy URL, sealed like a password.** The Network tab takes
  `http://user:pass@host:port` in one masked field (`proxy_url` in `internal/secrets`); blank
  keeps the stored URL and a **Remove proxy** button clears it. The legacy
  `proxy`/`proxy_user`/`proxy_pass` rows still load and are deleted on save. An invalid URL no
  longer echoes credentials in its error.
- **A suggestion row opens its card.** Clicking a row (or pressing Enter) on the instrument page
  opens Suggestions on that signal's status and purse, starting the page at it; a plan opens on
  its newest leg and the card is outlined and scrolled into view. Unknown focus ids answer 404,
  and the focus is part of the queue's ETag.

### Changed

- **The watch lease is one week.** A row whose state changes renews it for another week;
  `0042_watch_week_and_refresh.sql` adds `refreshed_at` and caps existing leases to now + 7 days.
- **Bar refresh is per row.** A watched name admitted mid-day is fetched on the next tick instead
  of waiting for tomorrow, and a failed fetch is stamped so it is retried the next day, not every
  tick. Daily series and the sparkline now ask Yahoo for `2y`, because a 365-day window carries
  about 247 sessions and the turn screen needs 252 closes.

### Fixed

- **Watched names got no headlines.** The morning per-stock search walked only active instruments;
  it now walks the book and the watch room.
- **The queue kept its deep-link anchor after an action**, hiding newer pending suggestions until
  a filter reset; the anchor is released when a card is decided.
- **A stray outbound client would have bypassed the proxy.** A test now fails on any `http.Client`
  built outside `internal/httpx`, which reads the proxy from the database and never `HTTP_PROXY`.

---

## v1.9.4

Watching is the room a stock waits in: it pages, it keeps a name that moves, and a fund can no
longer enter it.

### Changed

- **The watch list is paged, on the same pager as Audit.** `GET /api/watchlist` takes `offset`,
  `limit` and `by`, counts the filtered total into `x-total-count`, and the Book's Watching tab
  keeps all three in the URL — page 2 of "Model" is a link. Removing the last row of a page steps
  back a page instead of showing an empty one.
- **Watching is stocks only.** A fund was never a name with a stop to wait for. `Add` refuses one
  (`only a stock can be watched`), the Funds panel is gone, the search no longer auto-watches a
  fund, a fund's page carries no Watch button, and `0041_watchlist_stocks_only.sql` removes the
  rows that predate the rule.
- **Delete is by symbol.** `DELETE /api/watchlist/:symbol` replaces the id, and the instrument page
  reads membership from `GET /api/watchlist/symbols`, so it never needs a paged row.

### Fixed

- **A row could be deleted while it was still moving.** Nothing renewed `lease_until`, so a name
  watched for nearly six months aged out even while its state kept changing. A row whose state
  changes now keeps another full lease; a scan that re-stores the same numbers leaves it alone.

---

## v1.9.3

A watched name now has a price history, so the screen can see it turn.

### Fixed

- **Watched names got no bars, so they never turned.** The poll gathers the instruments in the book
  (`active = 1`); a watched name is inactive, and the only other writer was the add-instrument
  handler. A name suggested by the model or admitted by an issue list therefore had no series — and
  with no closes the fall, the tape and the screen's turn test cannot be computed, so its state
  stayed "watching" and the short-term list had nothing to suggest. The tick now refreshes every
  watched name's daily series once per IST day (`watch_bars_last`), stores it under the name's own
  instrument and recomputes the row's metrics.
- **A watched name whose instrument is listed on another exchange was skipped** by the metrics pass:
  it now resolves the row's bare name to the instrument it belongs to before reading the series.

---

## v1.9.2

The name on the watchlist opens its instrument whatever exchange it is listed on.

### Fixed

- **A watched name listed on another exchange answered "no instrument".** `SPICEJET` was on the
  watchlist while the instrument row said `SPICEJET.BSE`, and every lookup was an exact string
  compare, so the analysis page could not find it. `Instruments.Symbol` now resolves a loose name:
  an exact match first, then the NSE listing, then any other exchange holding that bare ticker — and
  the analysis, chart and decision handlers resolve through it. The glance sweep uses the same rule,
  so a watch row naming the bare ticker protects the listing it resolves to instead of watching its
  instrument be deleted.

---

## v1.9.1

The name you click in the watchlist opens again.

### Fixed

- **A watched name answered "no instrument" when clicked.** The glance sweep that runs after a trade
  plan deletes inactive instruments with no signal, trade or position — which is exactly what a
  model-suggested or IPO-added name is, until something is bought. A watchlist row did not protect
  one, so the instrument went and the row stayed; `/api/instruments/<symbol>/analysis` then answered
  404 and the page showed nothing. The sweep now leaves any symbol a watchlist row still names.
- **A row already orphaned repairs itself.** When the analysis page cannot find the instrument but a
  watchlist row names the symbol, the inactive instrument is recreated from that row's name and
  class and the page loads; the next poll fills its bars.
- **A name supplied without its exchange still has a price.** The model and NSE's issue list name a
  company without the market suffix — `INDIGOPNTS`, not `INDIGOPNTS.NS` — and every Yahoo read asked
  for the bare name, so the 1d and 1w chart answered `chart: http status 404` and the poll stored no
  bars. `models.ExchangeSymbol` adds `NS` for a bare stock ticker (a fund scheme code and a symbol
  that already names an exchange are left alone), the market source uses it for every read, and the
  watchlist and the issue list now store the exchange symbol rather than the bare one.

### Changed

- **One back control, and it goes back.** The instrument page had a link that guessed its
  destination
  — "Book" or "Archived" — from the record's state. It is now a single `AppBack` that says Back and
  returns to the page the reader came from; a page opened with no history falls back to the book.

---

## v1.9.0

The monthly rotation writes the plan it meant to write, and every query in the app now lives in one
package. The second half is a refactor with no intended behaviour change; the first half is a fix.

### Fixed

- **A monthly rotation stored its two signals one column out of step.** The insert named
  `(id, instrument_id, action, qty, entry, …)` but passed `qty, price, …`, so the quantity was
  written into the `id` column, the price into `qty`, the expiry into `entry`, and the generated
  uuid into `confidence`. The pair still came back with ids, which is why nothing looked broken —
  the plan it produced was nonsense. Both legs now bind in order, with a test that fails if a
  rotation row's `id`, `qty`, `entry`, `confidence` or `pair_id` lands anywhere but its own column.
- **Deleting a fill left its decision approved.** The delete path reopens the signal named in the
  fill's note, but it parsed that note as a number (`decision 123`) while signals have had uuid ids
  for several releases, so the parse always failed and the decision stayed approved with no trade
  behind it. The id is now read as the text it is, with a test that deletes a fill and checks its
  decision is pending again with `filled_qty` cleared.

### Changed

- **One package owns every query.** `internal/db/repo` now holds all of them — one file per table
  family (`news`, `bars`, `trades`, `engine`, `api`, `wire`, `ipo`, `auth`, `rules_llm`, `jobs`,
  `runs`, `watchlist`, `candidates`, `settings`) — and no domain package opens a query of its own.
  Transactions moved whole: a fill, a plan approval, an IPO allotment, an archive and a month reset
  each commit inside the method that owns them. No behaviour is intended to change.
- **A test holds the line.** `TestNoSQLOutsideTheRepository` walks `internal/` and fails the build if
  a `Query`, `QueryRow`, `Exec` or `Prepare` carrying SQL appears outside the repository.
- **One set of repositories, built once.** `repo.For(pool)` hands back the same pointers for a
  connection instead of a fresh object per call, so the poll and every handler work from one object
  graph. `TestThePoolGetsOneSetOfRepositories` checks it. The transaction wrappers are still built
  per transaction, because they belong to one `*sql.Tx`.

---

## v1.8.4

One setting, one way in and out; the news wire and the suggestions come through the repository too,
and the prompt that was never asked is gone. No behaviour change.

### Internal

- **Settings are read and written in one place.** Seven packages carried their own copy of the same
  two statements — `engine`, `news`, `scan`, `rules`, `benchmark`, `trend` and the API — each with its
  own idea of what "missing" means and its own `time.Now()` vs `tstamp.Now()`. They all go through
  `repo.Settings` now (`Get`, `Put`, `Time`, `Delete`), and the helpers left behind are one-liners.
- **`internal/wire` has no SQL left.** The day's read, the pending suggestions, the note on a watched
  name, the positions the read is written about and the bars it reasons from are repo methods now
  (`WireReads`, `Suggestions`, `Watchlist`, `Positions`, `News.Since`, `News.LinkedIDs`,
  `Bars.Latest`, `Bars.LastN`). The package keeps what it is for — deciding, approving, rejecting.
- **`trending_v1` is removed.** It was registered and embedded but no code ever asked it: the
  short-term list is built from NSE's two groups and read by `plan_trade_v1`. The file and its
  registry entry are gone, so a prompt that cannot run cannot drift.
- **The benchmarks moved with the data layer** (`internal/db/repo`, from `internal/store`), and the
  budget paragraph in `AGENTS.md` now carries the numbers this machine actually measures: indicators
  ~2.8 µs per 250 bars, prompt render ~43 µs, a tail bar write ~265 µs against ~5.2 ms cold.

---

## v1.8.3

The watching tab stops crashing, the wire read stops asking Google for an article it cannot give, and
the trade list stops quoting a percentage that was hours old.

### Fixed

- **A watch row with no tape crashed the Watching segment.** `r.tape.length` was read without a guard,
  so a name added a moment ago — no bars yet, `tape: null` — broke the whole page with
  _Cannot read properties of null_. The API type now says `number[] | null` and both reads are guarded.
- **The wire read attempted every article through Google's splash page.** A Google News RSS item links
  to `news.google.com/rss/articles/<opaque id>`, which only a browser resolves; fetching it returns a
  600 KB JavaScript page, so every body failed and the read produced nothing. Those items are now read
  from their headline, with the prompt told the body is unavailable, instead of being dropped.
- **A trade candidate quoted a stale percentage beside a live price.** The list printed the scan's
  `changePct`, measured whenever the scan ran, next to a price read at ask time. It now measures the
  move against the previous close from the same bars the price came from, and says which day it
  belongs to — `+15.02% vs the previous close, today`, or `last session` before the open.

### Changed

- **The analyser's tracked list names stocks only.** It was sending mutual-fund scheme codes
  (`0P0000XUY3`, …) to the model as if they were tickers, which wasted the prompt and invited it to
  answer with a fund code.
- **One story can name two companies.** The analyser now returns one item per company a headline
  moves, at most two per story, and the links are written once per headline so a second company no
  longer erases the first. `decide_v1` reads the headlines through those links, so a shared story
  reaches both books.
- **The candidate's news comes from what is already stored.** Linked headlines are the primary source;
  the `/v1/tools/search` fallback now runs only for a name with no stored news, and only when the app
  knows the company's name. A hit is checked against the name's own words, so `LSE:BBOX` is no longer
  served as evidence for `BBOX.NS`.
- **The audit drawer holds one height.** The formatted prompt is a fixed 460px pane, the raw panes the
  same; opening the raw exchange replaces the formatted one, and closing it brings the formatted pane
  back.

### Internal

- **One data layer.** `internal/db/repo` is now the only place a query is written, one struct per table
  family. `internal/store` is gone — bars, series, folding and headline writes are methods on
  `repo.Bars` / `repo.News` — and `internal/trend` has no SQL left. `AGENTS.md` carries the structure
  map and the rule: a new query is a new method, not a `pool.Query` in a domain package.

---

## v1.8.2

The analyser now runs every morning, including the weekend, and reads everything since its
last pass instead of the first forty headlines of it.

### Changed

- **It runs every day at 09:00**, Saturday, Sunday and holidays included — the marker says what is
  new, not a calendar — so each day reads its own overnight and Monday no longer faces three days of
  news. The per-stock decision it can trigger stays weekday-only. The loop wakes at 09:00 rather than
  at the end of a two-hour sleep.

### Fixed

- **The marker moves to the last headline read, not to the clock.** A run reads up to four batches of
  40, oldest first; previously it read 40 and then set `news_analyse_last = now`, so everything past
  the 40th was never analysed. A Monday 09:00 catch-up spans the weekend and would have lost most of it.

---

## v1.8.1

The analyser's suggestions no longer wait for the daily wire read.

### Fixed

- **A suggestion needs no wire read.** `watch_suggestions.read_id` was `NOT NULL`, so a name the
  analyser found was dropped — with only a log line — whenever that day's read had not run or had
  failed. Migration `0040` makes it nullable; the read's id is stored when the day has one.
- **A name the analyser cannot resolve is logged** with its symbol and name instead of vanishing.

### Changed

- **The analyser names the subject, not a peer.** A headline that names a listed company now answers
  with that company: run live, "Indigo Paints falls 4%" came back as a paint peer because it
  "moved more".

---

## v1.8.0

Headlines are read by a model during the session, and a link can be corrected by hand.

### Added

- **The news analyser.** Every 15 minutes between the 09:00 pre-open and the 15:30 close, one call
  reads the headlines since the last run and names the listed company each moves, which way, and
  why. A name the book already tracks gets its links replaced, so the decide gate fires on the
  story. A name nobody tracks is **not** created: it is stored as a suggestion and pushed to the
  phone, and only approving it puts it on the watchlist. Nothing is asked outside that window, and
  the per-stock decision no longer fires at night on a new headline.
- **Editing a story's links.** A `+` beside the chips opens the row: the current links with
  `Remove`, then a search field. A hand-written link is never overwritten by a later read.

### Changed

- **A word two tracked names share links neither.** "Indigo Paints falls 4%" no longer lands on the
  airline because its ticker is a word in the sentence; a name without its company suffix
  ("Indigo Paints" from "Indigo Paints Limited") now matches too. The per-instrument morning search
  uses the same rule instead of a single-name check.
- **`news.instrument_id`, the column the prompt reads, is recomputed on every link write** — one
  link names the stock, two name neither.

### Fixed

- **The one-day chart shows the last session, not the last 24 hours.** Before the open, at a weekend
  or on a holiday the window held no bars at all, which is why `1D` said "No data to show". It now
  asks for a week and keeps the newest day, and the intraday tape the prompt reads is trimmed the
  same way.

---

## v1.7.5

An issue with nothing applied for still reaches Watching.

### Added

- **A quantity of 0 is a watch.** An issue added with quantity 0 and price 0 is tracked but not
  applied for, and its listing day moves it into Watching — no model call, no key.

### Changed

- **The listing day decides, not `watch_pick_v1`.** Every issue whose listing date has arrived moves
  to Watching. A row with 0 quantity is taken out of the tracker; a row that was applied for is kept,
  so a late _allotted_ click still writes the short-term fill and removes the watch. `watch_pick_v1`
  and the review it drove are removed.
- **The issue form opens on zero.** Quantity and price both start at 0, the bid lot no longer
  prefills the quantity, the band's high no longer prefills the price, and `+` adds a lot from zero.

### Removed

- **The subscription column.** It existed so `watch_pick_v1` could weigh an issue's oversubscription.
  With the move driven by the date, nothing reads it, so `ipos.subscription` and the `nse_ipos` copy
  are dropped and the Band cell shows the band alone.

### Fixed

- **A row the listing day settled stops asking for a status.** `OutcomeDue` ignores a row that has
  already been settled, so the amber _Update status_ marker and the `due` flag no longer persist.

---

## v1.7.4

NSE is asked once, not twice.

### Fixed

- **The issue sheet is cached for ten minutes.** NSE answers `/api/ipo-detail` in about five seconds
  (connect and TLS are a fifth of a second; the rest is the exchange). Reopening an issue, or the
  form probing the same symbol while a name resolves, now reads the cached answer, and the form says
  _looking up the issue…_ while the first fetch runs.
- **No NSE call when the cache or the market search already found the symbol.** Only a name that
  neither knows falls through to the issue detail.
- **The new-issue fallback waits for the search.** In the search popup, _Add “the query” as an
  issue_ appears only after both the cache and the market have answered, and only when neither found
  anything; while the search runs the empty state reads _Searching…_.

---

## v1.7.3

An issue's symbol can be worked out from its name.

### Added

- **Symbol from a name.** When a new issue has a name and no symbol, the form tries the daily cache,
  then the market search, then the exchange's own convention — the first word in capitals
  (`Monomark Engineering (India) Limited` → `MONOMARK`) — probed against NSE's issue detail. A probe
  must return a bid lot, so a symbol NSE does not know leaves the field empty rather than filling it
  with a guess.

---

## v1.7.2

Fixes to the IPO form, the row state and the search.

### Fixed

- **The add form validates before it calls the API.** A missing name or listing date is marked on the
  field itself, so the form no longer answers with a server error; a band whose low is above its high
  and a bidding window that closes before it opens are caught too.
- **The quantity stepper works.** `−` steps down by a lot and stops at one lot (disabled there); `+`
  steps up, and the number sits centred in its field. The lot is read from the row while editing.
- **The dialog footer.** The note on the left is gone; **Remove** moved to the far left, with Cancel
  and Save on the right.
- **Refresh moved to the page header**, beside the same control on the other book tabs.
- **A closed IPO can be added from search.** When nothing in NSE's list matches, the Issues group
  offers _Add “<query>” as an issue_ and opens the form with that name. NSE's cache holds only the
  upcoming and current lists, so a past issue is otherwise invisible.

### Changed

- **The listing date carries the countdown while a row is waiting** (`in 2 days`, `tomorrow`, `today`),
  where it used to carry nothing; a status, once set, replaces it.

---

## v1.7.1

Two fixes to the IPO tab.

### Fixed

- The **IPO** segment no longer lights **Long-term** up with it; the two read as one selection.
- A fresh install pulls NSE's issue list even outside the 08:30 IST slot, so the search's **Issues**
  group answers instead of staying empty until the next weekday morning.

---

## v1.7.0

Prompts now read the event, not just the tape: the newest headline that names the instrument, the
session it moved, the gap, the volume and the path since. Capital-gains tax is modelled, and the
instrument page is rebuilt around a sticky card header and an axis-free chart.

### Added

- **The event window.** `decide_v1` now sees the newest stored headline for the name, the session
  it moved (the first bar after the headline's day), the gap, volume against its 20-day average,
  the path at +1/+3/+5 sessions, whether the gap was reclaimed, the volume since, and how many
  sessions have passed. A name with no dated event says so instead of inventing one. The prompt
  gained the three event classes, the impulse→decay→stabilise→recover lifecycle, and the
  exhaustion signals to look for.
- **The weekend effect.** Friday→Monday is measured over every Monday in the history (at least 60,
  with a 95% interval that must exclude zero) and printed only when it is significant. The
  instrument page shows the same computation beside the indicators.
- **Indicators at the edge of history.** A short history no longer suppresses a suggestion: 10
  bars are the floor, the 50-day mean is replaced by the 10-day, and a fresh listing has its own
  exit rule. The 200-bar long view is still used when it exists.
- **Statutory capital-gains tax.** 20% on a gain inside twelve months; 12.5% beyond it, on the
  year's long-term gains above ₹1.25 lakh. The plan asks for the gross that nets a target, and the
  four numbers live on Settings → Risk limits.
- **`cmd/scenario`.** A one-off replay tool: JSON in, JSON out, no database. It renders the real
  prompts (or calls the model), can fetch an old daily series for a two-year window ending at the
  scenario date, and scores each answer against what actually happened.
- **The wire read.** Once a day (08:30 IST on weekdays, Sunday evening) fifty headlines are triaged
  against the book's money; at most five articles are fetched and read; one compact block records
  the risk, the symbols and the expected life of the move. Medium/high-confidence names enter
  Watching with the read's note, low ones wait for approval. The block rides in the decide and plan
  prompts as advisory text; the News page stays a list of what arrived, and a manual read starts
  from its card on Audit. The Audit schedule strip lists every runnable prompt — the three plans,
  a poll and the wire read — each with the time it last ran and when it is next due.
- **IPO tracking.** The Book page gains an **IPO** segment: a table of the issues the owner applied
  for, in the same anatomy as the Stocks table — name and symbol, the band with the subscription
  under it, the bidding window as one cell, the listing date, and what was applied for. The listing
  date carries the row's state: green **Allotted**, graphite **Not allotted**, amber **Update
  status** once the allotment date has gone by with nothing set. NSE’s list of issues is pulled once
  a day at 08:30 IST into a local table, so a search answers instantly and never waits on the
  exchange; each morning the subscription is copied onto the owner’s row, so it survives the cache
  being emptied and still feeds the decision after the issue has left NSE’s list. Adding an issue
  _is_ applying — there is no open state and no skip, and the lot is not a field but the applied
  quantity's starting value, stepped a lot at a time in the same popup that later edits the row.
  After the close one outcome routes the name: _Allotted_ writes a fill at the applied price in the
  **short-term** purse and the name becomes a holding; _Not allotted_ writes only the outcome, and
  the name is reviewed once, on its listing date, by one model call that sees the subscription and
  the listing price — a watch becomes a Watching row, a pass leaves nothing and keeps the reason. A
  model that cannot answer watches the name anyway, and a row whose outcome was never set is never
  reviewed at all. Nothing is added through a button: the header’s search, now an icon that opens a
  popup, is the only door — a stock goes to its page, an issue opens the form.

### Changed

- **The instrument page.** A sticky card header carries the back link, the actions, the name and
  amount, and the symbol with today's change, each on its own aligned row. The chart drops both
  axes and keeps the SMA200 and average-cost lines, with the hover readout; 1D is the default,
  candles for stocks and a line for funds, chosen by an icon-only toggle. Position, The plan and
  Indicators share one row with Headlines full-width below, and both the candle bodies and the
  volume bars are 25% wider.
- **Icon-only where the icon is enough.** Refresh on the instrument and Book pages; the candle/line
  control.
- **Prompts carry `{{market_context}}`, `{{name}}` and `{{tax}}`.** The per-instrument call gets the
  event block; the trade plan carries the same lifecycle with volume and event age per candidate.

### Fixed

- A 1D chart on a name with no intraday bars reads as an empty series instead of a 500.
- The self-funded-window switch no longer creates a second, invisible document scroll on a phone.
- The SMA200 line and its label are no longer drawn as `0` when the mean is unavailable.

---

## v1.6.0

The app now has a wire, a waiting room for names that fell, and one daily prune. Settings moved into
the account menu, and saving no longer needs a scroll.

### Added

- **News.** A third destination reads India market news from Google News' India-market search —
  the business topic was too broad — plus one query per watched name, kept for seven days. The
  wire's cadence is a setting (`news_poll_mins`, default 10 minutes, Settings → Cadence); each
  watched name is queried once a day. Headlines open the publisher in a new tab; the stocks a story
  names are chips that link to their pages. `All · In book · Watching` filters the wire, and a story
  can name several stocks.
- **Watching, in the Book.** A third segment beside Long-term and Short-term holds the names that
  ran well and then fell, in separate Stocks and Funds tables with an `All · Model · You` filter.
  Each row carries the fall from its high, the state (`watching` / `turning` / `falling`), who added
  it, the lease and a price tape, with a trash button on hover. Twenty names are screened every
  fifteen minutes across the Nifty 100 and Midcap 150; the steady screen flags the turns, and one
  numbers-only model call answers `suggest / monitor / pass` for the batch. A missing key, the daily
  call cap or a failed call falls back to the screen's `suggest`. A `turning` name also joins the
  stock plan's candidates, so a turn can become a real suggestion.
- **Watch from the instrument page.** An archived or inactive name gets a `Watch` toggle on its
  overview; an active instrument says `In the book` instead. The table rows stay records — watching
  lives on the page you open.
- **A lease, and one daily prune.** A watched name leaves after six months if nobody acts on it, and
  one housekeeping job now applies every retention window: news 7 days, rejected signals 7 days,
  `api_calls` 90 days, runs 90, searches 7, memos 30, trend candidates 7, plan candidates 30,
  notifications 30. An approved decision is never deleted. A weekly review row — the week's counts
  and the top rejection reason — is written before any rejected decision is removed.
- **Search in the top bar.** The stock search takes the market state's old slot (⌘K, or `/`).
  Choosing a result opens that stock's page; a name that is not in the book is added to Watching on
  the way.

### Changed

- **Settings moved into the account menu**, with the theme toggle above it; the rail no longer has
  a Settings item. The market state is a `● Open` pill with the full sentence in its title.
- **Settings saves from the header.** Save and Discard sit beside the unsaved stamp, the rail and
  header stay still while the cards scroll, and the buttons are visible on a phone.
- **Holdings and archived rows read best first.** The Book's holdings and each Archived table sort
  by profit, the most made at the top and the deepest loss at the bottom; the archived page is two
  tables, Stocks and Funds, with the old filter gone.

## v1.5.0

A suggestion now carries a price the owner can place, the plan prompts know the time, and each
book reads the horizon it trades on.

### Added

- **The plan knows the clock and the quote.** `{{now}}` renders the IST minute and whether the
  exchange is open; every offered name is re-quoted at ask time, and the candidate line carries
  the price, the minute and the ATR. The stock list had been quoting the morning's cached close at
  13:15, and the trade list re-read only its first four names.
- **A “now” order is priced by the app.** The stored entry is the quote plus a small allowance
  (0.1% by default) for a buy and minus it for a sell, rounded to the ₹0.05 tick, so the printed
  limit is still placeable five minutes later. The model's own number is ignored; its `reference`
  must be the quote it was shown.
- **A resting limit is bounded and dated.** Only the long book may rest a limit: within two ATRs
  of the quote, with `valid_until`. The trade book places now, and a fund has no band to check.
- **Each book reads its own horizon.** The long book starts on a year of weeks and may ask for
  three years of months; the trade book starts on a week of hours and may ask for three months of
  days. A plan may ask for one or two names, once. A fitted line (drawdown, 3/6/12-month returns,
  distance to the 200-day in ATRs) sits beside the indicators, and the financials print three years.
- **Entry pricing and scan size are settings.** `entry_slippage_pct`, `limit_band_atr` and
  `scan_max_offers` join the runtime knobs. The Money tab splits pause into its own “Self-funded
  windows” box, the Cadence tab gives “What the short-term scan may offer” its own box, and the
  Risk tab gains an “Entry pricing” box.

### Fixed

- **`3y` was silently one year.** The chart range table had no `3y`, so the request fell through
  to the 366-day default; `1y` and `3y` are explicit now.
- **A three-year monthly series printed three identical Decembers.** Daily, weekly and monthly
  bars are stamped with the date; only intraday keeps the clock time.

## v1.4.0

When each plan runs is a setting, the chart draws candles and volume, and the queue is called
Suggestions.

### Added

- **Plan run times are a setting.** Stocks and mutual funds ask every N days at the open; the
  short-term book asks at every attempt inside up to three time ranges, each with its own cadence in
  minutes. Settings → Cadence has one row per purse, the derived “asks at” line under it. The
  scheduler wakes on the attempt boundaries themselves rather than a poll landing near them, and the
  ranges are checked before they are stored: the end after the start, the cadence a whole minute
  between 1 and 240, and no range may run into another.
- **One live plan per purse.** A newer short-term plan retires the pending one it replaces, so the
  queue never counts the same cash twice and an older plan cannot be approved after a newer one.
- **Candles and volume on the instrument chart.** A series that carries OHLC draws an
  open/high/low/close candle — up in `--green`, down in `--stamp-oxide` — with the day's volume
  beneath it. The Candle/Line switch sits in the panel head as a tab switch beside the range
  readout, and volume stays under both. A series without OHLC falls back to the close line, and a
  one-day chart's axis is labelled in clock time rather than dates. The close marker is drawn on
  the line only; a candle already shows where it closed.
- **A hover card, not text floating over the candles.** The bar under the pointer is read out in a
  paper card beside the crosshair: the date or time, the change against the previous bar, then open,
  high, low, close and volume as label-and-value pairs. It flips to the other side of the pointer
  near the right edge and stays inside the plot. The card replaces the in-chart text and the legend
  row under the axis, whose reference lines are already labelled where they meet the right edge.

### Changed

- **The queue is called Suggestions.** The nav, the page title, the instrument’s section, the strip
  on the book and the login page say suggestion where they said decision. The route and the API keep
  their names.
- **A paused purse stops buying, on every path.** The per-stock rules and the book plan no longer
  propose an entry while a purse is paused; a **sell** still comes through both — a stop does not care
  about the allowance — and the plan may buy only out of what its own sells free. Approving and
  posting a suggestion is untouched.

### Fixed

- **An instrument can be added again.** The uuid rewrite made `instruments.id` the key and dropped
  the `uuid` column, but the add, the fund scan and the seed still wrote it — every one of them
  failed against the migrated schema, on a fresh database and an old one alike. They insert the id
  now, and a test adds the same instrument twice to prove it promotes rather than duplicates.
- **A stock with no reference lines no longer breaks its chart.** Spreading the reference labels
  read the last element of an empty list, so an instrument with no position and no indicators threw
  and took the whole chart with it — the chart was blank on desktop, while a fund, which returns
  before that code, still drew. The empty list is returned before the spread now.
- **An average cost off the chart no longer flattens it.** The dashed average is drawn only when it
  falls inside the visible range; a cost from months ago used to stretch a one-day chart to its own
  scale, shrinking the candles to nothing.
- **IST dates no longer depend on the machine’s clock.** `schedule.ISTDay` and `InStockWindow` added
  five and a half hours to a local instant, so a machine set to IST read the next day’s date after
  18:30 — which is why the queue’s pause test failed every evening. Both convert to UTC first.

## v1.3.2

The paused-purse warning reaches every view of the queue, not just the one that was fetched last.

### Fixed

- **The queue's tag follows the pause.** The decisions fingerprint covered the rows and the purses
  but not the pause settings, so saving a window still answered 304. The cached body — notably the
  All view, cached before the pause existed — kept saying the purse was free, while Long, fetched
  after the save, showed the warning. The pause keys are part of the tag now.

## v1.3.1

A self-funded window can be saved again.

### Fixed

- **Re-saving the Money tab keeps the pause.** The tab sends the currency it loaded; once the
  ledger had entries, that unchanged value tripped the currency lock and the handler returned
  before writing the rest of the patch, so the pause was never saved. The lock now compares the
  submitted value with the stored one — an unchanged currency is a no-op, a real change is still
  refused.

## v1.3.0

The decision queue has its own endpoint and a cursor, each purse can be self-funded for its own
window, and the plan weighs the book at the price it has when it is asked.

### Added

- **The queue answers on its own endpoint.** `GET /api/decisions?status=&mode=&cursor=&limit=`
  returns the rows, the count behind each status tab, each purse's free cash and what the pending
  queue would cost. It pages on `(created_at, id)` and answers 304 while nothing has changed, so a
  quiet 60-second poll costs headers only. The dashboard no longer carries the queue; the Book
  page asks for its pending count separately.
- **A self-funded window per purse.** Long-term stocks, mutual funds and the short-term book can
  each be paused for their own dates in Settings — a switch, then 1 week, 1 month, 2 months or a
  custom end. Inside its window a purse may only buy with money its own sales free; a purse left
  off keeps its allowance and keeps running. A paused purse with an empty book asks nothing. The
  Decisions page names only the purses that are paused, with each one's own end date.

### Changed

- **The recent fills are five, and the API says five.** The dashboard asked for twenty and the
  page cut it to five; the call now asks for five.
- **Runs can be filtered by kind.** `GET /api/runs?prompt=plan_stock` (or `plan_fund`,
  `plan_trade`) narrows the list, and the response carries `runs_today`, so the audit page asks
  for one run instead of fifty to show the day's count.

### Fixed

- **A holding's price is fetched before the plan reads it.** `loadHoldings` returns the last stored
  bar, so a book question asked at 10:05 could weigh a position at its 09:45 price — or older, if
  the poll had skipped the name. Every open stock holding is now re-read from the exchange
  immediately before the prompt is built, best-effort: a refused quote leaves the stored price and
  the plan still runs. `TestThePlanRefreshesTheBookBeforeAsking` pins the order of events.

## v1.2.0

A decision says how sure the model was, the long-term plan finally gets the numbers it kept asking
for, and the short-term book asks twice in the morning instead of once.

### Added

- **A confidence on every plan move.** The model now names `low`, `medium` or `high` for each move,
  and the gauge that has had nothing to draw since the plan rewrite draws again — on the decision
  cards and in the instrument page's decisions table. The fund scan stores none: a ranking is not a
  judgement.
- **Financials in the long-term plan.** `plan_stock_v1` is asked for a six-month judgement, while
  `RenderPlan` filled only the book, the cash, the limits and the candidates. The mandate demands
  financials and forbids inventing them, so the only compliant answer was a pass — which is exactly
  what every run said. Revenue growth, profit growth and net margin now arrive for the ten
  benchmark picks and the held names, cached, once a day.

### Changed

- **The short-term plan asks at 09:05 and 10:05**, not 09:05 and 11:15, with 13:15 kept for exits.
  Measured over 2,940 sessions of 15-minute bars on 49 Nifty-50 names: the only positive drift of
  the day is 09:15–09:45 (+0.09% on the universe), and the median day's high is 10:15–10:30, with
  58% of highs already in before 11:00.
- **Every ask re-reads the price.** The candidate block refreshed a name only if it had no price for
  today, so a plan written at 11:15 quoted the 09:05 scan. It refreshes on every ask now.
- **The sign-off opens on the price you can see.** A decision written at 09:05 posts yesterday's
  close unless the price is edited by hand; each leg now shows `now 1,151.30` beside its stop and
  target, and the approve sheet prefills that live quote from the exchange.
- **A decision's name links to its instrument page**, so the stock behind a decision is one click
  from the review screen.

## v1.1.3

A fund decision you can act on: the daily fund scan names the money it would put in, so the card
shows a rupee amount and approving it posts a fill instead of refusing a zero.

### Fixed

- **A fund proposal carries a size.** The scan stored `qty 0` and no amount, and a fund is sized in
  rupees — so the card read "size on approval", the approve box opened on `0`, and the API refused
  the attempt with "quantity is required". The proposal now names the free money in the fund purse,
  floored at the long book's minimum trade amount, with a note instead of a proposal when there is
  less than that. It carries no unit count at all until the NAV turns rupees into units.
- **A fund decision is recognised by its instrument, not only by its plan.** Both decision cards
  decided "this is sized in rupees" from `plan_scope === "fund"`; a scan decision has no plan, so it
  was treated as a stock. They now also key off the instrument's class, which is how a fund decision
  gets the amount field and the NAV conversion on approval.
- **Prettier keeps the checkout's line endings.** `endOfLine: "auto"` in `web/.prettierrc.json` —
  the default `lf` rewrote every file on Windows, where `core.autocrlf` checks the tree out as CRLF,
  so `npm run format:check` failed on all 41 files for a reason that had nothing to do with style.

## v1.1.2

A stock you bought is in the book, whatever else the app knew about it first — and the front end
is formatted by a tool instead of by hand.

### Fixed

- **A bought instrument comes back into the book.** Discovery creates a symbol it has only met as
  an instrument with `active = 0`, so a candidate does not clutter the book before anyone owns it.
  A fill never flipped that back: the position was written, but the ledger shows active instruments
  only, so the fill appeared in recent fills while the holding appeared nowhere. Approving a
  short-term decision on a discovered name was exactly that path. A buy now reactivates the
  instrument, and migration `0034` brings back every instrument that already holds units.

### Changed

- **The front end is formatted by Prettier.** The Vue app had been written by hand in three indent
  widths, so a one-line edit could look like a rewrite. The config is 100 columns, 4 spaces in
  markup and styles and 2 in scripts; markdown is excluded, because `UI_STANDARDS.md` and the docs
  are prose. `npm run format` writes, `npm run format:check` checks, and CI does not run it.

## v1.1.1

The short-term list is ordered by the money that moved, so the evidence a plan reads goes to the
liquid names rather than the biggest percentage on the smallest turnover.

### Fixed

- **The trade list ranks by rupees moved, not percentage.** It was ordered by `change_pct`, so a
  micro cap up 11% on ₹12 crore outranked a large name up 3.5% on ₹1,819 crore — and because only
  the first four kept names get tape, headlines and a web search, the evidence went to the vertical
  runs the prompt's own mandate says not to chase. The key is now `turnover × change`: in the
  session that exposed it, ITI (₹1.50 bn moved) and TCS (₹642 m) lead, and SCPL (₹14 m) drops to
  fourth of five.
- **A stored list keeps that order.** `trend_candidates` was read back with the same
  `ORDER BY change_pct DESC`, so every call after the day's first would have served the old
  ranking. The stored rows now go through the same sort, and the query's `ORDER BY` is only a
  deterministic pre-sort.

## v1.1.0

The stored tape is a fraction of its old size: history folds into wide buckets, the chart draws a
range on demand, and both lists are ordered by the time they show.

### Added

- **A range control on the instrument chart.** 1D · 1W · 1M · 3M · 6M · 1Y sits under the
  Price/NAV panel: a day and a week come live from the exchange, a month and three months from the
  daily rows, six months and a year from the buckets. A fund offers only the four daily ranges,
  because it publishes one NAV a day and has no intraday series at all. The header note names the
  series actually drawn — `70 points · daily`, `25 points · 15-minute` — instead of always saying
  "daily close".
- **`GET /api/instruments/:symbol/chart?range=…`** answers one range at the resolution that fits
  it, and a `custom` window (`from`, `to`) live at the interval its span deserves.
- **A stored plan pushes once.** A plan that writes moves sends one notification (`trade plan · 1
move waiting`), high priority when it sells, deduped on the plan id so a retry does not buzz
  twice. Before this, only per-stock decisions and trade expiries were pushed, so a book that had
  moved to plans was silent.

### Changed

- **History is stored in tiers, not one dense row per session.** `bars` keeps the newest 70 daily
  rows; everything older folds into 13-session buckets — open from the first session, high the
  max, low the min, close from the last, volume summed — and only the newest 20 buckets are kept.
  90 rows where there used to be ~400, with the 200-day mean and the 52-week high/low unchanged to
  `1e-9`, because both windows end on a bucket boundary. A database written before this release
  converts itself on the first daily write.
- **The tape asks for one day, not five.** The prompt reads four hours (`PROMPT_WINDOW_HOURS`) and
  the tape is never stored, so the five-day request was four days of bytes nobody read on every
  poll. Same tape, a fifth of the payload.
- **"Last ran" and the dashboard's version tag follow the clock.** Both were keyed on `id`, and
  ids written before the uuid rewrite are random, so a schedule card could keep showing an older
  run and a changed page could answer `304`.

### Fixed

- **The audit and the decisions are ordered by the time they show**, with the id as the tiebreak
  inside one instant. Both were ordered by a primary key that is not chronological for rows
  written before the uuid migration.
- **A custom chart window on a fund asks for daily bars**, not hourly: a fund has one NAV a day,
  and the intraday request answered 404.

## v1.0.8

The daily plans ask at 09:05 instead of at midnight, and the model is handed lists it is allowed
to buy rather than lists its own mandate says to refuse.

### Added

- **A steady half of the long-term list.** The stock plan was offered only the week's ten biggest
  movers, while its mandate says not to chase a vertical run. Beside them it now gets up to five
  names above their 50-day and within 3% of their 200-day average — the boring case the mandate
  asks for.
- **The averages the prompt already demanded.** Every candidate line now ends with its distance
  from the 50- and 200-day average, computed from the year of closes the sweep fetches anyway.

### Changed

- **The daily plans ask at the open, not at midnight.** `stock_plan_last` and `mf_plan_last` were
  gated on the IST day alone, so the first tick after midnight asked the model with the exchange
  shut. Both now wait for 09:05 IST, and the first trade slot moved from 09:15 to 09:05 so the
  loop wakes for it. The audit's run cards say `once a day, at 09:05 IST`.
- **A skipped plan says why.** Every early return logs `plan skipped` with its reason at info
  level; before, a skip wrote nothing, so a quiet day and a broken scheduler looked identical.
- **`plan_stock_v1` asks for deployment.** Cash is a position, not the goal: a pass must name the
  rule each candidate failed, and a name that clears every rule should be bought rather than
  waited on.
- **`plan_trade_v1` stops rejecting a move for being a move.** A 15–20% day needs a dated
  catalyst; the band filter already removes the names at the circuit.

### Fixed

- **The fund plan no longer re-offers funds you already hold**, and an instrument with no NAV is
  skipped instead of failing the whole list.

## v1.0.7

A manual run closes once, a decision says which call wrote it, and the settings cards stop
overhanging the page rule.

### Added

- **A decision points at its call.** Signals carry their conversation, the audit accepts
  `?conversation=`, and each card says `see the call` — a link to that call, filtered — or
  `rules only` when no model call wrote it.

### Changed

- **The audit's time column carries the date.** `22 Nov 09:20` instead of `09:20`.

### Fixed

- **A manual run is closed once.** `planBookWith` finished the run with the model's note and
  `runManual` finished the same run again, so every manual plan printed two `run finished`
  lines with one id. The engine now closes a run only when it opened it, and `runs.Attach`
  keeps the conversation on the run so the caller's finish does not clear it.
- **The tool-call table is straight.** Its header band floated inside the card and auto layout
  squeezed `WHEN`, `KEY` and `TOOL` until dates and tool names broke mid-word. The band runs
  edge to edge like the audit's, the time carries its clock, and those columns no longer wrap.
- **The settings cards sit on the page rule.** The title's hairline ran 26px past the cards at
  a desk, because the rail and the card were a fixed 990px inside a 1016px column; the pane
  takes the rest of the row, so the rule, the KPIs and every card share one right edge.
- **A select no longer fills half a card.** The provider picker asked for a whole column to
  show four short words.

## v1.0.6

The audit keeps itself current, and the short-term scan says which floor a name missed — with the
turnover floor entered in lakh, where ten lakh is expressible.

### Changed

- **The audit refreshes itself.** A run card used to reload once, while the run was still going,
  and then wait for the five-second timer, which a hidden tab throttles. It now waits for the run
  to finish and reloads then; coming back to the tab reloads at once; and the calls panel says
  `· updated 14:15`, so the age of what is on screen is visible.
- **A left-out candidate names the number.** "under 5 rupees, under 10000000000 turnover, or
  locked at the band" is replaced by the floors that actually failed, with their values — in the
  log and in the block the trade plan reads.
- **The turnover floor is entered in lakh.** Whole crore could not express ten lakh; the field,
  its conversion and its validation speak lakh now (1 lakh is 1,00,000; 100 lakh is 1 crore). The
  stored value is unchanged, still rupees.

## v1.0.5

The recent fills are one list at every width: a date header, then a row per fill, with the
instrument's name on the left and its ticker on the right. The desktop table is gone.

### Changed

- **Recent fills is grouped by day on the desktop too.** The rows the phone already had — time,
  side, name, symbol, price, qty, value — replace the table, so the eye follows one pattern at
  every width. The phone keeps its narrower row: no price column and no ticker, because the name
  needs the room.
- **A fill carries its instrument's name.** `trades.History` returns `name` with each row, so a
  fill for something already sold still reads as a company rather than a ticker.

## v1.0.4

A refused Yahoo series used to take the instrument with it: nothing stored, nothing decided, the
book frozen at yesterday's close. The price now stays current and a recorded stop or target still
sells — without asking the model about a series that is a day old.

### Fixed

- **A refused daily series is no longer a blank tick.** The poll falls back to the bars already
  stored, so the tape's price reaches the book and the chart. The model is not asked: with
  indicators it cannot trust, the only rule left is a recorded stop or target against the live
  close, and that still produces a SELL. A name with less history than the rules need now
  accumulates a bar every tick instead of freezing at whatever the last refresh stored.

### Changed

- **Declarations carry no comments.** Fields, vars, constants and one-line helpers are named well
  enough; the comments that restated them are gone, and `AGENTS.md` forbids adding them back. What
  is left is one line at a point of non-obvious logic.

## v1.0.3

The poll stops failing on its own records, a run says why it did nothing, and the book stops
repeating itself: the recent fills are the book you are looking at, and a holding leads with its
name instead of its symbol.

### Fixed

- **A holding's ticks no longer fail on its own history.** `signals.id` and `trades.id` are UUIDs,
  but five readers scanned them as integers — `reuseModelSignal`, `latestSignal`, `rotateForCash`
  and the two approve endpoints. Any instrument with a previous decision failed its poll with
  `converting driver.Value type string ... to a int64`.
- **A plan that skipped says so.** "nothing worth doing" covered both "the model looked and
  passed" and "the model was never asked", and the second summary overwrote the first. A manual
  run now carries the reason it skipped — no model key, this slot already asked, the daily call
  cap, nothing held and nothing offered — and a pass keeps its own why.

### Changed

- **Recent fills is the book you are looking at.** The list is filtered by the book instead of
  showing both behind a "Book" column, which is gone.
- **The name leads, the symbol follows.** An instrument added without a name no longer takes its
  symbol as its name; `addInstrument` asks Yahoo. The instrument page, the fill rows and the
  archive print the name first and the symbol only when it is not already the title.

## v1.0.2

Every Yahoo request now leaves with the agent it was always meant to send. The header had been
dropped in the one place an outbound client is built, so the first request of a poll was answered
with a 429 and the app read that refusal as an outage.

### Fixed

- **The user agent is sent.** `httpx.ClientWith` accepted one and discarded it, so Yahoo saw
  `Go-http-client/1.1` and refused it. The header is stamped on the transport, and a request that
  sets its own keeps it.
- **One refused edge no longer stops the poll.** The cooldown is per host, and a 429 hands the
  request to the other edge before the caller loses its answer. A refusal costs one attempt per
  edge, not three on the host that just said no.

## v1.0.1

Prices are asked for differently, not more often. A chart request now names its window in epoch
seconds with the flags Yahoo's own web page sends, and the two Yahoo edges take turns instead of one
host taking every poll. What the app does with the answer is untouched.

### Changed

- **One way to ask for a chart.** `period1`/`period2` replace `range`, and `includePrePost`,
  `events`, `usePreMarketChartPreviousClose`, `lang`, `region` and `source` ride along. Intervals
  are unchanged: the prompt's tape is still 15 minutes, because every bar inside the window is a
  line of the prompt.
- **Yahoo's two edges share the load.** `query1` and `query2` are picked at random per request for
  charts, search and the spark sweep. One host absorbing a whole poll is what earns a `429`; the
  200 ms pace and the escalating cooldown are what survive one.

## v1.0.0

The front end is rewritten, every page is on the new design, and the API has the three endpoints those
screens needed. Nothing about the money changed: the same validator, the same single transaction per
write, the same append-only ledger.

### Added

- **One design across the app.** The book statement, the decisions queue and its sign-off form, the
  archive and its record, the audit list with the parsed-call drawer, the instrument page (chart, the
  three-card band, the fill dialog), every settings tab, access, and a new logs tab that holds the MCP
  tool calls. Each page is a view; the old renderers are gone.
- **A sign-in that carries the product.** Two panels: the dark one says what the book is, the paper one
  asks for the name and the password. The password field can be revealed, the username is whatever you
  set, and a first run still gets its setup card.
- **Every session, and one switch to end them.** `GET /api/sessions` lists the live browsers with the
  current one marked; `POST /api/sessions/revoke-all` ends them all and clears this cookie.
- **A changeable sign-in name.** `POST /api/auth/username` renames the one admin and asks for the
  current password, like the password change does. The header, the account menu and the sign-in field
  all read the stored name.
- **Delete one instrument, not the book.** `DELETE /api/instruments/{symbol}/records` erases the
  instrument and everything recorded against it, and returns its cash to the pot in one transaction.

### Changed

- **Fields obey one rule.** Mono 13px, 34px tall, one border, one corner. A unit rides inside the
  field, so every control in a column ends on the same edge.
- **The settings rail is a group, not a growing list.** Money, Risk limits, Model, Notifications,
  Cadence, Network, Access and Logs each own a URL.
- **The refresh cookie is scoped to `/api`**, so the session list can tell which browser is asking.
  The old `/api/auth` cookie is retired on every write and clear; without that, a browser that signed
  in before keeps sending the stale value first and the replay detector signs it out.

### Removed

- `GET /api/reset/candidates` and `POST /api/reset`. Deleting one instrument covers what they did,
  without the typed phrase.

### Fixed

- The risk-limits table wraps at 390 instead of clipping its last columns.
- Dialogs fill their body at every width, and a phone shows no keyboard hints.
- A field no longer drifts down when the cell beside it carries more help text.
- 598 lines of CSS that no page used are gone; the bundle is 21 kB smaller.

## v0.37.0

### Added

- **Delete the book from the archive page.** One quiet outlined button under the archived list opens a
  confirmation dialog: what it clears, an icon, the warning, one field and Cancel. Nothing is deleted
  until the field names an instrument and the button is pressed twice.
- **The confirmation is a real symbol.** `GET /api/reset/candidates` lists what may be typed, and the
  field's placeholder is the first symbol the book holds, so the hint lives in the field.

### Changed

- **`POST /api/reset` takes `{"symbol": "INFY.NS"}`** instead of a typed phrase, matched
  case-insensitively against `instruments`; anything else is a `400` that deletes nothing. A book with
  no instruments asks for `EMPTY`.
- The admin account, the session and `schema_migrations` survive, so a reset lands on an empty book.

## v0.36.0

### Added

- **Delete everything, below the archive list.** One destructive action, at the bottom of
  `/archived`: it clears the whole book - instruments, bars, holdings, fills, the cash ledger,
  decisions, notifications, runs, the call records, MCP keys and settings - and says how many rows it
  removed. `POST /api/reset` needs the exact phrase `DELETE EVERYTHING`, asks for a second click, and
  refuses without both.
- **The admin and your session survive**, so a reset lands on an empty book rather than the setup
  screen. `schema_migrations` stays, so the app does not try to migrate again.

## v0.35.0

### Added

- **The MCP history, on Settings → Access.** Every tool call a client made, newest first, with the
  key it used, the arguments it sent (secrets already redacted) and the outcome. `GET
/api/mcp/calls?limit=` serves it.

### Retention

- **The table keeps the newest 500 rows.** Older calls are deleted after every insert, so the history
  cannot grow without bound: the endpoint caps `limit` at 500, and the page offers 50, 200 or 500.

## v0.34.2

### Added

- **Change the password, from the app.** Settings â†’ Access gains a _Password_ section beside the MCP
  keys: current, new, and new again. A wrong current password is refused with a reason; a successful
  change ends every signed-in session and returns to the sign-in page, because the old refresh
  tokens are revoked in the same transaction.

### Docs

- `docs/testing/flows.md` now begins with **step 0, the door**: first-run setup, the `409` on a
  second setup, a wrong password, the redirect that keeps the book from flashing, the reload that
  keeps the session, sign-out, and the password change.

## v0.34.1

### Fixed

- **v0.34.0 rendered a blank page.** The router guard was registered above the `const router` that
  defines it, so the app threw on load and showed nothing but the skip link. The guard now runs
  after the router exists.
- **A signed-in page could still say "401 sign in".** The dashboard poll, the calls pager, the
  settings read and the notification test used a bare `fetch` and went out without the bearer; every
  call now goes through one helper that attaches the token and refreshes once.

### Changed

- **A radius scale instead of one value.** 6px for a compact control (icon button, row caret, tick,
  segment inside a group, approve/reject), 8px for a button or a field, 12px for a surface (card,
  dialog, panel, decision box, error band, table wrapper, settings tab), a pill for a filter or a
  status, and 4px for a stamp. Written down in `web/UI_STANDARDS.md`; a table's own corners are
  never rounded, its wrapper holds the radius.
- **The sign-in page uses the app's parts**: `SettingField` for its fields, the primary `.d-btn`,
  the `.error-band` (which takes focus after a failed submit), the shell's brand row, and the ink
  and paper tokens. One left edge and one right edge: at 1440 every element shares left 525 and
  right 915; at 390, 41 and 349.

## v0.34.0

**The app has a door.** One admin account, created on first run, and everything behind it.

- **First run** shows _Set up the admin_: choose a username and a password. Once that row exists the
  same page is a sign-in, and the setup call answers `409` from then on.
- **Sign-in issues a pair**: an HS256 access JWT good for fifteen minutes (key derived from
  `SECRET_KEY`) and a refresh token good for thirty days in an HttpOnly cookie, stored only as a
  hash and **rotated on every use** — presenting a spent token revokes the whole chain.
- **The gate**: every `/api/...` route except health and the auth endpoints requires the access
  token. The SPA keeps it in memory, refreshes once on a `401`, and falls back to `/login`.
- **Sign out** lives in the settings rail; changing the password ends every session.
- **Backward compatible**: migration `0030` only _adds_ `admin` and `refresh_tokens` and fills
  `api_keys.user_id`. An existing database keeps every row and stops at the setup screen once.
- **MCP is unchanged**: keys still open `/mcp`, now owned by the admin.

Upgrade: pull, start, and set the password the first time you open the app. There is no way to
recover it — that is the point — so put it somewhere safe.

## v0.33.1

### Changed

- **The MCP catalogue documents itself.** A model picks a tool from the catalogue, so each of the
  sixteen now carries a title, a summary that says what it returns (and, for the write tools, that
  money moves), and one example input it can copy. The eight that only read are marked read-only;
  the four that move money are marked destructive. A test walks the whole catalogue and fails if a
  tool loses its title, its example or its hint.

## v0.33.0

**The book is reachable by an assistant.** `POST /mcp` is an MCP server speaking Streamable HTTP
in stateless JSON mode, authenticated by a key you mint in Settings -> Access.

- **Keys.** A name, a scope and a lifetime in days -- or never. `read` sees the book; `write` also
  approves decisions, records and corrects fills, adds and restores instruments, and writes
  settings. The token is shown once and only its hash is stored; revoking is a timestamp, so the
  audit trail keeps its key. A key can never mint, list or read keys.
- **Nothing new to trust in the browser.** Keys guard `/mcp` only; the UI and `/api/...` are
  unchanged. `api_keys.user_id` is there for the login that comes later.
- **The same code path.** Every tool dispatches through the app's own router, so a fill recorded
  over MCP is the transaction the page would have run, with the same validation and refusals.
- **An audit row per call.** `mcp_calls` records the tool, the arguments (secrets redacted) and the
  outcome.
- **Access tab.** The settings rail gains a seventh tab in the same group: list, create, one-time
  reveal, revoke.

The write scope can move money. Settings written over MCP include the provider key, the ntfy token
and the proxy password -- written, never returned.

## v0.32.1

### Fixed

- **Upgrading a database that has ever sent a push.** `0027` drops `signals` while
  `notifications.signal_id` still points at it, and SQLite refuses that drop with foreign keys on.
  Any database with a notification row stopped there with _FOREIGN KEY constraint failed_, left
  `signals_new` behind, and every retry after that reported _table signals_new already exists_.
  `0027` and `0028` now switch the pragma off for the rewrite, run the whole rewrite in one
  transaction so a failure leaves the old tables intact, and clear a leftover `*_new` table first,
  so a database already stuck in that state recovers by booting, with no manual SQL.

## v0.32.0

**The database is keyed by UUIDs.** Every table's identity is a UUIDv7 in text (`internal/ids`, a
thin wrap over `google/uuid`), and every foreign key is that text — a plan's `plan_id`, a fill's
`instrument_id`, a notification's `signal_id`. There is no integer key and no second `uuid` column.
The id leads with the millisecond, so `ORDER BY id DESC` still means "newest first".

- **Upgrading rewrites the database.** Migrations `0023`–`0028` rebuild every table once, at boot,
  mapping old integers to new ids. **Take a copy of the database first** — the rebuild cannot be
  undone after it runs. A database created before any of this work was upgraded through the whole
  chain and exercised end to end.
- **The API speaks uuid.** `id` is a string everywhere — dashboard, calls, trades, runs, archived,
  headlines — and `approve`, `reject`, `PATCH` and `DELETE` take the uuid from the path. A script
  that hard-coded an integer id must switch to the value the API returns.
- **One instrument per symbol.** The unique index is case-insensitive and the add path normalises
  the code, so `infy.ns` can no longer become a second instrument beside `INFY.NS`; a migration
  merges any such twins onto the oldest row. A symbol may still appear twice in the ledger when one
  instrument is held in both books — that is two positions, not two instruments.

### UI

- **An audit row opens from the row.** The Show/Hide button is gone: clicking a call row expands it
  in place, clicking again closes it, and a caret keeps the keyboard path (`aria-expanded`,
  `aria-controls`).
- **Dark mode is readable.** The muted and tertiary inks measured 2.4:1 against the page; they now
  measure 4.9–6.2:1, and settings fields have a visible edge instead of a half-pixel hairline.
- **Touch targets are 44px** where the pointer is a finger, at desktop density otherwise.
- **Escape closes the add dialog** while its results are showing, not only from a fresh open.

### Fixed

- **Yahoo throttling.** Every request waits one shared 200 ms gap, a 429 costs thirty seconds and
  escalates instead of one flat five-minute block, and a spark chunk that is throttled is waited
  out and retried — a hundred-name sweep loses twenty names at worst, not the day's list.

### Housekeeping

- One migrations tree: `internal/db/migrations`. The byte-identical copy at the root is gone, and
  `AGENTS.md` records the identity convention.
- The `code-read` skill, installed globally, is the documented route into the code.

Verified: `go build`, `go vet`, `go test ./...`, `npx vitest run`, `npm run build`, a browser
walkthrough of `docs/testing/flows.md` (37 checks, both themes at 1440 and 390), and an upgrade of
a populated database through the whole migration chain.

## v0.31.2

### Performance

- **Fewer Yahoo calls, same data.** Daily bars are fetched once per instrument per IST day and
  today's candle is patched from the intraday tape already being read (then stored, so charts carry
  today's price). Fundamentals are cached for 12 hours and only fetched when a model call will
  actually happen. Trade-plan evidence skips its refresh when today's bars are already stored.
  At ten instruments this is roughly half the outbound requests per day.

## v0.31.1

### Fixes

- **A holdings row opens its instrument.** The row declared `role="link"` and an aria-label but had
  no click or keyboard handler, so no holding opened from the ledger — the short-term book included.
  Click, Enter and Space now route to `/i/<symbol>`.

## v0.31.0 — the Go rewrite

The backend is Go. Same database, same JSON, same prompts, same four environment variables; the
Rust tree, `Cargo.toml` and the benches are deleted. Design and task log: `docs/go-migration.md`.

- **gin + `database/sql` + `glebarez/go-sqlite`**, WAL from the DSN; secrets stay `enc:v1:`
  XChaCha20-Poly1305, so an existing database decrypts unchanged.
- **Every page and endpoint is served by the Go binary**, including the SPA fallback,
  `x-total-count` on the calls pager, the dashboard ETag over data, and the manual-run channel.
- **Fixed on the way**: the short-term page never saw its own position (the analysis route the UI
  calls did not exist and indicators came back `{}` instead of `null`); recording a fill sent an
  object where the API takes positional arguments; a fully sold position vanished until the
  instrument was archived; correcting an archived fill now restores the instrument.
- **Short-term**: the trade plan wakes exactly at 09:15/11:15/13:15 IST, the list is NSE-only (no
  LLM guessing), a name already held or under review is never offered again, and a plan may not add
  to a name it holds.
- **Resilience**: Yahoo 429s are retried, batched through spark (5 requests instead of 100), and
  backed off with a shared cooldown; "every symbol failed" is reported as a data outage, not a
  flat market.
- **Logging**: stderr plus `logs/app.log`, 10 MB per file, three old files kept; `--debug` for
  per-request and per-instrument detail, `--log-file` to move it.

## v0.30.0

The front end is Vue, every page is a view, and the renderers are gone. Design:
`docs/superpowers/specs/2026-11-14-vue-migration-design.md`. Standards: `web/UI_STANDARDS.md`.

### The migration, in seven stages

The stack moved first and the pages followed one at a time, so the app worked at every step and each
stage was verifiable against `docs/testing/flows.md`.

- **Vue 3 + vue-router** own the app element and the URL; `main.ts` is five routes and a redirect.
- **Every page is a view**: ledger (long and short), instrument, audit, archived, settings ×6 tabs.
- **daisyUI 5 + Tailwind 4 arrive prefixed** (`d-btn`, `d-input`, `d-modal`) with a theme built from
  this app's paper and ink. The prefix is the migration: a ported page took daisyUI's controls while
  the pages still drawn by renderers kept their own classes, so neither could restyle the other.
  Preflight is off for the same reason.
- **Deleted with the renderers**: `pages/`, `wiring/`, `renderer.ts`, `shell.ts`, `LegacyView.vue`,
  and the two components only they called. 1,688 lines removed for 641 added in the last commit
  alone; `humanDuration` and `today()` moved to modules that outlive a page.
- **The kit** is `components/` — `AppButton`, `AppStamp`, `AppEmpty`, `SettingField`, `AppShell`,
  `HoldingRow`, `DecisionItem`, `CallDrawer`, `ScheduleStrip`, `PriceChart`, `AddInstrument`.

### What the port fixed on the way

- The pager had four children in `space-between` — two buttons, a count and a size smeared across the
  row. Two groups now.
- The run button stretched full-width in its stacked form, reading as the card's subject.
- A card head is a title block **and** its controls: the count hugs the heading instead of floating
  between it and the button.
- The decisions status filter floated inside a fold body; it sits in the card head, beside the title.
- Chart reference labels sat on the line they named: nudged left and haloed in paper.
- The expected-profit field fills its card; a 90px box beside a button was a guess.
- Alignment is measured, not eyeballed: card titles inset 17px from their edge, every table number
  `text-align: end` with its own right edge, `scrollWidth === clientWidth`.

### `web/UI_STANDARDS.md`

The written form of the design system: the paper and ink tokens with their `oklch` values, four ink
levels and no more, the two type families and what each is for, the spacing scale, the stamp palette
where colour never means anything alone, the alignment rules, the component table, every state, the
copy rules (Indian digit grouping, U+2212 for a minus), and an eight-point review checklist.

### Also

- **One Docker job**, like financer's: the matrix and the digest/merge pair only existed to assemble a
  multi-arch index, and with a single platform there is nothing to merge.
- **`cargo fmt` applied** across 22 files, and `AGENTS.md` now says what every push runs: build,
  `fmt --check`, audit, tests, clippy — with audit findings fixed by updating dependencies and an
  ignore carrying its reason and its end condition.

## v0.29.0

Headlines moved off the model and onto Google News' own feed: English, India edition, dated, from
real publishers, and free — no API key, no search call. The short-term scan keeps its two searches,
which is where the web is actually doing work.

### Headlines come from Google News, not a general web search

The DeepSeek search answered a company query with quote pages, prize ceremonies and tax columns —
and it ignored `site:`, ignored `count`, and returned Chinese finance sites despite `lang:en`. Three
live runs proved it: 15 asked for, 3 returned, none of them news.

Headlines now come from **Google News RSS** (`market::googlenews`), English and the India edition,
`when:2d`, with the company quoted. No API key, no model call, and every item carries a real
publisher and a date. Two more passes narrow it:

- the headline must **name the company** — "Perplexity" and "80C Plan for a Lakh Salary" are not
  about Infosys;
- a **market publisher wins** when the feed has one — Reuters, Business Standard, Economic Times,
  Mint, Moneycontrol, CNBC, Hindu BusinessLine, Financial Express, MarketWatch — and when it has
  none, the rest is kept rather than losing the day.

Measured: 0 headlines stored before, **21** after, from MarketWatch, Business Standard, The Times
of India and The Economic Times.

## v0.28.1

News is now English and from today only, and the prompt reads a week back when a quiet week leaves
nothing fresher. Two searches feed a prompt — the morning pass and the ceiling trigger — and both
got this.

### News is English and from today only

Every search that feeds a prompt now carries `lang:en` and an `after:` bound of yesterday, and what
comes back is filtered to articles dated **today** — an undated page is not an article, and a
week-old one is not news. Applied to the morning pass and to the ceiling trigger's own search.

### …and reads a week back

Today-only means a holiday or a quiet weekend leaves the prompt with no headlines at all. The
prompt now reads **the last seven days**, newest first — so today's search wins by being newest, and
a quiet week falls back to whatever it did carry. Nine days old is not read: a stale catalyst read
as current is worse than silence.

## v0.28.0

Funds became first-class: a NAV chart, a fill that asks for rupees instead of units, and a plan that
can actually be approved. The audit and the headlines took on a three-month horizon instead of
growing for ever. And a long-term holding now defends itself — its stop follows the price up — while
the plan is asked when it runs past the pot's ceiling.

### A fund plan could not be approved

`approve_plan` checked the balance against `budget::available_in`, which reads the pot's **main**
purse. A fund plan spends the fund purse, so on a book whose stock purse was empty the approval
was refused with _"cash is 0.00"_ however much the fund purse held. It now reads the purse that
belongs to the plan's own asset class.

Found while making the fill form honest: a fund is bought with rupees at a NAV, so the form now
asks for **Amount ₹** and **NAV** and divides, instead of asking for units the model never named.

### A fund plan was filed under Stocks

The decisions box tagged every plan as a stock plan, so a `plan_mf_v1` result sat under the
**Stocks** heading. Plans now carry their own scope, and the fund heading reads _Funds_ when a
plan and a scan row share it.

### The commentary is gone

255 lines of explanatory comments across `src/` and `web/src/`, reduced to the one-line whys the
rule allows. `///` rustdoc and `//!` module docs stay: those are published documentation, not
commentary beside code.

### A fund decision asks for rupees too

The fund plan's fill was fixed to ask Amount and NAV; the fund _scan_ row still asked for a
quantity the scan never proposed (`0 units`) and left you to work out the units yourself. It asks
Amount ₹ and NAV now, prefills the NAV it knows, and says _size on approval_. The units are
divided on submit.

### The ceiling trigger searches before it asks

It was passing four numbers and the morning's headlines. It now runs its own dated search for that
holding and hands the fresh hits to the plan — _"instead of the morning ones"_, which was the point.

The band decision moved into `rules::evaluate::band_reason`, a pure function with its own test, so
the edge logic is provable without driving a whole poll.

### News is a morning web search, not a per-tick feed

Every instrument's news is now one dated `/v1/tools/search` per IST day, stored as headlines
(`engine::refresh_news`, guarded by `news_search_last`), instead of a Yahoo news request on every
poll. A tick no longer fetches news at all — `gather` reads what the search stored — so a
15-minute poll costs a bar fetch, not a bar fetch plus a news fetch.

The e2e and engine fixtures had to change with it: a new headline now means a **new stored row**,
not a different reply from the fake market. Three tests encoded the old contract and were updated
rather than the code being bent to keep them.

### A winner's stop follows the price up

Every open long-term holding now trails: `stop = max(stop, cost, close − 2×ATR)`, raised on each
poll and never pulled back down. Once the price is above what you paid the stop moves to at least
break-even, so a profit cannot quietly become a loss. Deterministic — no model, no tokens — because
the plan format has no "raise the stop" move: a stop only reaches the book through a BUY.

### The plan is asked when a holding passes the ceiling

The rules already act on a breached stop or a reached target. The gap is a holding that runs **past
the pot's `max_profit_pct`** without touching its own recorded target: nothing asked. That now pulls
the plan, once per IST day per holding, with the ceiling and the stop written into its context. It
fires only when the rules found nothing this tick, so it never duplicates an exit the rules already
made.

The first draft of this fired on the stop too — the engine tests caught it doing exactly that on
positions the rules had already decided, so the trigger was narrowed to the case they miss.

### Headlines keep three months too

`news` had the same shape as the audit: `INSERT OR IGNORE` by url, never pruned. It is swept with
the same 90-day cutoff, in the same tick as `api_calls`.

Worth knowing what that sweep is _not_ bounding: every active instrument's news is fetched on every
poll tick — held or merely watched, ~28 requests per name per session day at the default cadence. A
scheme-code fund is skipped entirely; a fund added by a Yahoo symbol goes through the stock path,
news included, because that is the "add the Yahoo code to get advice" case.

### Refresh reads; it does not rebuild an archived book

Refresh always fetched **and stored**, so pressing it on an archived instrument re-created the
bars archiving had deliberately cleared — the archive was undone by a button that promised to
price nothing. It now fetches and stores only when the instrument is in the book (`cached: true`);
on an archived one it reads the source and reports _archived, so nothing was stored_, leaving the
bar count at zero. Restoring puts it back in the book and caching resumes.

### The audit keeps three months

`api_calls` was append-only and never pruned — every outbound model call since the first day, with
its full request and response. It now keeps **90 days** and the poll loop sweeps the rest
(`audit::prune`); the rows newer than the cutoff are untouched.

### The fund scan stored NAV history for funds you never added

Storing a scheme's 3,400-point series was done for every curated fund that happened to be an
instrument — including the ones the scan itself had created as proposals — and again for each new
proposal. So a month of scanning left hundreds of thousands of bars for funds nobody bought.

It now stores only for a fund you **hold**. A fund you add by hand, or Refresh on its page, still
fetches its own series, so the chart arrives when there is something to chart.

### Two money writes were not transactions

`POST /api/positions` and `PATCH /api/positions/{id}` moved the units and the cash as separate
statements. A process killed between them left a holding with money that never left the purse —
against the app's own rule that every money write is one transaction. Both run in one now, and the
sale posts to the purse its own instrument class belongs to instead of always the stock purse.

### A fund added by hand gets its chart

Only the curated scan list ever fetched a NAV series, so a fund added by AMFI code had no chart
and the Refresh button asked the equity feed about a scheme code. Refresh now calls AMFI's mirror
and stores the series, and adding a fund by its AMFI code fetches it immediately. Verified live:
`120503` → 3,419 NAV points, 2013 to today.

### The market said "closed" while it was open

`priced_today` asked whether any bar was from today. Bars are **daily candles**, and a daily
candle is not published until the close — so between 09:15 and 15:30 the freshest price was
yesterday's, every weekday session read as a public holiday, and the chip said closed. It also
counted fund NAVs, which land after the close, as trading.

The clock decides now: in session is open, and "nothing has priced" only downgrades to holiday
after 09:45, when the absence is actually evidence.

### Funds get a NAV chart

The fund scan fetched a scheme's whole NAV history and then threw it away: it read the last NAV
and the trailing return and dropped the series. So a fund had no chart, ever. The series is stored
as daily bars now (every price is the NAV, volume 0), for any curated fund already in the book —
proposed today or held for a year.

The chart draws the **target NAV** — what the owner asked for on what they paid, `avg cost ×
(1 + expected %)` — as the dashed rule, and the caption carries the trailing year:

```
91 NAV points · 1y +17.9% · target NAV 59.69 · last 61.29
```

### A fund's page is a fund's page

The instrument page was built for a stock: the NAV chart was headed **Price**, the sidebar carried
_What the rules see_ (RSI, SMA200, ATR — computed on a NAV series that no fund decision consults)
and _Indicators_, and the fill form asked for a **Price**. A fund now shows **NAV**, keeps the
stock rule-check and indicators off the page, and records a fill in **units at a NAV**, long-term
only.

### Every control is 40px on a phone

The audit toolbar, the settings fields and the limits table were 28–38px tall; the back link was
17px. All of them reach 40 below 900px. Every route now measures zero controls under 40 at 390.

## v0.27.11

### The add dialog put the wrong instrument in the book

Found by the flow gate. The dialog filtered foreign listings — a NYSE ADR would be priced in
dollars and read as rupees — but it did so **after** slicing to six and numbering the rows. So:

- clicking the second result added the **first**;
- if the first six hits were all foreign, the dialog said _Nothing matches that_ while Indian
  listings sat just past the slice;
- the _"N more"_ hint counted the foreign ones you cannot pick.

The filter now runs first, and the slice, the row numbers and the selection all index the same
list. Typing `wipro` offers WIPRO.NS and WIPRO.BO, and picking the second adds `.BO`.

## v0.27.10

### A fund shows its name, not its AMFI code

The plan card reads the reply, which names moves by symbol — so a fund appeared as `0P0000XV5C.BO`.
The call detail now carries the names of the symbols that call actually moved, and the card prints
_Axis ELSS Tax Saver_.

### The ledger's touch targets were under 40px on a phone

The browser-flow gate caught it: the mode tabs were 30px tall and the decision-filter icons 26px.
Both are 40px below 900px, and the icons are 40×40 below 720px.

### The flow gate is green

`docs/testing/flows.md` walked at 1440 and 390 against a throwaway database — nine sections,
including approve/cancel/reject/delete-fill and a settings save that survives a reload. Run log
updated. One false alarm worth recording: the instrument page's chart is an in-page scroller, not a
page overflow.

## v0.27.9

### A fund plan's rupee size was being thrown away

`engine.rs` stores a plan's move in the `qty` and `entry` columns. A fund move has neither — it is
sized in rupees and arrives at NAV — so `amount` was dropped on the way in and the card drew a line
with nothing on it. The amount now travels in the move's JSON and reaches the card:

```
FUND PLAN · 1 move
BUY  Axis ELSS Tax Saver                                    Amount 2,250.00
```

- A single fund move prints its amount once; the `Cost` row is suppressed when it would repeat the
  same figure. Two fund moves still tot up into a `Cost`.
- A fund leg with no stored size still says **size on approval** rather than printing nothing.

### Comments

Removed the commentary added across this run. What stays is a one-line why where the code cannot
show it — the session deadline's weekend rule, and why the Dockerfile carries no cache mounts.

## v0.27.8

### One plan, one design

The audit drawer had the docket; the **ledger's** decisions box — where you actually approve the
thing — still drew the old plan card. Same plan, two looks. The ledger now draws the same docket:
a line per move, then the purse, then one paragraph, then the approve and reject controls.

- A fund leg, which carries no stored quantity, says **size on approval** rather than printing a
  quantity it does not have, and no longer shows a price stop a fund cannot have.
- A sale that exactly covers the buy no longer prints **"Also from the purse 0.00"**: an exact
  cover is not a figure worth a row.

### The Archived page's empty state was 490px wide

`.blotter td` is `nowrap`, so the sentence _"Nothing archived yet…"_ set that column's floor and
the table ran off a 390px page. An empty state is prose, not a figure; it wraps now.

Swept at a real 390px viewport — Holdings, Short-term, Archived, Audit, a call drawer, and both
Settings tabs: no page overflow, no element past the edge, no table scrolling sideways. Settings'
tab rail scrolls by design.

## v0.27.7

### The docket covers the two shapes it was missing

`v0.27.6` read a move as `qty × price`, which is how a **stock** move is sized. A **fund** move is
sized in rupees — `amount`, no units and no price, because units arrive at NAV — so the card drew a
blank line and a cost of zero.

- A fund move now prints `Amount 2,250.00`, and the purse totals by amount.
- A three-move stock plan was checked, not assumed: three lines, then
  `From the sale 30,700.00 · To buy 32,000.00 · Also from the purse 1,300.00`.

### Stacked, the two columns ran together

Below 900px `SENT TO THE MODEL` and `RECEIVED` stacked with nothing between them, so the heading
read as another line of the prompt above it. A hairline now separates them.

## v0.27.6

### The plan card is a docket, not a table

The moves table was six columns in a drawer: at 1,440 it was legible, at 390 it was a squeeze, and
its per-move justification — five citations and a paragraph under every leg — buried the four
numbers the reader actually has to check.

It is now one line per move plus the purse:

```
SELL  TATAMOTORS.NS      Qty 40  At 780.50        Gives 31,220.00
BUY   GABRIEL.NS         Qty 27  At 1,519.00  Stop 1,450.00  Target 1,700.00  Till 16 Nov
                         ─────────────────────────────────────────────────
                         From the sale     31,220.00
                         To buy            41,013.00
                         Also from the purse  9,793.00
```

- **The purse arithmetic is the point.** A sale that funds a buy now says what it frees, what the
  buy still needs and which way the difference runs — the same running-balance idea as the book.
  A buy-only plan prints `Cost`, a sell-only plan prints `Frees`.
- **The expiry is shown.** Every trade move carries `valid_until` and the card never printed it.
  A trade that goes stale at 15:30 has to say so.
- **The model's per-move `why` is gone from the card.** It is still in the raw exchange below it;
  the card keeps only the plan's own paragraph.

### Hotfix: the audit's Holding cell never wrapped

`v0.27.5` tightened the audit table for a phone and it still came up 16px short. The cause was not
padding: the Holding cell had no `.holding` class, so it inherited the blotter's `nowrap` and the
longest company name on the page — _Tata Consultancy Services_ — set that column's floor. The ledger
has always wrapped it; the audit never got the same class.

With it, a 390px viewport measures table 358 in a 358 slot, no horizontal scroll, and the Show
control inside the page instead of 7px past it.

## v0.27.5

### The plan card's figures sit on a grid, and its reason on the Holding column

The moves table inherited the audit blotter's `white-space: nowrap`, so the sentence under each
move could not wrap: it widened the Holding column until the figures were pushed off the card and
`880.00` was clipped mid-digit.

- The reason is its own row now, starting on the Holding column's text edge — prose that begins
  under the BUY stamp reads as part of the stamp.
- The table spans the card's content box exactly: the stamp starts on the body's left margin, the
  Target figure ends on its right one, and every header shares its figure's right edge. Measured,
  not eyeballed: 850/850, 1359/1359, 904/904.
- Figures are `tabular-nums`, and never wrap — half a price on the next line is not a price.

### The drawer had no phone layout

`SENT TO THE MODEL | RECEIVED` stayed two columns at every width, so on a phone the answer was
clipped at the drawer's right edge. It stacks below 900px. The audit table itself was 28px wider
than a 358px page; cell padding and the plan card's fixed stamp column give that back, and Qty and
Stop drop on a phone so the four remaining columns fit.

## v0.27.4

### Hotfix: the build cache was making the build slower

`v0.27.3` added `--mount=type=cache` to the two cargo steps. A cache mount keeps its contents
**out of the layer**, so when the `cargo chef cook` layer hit — which is every release, since a
version bump does not change `recipe.json` — it replayed with an empty `target/`, and the build
step then re-downloaded and recompiled every dependency. Measured on the v0.27.3 run: `cook`
0.1s, `build` **114.4s**. The same pair on v0.27.1, without the mounts, was 88s and 26.5s.

The layer _is_ the cache here — `cache-to: type=registry,mode=max` preserves it across builds and
a mount does not. The mounts are gone; a dependency rebuild now happens only when `Cargo.toml` or
`Cargo.lock` actually changes.

## v0.27.3

### Hotfix: a Friday trade plan was refused for naming Tuesday

A live `plan_trade_v1` call was refused whole — `plan_refused` — on a name with a clean, dated
catalyst. The expiry it named, Tuesday 17 Nov's close, is the **second** session after that Friday.
The validator added three _calendar_ days to the clock instead, and three days from Friday evening
is Monday, so Tuesday read as "more than 3 sessions out".

- The deadline is now the close of the third **trading** day, weekends skipped. Exchange holidays
  are not modelled, which only ever makes it stricter, never looser.
- `plan_trade_v1` carried two expiry rules that could not both hold — _"tomorrow's close at the
  latest"_ and _"never more than three sessions"_ — so the model was guessing which one the app
  meant. It is one rule now, spelled with the stamp format.

### Hotfix: the audit printed `plan_refused` instead of the reason

A refused plan keeps its sentence in `reasons`, not `detail`, and `blocked_reason` only looked for
`detail` — so the call viewer printed the bare key. It reads _"BONFIG.NS: expiry is more than 3
sessions out — that is not this book's trade"_ now.

### Hotfix: a refused plan said "awaiting you"

The audit row forced every call that touched a plan to `PLAN`, so a plan refused whole wore the
badge **plan · awaiting you** — the one thing it was not. It says **plan · refused**, and the
reason is behind View.

### The call viewer says what the next click does

The audit's last column was **Open**, with a button that read "Open" whether the exchange was
showing or not. It reads **Show** until you open it and **Hide** once it is open, so the control
says what it will do rather than what it did.

## v0.27.2

### Hotfix: a refused proposal was offered as a decision

The ledger's Decisions box let a refused proposal through — a call the validator turned down,
stored `BLOCKED` with a `detail` — and stamped it REFUSED. There was nothing to approve on it:
no fill to post, no money to move. It is a record of what happened, not a thing to decide.

The box is a to-do list again: only `BUY` and `SELL` proposals reach it. Blocked and refused rows
stay where the record lives — the instrument's page and the audit.

## v0.27.1

### Hotfix: a sold-out holding lingered as a zero-quantity row

A position fully sold off is closed (`qty = 0, state = 'closed'`) in the database, but the ledger
query that builds the holdings table returned every position for the mode, closed or not. The
result was a phantom row — the same stock again, with `Qty 0`, `Invested ₹0.00` and `P&L ₹0.00` —
sitting under the live holding. The instrument page already filtered to `state = 'open'`; the
ledger now does too, so a closed position leaves the book the moment it is sold.

## v0.27.0

### The short-term list has floors

The scan was offering ₹0.73–₹3.85 micro-caps pinned at their circuit band, and every plan came back
_"nothing clears costs"_ — correctly, because you cannot buy a locked band or trade a stock whose
whole move is three ticks. Three floors now decide what the model is even offered, and all three are
**settings** (Settings → Cadence → _What the short-term scan may offer_):

- **Price floor ₹10** — below that a single tick is a large part of the move.
- **Turnover floor, one crore a day** — an order from this purse has to be a rounding error. Typed in
  **whole crore**; stored in rupees.
- **Locked-band cut-off 19.5%** — a stock at its ceiling has no fill at any price you name.

Same day, same exchange list: **21 candidates became 14**, and the plan that followed was the first
actionable one — sell RELIANCE (+11.6%, no stop, no catalyst), buy GABRIEL 27 @ 1619 with a stop at
1540, a target at 1790 and an expiry at tomorrow's close.

### Every prompt was tested against the live model

`plan_stock_v1`, `plan_mf_v1`, `plan_trade_v1`, `decide_v1` and `trending_v1`, on a throwaway
database, with real replies read back. No prompt carried an unfilled placeholder, nothing 4xx'd,
nothing failed to parse. Three bugs fell out:

- **A trade SELL was refused for having no expiry.** An exit has no shelf life; the expiry is a
  BUY's contract. That refusal threw away a perfectly good _"take the profit now"_.
- **A refused plan was filed in the long purse** whatever purse asked.
- **`plan_trade_v1` invited a placeholder second leg** — the model emitted `qty: 0, why:
"placeholder"` to fill the slot and the whole plan was refused. The prompt now says one move is a
  plan, and that a leg you would not place refuses the plan whole.

Removed as unreachable: `prompts/trend_v1.md`, `prompts/short_v1.md`, `render_trend` and
`decide_template` — no `RunInput` is ever built with `Mode::Trade`.

### Web search asks about the company, not the ticker

`ANTGRAPHIC news today` was tokenised into `ant` and returned **Anthropic's IPO**. The query now
quotes the company's name (`"Antarctica" OR ANTGRAPHIC share news`), and a result reaches the prompt
only if the ticker or the first two words of the name appear in its title or snippet.

### Development: a `.env`, and never in the repository

A gitignored `.env` can carry `DEEPSEEK_API_KEY` (`OPENAI`/`GEMINI`/`CUSTOM` too) so prompts can be
exercised without a key at rest. It only fills variables that are not already exported and **never
writes a setting** — a stored key wins. `.env.example` is the template; `.env` never ships.

### Packages: arm64 only, cached in Actions, pruned weekly

Every release left nine package versions behind — one tagged index, the platform manifests, their
attestations and two registry cache images — and GHCR has no retention policy for a user-owned
package. Now: build cache in the Actions cache, **arm64 only** (the deployment is arm64; the second
architecture doubled every manifest and layer), and a **weekly prune** keeping the newest five
releases. Swept by hand: **423 versions → 27**, **94 artifacts → 0**.

## v0.26.0

The two books have different appetites now. Design: `docs/superpowers/specs/2026-11-11-two-books-design.md`.

### The long-term book is offered the market, not itself

Its "today's list" was every active instrument — the book showing itself its own holdings, which is
no choice at all. It is now the **Nifty 100, ranked by five-session return**: positive only, best
first, ten names.

- Constituents from the NSE archives CSV (that endpoint refuses a non-browser client), one Yahoo
  daily chart per symbol, once per IST day.
- Five sessions, and six closes are required to be ranked; a window containing a zero or a NaN is
  dropped rather than read as a crash.
- Positive only: a top ten from a falling market would be the names that fell least.
- Kept in `plan_candidates` for the day, so a retry costs nothing.

### The trade purse gets a book call every two hours

`plan_trade_v1` — **0–2 moves that only make sense together**, at **09:15, 11:15, 13:15 IST**. It
replaced the per-stock short-term pass, which could never say _"sell A to fund B"_ because each call
knew only its own candidate.

- Delivery, T+1: nothing can be sold the session it was bought, and the first exit is the next open.
- **The stop is the loss trigger**, not the entry — a 0.2% wobble must not close a good trade.
- Every move carries an **expiry**, enforced at three sessions.
- Evidence for four candidates, not twenty: tape, stored headlines and dated web results.
- `trend::sweep_glances` removes the names a plan looked at and did not move on, so a twenty-ticker
  scan that buys one leaves one row. Migration `0021` clears the glances older builds left behind.

### An expired idea is a sell the app makes

An open trade position whose approved entry has passed its own `valid_until` gets a SELL —
recorded, pending, in the trade purse, with the reason on the record, and a push. One exit at a
time; none while one waits to be approved. The plan says how long the reason lasts; the app does
not hope it changes its mind.

### A refused proposal is no longer invisible

`Outcome::Rejected` fell back to the rules' candidate, which is usually a HOLD, and a HOLD records
nothing — so a `decide_v1` verdict could be a real buy with entry, stop and target, refused for a
concrete reason, and leave no trace outside Audit. It is now recorded as BLOCKED with the validator's
reason, shown in the ledger's Decisions box as **REFUSED**, and never pushed (there is nothing to
approve). Short-term proposals also announce themselves again: `report.ideas` was read to build the
push and never written.

### Adding an instrument makes it active

`INSERT OR IGNORE` honoured the row the scan had already created for a discovered name — which is
`active = 0` — so the record appeared to be created and then vanished from the ledger (whose
holdings query filters `i.active = 1`) while the instrument page offered **Restore** for something
never archived. Adding promotes the row; a genuinely archived name is refused with _restore it from
its own page_.

### A browser flow suite, and the bugs it found

`docs/testing/flows.md` — every page, every control, what it must do — walked with the Chrome
DevTools MCP against a throwaway database. **A release is not cut until it is green.** CI does not
run it; it needs a browser.

Walking it found: a NYSE ADR could be added and its dollars read as rupees (**+11,674%** "vs close");
the refresh button printed _undefined headlines_ (client read `news`, server sends `headlines`);
Archive used a native `confirm()` unlike every other two-step control; the reject form's submit
duplicated the opener's label and could reject a decision by accident; the currency select looked
editable while locked; and a filtered audit page with no matches said _No calls yet_.

### Removed

`src/backtest.rs` (a 120-line harness with no caller), `balance-rail.ts`, `ledger-row.ts`,
`budget::available_in_on`, 43 CSS classes with no markup behind them, two tokens nothing read, and
the per-stock short-term pass with its run kind and manual path (old audit rows still read).

## v0.25.1

### Hotfix: the Archived page showed everything the scan had ever noticed

Discovery and archiving both wrote `instruments.active = 0`, so the page that lists what _you_
archived was listing **every ticker the short-term scan mentioned** — in a demo database, twenty
rows of names that were never in the book, one of which was the owner's.

- Migration `0020` adds `instruments.archived_at`: the record of a decision, null for a name the
  scan merely noticed. The page lists on that.
- The backfill keeps every instrument with **fills or decisions** — history is a person's trail — and
  drops the ones with neither.
- **Restore** clears the date, so a row is neither archived nor mistaken for discovered.
- The trailing **"open to restore"** column is gone: the whole row is the link to the instrument,
  where Restore lives, so the column repeated what the row already does.

### Hotfix: the Last fill column did not share the page's edge

Its header was left-aligned over a right-aligned value. Header and date are both right now, so
Fills, Decisions, Last fill and Realised end on the same line as every other figure on the page
(measured: header right edge 1159/1159, Realised 1393/1393). The instrument page's `vs close` column
had the same inversion and is fixed with it.

## v0.25.0

### The window goes into the search query

I had said DeepSeek's search had no date filter. It has one: the query operators are `site:`,
`-site:`, `-term`, `-"phrase"`, `"phrase"`, `lang:`, **`after:`** and **`before:`**. So the window is
now asked for, not only enforced afterwards:

```
CHOLAFIN news today after:2026-11-08 lang:en
Indian stock market biggest movers news after:2026-11-08 lang:en
```

Asking matters because `count` is five: filtering afterwards means asking for five and discarding
three, and getting two. `lang:en` also drops the non-English quote pages that were turning up in the
prompt. The `date` filter stays — the server **ranks** by recency, only our filter **guarantees** it.

### The audit page ticks

It is a live log while a run is happening and a static record otherwise, so the reader decides.

- A **tick in the filter toolbar**, on by default, reloading the list every **five seconds** — with a
  select beside it for **5 s · 15 s · 30 s · 1 min**, both remembered in `localStorage`.
- It sits with the filters it updates, not in the page head: same height, same border, aligned to the
  same baseline as the selects (measured, identical 377/404 box, flush right edge).
- The dot is the state and the words are the meaning; the checkbox behind it is a real, focusable
  input with an ink focus ring, not a decorated `<div>`.
- One timer, re-armed on every render; it never fires while a form or a select has focus, or while
  the tab is hidden. Verified: one request per 5 s, none at 15 s, none when off.

## v0.24.0

### A price in prose is not a price

A real prompt came back with a `pass` on CHOLAFIN, and it was right: the candidate line said
_"Up 3.82% to ₹1604.2"_ while our own tape said **₹1790.80** on 09 Nov. That ₹1604.20 was our own
close from **29 October**, carried in the `why` line written by the _previous_ scan's model from a
web snippet — and we pasted it into the next call as a fact. Two prices from two worlds; a
contradiction, and a contradiction is a `pass`.

- The scan's line is now labelled for what it is: **"scan's note, unverified — do not take a price
  from it"**, and the prompt says the tape is our own data and the only record of what the stock
  traded at. An idea that only works at a feed's number is a `pass`.
- **Feed versus tape is compared here, not by the model**: more than 5% apart and the line says so —
  _"the feed says 1604.20 while our last close was 1790.80 (−10.4%) — one of the two is stale; trust
  the tape"_.
- A candidate with no exchange price says **"no exchange price for it, so the tape below is the
  price"**, instead of "price read from the tape", which sounded like a measurement.

### Three days is news, older is background

The Search API has **no date filter** — `query`, `count`, `ori_question`, `localization`,
`need_content`, and nothing else. Each result does carry a `date`, so the window is ours:

- A hit older than **three days** is dropped, and so is an **undated** one — a quote page or an
  `/api/xbrl` filings page has no date because it is not an article, and a blank date reads as
  "current". In the CHOLAFIN prompt, four of eight results died to that rule.
- The same window applies to the daily trending scan, so a March earnings transcript cannot land on
  today's list.
- A result with **no title** is dropped for the same reason: it renders as a bare URL.
- When the search finds things but none inside the window, the prompt says _"nothing dated in the
  last three days — treat the move as having no known catalyst"_, and the run notes record how many
  hits were dropped.

## v0.23.0

### The audit page reads straight

- **A long answer is no longer cut off.** The drawer lives inside a blotter table cell, and the
  cell's `white-space: nowrap` was inherited by everything inside it — so a paragraph of reasoning
  laid itself out as one endless line, ran off the row, and looked truncated. The drawer is prose
  again; measured, not eyeballed: no horizontal overflow, prose `scrollWidth === clientWidth`, and
  the verdict card fills its column.
- **Copy, on both sides.** Every raw block carries a copy button in its top-right corner that copies
  the stored JSON **byte for byte** (the full text sits beside the truncated `<pre>`), with the
  count confirmed on the button and a 40px target on a phone.
- **A search call is not a failed chat.** It has its own view: the query, how many results were
  asked for, how many came back, and the ranked list with title, source, date and snippet — in a
  **fixed-height, scrollable panel**, so the sheet does not jump between one hit and five.
- **Prompt type says what the call was.** It was the first word of `purpose`, which for a search is
  the query — so `"MARUTI news today"` printed **MARUTI** as a prompt type and pushed "news today"
  into the holding column. Tool calls now read **Web search** / **Web fetch**; the holding column
  names the instrument, or the query when the name is not in the book.
- Search rows **name their holding**: a search is recorded as `search SYMBOL`, which the audit's
  purpose-join already reads.

### Less prompt, more signal

- What the model reads from a web search is now **title · day · source · snippet** — no URL it
  cannot open, no 700-word article dump, and **5** results instead of 8. A dated reason is the
  point; the rest was tokens.

## v0.22.0

### Notifications: off is off, and a push is provable

- **No ntfy topic used to mean a broken push, not a silent one.** The notifier was built with an
  empty topic and pointed at the service root, so every decision that produced a signal failed its
  push — and, worse, reported the failure against the decision. A notifier with no topic now reports
  `configured() == false`; nothing is sent, no `notifications` row is written, and the run says
  _"recorded without a push"_ instead of silently doing nothing.
- A push that **fails** is still an error in the run report, and still retried on the next tick,
  because the dedupe row is only written after a successful send.
- A **live test** now exists for the question "is a notification actually arriving":
  `cargo test --test notify live -- --ignored`. It pushes to ntfy.sh, then reads the topic back —
  an accepted request is not proof the service kept it. Ignored by default, so no test hits the
  network.

### The short-term list is asked once a day, from three places

- **The exchange's gainers** and **the Nifty 50's own top movers** — both from one NSE request
  (`live-analysis-variations` carries an `allSec` group and a `NIFTY` group; the obvious
  `equity-stockIndices` endpoint refuses non-browser clients).
- **What the web says is moving** — one `/v1/tools/search` query, read by a new `trending_v1`
  prompt that answers with bare NSE tickers and one line of why. The search and fetch APIs were
  already written and audited in `src/llm/deepseek.rs`; nothing called them until now.
- **Deduplicated by symbol**, the exchange's row winning because it carries a price, and stored in
  `trend_candidates` (migration `0019`) for the IST day. A tick reads the list instead of buying it
  again; _Run again_ clears it (`trend::forget_today`).
- **Each name is analysed with today's web**: one search per candidate, numbered results passed as
  `{{web}}`, cites still indices so the validator and the audit drawer keep working.
- The short-term prompt is now explicitly Indian: NSE/BSE delivery, **T+1 so the earliest exit is
  tomorrow**, 2/5/10/20% circuit bands and an upper circuit you cannot buy, T2T/ASM/GSM and
  F&O-ban names, no shorting, round-trip charges, IST session, `valid_until` in `+05:30`.
- **The short-term gate finally bites.** It was documented as "only when the price moved or the
  headlines changed" but never wrote its memo, so every tick asked about every name. It records
  now, success or failure.

### The audit drawer reads like a document

- The prompt is **rendered markdown** — headings, numbered rules, emphasis, code — instead of a
  `<pre>` dump, and it **scrolls in its own column** so the drawer is the height of the answer, not
  the question.
- The **duplicate JSON under the verdict is gone**: the card is the answer, and the raw bodies stay
  one click away under _Raw request and response_.

# Changelog

Tags before `v0.19.0` were cut without notes; their subjects are in `git log`. This file starts
here and records what changed for a reader of the software, not for a reader of the diff.

## v0.21.0

### Audit: the schedule first, the record below

- **One card per scheduled prompt** — Stock plan, Fund plan, Short-term pass — each showing the
  **time it last ran**, what came of it, **when it is due next**, and its cadence in words
  (_"once a day, first tick after midnight IST"_). `GET /api/schedule` computes that from the same
  markers the scheduler uses, so the page never re-implements the rules.
- **`Run again` now runs.** A manual run used to be silently refused by the once-a-day gate and
  reported as _"nothing worth doing"_; it now skips that gate (the daily call cap still applies)
  and writes the day marker.
- **Scheduled polls stop writing run rows** — ninety-six "nothing happened" rows a day that no
  screen showed, while the calls they made are already the history table. Migration `0018` deletes
  the old ones. The strip shows the three prompts that decide something.
- **Filters**: prompt, call, model and review, server-side because the list is paged, with
  `x-total-count` following the filter and the values read from `/api/calls/facets`. The channel
  filter is `?channel=` so it cannot swallow `?call=<id>`, the deep link that opens one call.
- **The drawer is two columns**: what was sent, and what came back — the parsed verdict above the
  verbatim reply, instead of the same content shown twice.
- Model names read as labels (`decide_v1` → **Decide v1**); prompt type and call are capitalised;
  an empty review is an empty cell, not "no decision"; the Outcome column is gone.

### Market state

- **`GET /api/market`** reads the clock and the data: weekend, before the open, after the close,
  open — or, on a weekday inside session hours with nothing priced today, _probably a holiday_, and
  it says probably. There is no holiday calendar in this app, and the tooltip says so.
- Shown **at the foot of the rail**: a dot for colour, the status in words, and the one date that
  matters — _"Opens 11 Nov 09:15"_, or _"Closes 15:30"_ when it is open.

### The frame

- **The rail never scrolls.** It is a full-height column that ends in the market block; only the
  page column moves. On a phone the rail is a bar, the market state moves under the page title.

## v0.20.0

### Fills are correctable, and removable

- **Delete a fill**, next to Save and Cancel in the edit row. The trade row goes, the position moves
  back by exactly what that fill moved it, and the money returns as its own `adjust` entry — the
  ledger stays append-only. A fill that satisfied a decision **reopens that decision**, so an
  approval never exists without a fill behind it. A delete that would leave the book short is
  refused. The button asks twice, in place.
- Every money write is now one transaction: position, trade row and cash ledger commit together,
  and a plan posts all its legs or none.

### Archived instruments

- **Realised P&L** from the fills themselves — there is no price left to value an archived
  instrument at. The list shows `+300.00 / 300.00 out`, and `—` rather than a confident `+0.00`
  when nothing has been sold.
- **Restore** on the instrument's own page (the Manage card swaps Archive for Restore); the
  archived list points there instead of duplicating the button. Prices are fetched again on the
  next poll.
- **Decisions and headlines fold**, opening themselves only when they have content.

### Audit

- **Opening a call works again.** The drawer's query named the holding from the call's purpose but
  only the list query got the join, so every View answered 500. A test now opens a call with a
  decision and one without.
- **The Outcome column is gone**: a failed call says so as a `failed` pill in Review, and the
  message is in the drawer. The duplicated caption line went with it, and "+N earlier" moved out of
  the last run card.

### Interface

- `--green` and `--green-bg` were used in five rules and **defined nowhere**, so every gain, PASS
  and DONE rendered as plain ink. Defined, light and dark: status now reads as colour _and_ word.
- **One alignment rule**: tables default to text-left, numbers opt in with `.num`. Every table's
  headers share their cells' edges — measured, not eyeballed.
- A zero no longer wears a plus sign (`Unrealised +0` → `0`).
- Settings: the Money tab's duplicated paragraph is gone, the saved/unsaved pill sits beside the
  title, and a select is the same width as the input next to it.
- Mobile: one run card per row (no sideways scroll), pills and timestamps never wrap, the pager
  wraps its count, and touch targets are 40px.
- **Button copy**: `Add instrument…`, `Post fill` / `Post fills`, `Record fill`, `Save`,
  `Delete fill`, `Refresh`, `Archive`, `Restore`, `Open`, `Send test`, `Test proxy`, `Discard`.
  _"Sell it before archiving"_ was a sentence wearing a button — the control is a disabled
  `Archive` and the sentence is help text.

### Dependencies

- `chacha20poly1305` 0.11, `base64` 0.23, `vite` 8, `vitest` 5, `typescript` 7, plus the usual
  lockfile refresh. The new toolchain caught orphaned CSS and thirteen stale test fixtures.
- `Cargo.toml` reports `0.20.0`, matching the tag.

## v0.19.0

### The book

- **The model sees the whole book.** Every prompt carries the holdings and one plain sentence —
  _you may spend at most ₹12,45,570 in this purse; a buy costing more is refused, not shrunk_ — so a
  proposal can no longer be sized against money that does not exist.
- **Two plans, two prompts, two purses.** `plan_stock_v1` sees the stock book, sizes in units, and
  every buy must carry a stop and a target. `plan_mf_v1` sees the fund book only, sizes in rupees,
  and has no stops — a fund has no price to stop at. Neither can name the other's instrument.
- **Both plans are once-a-day book decisions** (`stock_plan_last`, `mf_plan_last`), asked on the
  first tick of the IST day — including the first tick after a restart. Per-stock calls cover the
  intraday.
- **A buy needs no sale.** A plan is judged on whether it fits the purse, not on whether it
  contains a sell. Sells still execute first.
- **Approval posts every leg, or none.** A fill moves the position, the trade row and the cash
  ledger in one transaction; a plan is one transaction end to end.

### Exit plans that survive approval

- Approving a decision now writes its stop and target onto the **position**, which is what the
  rules layer compares the close against. Before this, an approved buy had no exit at all.
- A fund shows a NAV exit derived from its profit expectation (`76.75 → +25%`), because a fund has
  no price to stop at.

### Audit

- The page shows **runs** — poll, stock plan, fund plan, short-term pass — opened before the work
  and closed after it, so _running_ is visible while it happens. Orphans are closed at boot.
- **Run now** executes the same code the scheduler does, through the poll loop that owns the
  clients. A manual run is one run, not a run plus a tick.
- The calls table pages with `offset`/`limit` and a page-size selector; the total travels in a
  header.
- A quiet tick says why it was quiet: _0 decisions · 2 not asked: INFY.NS, HDFCBANK.NS_.
- Decisions lead with the holding's **name**; a fund shows its scheme name, not `0P0000XV5C.BO`.
- Blocked proposals no longer sit in the decisions box — that box is for decisions. The refusal
  stays on the instrument's record and in the audit.
- The drawer is one sheet: a verdict card, then the exchange. It no longer repeats the row.

### Behaviour removed

- **The silence interval is gone.** A call happens when the price moved or the headlines changed,
  and for no other reason. `max_silence_secs` no longer exists.

### Data

- Three indexes that no query could use are dropped; `runs_running` is a partial index (running
  rows only) so the audit page's count stays at 0.011 ms with 36,000 runs behind it.
- NSE's gainers payload mixes `22.86` with `"22.86 Cr"`. One formatted value used to reject the
  whole list; every numeric field now reads numbers, numeric strings, percentages and Indian
  magnitudes.
- Append-only `cash_ledger` and `api_calls` are unchanged. A corrected fill still posts an
  `adjust` entry rather than rewriting history.

### Known

- `cargo audit` reports RUSTSEC-2026-0459 against the SQLite bundled by `libsqlite3-sys` 0.37.0,
  which sqlx 0.9 caps below the patched 0.39. It is acknowledged in `.cargo/audit.toml` with the reason — the exploit
  needs a database or SQL the app did not write, and this app opens its own file and binds every
  parameter — and the ignore is to be deleted the day sqlx allows `libsqlite3-sys` 0.39.

### Front end

- Three layers: `pages/` renders, `components/` holds the atoms (one stamp, one pill, one date
  helper), `wiring/` binds events per feature. `main.ts` is a router and a timer.
- The app shell revalidates (`no-cache`), so a rebuilt front end no longer needs a hard refresh.
- Free to deploy sits with the figures; the decisions list scrolls inside its card.
