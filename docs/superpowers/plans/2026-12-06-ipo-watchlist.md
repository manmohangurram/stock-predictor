# Plan — IPO watch from the listing date

Implements `2026-12-06-ipo-watchlist-design.md`. One PR, no migration, no new table.

Every slice: `go build ./...`, `gofmt -l cmd internal`, `go vet ./...`, `go test ./...`. Slice 4 also
runs `cd web && npx vitest run && npm run build && npm run format:check`.

---

## Slice 1 — the listing-day pass

`internal/ipo/pick.go` is rewritten. It keeps `settle` and `pickDueRows` and loses the model:

- `Pick`, `Result`, `PickDeps`, `evidence`, `listingPrice`, `listingBars`, `barInfo`, `errNoBars`,
  `humanDay`, `plural`, `hashOf`, `jsonBlock` and `pickPrompt` are deleted. So are the `llm`,
  `provider`, `encoding/json` and `fmt` imports.
- `pickDueRows(pool, now)` takes every row that is not `allotted` and has no `picked_at`, whose
  `lists_at` has arrived and which has a symbol. The `listingBars` check is gone.
- `settle(pool, row, now)` writes the watch row and then either deletes the issue (qty 0) or marks
  it (`outcome_reason` + `picked_at`, `status` untouched), in one transaction.
- `SettleDue(pool, now) (bool, string, error)` settles every due row, each in its own transaction,
  and returns a count note. `PickDue` is gone.
- The watch row is written with `added_by = 'user'` and the usual six-month lease, creating an
  inactive instrument when the symbol has none.

`internal/ipo/ipo.go`: `OutcomeDue` returns false once `picked_at` is set.

## Slice 2 — the loop hook

- `engine.PickIPO` → `engine.SettleIPO`, no `rules.ModelConfigFor`, no key check.
- `cmd/server/main.go` pollLoop: the call and its two log lines say settle, not review.

## Slice 3 — `watch_pick_v1` is deleted

- `internal/llm/prompts.go`: the `templates` entry goes.
- `prompts/watch_pick_v1.md` and `internal/llm/prompts/watch_pick_v1.md` are removed.

## Slice 4 — the dialog opens on a watch

`web/src/components/IpoDialog.vue`:

- A new row opens with quantity `0` and no price; the band's high no longer prefills the applied
  price.
- `applyDetail` no longer copies the bid lot into the quantity.
- `+` adds one lot from zero, `−` stops at zero, and the quantity's floor is zero rather than a lot.

## Slice 5 — tests

`internal/ipo/ipo_test.go`: the fixture transport, `replying`, `fakeModel` and the three review
tests go. Added:

- a qty-0 row at its listing day is deleted and its symbol is in `watchlist`
- a qty-0 row before its listing day is untouched
- an applied qty>0 row at its listing day keeps the row, gains a watch, and is not due
- a `not_allotted` row is watched exactly once
- an `allotted` row is untouched by the pass
- a late allotted click after settling writes the fill and removes the watch

## Slice 6 — docs

- `AGENTS.md`: the prompt list loses `watch_pick_v1`.
- `docs/testing/flows.md` §12: the review rows become the date rule, and the qty-0 flow is added.
- `CHANGELOG.md`: one entry.
