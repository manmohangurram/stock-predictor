# Browser flows — the release gate

Every page, every control, what it must do. Walked with the **Chrome DevTools MCP** against a
throwaway database, not with curl and not in CI: the point of these flows is what a person sees.

**A release is not cut until this list is green.** Record the run date at the bottom.

## How to run it

```sh
# 1. a throwaway database — never your real one
rm -f /tmp/flows.db*
DB_PATH=/tmp/flows.db BIND=127.0.0.1:8100 SECRET_KEY=$(printf 'a%.0s' {1..64}) \
  go run ./cmd/server --seed --no-positions      # instruments only, then add instruments below

DB_PATH=/tmp/flows.db BIND=127.0.0.1:8100 SECRET_KEY=$(printf 'a%.0s' {1..64}) \
  go run ./cmd/server &                          # the server

# 2. fund the purses and give the books something to show
curl -X PUT localhost:8100/api/settings -H 'content-type: application/json' \
  -d '{"budget":200000,"trading_budget":50000}'
for s in INFY.NS TCS.NS HDFCBANK.NS; do
  curl -X POST "localhost:8100/api/instruments/$s/trades" -H 'content-type: application/json' \
    -d '{"side":"buy","qty":10,"price":100.0,"at":"2026-11-05T05:00:00Z"}'; done
curl -X POST "localhost:8100/api/instruments/RELIANCE.NS/trades" -H 'content-type: application/json' \
  -d '{"side":"buy","qty":5,"price":1200.0,"at":"2026-11-06T05:00:00Z","mode":"trade"}'
```

Then, with the MCP attached to that page:

1. `navigate_page` to the URL in the first column.
2. Wait ~900 ms (`evaluate_script` with a `setTimeout` sleep) — the page renders client-side.
3. Act on the control in the second column, assert the third.
4. **A click that is a plain `<a href>` destroys the execution context** — assert its `href`
   instead, and check the destination by navigating to it. Only JS-driven controls can be clicked
   and asserted in one call.
5. Native dialogs need a **trusted** key: `press_key` with `Escape` closes the add dialog,
   `evaluate_script` synthesising the event does not.

## 0. Sign in (`/login`)

| Control | Must do |
|---|---|
| First run, no admin | The page says *Set up the admin*: username, password, password again |
| Set up | Creates the admin, signs in and lands on `/`, which renders the book |
| Setup called twice | `409` — the page shows *Sign in* instead |
| Wrong password | *That password does not match.*, and the band takes focus |
| Signed out, any page | Redirects to `/login`; the book never flashes |
| Refresh | A reload keeps the session (the HttpOnly cookie mints a new access token) |
| Sign out (settings rail) | Returns to `/login`; the old refresh token is refused |
| Password change (Settings → Access) | Ends every session and returns to `/login` |

## 1. Rail (every page)

| Control | Must do | How to check |
|---|---|---|
| Ledger | Go to `/` | `nav.rail a[href="/"]` exists |
| Audit | Go to `/calls` | `href="/calls"` |
| Settings | Go to `/settings` | `href="/settings"` |
| Archived | Go to `/archived` | `href="/archived"` |
| Market state | Dot + words + next open | `.rail-market .lbl` non-empty; `[data-market][data-state]` is `open`/`closed`/`holiday` |

The rail is a frame: it never scrolls, and only `.main` moves.

## 2. Ledger — long-term (`/`)

| Control | Must do |
|---|---|
| Head figures | Invested, Now, Unrealised, Free to deploy — the last with *of 2,00,000* |
| Add instrument… | Opens the dialog (`#add-dialog[open]`) |
| Long-term / Short-term tabs | `href="/?mode=long"` / `/?mode=trade`; the active one has `aria-current="page"` |
| Suggestion filter icons | `href` carries `?mode=long&decisions=pending|approved|rejected|all` |
| Approve (✓) | Opens `.approve-form` **unhidden**, pre-filled with qty/price/date; no money moves yet |
| Approve → Post fill | Records the fill, decision leaves the pending list, position size changes |
| Cancel | The open form hides, nothing written |
| Reject (✕) | Opens `.reject-form` with a reason field |
| Reject → **Reject suggestion** | Suggestion leaves pending; no money moves |
| Stocks table | Holding, Qty, Bought, Invested, Now, Value, P&L, Signal, Exit plan — numbers right-aligned to their own header |
| Empty suggestions box | *Nothing under review.* |

