# Plan — IPO tracking

Implements `2026-12-04-ipo-watching-design.md` as revised 2026-12-06 (decisions I1–I11 and N1–N5).
The last slice of the same PR.

Every slice: `go build ./...`, `gofmt -l cmd internal`, `go vet ./...`, `go test ./...`. Slices 5–8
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
```

`internal/ipo/ipo.go`: `Row`, `Input`, `Add` (upsert by name), `List`, `SetApplied`, `Remove`,
`Due`. Dates normalise to `YYYY-MM-DD`; `lists_at` is required; `symbol` is not.

Acceptance: a name added twice updates one row; a missing listing date is refused; a symbol can be
filled later without breaking the name key.

## Slice 2 — the NSE feed

`internal/ipo/feed.go`, called through `internal/httpx` with its User-Agent and the settings proxy:

- `Lookup(rt *rules.Runtime, query string) ([]Candidate, error)` reads
  `/api/all-upcoming-issues?category=ipo` and `/api/ipo-current-issue`, matches `companyName` and
  `symbol` case-insensitively, and merges the two lists by symbol.
- `Candidate` carries name, symbol, `price_low`/`price_high` (parsed from `"Rs.163 to Rs.172"` and
  `"Rs.81"`), lot, open, close, board (`Equity` / `SME`) and subscription when present.
- `Sheet(rt, symbol)` reads `/api/ipo-detail` for the lot and the minimum order.
- Dates arrive as `02-Dec-2026` and leave as `2026-12-02`.
- Nothing is polled; nothing is stored. A failure returns an error the handler turns into an empty
  candidate list, because the form is usable without it.

Acceptance: the Matangi sheet parses to band 163–172, lot 87, period 01–12-2026 to 03–12-2026; a
feed failure yields no candidates and no 500.

## Slice 3 — routing at status

`Mark(pool, name, outcome, qty, now)`:

- `allotted`: one transaction holding an instrument lookup-or-insert, `trades.RecordOn(…, SideBuy,
qty, applied_price, "IPO allotment at the issue price", now, models.ModeTrade)` and the row's
  `allotted_qty` / `status`. The Watching row for the symbol is removed in the same transaction.
  A refusal from `RecordOn` (ceiling, cash) rolls the status back.
- `not_allotted`: `watchlist.Add(pool, …, by: "user")`, then `status = not_allotted`. `ErrActive` and
  `ErrWatched` are success, not failure.
- `skip`: the status only.
- A row that already carries a terminal status is refused with `ErrRouted`.

Acceptance: one fill at the applied price in the trade purse; no second fill; not allotted leaves a
watch row; skipped leaves neither.

## Slice 4 — API

- `GET /api/ipos` — rows with `days_to_close` / `days_to_list` computed in IST, plus `today`.
- `POST /api/ipos` — add or update by name.
- `PATCH /api/ipos/:name` — `applied_qty`, `applied_price`, or an `outcome`.
- `DELETE /api/ipos/:name`.
- `GET /api/ipos/lookup?q=` — candidates, display only, no write.

Acceptance: `409` on a second outcome; `400` with a readable message when the listing date is missing.

## Slice 5 — the IPO tab

The Book page gains its fourth segment (`?mode=ipo`), and `IpoPanel.vue` is rewritten as a table with
the Stocks table's anatomy:

| Issue | Symbol | Information | Opens | Closes | Lists | Status | Actions |

- Information: `₹163–₹172 · lot 87 · 218.6×`.
- `applied_qty` and `applied_price` editable until `closes_at`; after it, **Allotted** (quantity
  defaults to the applied) and **Not allotted**.
- Empty state: one line and _Add an issue_; never a dead end.

Acceptance: 1440 and 390, light and dark; numbers right-aligned, names left, no horizontal scroll on
a phone.

## Slice 6 — the search popup

`TopSearch.vue` becomes an icon that opens a dialog: one field, two groups.

- **Instruments** — the existing `/api/search` (Yahoo). Choosing one navigates.
- **Issues** — Slice 4's lookup. Choosing one opens the application form, prefilled, with the
  listing date empty and required.

Keyboard: arrow keys within a group, Enter to choose, Escape to close, focus trapped while open.

Acceptance: one query returns both groups; choosing an issue opens the form with the band and dates
filled; the form will not save without a listing date.

## Slice 7 — retire _Add instrument_

The ledger header's `AddInstrument.vue` goes. A name enters the app one way: search → the instrument
page → **Record a fill**. The instrument page keeps its fill form, and an instrument created by a fill
is active (already true, `trades.RecordOn` sets it).

Acceptance: no "Add instrument" control anywhere; a stock added through search and a fill reaches the
ledger; the instrument page's fill form still works.

## Slice 8 — one home for pending suggestions

Watching's _Suggested watches_ group moves into the **Suggestions** tab, with the same approve and
reject; the group leaves Watching rather than appearing twice.

Acceptance: the same two pending rows appear in Suggestions, approving one adds the Watching row,
and Watching no longer renders the group.

## Slice 9 — tests

- Upsert by name does not duplicate; a symbol filled later keeps the row.
- `allotted` writes one fill at `applied_price`, mode `trade`, and removes the watch row.
- A fill refused for cash leaves the row pre-status.
- `not_allotted` writes one watch row; `skip` writes neither.
- The countdown is IST, not the server's zone.
- The feed parses a band (`Rs.163 to Rs.172`), a single price (`Rs.81`) and `02-Dec-2026`; a failure
  returns no candidates.
- No test touches the network: the feed is driven through `llm`-style fixture transport.

## Acceptance for the whole feature

The spec's §8, plus: the tab is a segment of the Book page and not a rail item; a skipped or deleted
row leaves nothing behind; marking twice is refused rather than double-counted; the search popup is
the only way an instrument or an issue enters the app.
