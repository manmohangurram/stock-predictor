# Suggestions at the right time and the right price

Date: 2026-12-03
Status: implemented in this branch (v1.5.0)

## The question

A book-level plan once offered TRENT at 3,450 while the market was 3,420. The owner places a
limit at (or very near) the number on the card, so that suggestion was dead on arrival. Two
separate defects were behind it, and neither was a lack of model intelligence:

1. **The plan prompt had no clock and no live price.** `RenderPlan` substituted `book`, `cap`,
   `cash`, `currency`, `limits`, `candidates` and `fundamentals`, and nothing else. The stock
   plan's candidates came from `benchmark.DailyList`, which caches one `Pick.Close` per IST day,
   so a 13:15 ask quoted the 09:05 price. The trade list had the same shape: `trend.dailyList`
   is cached per IST day and only the first four candidates were re-quoted.
2. **Nothing checked the price against the market.** `ValidatePlan` checked sides, quantity,
   cash, limits and expiry. A model-typed entry was copied into `signals` verbatim.

## What the literature says

- **Quantformer (arXiv:2404.00424)** and **Qlib (arXiv:2009.11189)**: labelled, fitted factors
  beat prose. The useful tokens are computed features (drawdown, distance to the 200-day in
  ATRs, returns over the book's own horizons), not a wall of raw bars.
- **TradingAgents (arXiv:2412.20138)**: role separation and an explicit risk stage improve
  decisions; the risk stage is exactly "is this price one I could deal at".
- **Lopez-Lira & Tang (arXiv:2304.07619)**: the tradable edge is in ranking and follow-through,
  not in a fill price. So the app should make the price *placeable* and let the stop do the
  work, rather than ask the model for a price forecast.
- **FinMem (arXiv:2311.13743)**: layered memory and own-outcome feedback. The outcome columns
  added to `reason_json` (`quote`, `quote_atr`, `quote_at`, `entry_basis`) are the first layer
  of that ledger.

No model can call the direction of a six-minute move. For a liquid Nifty-100 name, six minutes
is roughly 0.1–0.2% of a session, well inside one ATR. The correct response to the owner's
five-minute buffer is a **marketable limit**, not a forecast: the quote plus a small allowance
for a buy, minus it for a sell. A limit is a ceiling, not the price paid, so the order fills at
the best available price.

## What changed

- The plan prompts carry `{{now}}`, rendered as IST time plus whether the exchange is open.
- Every offered candidate is quoted at ask time. The stock list is re-quoted symbol by symbol;
  the trade list re-reads every name it offers; held names are quoted from the bars the book
  refresh just wrote.
- The candidate line carries the quote, the minute and the ATR the band is measured in.
- A `"now"` move is priced by the app at `quote × (1 + slippage)` for a buy and
  `quote × (1 − slippage)` for a sell. The model's typed number is ignored; `reference` is
  checked against the quote, which is the "did you read the line" test.
- A `"limit"` move keeps the model's price, must sit within `limit_band_atr` (default 2) of the
  quote, and needs `valid_until`. The trade book may not rest a limit at all.
- The data horizons match the book: the long book reads a year of weeks first and may ask for
  three years of months; the trade book reads a week of hours first and may ask for three
  months of days. Plans may ask for one or two names, once.
- Fundamentals print up to three financial years instead of one; the data is already fetched.
- A fitted line accompanies the indicators: drawdown from the 52-week high, 3/6/12-month
  returns and distance to the 200-day in ATRs.

## What this deliberately does not do

- It does not predict a fill price. The band bounds invention; the market decides the fill.
- It does not add prose to the prompts. The new blocks are numbers and one clock line.
- It does not fine-tune a price model on four symbols, and it does not offer an unbounded
  "market" entry.
- It does not add a second escalation round: one ask, then the plan must answer.

## How success is measured

- Every `"now"` entry is within one tick of the quote by construction; the stored
  `entry_basis` and `quote` make it auditable.
- A `"limit"` is always inside the band and always carries an expiry.
- No plan can move a name that was not quoted at that ask.
- Quote age is recorded per move, so slippage and fill rate can be reviewed from `reason_json`
  before any further prompt work.