## 3. Ledger — short-term (`/?mode=trade`)

| Control | Must do |
|---|---|
| Title | **Short-term book**, subtitle *separate capital, separate limits* |
| Free to deploy | The **trade** purse, not the long one |
| Section | **Short-term positions** only — long holdings absent |
| Suggestions | Trade-purse suggestions only; an expiry SELL shows its reason |

## 4. Add instrument dialog

| Control | Must do |
|---|---|
| ⌘K / Ctrl-K, or **Add instrument…** | Dialog opens, search field focused |
| Type `wipro` | Results appear; grouped **Stocks** / **Mutual funds** |
| Result list | **Only NSE/BSE and funds** — a NYSE ADR must not appear (it would be priced in dollars and read as rupees) |
| Pick the second of two results | It adds the code you clicked, not the first — the list is filtered before it is sliced and numbered |
| Click a result | Navigates to `/i/CODE`; chart, *Record fill* form, archive button |
| Escape (`press_key`) | Closes the dialog |
| Server: `POST /api/instruments {"code":"WIT"}` | **400** *not an Indian listing — add an NSE (.NS) or BSE (.BO) symbol…* |

## 5. Fund suggestions (`kind=fundscan`, `plan_mf_v1`)

| Control | Must do |
|---|---|
| Ledger suggestions box | A fund plan sits under **Funds**, never **Stocks** |
| Plan docket | `Amount 2,250.00` per move, never `Qty`/`Stop`/`Target` — a fund exits at a NAV |
| Approve a fund scan row | Fields are **Amount ₹** and **NAV** (NAV prefilled), *Proposed* reads *size on approval · NAV …* |
| Post the fill | Units are `amount ÷ NAV`, floored to 3 decimals, and the money leaves the **fund** purse |
| Approve a fund plan with an empty stock purse | It posts — the check reads the fund purse, not the main one |

## 6. Instrument page (`/i/INFY.NS`)

| Control | Must do |
|---|---|
| Chart | Drawn, with the price line and the stop/target rules |
| Record fill (buy 25 @ 250) | Row appears in Fills; the position and the ledger update |
| Correct fill (pencil) | Editor opens; Save rewrites the price; *vs close* recomputes |
| Delete fill | Arms on the first click (*Delete? Click again*), deletes on the second |
| Expected profit % | Saves; the value survives a reload |
| Refresh (in the book) | Status becomes *Stored N bars and M headlines*, the button re-enables |
| Refresh (archived) | Fetches from the source but says *archived, so nothing was stored*; the bar count stays 0 — archiving cleared it and a read must not rebuild it |
| Refresh (a fund) | Goes to AMFI by scheme code, not the equity feed; a fund with only a Yahoo symbol falls back to Yahoo |
| Archive (not held) | Arms on the first click with the warning, archives on the second, returns to the ledger |
| Archive (held) | Disabled, with *cannot be archived — sell it first* |
| Delete (not held) | Opens a dialog; typing the symbol enables *Delete instrument*, which removes that stock and its records and returns to the ledger |
| Delete (held) | Disabled, with *cannot be deleted — sell it first* |
| Suggestion tabs | `href` carries `?decisions=pending|approved|rejected|all` |
| Headline links | Open the publisher in a new tab |

## 7. Archived (`/archived`)

| Control | Must do |
|---|---|
| Row list | Only instruments **a person archived** — never one the scan noticed |
| Columns | Holding, Fills, Suggestions, Last fill, Realised — the date right-aligned with the figures |
| Open an archived instrument | *It is archived: no prices are fetched and no suggestions are made* + **Restore** |
| Restore | Buttons become **Archive** again; the instrument is back in the book |
| Empty state | *Nothing archived yet. Archive an instrument from its page…* |

## 8. Audit (`/calls`)

