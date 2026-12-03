# Watchlist, News, and housekeeping — design

Companion to `docs/superpowers/specs/2026-10-27-stock-predictor-design.md`. Binding for the
front-end and the scheduler work in this change.

---

## 1. Intent

**Who.** One person, a retail investor on the NSE with a fixed monthly pot.

**What they must be able to do.** Read the Indian market news inside the app; keep a list of large
and mid-cap names that ran well and then fell, so the app can suggest the buy at the turn instead
of the owner remembering to look; and stop the database growing without a stated window.

**How it must feel.** The news is a calm wire, not a feed that pulls. The watchlist is a waiting
room, never an order. Nothing here sells — stops, targets and expiry already cover the exit.

---

## 2. Decisions

| Topic              | Decision                                                                                                                                                                                                                                                                                 |
| ------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Watchlist home     | The Book page, as a third segment beside Long-term and Short-term                                                                                                                                                                                                                        |
| Who may be watched | A name that is **not** an active instrument. An archived instrument may be watched; a new symbol from search may be watched                                                                                                                                                              |
| Who adds           | The model adds names itself; the owner may add and remove any                                                                                                                                                                                                                            |
| Provenance         | Every row stores `added_by` (`model` or `user`) and the Book shows it                                                                                                                                                                                                                    |
| Lease              | Six months from `added_at`; a name that never turns is removed by housekeeping                                                                                                                                                                                                           |
| Buy trigger        | The fall stops, price reclaims its average, and the week's news is not worsening                                                                                                                                                                                                         |
| Universe           | Top 250 — Nifty 100 + Midcap 150 — with a price and turnover floor                                                                                                                                                                                                                       |
| Scan               | 20 symbols per batch, one batch every 15 minutes (13 batches ≈ 3¼ hours for 250)                                                                                                                                                                                                         |
| Scan content       | Numbers only. A batch whose steady names are not yet watched costs one model call answering `suggest / monitor / pass`; `suggest` admits as `turning`, `monitor` as `watching`, `pass` drops. A missing key, the daily cap or a failed call falls back to the steady screen's `suggest`. |
| Watchlist → plan   | A `turning` watched name joins the stock plan's candidate block, so the model can propose the buy at the turn.                                                                                                                                                                           |
| Steady definition  | close > SMA50 > SMA200 and SMA200 rising; 3/6/12-month returns positive; within 25% of the 52-week high and ≥25% above the low; drawdown ≤ 20%; up-weeks ≥ 54%; ATR% ≤ 6%; ≤ 3 ATRs above SMA50. Ranked by 6-month return ÷ ATR%                                                         |
| News source        | Google News, India edition: the India-market search for the wire, one query per watched name.                                                                                                                                                                                            |
| News window        | The wire is polled at the `news_poll_mins` cadence (default 10 minutes); each watched name is queried once an IST day, so the request budget lasts the day. Kept 7 days — the same window the per-stock prompt reads.                                                                    |
| Article            | The row links out to the publisher in a new tab. No in-app reader                                                                                                                                                                                                                        |
| Attribution        | One story may name several stocks; the chips link to each stock's page                                                                                                                                                                                                                   |
| Housekeeping       | One daily job: `api_calls` 3 months, rejected signals 7 days, approved forever, pending never                                                                                                                                                                                            |
| Weekly review      | Deferred, and the prune of rejected decisions waits for it before it is called permanent                                                                                                                                                                                                 |

---

## 3. Data

### 3.1 `watchlist`

```sql
CREATE TABLE IF NOT EXISTS watchlist (
    id          TEXT PRIMARY KEY,              -- UUIDv7
    symbol      TEXT NOT NULL UNIQUE,          -- Yahoo form, e.g. INDIGO.NS
    name        TEXT NOT NULL,
    class       TEXT NOT NULL DEFAULT 'stock', -- stock | fund
    added_by    TEXT NOT NULL DEFAULT 'user',  -- model | user
    added_at    TEXT NOT NULL,
    lease_until TEXT NOT NULL,
    state       TEXT NOT NULL DEFAULT 'watching', -- watching | turning | falling
    fell_pct    REAL,                          -- from the 52-week high, negative
    sessions    INTEGER,                       -- sessions since that high
    tape        TEXT                           -- last 60 closes as JSON, for the row's spark
);
CREATE INDEX IF NOT EXISTS watchlist_by_added ON watchlist (added_at DESC);
```

