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

| Control                             | Must do                                                                   |
| ----------------------------------- | ------------------------------------------------------------------------- |
| First run, no admin                 | The page says _Set up the admin_: username, password, password again      |
| Set up                              | Creates the admin, signs in and lands on `/`, which renders the book      |
| Setup called twice                  | `409` — the page shows _Sign in_ instead                                  |
| Wrong password                      | _That password does not match._, and the band takes focus                 |
| Signed out, any page                | Redirects to `/login`; the book never flashes                             |
| Refresh                             | A reload keeps the session (the HttpOnly cookie mints a new access token) |
| Sign out (account menu)             | Returns to `/login`; the old refresh token is refused                     |
| Password change (Settings → Access) | Ends every session and returns to `/login`                                |

## 1. Shell (every page)

| Control      | Must do                   | How to check                                                      |
| ------------ | ------------------------- | ----------------------------------------------------------------- |
| Book         | Go to `/`                 | `.topnav a[href="/"]` exists                                      |
| Suggestions  | Go to `/decisions`        | `.topnav a[href="/decisions"]`                                    |
| News         | Go to `/news`             | `.topnav a[href="/news"]`                                         |
| Archived     | Go to `/archived`         | `.topnav a[href="/archived"]`                                     |
| Audit        | Go to `/calls`            | `.topnav a[href="/calls"]`                                        |
| Account menu | Settings, theme, sign out | `.acct-menu` opens; Settings goes to `/settings`                  |
| Market state | Dot + words + next open   | `.mkt` non-empty; `.mkt[data-state]` is `open`/`closed`/`holiday` |
| Skip link    | Focuses the page content  | `.skip[href="#main"]` exists and is first in tab order            |

On a phone the destinations move to a bottom tab bar with the same links.

## 2. Ledger — long-term (`/`)

| Control               | Must do                                                                                                        |
| --------------------- | -------------------------------------------------------------------------------------------------------------- |
| Head figures          | Portfolio value, unrealised P&L and free-to-deploy from the dashboard                                          |
| Search icon (top bar) | Opens the search popup (§4); no page carries an add control                                                    |
| Book tabs             | Long-term · Short-term · IPO · Watching; the active one has `aria-pressed="true"` and the URL carries `?mode=` |
| Pending strip         | Shows the waiting count and links to `/decisions`; deciding happens on that page, not here                     |
| Stocks table          | Holding, Qty, Invested, Now, Value, P&L, Signal, Exit plan — numbers right-aligned to their own header         |
| Recent fills          | Newest five fills, grouped by day, with signed net                                                             |
| Empty book            | _Nothing here yet — add an instrument above._                                                                  |

## 3. Ledger — short-term (`/?mode=trade`)

| Control        | Must do                                                                |
| -------------- | ---------------------------------------------------------------------- |
| Subtitle       | _Short-term book · separate purse_                                     |
| Free to deploy | The **trade** purse, not the long one                                  |
| Section        | Trade-purse positions only — long holdings absent                      |
| Pending strip  | Links to `/decisions?mode=trade`; a trade expiry SELL shows its reason |

## 3a. Suggestions (`/decisions`)

| Control                    | Must do                                                                                                 |
| -------------------------- | ------------------------------------------------------------------------------------------------------- |
| Horizon and status filters | All / Long / Short and Pending / Approved / Rejected, carried in the URL (`?mode=&status=`)             |
| Pending wire suggestions   | Wait on the same page and approve or reject without moving money                                        |
| Approve a decision or plan | Opens the sign-off form pre-filled with qty/price or amount/NAV; posting records the fill(s) atomically |
| Cancel                     | Closes the form; nothing is written                                                                     |
| Reject                     | Takes an optional reason; a plan is rejected whole; no money moves                                      |
| Pager                      | Pages forward with a cursor; the server answers 304 when nothing changed                                |
| Empty queue                | Shows a loading sentence while reading, then the empty state after `loaded`                             |

## 4. Search popup (every page)

