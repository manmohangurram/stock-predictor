# Plan — IPO tracking

Implements `2026-12-04-ipo-watching-design.md` as revised 2026-12-06 (decisions I1–I11, N1–N7).
The last slice of the same PR.

Every slice: `go build ./...`, `gofmt -l cmd internal`, `go vet ./...`, `go test ./...`. Slices 6–8
need screenshots at 1440 and 390 in both themes.

**The schema has not shipped.** `0037_ipos.sql` exists in the working tree from the abandoned panel
inside Watching, and is rewritten by Slice 1 rather than added to. The same goes for `internal/ipo`,
`internal/api/handlers_ipo.go`, `IpoPanel.vue` and the `api.ts` additions: none of them are committed,
so they are reshaped, not amended.

---

## Slice 1 — schema and store

Migration `0037_ipos.sql`, replacing the file in the tree:

```sql
CREATE TABLE IF NOT EXISTS ipos (
    id            TEXT PRIMARY KEY,
    symbol        TEXT,
    name          TEXT NOT NULL,
    price_low     REAL,
    price_high    REAL,
    lot           REAL,
    applied_qty   REAL NOT NULL DEFAULT 0,
    applied_price REAL,
    allotted_qty  REAL NOT NULL DEFAULT 0,
    subscription  REAL,
    opens_at      TEXT,
    closes_at     TEXT,
    allots_at     TEXT,
    lists_at      TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'applied',
    outcome_reason TEXT,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ipos_by_listing ON ipos (lists_at);
CREATE INDEX IF NOT EXISTS ipos_by_symbol ON ipos (symbol);
CREATE UNIQUE INDEX IF NOT EXISTS ipos_by_name ON ipos (name COLLATE NOCASE);

CREATE TABLE IF NOT EXISTS nse_ipos (
    symbol       TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    price_low    REAL,
    price_high   REAL,
    board        TEXT,
    opens_at     TEXT,
    closes_at    TEXT,
    status       TEXT,
    subscription REAL,
    synced_at    TEXT NOT NULL
);
```

`ipos` is the owner's record. `nse_ipos` is a cache: no owner intent, emptied by the next sync.
`ipos.subscription` is the copy that survives that; `ipos.outcome_reason` holds the pick's sentence.
Statuses are `applied | allotted | not_allotted` — a row exists because money was sent, so there is
no `open` and no `skipped`.

`internal/ipo/ipo.go`: `Row`, `Input`, `Add` (upsert by name), `List`, `SetApplied`, `Remove`,
`Due`. Dates normalise to `YYYY-MM-DD`; `lists_at` is required; `symbol` is not.

Acceptance: a name added twice updates one row; a missing listing date is refused; a symbol can be
filled later without breaking the name key.

## Slice 2 — the feed and the cache

`internal/ipo/feed.go`, every call through `internal/httpx` (its User-Agent, the settings proxy):

- `Sync(pool, rt, now)` reads `/api/all-upcoming-issues?category=ipo` and `/api/ipo-current-issue`,
  merges them by symbol, and **replaces** `nse_ipos` inside one transaction: `DELETE` then `INSERT`.
  A failure rolls back and leaves yesterday's rows in place.
  In the same transaction, and before the commit, today's figure is copied onto every tracked row:

  ```sql
  UPDATE ipos
     SET subscription = COALESCE(
          (SELECT n.subscription FROM nse_ipos n WHERE n.symbol = ipos.symbol), subscription);
  ```

  So a symbol that is in the owner's book only keeps yesterday's number, and one that is gone from
  NSE's list keeps the last figure it had — which is the final one, because NSE drops an issue a few
  days after the close.

- `Lookup(pool, query)` is a `LIKE` over `nse_ipos` on name and symbol. No network, ever.
- `Sheet(rt, symbol)` reads `/api/ipo-detail` for the bid lot and minimum order, once, when a
  candidate is chosen — neither list endpoint carries the lot.

Parsing: `"Rs.163 to Rs.172"` → `price_low 163`, `price_high 172`; `"Rs.81"` → both 81;
`02-Dec-2026` → `2026-12-02`. Subscription is `noOfTime` on the current list, the combined figure; it
is a string or absent, parses to a float, and absent never overwrites a stored value.

Acceptance: the Matangi sheet parses to band 163–172, lot 87, period 01–03 Dec; a failed fetch
leaves the cache and the tracked subscription untouched and returns the error; `Lookup` answers with
the network down; an issue that has left NSE's list keeps the figure from its last sync.

## Slice 3 — the daily run

A new run kind, so the strip can show it and a person can start it:

- `runs.Prompt` gains `IPO = "ipo"`, `runs.ManualKind` gains `ManualIPO`.
- `engine.SyncIPOs(deps, now, force)`: skips unless the IST day's marker `ipo_sync_last` is unset and
  the slot (first tick at or after 08:30 IST) is open; writes the marker on success; returns a summary
  (`"ipo list: 21 issues"`).
