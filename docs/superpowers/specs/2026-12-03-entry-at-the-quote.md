# Entry at the quote — design

Date: 2026-12-03
Serves: "a suggestion arrives at the right time, at a price the owner can place"

## Problem

The plan call sees no clock, quotes prices cached at the start of the IST day, and copies the
model's typed entry into `signals` without checking it against the market. The owner places a
limit at the suggested number, so a price that is 1% off the quote is a dead suggestion.

## Decisions

### D1. The app prices a "now" order; the model does not

A move declares `entry_basis` (`"now"` or `"limit"`). For `"now"` the stored and displayed price
is `quote × (1 + entry_slippage_pct/100)` for a buy and `quote × (1 − …)` for a sell, rounded to
the ₹0.05 tick. The model's typed `price` is ignored; `reference` must match the quote within
0.2%, which is the read-the-line check. Silence means `"now"`.

### D2. A "limit" is a resting order, bounded and dated

For a long-book move only, `"limit"` keeps the model's price, requires `valid_until`, and must
sit within `limit_band_atr × ATR14` of the quote. The trade book refuses a resting limit: a
trade lives hours, not days. Funds never take a band (NAV has no intraday price).

### D3. Every offered name is quoted at ask time

Stock plan: `benchmark.DailyList` returns picks; the engine re-reads `Bars` for each offered
symbol and builds the line with the live price and ATR. Trade plan: `trend.CandidateBlock`
refreshes every offered name (capped by `scan_max_offers`) and returns the quotes. Held names
are quoted from the daily bars `refreshBook` just wrote. A move for a name with no quote is
refused.

### D4. The plan knows the time

`RenderPlan` takes `now` and substitutes `{{now}}` with `ClockLine`: day, IST minute, and
whether the exchange is open, opens at 09:15, or has closed. Pre-open the line says the prices
are the last close — which is true at the 09:05 ask.

### D5. Data horizons match the book

| Call | First round | After one ask |
|---|---|---|
| Long, per-stock | 1 year weekly (aggregated locally) | 3 years monthly |
| Long, plan | one line + indicators + financials | 1–2 names, 1 year weekly |
| Trade, plan | per-name line; top 4 also a week hourly | 1–2 names, a week hourly |
| Funds | none | none |

`llm.Series` carries bars, a caption and whether timestamps are dates. The escalation replaces
the series; it never stacks.

### D6. Fitted facts beside the chart

`{{features}}`: drawdown from the 52-week high, 3/6/12-month returns and distance to the 200-day
in ATRs. `Fundamentals.Summary` prints up to three financial years.

### D7. Settings

| Key | Default | Range | Used by |
|---|---|---|---|
| `entry_slippage_pct` | 0.1 | 0–1 | `marketable` in the engine |
| `limit_band_atr` | 2.0 | 0.5–10 | `ValidatePlan` |
| `scan_max_offers` | 10 | 3–30 | `trend.CandidateBlock` |

The Money tab gains a separate "Self-funded windows" box; the Cadence tab a separate "What the
short-term scan may offer" box; the Risk tab an "Entry pricing" box.

## Contract

```json
{"moves":[{"action":"BUY","symbol":"INFY.NS","qty":10,"price":1146.3,
  "entry_basis":"now","reference":1146.3,"stop":1100,"target":1250,"valid_until":null}]}
```

```json
{"request_history":["INFY.NS","TCS.NS"]}
```

## Acceptance

- A `"now"` move stores exactly the marketable limit; `reason_json` carries `entry_basis`,
  `reference`, `quote`, `quote_atr`, `quote_at`.
- A `"limit"` outside the band, or without an expiry, or in the trade book, is refused with the
  numbers in the message.
- A buy for a symbol absent from the quote map is refused.
- Both plan prompts render `{{now}}`; neither contains the literal.
- `go build`, `go vet`, `go test`, the web build and Prettier all pass.

## Out of scope

- Predicting a six-minute price.
- Watching whether a resting limit fills.
- A second escalation round.
- Any UI change to the suggestion cards themselves (the stored price is already placeable).