| Control                                        | Must do                                                                                                    |
| ---------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| The icon (⌘K / Ctrl-K, or `/`)                 | Opens a dialog; the header holds no input                                                                  |
| One query, two groups                          | **Stocks**, **Mutual funds** (Yahoo) and **Issues** (NSE cache), each with its own heading                 |
| Result list                                    | **Only NSE/BSE and funds** — a NYSE ADR must not appear (it would be priced in dollars and read as rupees) |
| Pick the second of two results                 | It opens the code you clicked, not the first — the list is filtered before it is sliced and numbered       |
| Choosing an instrument                         | Navigates to `/i/CODE`; chart, _Record fill_ form, archive button                                          |
| Choosing an issue                              | Opens the application form (§12), prefilled, listing date empty                                            |
| Nothing in the issue list                      | _Add “the query” as an issue_ opens the form with that name — a closed issue is entered by hand            |
| Escape (`press_key`)                           | Closes the dialog                                                                                          |
| Server: `POST /api/instruments {"code":"WIT"}` | **400** _not an Indian listing — add an NSE (.NS) or BSE (.BO) symbol…_                                    |

## 5. Fund suggestions (`plan_mf_v1`)

| Control                                       | Must do                                                                                           |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| Suggestions page (`/decisions`)               | A fund plan sits under its own fund plan card with _Amount_ per move, never _Qty_/_Stop_/_Target_ |
| Plan docket                                   | `Amount 2,250.00` per move, never `Qty`/`Stop`/`Target` — a fund exits at a NAV                   |
| Approve a fund plan move                      | Fields are **Amount ₹** and **NAV** (NAV prefilled), _Proposed_ reads _size on approval · NAV …_  |
| Post the fill                                 | Units are `amount ÷ NAV`, floored to 3 decimals, and the money leaves the **fund** purse          |
| Approve a fund plan with an empty stock purse | It posts — the check reads the fund purse, not the main one                                       |
| A fund held with a NAV series                 | The daily fund scan refreshes its bars and proposes no signal                                     |

## 6. Instrument page (`/i/INFY.NS`)

| Control                    | Must do                                                                                                                                         |
| -------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| Chart                      | Drawn, with the price line and the stop/target rules                                                                                            |
| Record fill (buy 25 @ 250) | Row appears in Fills; the position and the ledger update                                                                                        |
| Correct fill (pencil)      | Editor opens; Save rewrites the price; _vs close_ recomputes                                                                                    |
| Delete fill                | Arms on the first click (_Delete? Click again_), deletes on the second                                                                          |
| Expected profit %          | Saves; the value survives a reload                                                                                                              |
| Refresh (in the book)      | Status becomes _Stored N bars and M headlines_, the button re-enables                                                                           |
| Refresh (archived)         | Fetches from the source but says _archived, so nothing was stored_; the bar count stays 0 — archiving cleared it and a read must not rebuild it |
| Refresh (a fund)           | Goes to AMFI by scheme code, not the equity feed; a fund with only a Yahoo symbol falls back to Yahoo                                           |
| Archive (not held)         | Arms on the first click with the warning, archives on the second, returns to the ledger                                                         |
| Archive (held)             | Disabled, with _cannot be archived — sell it first_                                                                                             |
| Delete (not held)          | Opens a dialog; typing the symbol enables _Delete instrument_, which removes that stock and its records and returns to the ledger               |
| Delete (held)              | Disabled, with _cannot be deleted — sell it first_                                                                                              |
| Suggestion links           | Open `/decisions` with the signal's status tab and purse, with the page starting at it and its card outlined                                    |
| Headline links             | Open the publisher in a new tab                                                                                                                 |

## 7. Archived (`/archived`)

| Control                     | Must do                                                                                    |
| --------------------------- | ------------------------------------------------------------------------------------------ |
| Row list                    | Only instruments **a person archived** — never one the scan noticed                        |
| Columns                     | Holding, Fills, Suggestions, Last fill, Realised — the date right-aligned with the figures |
| Open an archived instrument | _It is archived: no prices are fetched and no suggestions are made_ + **Restore**          |
| Restore                     | Buttons become **Archive** again; the instrument is back in the book                       |
| Empty state                 | _Nothing archived yet. Archive an instrument from its page…_                               |

## 8. Audit (`/calls`)