| Control | Must do |
|---|---|
| Schedule cards | Six rectangles — three to a row on a desktop, one per line on a phone: Stock plan, Fund plan, Trade plan, A poll, Wire read, IPO list — an icon and the name with *Run again* centred on the right edge, and one line under it, _Last 09:05 · Next 12:40_ |
| Run again | Starts that prompt: the button reads *Starting…*, then *Working…*, then the card shows the new last run |
| Filters (prompt, call, model, review) | Server-side; the page navigates with the filter in the URL |
| Filter that matches nothing | *No calls match these filters — clear them.* (never "No calls yet") |
| Auto-refresh tick | Off by default only if the reader turned it off; reloads every N seconds; the choice and the interval persist |
| Interval select | 5 s / 15 s / 30 s / 1 min, remembered |
| Show / Hide | The control says what the next click does. Drawer: **Sent to the model** (markdown: headings, numbered rules, code) and **Received** (verdict card, one answer, no duplicate JSON) |
| Copy button | One per raw block, top-right; copies the stored JSON byte for byte |
| Page size | 25 / 50 / 100 per page, reflected in the URL |

## 9. Settings (`/settings/{money,risk,model,notifications,cadence,network}`)

| Control | Must do |
|---|---|
| Six tabs | Each loads its own fields; the tab label carries its state (*Model — no key*, *Notifications — off*, *Network — direct*) |
| Money | Three allowances (long, funds, short-term) with what each means and what is free this month |
| Currency | **Disabled** once the ledger has entries, with the reason underneath |
| Risk limits | Per-purse min/max profit and trade size, long and trade separately |
| Model | Provider, model, base URL, key — a stored key is never shown again |
| Notifications | ntfy URL, topic, token, and a **Test** button that reports what happened |
| Cadence | Poll seconds, off-hours seconds, prompt window, daily cap, minimum price move |
| Network | Proxy with credentials, and a **Test** button |
| Save | Writes, says *Saved*, and the value survives a reload |
| Discard | Reverts the field to the stored value without writing |

## 10. Access (`/settings/access`)

| Control | Must do |
|---|---|
| Access tab | Seventh tab in the settings rail, marked current on `/settings/access` |
| Key table | Name, scope, prefix, created, expires, last used; a revoked key stays listed and says *revoked* |
| Create | Name, scope, lifetime (1/7/30/90/365 days or never) -- the plaintext appears once in a panel |
| Copy | Copies the token; the panel can be dismissed and the token is then gone for good |
| Revoke | Arms on the first click, revokes on the second; the row survives and reads *revoked* |
| `POST /mcp` without a key | `401` with `WWW-Authenticate: Bearer` |
| A revoked key | `401`; an expired one too |
| A read key's `tools/list` | Eight read tools, no write tool at all |

## 11. Mobile (390 x 844)
 × 844)

| Page | Must do |
|---|---|
| Ledger | Cards stack, no horizontal scroll, touch targets ≥ 40 px |
| Audit | Schedule cards stack; the toolbar wraps; the table scrolls inside itself |
| Archived / Settings | Readable, save reachable |

## 12. IPO (`/?mode=ipo`)

| Control | Must do |
|---|---|
| The segment | Fourth tab of the Book page: Long-term · Short-term · IPO · Watching |
| The table | Same anatomy as Stocks: Issue, Symbol, Information (band · lot · subscription), Opens, Closes, Lists, Status, Actions |
| Contents | Applications only — an issue nobody applied for is not tracked |
| Countdown | IST, computed by the server; *lists today*, *lists in 4 days*, *listed 2 days ago* |
| Add an issue | Opens the form; **Look up** searches NSE by name and prefills band, lot, open and close |
| Prefilled fields | Name, symbol, band, lot, opens, closes — never the allotment or listing date, which NSE does not have |
| Listing date | Required; the form refuses to save without it |
| Not found | Every field is typed by hand, in the same form |
| Editing | Applied quantity and applied price editable until the close |
| Allotted | After the close: one fill at the applied price in the **short-term** purse; the name enters the short-term book and its Watching row goes |
| Not allotted | After the close: a Watching row appears by itself, so the scan may promote it |
| Skipped | Routes nowhere — no fill, no watch row |
| Marking twice | `409`; a refused fill leaves the row exactly as it was |
| Remove | Deletes the tracker row only; a fill already recorded stays in the ledger |
| List sync | The head says when the NSE list was last pulled; **Refresh** pulls it now, and the daily card on Audit says the same |

