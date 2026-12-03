# Entry at the quote — implementation plan

Date: 2026-12-03
Spec: `docs/superpowers/specs/2026-12-03-entry-at-the-quote.md`
Research: `docs/research/2026-12-03-entry-timing-and-price.md`

## Task 1 — price primitives (`internal/llm`)

- `plan.go`: `Move.EntryBasis`, `Move.Reference`, `Move.Basis()`; `Quote{Price, ATR, At}`;
  `checkQuote` wired into `ValidatePlan` (new params `quotes map[string]Quote`,
  `limitBandATR float64`); `DefaultLimitBandATR`, `MaxAskedSymbols`.
- `prompts.go`: `RenderPlan(scope, now, …)`, `ClockLine`, `{{history_caption}}`, `{{features}}`.
- `orchestrate.go`: `RunInput.History Series` + `Features`; round 1 renders the series; round 2
  fetches `DeepSeries(mode)` and replaces it; `FormatHistory` delegates to `FormatSeries`.
- New `history.go`: `Series`, `FirstSeries`, `DeepSeries`, `SeriesCaption`, `DateOnly`,
  `Weekly`, `Tail`, `FormatSeries`.
- `parse.go` unchanged; `plan.go` parses `request_history`.

## Task 2 — providers (`internal/market`)

- `yahoo.go`: `rangeSpan` learns `1y` and `3y` (the old default would have silently returned
  366 days for `3y`).
- `fundamentals.go`: `Summary` prints up to three financial years; growth and valuation follow.

## Task 3 — the engine (`internal/engine`)

- `EngineDeps.DailyList` returns `[]benchmark.Pick`; `CandidateBlock` returns quotes.
- `planBookWith`: quote map, `offerBlock`, `addHeldQuotes`, ask-time render, one `request_history`
  round, marketable-limit rewrite, validation with quotes, outcome columns in `reason_json`.
- `pollInstrument` / `Advise`: `historyFor` + `featureLine` into `RunInput`.
- Helpers: `liveQuote`, `dailyBySymbol`, `marketable`, `planHistory`.

## Task 4 — the scan (`internal/trend`)

- `CandidateBlock`: cap at `scan_max_offers`; refresh every offered name; return quotes; print
  the live price and minute; the top four keep tape, headlines, web and a week of hourly bars.

## Task 5 — the list (`internal/benchmark`)

- `Pick.LineAt(price, atr, at, currency)`; `Line` stays for any other reader.

## Task 6 — settings (`internal/rules`)

- `Runtime`/`View`/`Defaults`/`Knobs`/`RuntimeFromMap`: `scan_max_offers`,
  `entry_slippage_pct`, `limit_band_atr`.
- `SettingsPatch` and `SetSettings` accept them; `RuntimeCheck` enforces the ranges.

## Task 7 — prompts

- `decide_v1.md`: `{{features}}`, the history block, the longer-view wording for `need_more`.
- `escalate_v1.md`: `{{history_caption}}`.
- `plan_stock_v1.md`, `plan_trade_v1.md`: clock, `entry_basis`, `reference`, `request_history`,
  and the JSON examples.

## Task 8 — the settings page

- `api.ts`, `settings-patch.ts`: the three fields.
- `SettingsView.vue`: "Self-funded windows" as its own box in Money; "What the short-term scan
  may offer" as its own box in Cadence (with offers); "Entry pricing" in Risk.

## Task 9 — tests

- `internal/llm/plan_test.go`: no-quote refusal, band refusal, limit needs an expiry, the trade
  book refuses a limit, a wrong reference, `request_history`.
- `internal/llm/history_test.go`: weekly folding, date-only formatting, the horizon table.
- Existing `ValidatePlan` call sites gain the two new arguments.

## Task 10 — gates

`go build ./...`, `go vet ./...`, `go test ./...`, `gofmt -l` on touched files,
`cd web && npx vitest run && npm run build && npm run format:check`.