- `pollLoop` calls it beside `WireRead`, and `runManual` answers `ManualIPO` with a forced sync.
- `GET /api/schedule` gains an `ipo` entry: label _IPO list_, rule _once a day at 08:30 IST_, next due
  from the marker, last run from a newer of the marker and a manual run.
- The strip's grid already holds six cards at three per row, so it fills rather than wraps awkwardly.

Acceptance: one sync a day; a manual run forces it; the marker is written only on success; the card
shows last ran and next due.

## Slice 4 — routing at status, and the review on the listing day

`internal/ipo/pick.go` and a new prompt `prompts/watch_pick_v1.md`:

- `Pick(rt, row) (Result, error)` renders the issue block (§5.3 of the spec: name, symbol, band,
  applied qty and price, subscription, listing price and the sessions since it), calls through the
  same `llm` path as every other prompt, and parses
  `{"watch": bool, "confidence": string, "reason": string}`. It is not `watch_v1`, which screens a
  batch that already has a six-month series.
- The reply is stored in `api_calls` like any other call, so the argument is readable on Audit.
- `AGENTS.md`'s list of prompt files gains `watch_pick_v1`.

`Mark(pool, name, outcome, qty, now)` — no model call anywhere in it:

- `allotted`: one transaction holding an instrument lookup-or-insert, `trades.RecordOn(…, SideBuy,
qty, applied_price, "IPO allotment at the issue price", now, models.ModeTrade)` and the row's
  `allotted_qty` / `status`. The Watching row for the symbol is removed in the same transaction.
  A refusal (ceiling, cash) rolls the status back.
- `not_allotted`: `status` and nothing else. The review is a separate pass.
- A row already carrying a terminal status is refused with `ErrRouted`.

`PickDue(pool, rt, now)` runs from `pollLoop` after each poll and is the only caller of `Pick`:

- Selects rows with `status = 'not_allotted'`, `lists_at <= today` (IST), `picked_at IS NULL`, and at
  least one daily bar on or after `lists_at`. A row whose outcome was never set is never selected.
- For each: `Pick`, then one transaction writing `picked_at`, `outcome_reason`, and — when the
  answer was watch — `watchlist.AddWith(…, by: "model")`. `ErrActive` and `ErrWatched` are success:
  the name is already somewhere.
- A failure (no reply, timeout, unparseable JSON) **still watches the name**, records the failure as
  the reason, and leaves `picked_at` null so the next poll retries.
- Guarded so a poll never waits: at most one review per poll, and the pass is skipped while another
  is in flight.

Acceptance: one fill at the applied price in the trade purse; no second fill; `not_allotted` writes
no watch row by itself; the row is reviewed once the listing day's bar exists, not before; a row
with no outcome is never reviewed; a model that does not answer still leaves a Watching row and is
retried.

## Slice 5 — API

- `GET /api/ipos` — rows with `days_to_close` / `days_to_list` computed in IST, plus `today` and the
  cache's `synced_at`.
- `POST /api/ipos` — add or update by name; carries `applied_qty` and `applied_price` because adding
  is applying.
- `PATCH /api/ipos/:name` — `applied_qty`, `applied_price`, or `{"outcome": "allotted" |
"not_allotted"}`. The reply says what the outcome did (`{"filled": true}`), not what a review
  will decide later.
- `DELETE /api/ipos/:name`.
- `GET /api/ipos/lookup?q=` — candidates from the cache, display only.
- `POST /api/ipos/sheet` — one `ipo-detail` call for a chosen symbol; returns the lot.
- `POST /api/ipos/sync` — runs Slice 3 by hand, through the manual-run channel.

Acceptance: `409` on a second outcome; `400` with a readable message when the listing date is
missing; a lookup with the network down still answers; a `not_allotted` mark returns immediately,
without waiting on a model.

## Slice 6 — the IPO tab

The Book page gains its fourth segment (`?mode=ipo`); `IpoPanel.vue` is rewritten as a table with the
Stocks table's anatomy:

| Issue | Band | Bidding | Lists | Applied |

- **Issue**: name and symbol. No badge rides here.
- **Band**: `₹163.00 – ₹172.00` with `218.7×` under it. **Applied**: `87` with `at ₹172.00` under it.
- **Bidding**: the window in one cell — `01 – 03 Dec`, `28 Nov – 02 Dec` across a month boundary.
- **Lists**: the listing date with the status under it, in the app's tinted pill — green **Allotted**,
  graphite **Not allotted**, amber **Update status** when the allotment date has passed with nothing
  set. No countdown, and no icon beside the name.
- **No lot column.** The lot is the applied quantity's starting value, not a fact of its own.
- The whole row opens the dialog (below); there are no per-row buttons and no web link.
- Phone: band and bidding drop away; the issue, the listing date with its status, and what was
  applied for remain — three columns, as the Watching table keeps three.
