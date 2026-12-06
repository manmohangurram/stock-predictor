# Prompt intelligence — the event window and the effect lifecycle

Companion to `docs/superpowers/specs/2026-10-27-stock-predictor-design.md`. Binding for the
`decide_v1` and `plan_trade_v1` prompts and for the two computed blocks they read.

---

## 1. Intent

The suggestions extrapolate the tape. Two failures, both from the same missing data:

- a stock has risen for a few sessions, so the model assumes continuation;
- a stock has fallen after a result, so the model calls it a downtrend — when it is event drift that
  exhausts and stabilises.

Neither is fixable in prose. `prompts/decide_v1.md` already tells the model that "an orderly move on
rising volume is conviction" and "a headline about something the price already did yesterday is
history" — but the data it receives is **ten closing prices**. It cannot see a gap, a volume
multiple, or the path after an event, so it reasons over the only thing it has: direction.

This change gives it the event, the reaction to the event, and the path since — and teaches it the
lifecycle in words.

---

## 2. What the model sees today

| Block               | Content                                                                   | Source                                 |
| ------------------- | ------------------------------------------------------------------------- | -------------------------------------- |
| `{{daily_summary}}` | `2024-01-16 839.60, 2024-01-17 768.80, …` — **close only**, 10 sessions   | `engine.formatDaily(bars, 10)`         |
| `{{price_window}}`  | intraday 15-minute OHLCV, last `PROMPT_WINDOW_HOURS` (default 4 h)        | `engine.formatWindow`                  |
| `{{price_history}}` | `date open high low close volume`, the longer view, but **only if asked** | `PromptContext.PriceHistory`           |
| `{{headlines}}`     | `[id] title — publisher, date`                                            | `engine.storedHeadlines`, 7-day window |

So volume exists in the world and is withheld from the daily view; and the headlines carry no link
to the session they moved.

---

## 3. The event window

Computed from the instrument's daily bars and its stored headlines; pure, no network.

**Choosing the event.** The newest stored headline that names the instrument. Its date `d` gives the
**event session**: the first daily bar strictly after the end of `d` (a headline dated 16 Jan moves
the 17 Jan session). If no bar follows `d`, there is no event yet and the block says so.

**What the block states**

- the headline (trimmed to 90 characters), publisher and date;
- the event session date, the **gap** (`open/prior close − 1`) and the **volume multiple**
  (`volume / mean(volume of the 20 sessions before the event)`);
- the **path** from the prior close at day +1, +3 and +5 (or "no bar yet" past the end);
- whether the gap was **reclaimed** — any close after the event at or above the prior close;
- the **volume since** — mean of the last 3 sessions over the 20-day mean, and whether it is rising
  or falling;
- **sessions since** the event.

Rendered example (the HDFC case, which the prompt also uses):

```
Newest event: "HDFC Bank Q3 net profit misses estimates" — Reuters, 2024-01-16
session 2024-01-17: gap -8.4%, volume 7.1x its 20-day average
from the prior close: +1d -8.4%, +3d -11.5%, +5d -10.9%
gap reclaimed: no
volume since: 1.8x the 20-day average, falling
sessions since the event: 4
```

**Rules**

- Fewer than 21 bars before the event → the volume multiple is omitted, never guessed.
- A headline with no price reaction yet → "event dated X; no session since".
- No headline in the stored window → "(no dated event in the last 7 days)".

---

## 4. The weekend effect

Computed per instrument from its daily bars, over the last 24 months.

- Session return `close_t / close_{t−1} − 1`.
- A **Monday** return is the return of the first session after a Friday (so a holiday Monday is
  skipped, not mislabelled).
- Report `n`, mean, share up, best and worst.

**Omitted unless significant.** The block appears only when `n ≥ 60` **and** the 95% interval on the
mean excludes zero (`|mean| ≥ 1.96 · stdev / √n`). Otherwise nothing is printed — a 0.01% effect
with a wide interval is noise, and printing it invites the model to trade on it.

Rendered when it qualifies:

```
weekend: Fri→Mon over 96 Mondays — mean +0.31%, up 58%, worst -6.2%
```

---

## 5. Daily bars

`formatDaily` gains open, high, low and volume, and widens from 10 to 20 sessions:

```
2024-01-16 O 841.0 H 843.2 L 834.1 C 839.6 V 11.2M
```

Compact enough to stay inside the token budget, complete enough to see a gap and a volume spike.
`V` is formatted `12.3M` / `842K` / `930`.

---

## 5a. Indicators at the edges of history

`MinBars` drops from 200 to 20. RSI14 and ATR14 are computed from 20 sessions; SMA50 appears at 50;
SMA200 at 200. `Indicators.Bars` carries the sample size, so every caller can tell "not computed"
from "zero".

- The **long-term** book still requires `HasLong()`; below 200 sessions it falls back to price-only
  exits, exactly as before.
