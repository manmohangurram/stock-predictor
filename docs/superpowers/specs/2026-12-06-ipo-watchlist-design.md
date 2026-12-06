# IPO watchlist — design

2026-12-06. Supersedes the first draft of this file, which carried a subscription field, a separate
watch mode, an equity-master gate and a search-popup redesign. None of that ships. The whole feature
is: **a qty 0 issue is a watch, and the listing date moves it.**

## 1. Intent

The owner follows issues he did not apply for. He adds one with `qty 0` and no price, and on its
listing day the issue row disappears and the stock appears in **Watching**. Nothing asks a model
anything, and nothing in the UI changes.

## 2. A qty 0 issue is a watch

No new status, no new column, no new table. The marker is `ipos.applied_qty = 0` with
`applied_price IS NULL`.

- `ipo.Save` already accepts it: `validate` rejects only a negative quantity, and `appliedPrice` may
  be null.
- `IpoDialog` already saves it: `ready` is name + listing date + a sane band, and `payload()` sends
  `applied_qty: Number(form.qty) || 0` and `applied_price: numberOrNull(form.price)`.
- `IpoDialog` opens on `0` and `0`. The bid lot no longer prefills the quantity, the band's high no
  longer prefills the price, and `+` adds one lot from zero, so an application is two clicks and a
  watch is none.

## 3. The listing-day pass

`pick.go` stops asking `watch_pick_v1` and applies one rule per row whose `lists_at` has arrived.

| Row at `lists_at <= today`       | Outcome                                                            |
| -------------------------------- | ------------------------------------------------------------------ |
| `applied_qty = 0`                | the `watchlist` row is inserted, then the `ipos` row is deleted    |
| `applied_qty > 0`, still applied | the `watchlist` row is inserted, the `ipos` row is kept and marked |
| `status = not_allotted`          | the `watchlist` row is inserted, the `ipos` row is kept and marked |
| `status = allotted`              | untouched — `Mark` already wrote the fill and deleted the watch    |

Rules:

- **A qty-0 row is deleted** because there is nothing left to record and nothing to click later.
- **A qty>0 row is kept** because the owner's late _allotted_ click must still win: `Mark` writes
  the short-term fill and deletes the watch in one transaction, and it only refuses a row that is
  already terminal. So the auto pass must not write `not_allotted`; it writes `outcome_reason` and
  `picked_at` and leaves `status = applied`.
- **No bars are required.** The trigger is the date, not a traded price, so a name that has not
  printed a bar still moves.
- **No symbol** → the row is skipped and the next poll retries.
- **Every due row settles in one pass**, each in its own transaction, so a failure leaves the rest
  untouched. There is no model call and so no reason to throttle to one row per poll.
- **`added_by = 'user'`.** The model no longer adds these rows, and the Watching filter has no third
  value; `watchlist.AddWith` already coerces anything that is not `model` to `user`.
- The lease is written as for any added row. An inactive instrument is created when the symbol has
  none, which is what keeps the watch row alive — `scan.Run` deletes a watch whose instrument is
  active.

## 4. A settled row is not due

`OutcomeDue` returns false when `picked_at` is set. Without that, a qty>0 row that was auto-assumed
wears the amber _Update status_ marker forever and `Due` re-lists it on every load. The row keeps
`status = applied`, so the late allotted click still passes `Mark`'s terminal check.

## 5. Deleted

| What                                                                                            | Where                                             |
| ----------------------------------------------------------------------------------------------- | ------------------------------------------------- |
| `Pick`, `evidence`, `listingPrice`, `listingBars`, `barInfo`, `Result`, `PickDeps`, `errNoBars` | `internal/ipo/pick.go`                            |
| the `watch_pick_v1` prompt                                                                      | `internal/llm/prompts/`, `prompts/`, `prompts.go` |
| `ipos.subscription` and the cache column it was copied from                                     | migration `0038`, `feed.go`, `IpoPanel.vue`       |
| the model-key gate                                                                              | `engine.PickIPO`                                  |

`settle` and `pickDueRows` stay, rewritten.

## 6. Renamed

`engine.PickIPO` → `engine.SettleIPO` and `ipo.PickDue` → `ipo.SettleDue`. One caller in
`cmd/server/pollLoop` and its two log lines. `PickDeps` goes: the pass needs a pool and a clock.

## 7. UI change: four lines in the dialog

`IpoDialog.vue` opens a new issue at quantity `0` and price `0`, stops prefilling the quantity from
bid lot and the price from the band's high, and floors the stepper at zero instead of a lot.
`IpoPanel.vue`, `LedgerView.vue` and `api.ts` are untouched. A qty-0 row renders as `0` under
Applied until it settles, and then it is gone.

## 8. Tests

`internal/ipo/ipo_test.go` loses the three fixture-transport tests with the transport. Replacements:

- a qty-0 row at its listing day is deleted and its symbol is in `watchlist`
- a qty-0 row before its listing day is untouched
- an applied qty>0 row at its listing day keeps the row and gains a watch
- a `not_allotted` row at its listing day gains a watch exactly once
- an `allotted` row is untouched
- a settled row is no longer `OutcomeDue`
- a late allotted click after settling writes the fill and removes the watch

## 9. Decisions

| #   | Question                            | Answer                                                               |
| --- | ----------------------------------- | -------------------------------------------------------------------- |
| W1  | Where does a followed issue live?   | The IPO segment, as a row with qty 0, until its listing day.         |
| W2  | New status, column or table?        | No. qty 0 is the marker.                                             |
| W3  | Does a model decide the watch?      | No. Every unresolved issue past its listing day is watched.          |
| W4  | Is a qty-0 row kept after settling? | No. Deleted, because there is nothing to record.                     |
| W5  | Is a qty>0 un-updated row kept?     | Yes, so the late allotted click still wins.                          |
| W6  | Does the move wait for a bar?       | No. The date is the trigger.                                         |
| W7  | Does it enter the book?             | No fill, so no position: a Watching row with an inactive instrument. |
| W8  | Is the subscription tracked?        | No. The column is dropped; nothing read it once the pick was gone.   |
| W9  | When does the pass run?             | From the poll loop, for every due row.                               |

## 10. Out of scope

A move at the close date, an IPOs table under Watching, merging Stocks and Funds, renaming the
Watching segment, the search-popup redesign, subscriptions, and buying on listing.