- Head: _list synced 2 h ago_ and **Refresh**. No add button — see Slice 7. Empty state: one line
  naming the door, _No issue tracked. Search for one, ⌘K_.

`IpoDialog.vue` is the one form, opened by a search result (Slice 7) and by a row:

- Order: name and symbol on one row; then band low/high, opens/closes, allotment/lists two to a
  row; then one row of three — **applied qty** (a stepper moving by the lot, starting at one lot),
  **applied price**, and **Costs**, the product, read-only. There is no lot field.
- Adding: lookup by name fills the facts; the quantity and the price are the owner's; the listing
  date is required. The outcome row is present but inert.
- Editing: every field editable until the close; after it, **Allotted** and **Not allotted**. The
  mark is instant — no model call waits on it; the review happens on the listing date (Slice 4).
- Two columns from 561px up; the body scrolls and the footer stays put, so the dialog never overflows
  a 390×844 screen.

Acceptance: 1440 and 390, light and dark; numbers right-aligned, names left, header and cell edges
measured with `getBoundingClientRect()`, `scrollWidth === clientWidth`; a row opens the dialog with
the row's values; the dialog fits 390 without clipping its footer.

## Slice 7 — the search is the only door

`TopSearch.vue` loses its 260px bar and keeps **only the icon button**, which opens the dialog. One
field, two groups:

- **Instruments** — the existing `/api/search` (Yahoo). Choosing one navigates to the instrument page,
  where **Record a fill** already lives.
- **Issues** — Slice 5's lookup. Choosing one opens the application popup, prefilled from the cache,
  with the lot fetched for that symbol and the listing date empty and required. When the query
  matches nothing, the same popup opens empty for a hand-typed issue.

Keyboard: `⌘K`/`/` open it, arrows move within a group, Enter chooses, Escape closes, focus trapped.

Acceptance: no add button on any page; one query returns both groups; choosing a stock lands on its
page; choosing an issue opens the form with the band and dates filled; the form will not save without
a listing date; the header shows an icon, not a field.

## Slice 8 — retire every add button

`AddInstrument.vue` and the IPO panel's add button both go, and the page headers keep only
**Refresh**. A name enters the app one way: search → the instrument page → **Record a fill**; an
issue enters one way: search → the popup. An instrument created by a fill is active (already true,
`trades.RecordOn` sets it).

Acceptance: no "Add instrument" or "Add an issue" control anywhere; a stock added through search and
a fill reaches the ledger; an issue added through search reaches the IPO tab; the instrument page's
fill form still works. `docs/testing/flows.md` §2 and §4 are rewritten to match: the ledger's
_Add instrument…_ row goes, and the dialog section becomes the search popup.

## Slice 9 — one home for pending suggestions

Watching's _Suggested watches_ group moves into the **Suggestions** tab, with the same approve and
reject; the group leaves Watching rather than appearing twice.

Acceptance: the same two pending rows appear in Suggestions, approving one adds the Watching row, and
Watching no longer renders the group.

## Slice 10 — tests

- Upsert by name does not duplicate; a symbol filled later keeps the row.
- `allotted` writes one fill at `applied_price`, mode `trade`, and removes the watch row.
- A fill refused for cash leaves the row pre-status.
- `not_allotted` writes the status and no watch row, and returns without calling a model.
- `PickDue` reviews a not-allotted row only once the listing day's bar exists, and not before.
- A not-allotted row with `picked_at` set is not reviewed again.
- A row with no outcome is never reviewed, even after its listing date.
- A review with a watch verdict writes one watch row and stores the reason; a pass writes none and
  still stores the reason.
- A review whose transport fails still writes one watch row, says so, and leaves `picked_at` null so
  the next poll retries.
- A second outcome on the same row is `ErrRouted`.
- A sync that no longer lists a tracked symbol keeps its `subscription`; a null `noOfTime` never
  overwrites a stored figure; a failed sync leaves both the cache and the figures as they were.
- The bidding window renders as one cell (`01 – 03 Dec`, and `28 Nov – 02 Dec` across months).
- The status sits under the listing date as a tinted pill, and **Update status** appears once the
  allotment date has passed with no outcome.
- The feed parses a band (`Rs.163 to Rs.172`), a single price (`Rs.81`), `02-Dec-2026`, and both
  lists merged by symbol.
- `Sync` replaces the cache in one transaction; a mid-sync failure leaves the previous rows.
- `Lookup` answers from the table with the transport stubbed to fail.
- No test touches the network: the feed and the pick are driven through the `llm`-style fixture
  transport.

## Acceptance for the whole feature

The spec's §8, plus: the tab is a segment of the Book page and not a rail item; a deleted row leaves
nothing behind; marking twice is refused rather than double-counted; the search popup is the only
way an instrument or an issue enters the app; a day's search never waits on NSE; a missed
allotment's watch row appears on the listing day, and only because one model call said it should.