| Control                               | Must do                                                                                                                                                                                                                                                   |
| ------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Schedule cards                        | Six rectangles — three to a row on a desktop, one per line on a phone: Stock plan, Fund plan, Trade plan, A poll, Wire read, IPO list — an icon and the name with _Run again_ centred on the right edge, and one line under it, _Last 09:05 · Next 12:40_ |
| Run again                             | Starts that prompt: the button reads _Starting…_, then _Working…_, then the card shows the new last run                                                                                                                                                   |
| Filters (prompt, call, model, review) | Server-side; the page navigates with the filter in the URL                                                                                                                                                                                                |
| Filter that matches nothing           | _No calls match these filters — clear them._ (never "No calls yet")                                                                                                                                                                                       |
| Auto-refresh tick                     | Off by default only if the reader turned it off; reloads every N seconds; the choice and the interval persist                                                                                                                                             |
| Interval select                       | 5 s / 15 s / 30 s / 1 min, remembered                                                                                                                                                                                                                     |
| Show / Hide                           | The control says what the next click does. Drawer: **Sent to the model** (markdown: headings, numbered rules, code) and **Received** (verdict card, one answer, no duplicate JSON)                                                                        |
| Copy button                           | One per raw block, top-right; copies the stored JSON byte for byte                                                                                                                                                                                        |
| Page size                             | 25 / 50 / 100 per page, reflected in the URL                                                                                                                                                                                                              |

## 9. Settings (`/settings/{money,risk,model,notifications,cadence,network}`)

| Control       | Must do                                                                                                                                                                                      |
| ------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Six tabs      | Each loads its own fields; the tab label carries its state (_Model — no key_, _Notifications — off_, _Network — direct_)                                                                     |
| Money         | Three allowances (long, funds, short-term) with what each means and what is free this month                                                                                                  |
| Currency      | **Disabled** once the ledger has entries, with the reason underneath                                                                                                                         |
| Risk limits   | Per-purse min/max profit and trade size, long and trade separately                                                                                                                           |
| Model         | Provider, model, base URL, key — a stored key is never shown again                                                                                                                           |
| Notifications | ntfy and PushGo sections, each with an **On / Off** switch; a provider refuses to turn on without its required fields; **Send test** goes to every enabled service and reports what happened |
| Cadence       | Poll/off-hours seconds, news poll minutes, prompt window, daily cap, minimum price move, scan filters, plan run times                                                                        |
| Network       | One **Proxy URL** field taking the complete URL with credentials (masked, write-only, blank keeps it), bypass list, **Test** and **Remove proxy**                                            |
| Save          | Writes, says _Saved_, and the value survives a reload                                                                                                                                        |
| Discard       | Reverts the field to the stored value without writing; switching tabs keeps a dirty draft for that tab                                                                                       |

## 10. Access (`/settings/access`) and Logs (`/settings/logs`)

| Control                   | Must do                                                                                         |
| ------------------------- | ----------------------------------------------------------------------------------------------- |
| Access tab                | Separate route in the settings rail, marked current on `/settings/access`                       |
| Logs tab                  | Separate route `/settings/logs`, showing recent MCP tool calls                                  |
| Key table                 | Name, scope, prefix, created, expires, last used; a revoked key stays listed and says _revoked_ |
| Create                    | Name, scope, lifetime (1/7/30/90/365 days or never) -- the plaintext appears once in a panel    |
| Copy                      | Copies the token; the panel can be dismissed and the token is then gone for good                |
| Revoke                    | Arms on the first click, revokes on the second; the row survives and reads _revoked_            |
| `POST /mcp` without a key | `401` with `WWW-Authenticate: Bearer`                                                           |
| A revoked key             | `401`; an expired one too                                                                       |
| A read key's `tools/list` | 23 read tools (book, watch room, fresh listings, IPO, news, wire, audit), no write tool at all  |

## 11. Mobile (390 x 844)

| Page                | Must do                                                                  |
| ------------------- | ------------------------------------------------------------------------ |
| Ledger              | Cards stack, no horizontal scroll, touch targets ≥ 40 px                 |
| Audit               | Schedule cards stack; the toolbar wraps; the table scrolls inside itself |
| Archived / Settings | Readable, save reachable                                                 |

## 12. IPO (`/?mode=ipo`)

