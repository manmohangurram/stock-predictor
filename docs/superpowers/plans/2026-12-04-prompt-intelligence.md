# Plan — prompt intelligence

Implements `docs/superpowers/specs/2026-12-04-prompt-intelligence-design.md`. One slice of the
larger PR; the wire read and the IPO tracker come after, in the same pull request.

Every slice: `go build ./...`, `gofmt -l cmd internal`, `go vet ./...`, `go test ./...`,
`cd web && npx vitest run && npm run build`. A UI slice also needs screenshots at 1440 and 390 in
both themes.

---

## Slice 1 — `internal/tape`

New package, pure functions over `[]models.Bar` and `[]models.Headline`. No database, no clock
beyond the `now` argument, no network.

- `EventWindow(bars, headlines, now) string` — spec §3.
- `WeekendEffect(bars) (Stat, bool)` — spec §4, `ok` false when not significant.
- `formatVolume(int64) string` — the `12.3M` form, shared with the daily summary.

Tests: table-driven fixtures — a gap-down on 7× volume that does not reclaim (the HDFC shape), a
gap that reclaims, an event with no session yet, a short history, a holiday Monday, a week with no
Friday, a sample too small to be significant.

**Risk.** The "first bar strictly after the headline date" rule. A headline dated on a trading day
but published after the close must react the _next_ session, and a headline dated on a Saturday
must react the Monday. Both are covered by comparing the headline's day to the bar's day, not by
adding one day.

---

## Slice 2 — daily bars

`engine.formatDaily`: 20 sessions, `O H L C V`. One caller, one test.

**Risk.** The token budget. 20 lines at ~40 characters is about 200 tokens; check the rendered
prompt length against the current one before shipping, and drop back to 15 if it grows too far.

---

## Slice 3 — prompt wiring

- `internal/engine/engine.go`: `gathered` gains `eventWindow` and `weekendEffect`, computed in
  `gather` from `bars` and `news`.
- `internal/llm/prompts.go`: `PromptContext` gains `MarketContext`;
  `Render` fills `{{market_context}}`.
- `prompts/decide_v1.md`: the new section from spec §6.
- `prompts/plan_trade_v1.md`: the same lifecycle, plus the candidate line.
- Copy both to `internal/llm/prompts/` — the sync test is byte-exact.

**Risk.** A placeholder the renderer does not fill reaches the model literally. Check the sync test
and render a sample before calling it done.

---

## Slice 4 — the plan candidate line

`internal/llm/plan.go`: the trade-plan candidate line gains the volume multiple and the event's
age, using `tape.EventWindow`'s inputs rather than a second implementation.

---

## Slice 5 — the instrument page

- `internal/api`: the instrument analysis payload gains the weekend stat, computed through
  `tape.WeekendEffect`.
- `web/src/views/InstrumentView.vue`: a compact block under the indicators.
- Screenshots: desktop and phone, both themes.

---

## Slice 6 — `cmd/scenario`

Spec §8. JSON in, JSON out, no database. `-dry` renders the prompts without spending a call; a
scored run refuses a scenario whose indicators are not supplied.

The command is not imported by the server and adds no table.

---

## Deferred

The wire read (`watch_suggestions`, the headline triage, the article read, the confidence gate);
the IPO tracker; `plan_stock_v1`; computed candlestick labels.
