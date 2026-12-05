# Plan — IPO watching

Implements `docs/superpowers/specs/2026-12-04-ipo-watching-design.md` with the §7 proposed answers
accepted (I1–I11). The last slice of the same PR.

Every slice: `go build ./...`, `gofmt -l cmd internal`, `go vet ./...`, `go test ./...`. The UI
slice needs screenshots at 1440 and 390 in both themes.

---

## Answers taken from the spec

- Manual entry, plus a display-only lookup (I1, I7).
- The panel lives inside the Watching segment, not a new rail item (I2).
- Two facts: `applied` before listing, `allotted` at listing (I3).
- Allotted → a fill at the **issue price**, mode `long`. A skipped issue bought on listing day is a
  market fill, mode `trade` (I4).
- Not allotted → a Watching row, state `watching`, for the scan to promote at the turn (I5).
- Skipping routes nowhere and writes no watchlist row (I6).
- No feed; the issue's symbol is not in the wire universe (I8).
- `allotted` equal to `applied_qty` is the same row with status `LISTED` (I9); the issue price is
  kept (I10); a shortfall is simply a smaller `allotted` (I11).

## Slice 1 — schema and store

Migration `0037_ipos.sql`:

```sql
CREATE TABLE IF NOT EXISTS ipos (
    id           TEXT PRIMARY KEY,
    symbol       TEXT NOT NULL UNIQUE,
    name         TEXT NOT NULL,
    issue_price  REAL NOT NULL,
    applied_qty  REAL NOT NULL DEFAULT 0,
    allotted_qty REAL NOT NULL DEFAULT 0,
    opens_at     TEXT NOT NULL,
    closes_at    TEXT NOT NULL,
    lists_at     TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'open', -- open | applied | allotted | not_allotted | listed | skipped
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ipos_by_listing ON ipos (lists_at);
```

`internal/ipo/ipo.go`: `Row`, `Input`, `Add` (upsert by symbol), `List`, `Patch`, `Remove`,
`Due` (applied issues whose `lists_at` has passed).

## Slice 2 — routing at listing

`Mark(symbol, outcome)`: `allotted` records one buy fill at `issue_price`, mode `long`, through the
same `trades::record` path; `not_allotted` admits a Watching row via `watchlist.Add`. Both are one
transaction each and are refused when the row already reached a terminal state. `skip` writes
nothing.

## Slice 3 — API

- `GET /api/ipos` — open and applied issues with an IST countdown.
- `POST /api/ipos` — add or update by symbol.
- `PATCH /api/ipos/:symbol` — applied quantity, allotted quantity, mark allotted / not allotted /
  skip.
- `DELETE /api/ipos/:symbol`.
- `POST /api/ipos/lookup` — display only, no write.

## Slice 4 — UI

The Watching segment gains an **IPOs** panel above the tables:

- a row per issue: name, symbol, issue price, applied/allotted, the IST countdown to close or
  listing, and a status tag;
- an "Add an issue" inline form (symbol, name, price, dates, applied quantity);
- at listing, `Allotted` (with the quantity) records the fill and offers "Record the fill", while
  `Not allotted` admits the Watching row; `Skip` is refused once the issue has routed;
- the panel is hidden when there are no issues and the watching tables are empty.

## Slice 5 — tests

- Upsert by symbol does not duplicate.
- Allotted records one fill at the issue price and no second one.
- Not allotted admits a Watching row; skip writes neither.
- A partial allotment is one row with a smaller `allotted`.
- The countdown uses IST, not the server's zone.

## Acceptance

The spec's §8, plus: the panel is inside Watching, not a new rail item; a skipped issue leaves no
watchlist row; marking allotted twice is refused rather than double-counted; no test touches the
network.
