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
    opens_at      TEXT,
    closes_at     TEXT,
    allots_at     TEXT,
    lists_at      TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'open',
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

`internal/ipo/ipo.go`: `Row`, `Input`, `Add` (upsert by name), `List`, `SetApplied`, `Remove`,
`Due`. Dates normalise to `YYYY-MM-DD`; `lists_at` is required; `symbol` is not.

Acceptance: a name added twice updates one row; a missing listing date is refused; a symbol can be
filled later without breaking the name key.

## Slice 2 — the feed and the cache

`internal/ipo/feed.go`, every call through `internal/httpx` (its User-Agent, the settings proxy):

- `Sync(pool, rt, now)` reads `/api/all-upcoming-issues?category=ipo` and `/api/ipo-current-issue`,
  merges them by symbol, and **replaces** `nse_ipos` inside one transaction: `DELETE` then `INSERT`.
  A failure rolls back and leaves yesterday's rows in place.
- `Lookup(pool, query)` is a `LIKE` over `nse_ipos` on name and symbol. No network, ever.
- `Sheet(rt, symbol)` reads `/api/ipo-detail` for the bid lot and minimum order, once, when a
  candidate is chosen — neither list endpoint carries the lot.

Parsing: `"Rs.163 to Rs.172"` → `price_low 163`, `price_high 172`; `"Rs.81"` → both 81;
`02-Dec-2026` → `2026-12-02`. Subscription is `noOfTime` on the current list, the combined figure.

Acceptance: the Matangi sheet parses to band 163–172, lot 87, period 01–03 Dec; a failed fetch
leaves the cache intact and returns the error; `Lookup` answers with the network down.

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

## Slice 4 — routing at status

`Mark(pool, name, outcome, qty, now)`:

- `allotted`: one transaction holding an instrument lookup-or-insert, `trades.RecordOn(…, SideBuy,
qty, applied_price, "IPO allotment at the issue price", now, models.ModeTrade)` and the row's
  `allotted_qty` / `status`. The Watching row for the symbol is removed in the same transaction.
  A refusal (ceiling, cash) rolls the status back.
- `not_allotted`: `watchlist.Add(pool, …, by: "user")`, then `status = not_allotted`. `ErrActive` and
  `ErrWatched` are success, not failure.
- `skip`: the status only.
- A row already carrying a terminal status is refused with `ErrRouted`.

Acceptance: one fill at the applied price in the trade purse; no second fill; not allotted leaves a
watch row; skipped leaves neither.

## Slice 5 — API

- `GET /api/ipos` — rows with `days_to_close` / `days_to_list` computed in IST, plus `today` and the
  cache's `synced_at`.
- `POST /api/ipos` — add or update by name.
- `PATCH /api/ipos/:name` — `applied_qty`, `applied_price`, or an `outcome`.
- `DELETE /api/ipos/:name`.
- `GET /api/ipos/lookup?q=` — candidates from the cache, display only.
- `POST /api/ipos/sheet` — one `ipo-detail` call for a chosen symbol; returns the lot.
- `POST /api/ipos/sync` — runs Slice 3 by hand, through the manual-run channel.

Acceptance: `409` on a second outcome; `400` with a readable message when the listing date is
missing; a lookup with the network down still answers.

## Slice 6 — the IPO tab

The Book page gains its fourth segment (`?mode=ipo`); `IpoPanel.vue` is rewritten as a table with the
Stocks table's anatomy:

| Issue | Symbol | Information | Opens | Closes | Lists | Status | Actions |

- Information: `₹163–₹172 · lot 87 · 218.6×`.
- `applied_qty` and `applied_price` editable until `closes_at`; after it, **Allotted** (quantity
  defaults to the applied) and **Not allotted**.
- Head: _list synced 2 h ago_ and **Refresh** (the manual sync).
- Empty state: one line and _Add an issue_; never a dead end.

Acceptance: 1440 and 390, light and dark; numbers right-aligned, names left, no horizontal scroll on
a phone.

## Slice 7 — the search popup

`TopSearch.vue` becomes an icon that opens a dialog: one field, two groups.

- **Instruments** — the existing `/api/search` (Yahoo). Choosing one navigates.
- **Issues** — Slice 5's lookup. Choosing one opens the application form, prefilled from the cache,
  fetches the lot for that symbol, and leaves the listing date empty and required.

Keyboard: arrows within a group, Enter to choose, Escape to close, focus trapped while open.

Acceptance: one query returns both groups; choosing an issue opens the form with the band and dates
filled; the form will not save without a listing date.

## Slice 8 — retire _Add instrument_

The ledger header's `AddInstrument.vue` goes. A name enters the app one way: search → the instrument
page → **Record a fill**. An instrument created by a fill is active (already true, `trades.RecordOn`
sets it).

Acceptance: no "Add instrument" control anywhere; a stock added through search and a fill reaches the
ledger; the instrument page's fill form still works.

## Slice 9 — one home for pending suggestions

Watching's _Suggested watches_ group moves into the **Suggestions** tab, with the same approve and
reject; the group leaves Watching rather than appearing twice.

Acceptance: the same two pending rows appear in Suggestions, approving one adds the Watching row, and
Watching no longer renders the group.

## Slice 10 — tests

- Upsert by name does not duplicate; a symbol filled later keeps the row.
- `allotted` writes one fill at `applied_price`, mode `trade`, and removes the watch row.
- A fill refused for cash leaves the row pre-status.
- `not_allotted` writes one watch row; `skip` writes neither.
- The countdown is IST, not the server's zone.
- The feed parses a band (`Rs.163 to Rs.172`), a single price (`Rs.81`), `02-Dec-2026`, and both
  lists merged by symbol.
- `Sync` replaces the cache in one transaction; a mid-sync failure leaves the previous rows.
- `Lookup` answers from the table with the transport stubbed to fail.
- No test touches the network: the feed is driven through `llm`-style fixture transport.

## Acceptance for the whole feature

The spec's §8, plus: the tab is a segment of the Book page and not a rail item; a skipped or deleted
row leaves nothing behind; marking twice is refused rather than double-counted; the search popup is
the only way an instrument or an issue enters the app; a day's search never waits on NSE.