| Control            | Must do                                                                                                                                                                                                                                                                                                                       |
| ------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| The segment        | Fourth tab of the Book page: Long-term · Short-term · IPO · Watching                                                                                                                                                                                                                                                          |
| The table          | Same anatomy as Stocks: Issue (name, symbol), Band, Bidding (`01 – 03 Dec`), Lists, Applied                                                                                                                                                                                                                                   |
| Status under Lists | The listing date carries a tinted pill beneath it — green **Allotted**, graphite **Not allotted**, amber **Update status**                                                                                                                                                                                                    |
| Waiting row        | With no status yet, the date carries the countdown instead: `in 2 days`, `tomorrow`, `today`                                                                                                                                                                                                                                  |
| No lot column      | The lot is not a column; it is what `+` adds and what a name resolves to                                                                                                                                                                                                                                                      |
| Contents           | Applications and watches: an issue with quantity **0** is a watch, kept until its listing day                                                                                                                                                                                                                                 |
| No add button      | An issue enters through the header search only; the empty state says so                                                                                                                                                                                                                                                       |
| The popup          | A row click opens it with the row's values; every field editable until the close                                                                                                                                                                                                                                              |
| Missing fields     | Save refuses without a name or a listing date; the field carries the message and no request is sent                                                                                                                                                                                                                           |
| The stepper        | `−` removes a lot and stops at zero; `+` adds a lot; the quantity is centred in its field                                                                                                                                                                                                                                     |
| Prefilled fields   | Name, symbol, band, lot, opens, closes — never the allotment or listing date, which NSE does not have, and never the quantity or the price                                                                                                                                                                                    |
| Quantity and price | One row of three: the quantity starts at **0** and the price at **0**, which is how an issue is followed rather than applied for; `+` adds one lot and **Costs** shows the product                                                                                                                                            |
| Listing date       | Required; the form refuses to save without it                                                                                                                                                                                                                                                                                 |
| Not found          | Every field is typed by hand, in the same popup                                                                                                                                                                                                                                                                               |
| Allotted           | After the close: one fill at the applied price in the **short-term** purse; the name enters the short-term book and its Watching row goes                                                                                                                                                                                     |
| Not allotted       | Writes the outcome and no fill, instantly. No watch yet: the listing day decides.                                                                                                                                                                                                                                             |
| The listing day    | Every issue whose date has arrived moves out of the tab, with no model call. An allotted one already moved to stocks and its row is deleted; a quantity 0 or not-allotted one is deleted and its symbol enters Watching; an applied row with no outcome enters Watching and is kept so a late allotment can still be recorded |
| The watch row      | The symbol appears in Watching with an inactive instrument, added by the owner, and the reason sits on the issue row                                                                                                                                                                                                          |
| No outcome         | An unpicked row is assumed not allotted at its listing date: it is watched and stops wearing **Update status**                                                                                                                                                                                                                |
| Late allotment     | Marking _allotted_ after the listing day still writes the fill in the short-term purse and removes the watch — the click wins over the assumption                                                                                                                                                                             |
| Marking twice      | `409`; a refused fill leaves the row exactly as it was                                                                                                                                                                                                                                                                        |
| Remove             | Deletes the tracker row only; a fill already recorded stays in the ledger                                                                                                                                                                                                                                                     |
| List sync          | The panel head says when the NSE list was last pulled; the page-header **Refresh** pulls it now, and the daily card on Audit says the same                                                                                                                                                                                    |

## 13. News (`/news`)

| Control      | Must do                                                                                                                 |
| ------------ | ----------------------------------------------------------------------------------------------------------------------- |
| The row      | Time, headline (opens the publisher), publisher, and one chip per linked stock — a green chip is held                   |
| The `+` chip | Opens the popover for that story and no other; a second click closes it                                                 |
| The popover  | The current links with their company names and `Remove`, then a search field                                            |
| Remove       | Drops the chip at once, leaves the story open, and answers the new chip list                                            |
| Add          | Searches the market, lists Indian stocks only, and a click appends the chip                                             |
| A hand link  | Survives the next analyser run; a read never deletes it                                                                 |
| The analyser | Runs weekdays 09:00–15:30 IST only; a headline that lands at night waits for the 09:00 run                              |
| A suggestion | A name the book does not hold is pushed to the phone and listed on the Wire page; nothing is added until it is approved |