- The **short-term** book works from 20 sessions, and its buy gate uses `close > SMA50` alone when no
  200-day mean exists.
- The prompt prints `sma50=— sma200=— … (26 sessions stored; the 200-day mean needs 200)` rather than
  `0.00`, which the model would read as a real value.
- The instrument page prints `—` for a mean with no history behind it.

This is what makes a five-week-old listing tradable and testable at all. It is also why the scenario
tool can now pull a live series straight from Yahoo and render an honest prompt for an IPO.

### Safety before the turn (decided)

The turn rule teaches the model to take a confirmed reversal. It does **not** override the
reward-to-risk rule: when the level that broke has only just been reclaimed and the remaining reward
to the prior high is under several times the risk, the answer stays `pass`. Two replays settled
this — a V-recovery missed from 4549 to 5720 was accepted, because the owner would rather miss a
recovery than buy a falling knife, and a short-term gain is taxed on top of costs before it is
profit.

### The fresh-listing exit

A position in a name with no 50-day mean would otherwise have only its stop and its target, so it
rides a decline until the stop is hit. The 10-day mean is the trend line such a name actually has:

- `rules.Candidate` exits a held position when `close < SMA10` and no 50-day mean exists, without
  the RSI gate — there is no mature trend to whipsaw.
- `decide_v1` says the same in words, and adds the event test: when the impulse that justified the
  entry has exhausted — volume collapsing, the gap given back, a close back inside the range — the
  profit is taken rather than nursed until the stop.

---

## 6. Prompt changes

`decide_v1` gains the block and the structure. `plan_trade_v1` gains the same structure plus the
candidate line — it is one call over several names, so the event context reaches it per candidate
(volume multiple and event age in each line) rather than as one `{{market_context}}` block. The
event window and the weekend line are rendered as one `{{market_context}}` block for the
per-instrument call, so an absent weekend line leaves no dangling heading.

**`decide_v1`** — a new section, replacing the current one-line assumptions in the playbook:

- **Three classes of event.** _Recoverable_ (a result miss, a one-off charge, weather, a strike) —
  impulse, decay, stabilisation, recovery. _Structural_ (fraud, a credit event, a regulatory ban,
  an escalation) — impulse, then sustained drift, **no automatic recovery**. _Ongoing_ (AI's effect
  on services demand, tariff talk) — direction may be both ways; say so and lower confidence.
- **The lifecycle.** Strength is in the first 1–3 sessions; the follow-through is 3–10; the move is
  over when volume dries and closes stop making new extremes. Buying the impulse day is not the
  trade — the trade is the turn.
- **Exhaustion signals.** Volume halving, a close that fails to make a new low/high, a long wick
  rejected, a narrow range day inside the previous range.
- **Candlestick vocabulary** (names only, the model reads them from the prices): range day, inside
  day, gap-and-go, gap-and-fade, reversal wick, higher-low, lower-high.
- **The worked example** is the HDFC case, with its numbers.

**`plan_trade_v1`** — the candidate line gains the volume multiple and the event's age, so a
candidate that gapped on 7× volume is not read the same as one that drifted.

---

## 7. Where it is shown

The Friday→Monday table is shown **in chat, once, and on the instrument page** — a compact block
under the existing indicators, reading the same computation the prompt uses. The page must not
re-implement the rule.

---

## 8. The scenario tool

A one-off command, `cmd/scenario`, not wired into the loop and not a CI test. **No database**: the
scenarios and the results are JSON files.

```
go run ./cmd/scenario -dry        # render the prompts, spend nothing
go run ./cmd/scenario            # call the model, write Temp/scenario-results.json
```

- `cmd/scenario/scenarios.json` carries, per case: the symbol, the date, the indicators, the daily
  summary, the market context, the headlines, what actually happened, and what the answer must and
  must not say.
- The model key comes from `.env` (`DEEPSEEK_API_KEY`), never from the database.
- Each answer is written to `Temp/scenario-results.json` beside the realised path and a
  pass/miss verdict from `must_mention` / `must_not`.
- A scored run is refused when the indicators are not supplied: inventing them would test the prompt
  against a fiction.
- `"fetch": "yahoo"` pulls the real daily series instead of pasted indicators — a two-year window
  ending at the scenario date, so an old anchor replays as it traded.

Five sessions is the judging horizon, with the 20-session path stored beside it as context. A
correct `pass` on a name that then fell is a **pass**, not a miss.

---

## 9. Out of scope

The headline wire read; the IPO tracker; any change to `plan_stock_v1`; computed candlestick labels
per bar (vocabulary only); a second data feed.

---

## 10. Acceptance

- `formatDaily` prints OHLCV and 20 sessions.
- The HDFC replay produces the event window above, and `decide_v1`'s answer differs from the
  answer the current prompt gives on the same inputs.
- The weekend block is absent for a name whose effect is not significant, and present when it is.
- The instrument page shows the weekend table for a name with enough history.
- No test touches the network; the computations are table-driven over fixture bars.