A watched name is **not** an active `instruments` row. A symbol with no instrument gets an
**inactive** one (`active = 0`, `archived_at` null) so its bars, chart and overview page exist
without it entering the ledger or the poll; the watchlist row stays the record of the watch, so
archiving that instrument does not delete the watch. Archiving an instrument deletes its bars and
news, which is why the watch cannot hang off the instrument's state.

### 3.2 `news` links

`news.instrument_id` is replaced by a join table, because one story may name several stocks:

```sql
CREATE TABLE IF NOT EXISTS news_links (
    news_id       TEXT NOT NULL REFERENCES news(id) ON DELETE CASCADE,
    instrument_id TEXT NOT NULL REFERENCES instruments(id) ON DELETE CASCADE,
    PRIMARY KEY (news_id, instrument_id)
);
```

`news.instrument_id` stays for one release, written when exactly one stock is linked, so the
per-stock prompt keeps working while the new code rolls out.

### 3.3 Publisher and title

Google News supplies `<source url="…">Publisher</source>` on every item, and appends
`" - Publisher"` to the title. The publisher is stored from `<source>`; the suffix is stripped.
Google News supplies **no summary** — `<description>` is a link plus the publisher again. The
`body` column stays empty unless a later slice fetches `og:description`; the News page shows the
line only when it is present.

---

## 4. Behaviour

### 4.1 Book — Watching

- Third segment (`?mode=watching`) beside Long-term and Short-term.
- Two tables, **Stocks** and **Funds**, each its own panel; a filter in the head reads
  `All · Model · You` and applies to both.
- A row reuses the holdings grid (`minmax(0,1.6fr) 120px 158px 18px`, 18px gaps): name and the
  `MODEL`/`YOU` tag, the 110×30 tape, the state pill and lease, the chevron to the stock page.
- The delete control is a trash button at the row's right, inert until the row is hovered or the
  button is focused, always visible on a phone.
- Adding is refused with a reason when the symbol is an active instrument.
- A `turning` name also joins the stock plan's candidate block, so the plan may propose the buy
  without the owner remembering to look. The instrument page for an archived, watched or active
  name carries the Watch control: archived and inactive names can be added, an active one says
  `In the book`.

### 4.2 News

- One column: day heading, time, headline (opens the publisher), publisher, chips.
- Each chip is a link to `/i/<symbol>`; the row is a `div`, never a nested anchor.
- Filter `All · In book · Watching`.

### 4.3 Shell

- Search takes the market state's slot; the results are today's search, unchanged.
- Market state becomes a `● Open` pill with the full sentence in its title and accessible name.
- Theme toggle, Settings, then Sign out in the account menu. Only Sign out is oxide.

### 4.4 Settings

- Header and rail fixed; only the cards scroll.
- Save and Cancel in the header beside the unsaved stamp.

---

## 5. Housekeeping

One job, `housekeeping_last`, run once per IST day off the poll loop, in this order:

0. A **weekly review** row (`runs`, prompt `review`), written before anything is deleted: the
   week's decision counts and the most common rejection reason. `review_last` gates it.
1. `news` older than 7 days.
2. `signals` with `status = 'rejected'` older than 7 days — their `notifications` first, and any
   surviving `signals.pair_id` pointing at them nulled.
3. `api_calls` older than 3 months.
4. `runs` 90 days, `search_results` 7 days, `llm_memos` 30 days, `trend_candidates` 7 days,
   `plan_candidates` 30 days, `notifications` 30 days.

Never touched: `trades`, `cash_ledger`, `positions`, `signals` except rejected, `instruments`,
`ipo_applications`, `settings`, `admin`, `api_keys`, `refresh_tokens`.

`AGENTS.md`'s "`api_calls` are append-only" becomes "append-only while retained".

---

## 6. Out of scope

Selling or shorting from any of this; an in-app article reader; a second settings surface; a rail
item beyond News; auto-fill of any suggestion.

---

## 7. Acceptance

- The Book's Watching segment shows stocks and funds separately, a Model/You filter, and rows that
  line up with the holdings rows to the pixel.
- A name that is an active instrument cannot be watched; an archived one can.
- The News page lists a 7-day wire with working chips and working headline links.
- Settings keeps its header and rail still while the cards scroll; Save is reachable without
  scrolling.
- Housekeeping removes exactly the windows above and nothing else.