## 14. Watching (`/?mode=watching`)

| Control                         | Must do                                                                                                                                             |
| ------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Freshly listed                  | An IPO in its first week sits above the table: name, symbol, days since listing, live price, change and IPO band; a click opens the instrument page |
| Freshly listed empty            | The panel is hidden when no stock listed in the last seven days                                                                                     |
| The table                       | Stocks only — there is no Funds panel; a fund is held, not watched                                                                                  |
| The row                         | Name, symbol and sessions, the tape, how far it fell, its state, who added it, and the lease left                                                   |
| The row click                   | Opens the name's instrument page, archived or watched                                                                                               |
| The filter                      | `All · Model · You` filters on the server, resets to page 1, and the count follows the filter                                                       |
| The pager                       | The same one as Audit: `Showing x–y of n`, the page size, and Previous/Next disabled at the ends                                                    |
| Removing the last row of a page | Steps back a page instead of showing an empty one                                                                                                   |
| The fund page                   | Carries no Watch button; a stock page outside the book does                                                                                         |
| The lease                       | Renews when the row's state changes — a name only waiting is not deleted mid-watch                                                                  |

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

| Date       | Build                   | Result      | Notes                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| ---------- | ----------------------- | ----------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 2026-11-20 | `v0.34.2`               | **partial** | Walked the door (setup, sign-in, sign-out, password change), the ledger long-term, the audit list and one expanded row, Settings · Money, and the Access page, at 1440 and 390 in both themes. Found and fixed in this session: the router guard registered before the router existed, so every page rendered blank (v0.34.0 -> v0.34.1); the dashboard poll, calls pager, settings read and notification test bypassed the bearer and a signed-in page could still say _401 sign in_; the sign-in card used a spacing token that does not exist, so it had no padding; the radius was one value for everything. Not walked here: the short-term book, the fund decisions, the instrument page's fill editor, archive/restore, and the remaining settings tabs. The MCP tools were exercised by tests and `curl`, not by a client.                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 2026-11-17 | Go port (`cmd/server`)  | **partial** | Walked the ledger (long and short-term), decisions (approve, cancel, reject), the instrument page (record 25 @ 250, correct 250→260, delete with the two-step arm), archive/restore, the audit page (schedule cards, filters, empty-filter copy, pager), and all six settings tabs (save survives reload: `poll_secs` 900→600), against a throwaway DB. Found and fixed: the UI calls `/api/instruments/{symbol}/analysis`, which the Go router did not serve (the page rendered only the shell); `indicators` was sent as `{}` instead of `null` when no bars exist, crashing the page on `toFixed`; the record-fill call passed an object where `api.recordTrade` takes positional arguments, so every fill was refused with _invalid body_. Server-side `POST /api/instruments {"code":"WIT"}` correctly answers 400 with the Indian-listing message. Not walked here: **mobile 390** (this browser harness has no viewport control) and **screenshot** (needs a visible desktop window); the add-dialog **Escape** did not close under `press_key` in this harness even with the search field focused; **search results** were unavailable because Yahoo answered `429` for the instrument-search request (the AMFI cache now stops the 1.5 MB refetch per keystroke). |
| 2026-11-13 | `92aa174` + this commit | **green**   | 9 sections walked at 1440 and 390. Found and fixed: the ledger's mode tabs (30px) and decision-filter icons (26px) were under the 40px touch target; the add dialog filtered foreign listings _after_ slicing and indexing, so clicking the second result added the first. Confirmed: approve opens pre-filled and posts (TCS 10 → 15 units), cancel writes nothing, reject writes a reason and moves no money, delete fill arms then deletes, Save survives a reload (`poll_secs` 600). The instrument page's chart is an in-page scroller (324px view over a 560px drawing), not a page overflow.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 2026-11-11 | `ebd2413` + this commit | **green**   | 9 pages, 60+ controls walked. Found and fixed: a US ADR could be added (nonsense `vs close`), the refresh status said _undefined headlines_, Archive used a native `confirm`, the currency select looked editable while locked, the reject form's submit duplicated the opener's label, and a filtered audit page said "No calls yet".                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