## 13. Search popup (every page)

| Control | Must do |
|---|---|
| The icon | Opens a dialog; the header no longer holds an input |
| One query, two groups | **Instruments** (Yahoo) and **Issues** (NSE), each with its own heading |
| Choosing an instrument | Navigates to its page, where a fill is recorded |
| Choosing an issue | Opens the application form, prefilled, listing date empty |
| Keyboard | Arrows move within a group, Enter chooses, Escape closes, focus is trapped while open |
| No results | *Nothing matches* in each group, never an empty box |

## Known limits (accepted, not bugs)

- **No live model in a flow run.** Without a key every model call ends in `http 401`, which is the
  expected shape: the flow proves the wiring, not the model's opinion.
- **Trade stops are advisory between plans.** A trade position whose stop is breached is closed by
  the next trade plan or the expiry sweep, not by the per-tick rules (those manage the long purse).
- **A discovered name keeps no row** unless it produced a decision, a fill or a position.
- **A web result older than three days, undated, or untitled never reaches a prompt.**
- **`window.confirm` / `alert` are not used** — two-step controls and inline status instead. If one
  appears, that is a regression.

## Run log

| Date | Build | Result | Notes |
|---|---|---|---|
| 2026-11-20 | `v0.34.2` | **partial** | Walked the door (setup, sign-in, sign-out, password change), the ledger long-term, the audit list and one expanded row, Settings · Money, and the Access page, at 1440 and 390 in both themes. Found and fixed in this session: the router guard registered before the router existed, so every page rendered blank (v0.34.0 -> v0.34.1); the dashboard poll, calls pager, settings read and notification test bypassed the bearer and a signed-in page could still say *401 sign in*; the sign-in card used a spacing token that does not exist, so it had no padding; the radius was one value for everything. Not walked here: the short-term book, the fund decisions, the instrument page's fill editor, archive/restore, and the remaining settings tabs. The MCP tools were exercised by tests and `curl`, not by a client. |
| 2026-11-17 | Go port (`cmd/server`) | **partial** | Walked the ledger (long and short-term), decisions (approve, cancel, reject), the instrument page (record 25 @ 250, correct 250→260, delete with the two-step arm), archive/restore, the audit page (schedule cards, filters, empty-filter copy, pager), and all six settings tabs (save survives reload: `poll_secs` 900→600), against a throwaway DB. Found and fixed: the UI calls `/api/instruments/{symbol}/analysis`, which the Go router did not serve (the page rendered only the shell); `indicators` was sent as `{}` instead of `null` when no bars exist, crashing the page on `toFixed`; the record-fill call passed an object where `api.recordTrade` takes positional arguments, so every fill was refused with *invalid body*. Server-side `POST /api/instruments {"code":"WIT"}` correctly answers 400 with the Indian-listing message. Not walked here: **mobile 390** (this browser harness has no viewport control) and **screenshot** (needs a visible desktop window); the add-dialog **Escape** did not close under `press_key` in this harness even with the search field focused; **search results** were unavailable because Yahoo answered `429` for the instrument-search request (the AMFI cache now stops the 1.5 MB refetch per keystroke). |
| 2026-11-13 | `92aa174` + this commit | **green** | 9 sections walked at 1440 and 390. Found and fixed: the ledger's mode tabs (30px) and decision-filter icons (26px) were under the 40px touch target; the add dialog filtered foreign listings *after* slicing and indexing, so clicking the second result added the first. Confirmed: approve opens pre-filled and posts (TCS 10 → 15 units), cancel writes nothing, reject writes a reason and moves no money, delete fill arms then deletes, Save survives a reload (`poll_secs` 600). The instrument page's chart is an in-page scroller (324px view over a 560px drawing), not a page overflow. |
| 2026-11-11 | `ebd2413` + this commit | **green** | 9 pages, 60+ controls walked. Found and fixed: a US ADR could be added (nonsense `vs close`), the refresh status said *undefined headlines*, Archive used a native `confirm`, the currency select looked editable while locked, the reject form's submit duplicated the opener's label, and a filtered audit page said "No calls yet". |
