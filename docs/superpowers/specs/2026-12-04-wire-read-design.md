# Wire read — design and open questions

Feature 2 of three. Feature 1 (prompt intelligence) is built; Feature 3 is the IPO tracker.
Companion to `docs/superpowers/specs/2026-12-04-prompt-intelligence-design.md`, which supplies the
prompt surface this feeds.

This document is a **spec and its open questions only**. The plan and the code wait until the
questions in §10 are answered.

---

## 1. Intent

The app knows what a price did; it does not know what happened in the world. `news.Match`
(`internal/news/news.go`) links a story by ticker or company name, so *"Iran strikes; Brent spikes"*
links to nothing and *"AI capex slows"* links to nothing — yet both move the book.

One model pass a day over the headlines answers three things the keyword matcher cannot:

1. which stories touch a name the owner holds or watches;
2. which of those are big enough to matter to **this** portfolio, either direction;
3. for the ones that matter, read the article and say which symbol moves, which way, for how long.

The result is one stored block the plans read, and a short set of names proposed for Watching with
the reason attached.

---

## 2. The pipeline

```
news (7-day table)
  50 headlines ──► TRIAGE (model, headlines only)
                      │  drops most; keeps the ones that touch the book
                      ▼
                  FETCH (llm.FetchPage, ≤5 articles)
                      ▼
                  READ (model, article body)
                      ▼
                  structured items + should_watch
                      ▼
   ┌──────────────────┴───────────────────┐
   ▼                                      ▼
news_reads (one row/day)          medium/high → watchlist
   │                              low         → watch_suggestions (pending)
   ▼
plan prompts read one compact block
```

`llm.FetchPage` (`internal/llm/deepseek.go:263`) calls DeepSeek `/v1/tools/fetch`, which fetches the
URL server-side and returns clean text. **No local HTML parser is written.**

---

## 3. Data (proposed)

```sql
CREATE TABLE IF NOT EXISTS news_reads (
    id           TEXT PRIMARY KEY,
    day          TEXT NOT NULL UNIQUE,   -- IST date
    risk         TEXT NOT NULL,          -- calm | watch | elevated | severe
    summary      TEXT NOT NULL,          -- the compact block the plans read
    items_json   TEXT NOT NULL,          -- the structured items, for the page and audit
    headlines    INTEGER NOT NULL,       -- how many went into the triage
    articles     INTEGER NOT NULL,       -- how many bodies were read
    model        TEXT,
    call_id      INTEGER,                -- api_calls row
    created_at   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS watch_suggestions (
    id          TEXT PRIMARY KEY,
    symbol      TEXT NOT NULL,
    name        TEXT NOT NULL,
    reason      TEXT NOT NULL,           -- the model's note
    confidence  TEXT NOT NULL,           -- low | medium | high
    headline_id TEXT,                    -- news.id, text since migration 0028
    read_id     TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending', -- pending | approved | rejected
    created_at  TEXT NOT NULL,
    expires_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS watch_suggestions_by_status ON watch_suggestions (status, created_at DESC);
```

`watchlist` gains the reason the read supplied:

```sql
ALTER TABLE watchlist ADD COLUMN note TEXT;
```

---

## 4. Triage (stage 1)

**Input**

- up to 50 headlines: `[ref] title — publisher, date`;
- the portfolio as symbols **and** the money on each: held quantity, weight, unrealised P&L, ATR%;
- the watchlist symbols;
- today's date and the session.

**Task** — keep only the stories that could change the portfolio's P&L, either direction; rank them
by estimated impact; return at most the number the fetch cap allows, each with a one-line reason.

**Output**

```json
{ "keep": [ { "ref": 12, "why": "crude above $90 hits aviation fuel cost" } ] }
```

The normal answer is `{"keep": []}`. That costs one call and nothing is fetched.

---

## 5. Read (stage 3)

**Input** — the headline, its date and publisher, the fetched body (trimmed), the portfolio, the
universe and watchlist.

**Output**

```json
{
  "event_class": "supply | earnings | livelihood | jobs | policy | trust",
  "disrupted": "what stops or shifts",
  "items": [
    { "symbol": "ONGC.NS", "direction": "up", "effect_sessions": 4, "move_pct": 6,
      "why": "crude above $90 lifts upstream realisations" },
    { "symbol": "INDIGO.NS", "direction": "down", "effect_sessions": 12, "move_pct": -4,
      "why": "fuel is a large share of cost; the margin hit lasts quarters" }
  ],
  "should_watch": [
    { "symbol": "INDIGO.NS", "confidence": "medium",
      "note": "fuel shock: a cost line, not demand — watch for the turn" }
  ],
  "risk": "elevated"
}
```

One headline may produce **both** directions: that is the livelihood case.

**Rejected symbols are dropped, not invented.** A symbol outside the universe or watchlist is
ignored.

---

## 6. Act (stage 4)

- `should_watch` with `medium` / `high` → `watchlist.AddWith(..., by: "model")`, with the note stored
  as `watchlist.note`.
- `should_watch` with `low` → a `watch_suggestions` row, `pending`. Nothing enters Watching.
- Approving a suggestion calls the same add path and marks the row `approved`; rejecting marks it
  `rejected`. Both keep the row for audit.
- An unapproved suggestion past `expires_at` is removed by housekeeping.

---

## 7. Consumption (stage 5)

`news_reads.summary` is rendered into the three plan prompts as one block:

```
Wire read for 2026-12-04 (elevated):
- crude: ONGC up, IndiGo down — 4 to 12 sessions; supply
- nothing else touches the book today
```

`decide_v1` also sees it, so a single-stock call knows the day's weather.

**Advisory only.** The block never changes a limit, never blocks a buy, and never overrides a stop.

---

## 8. Cadence

| When | Window | Purpose |
| --- | --- | --- |
| First tick at or after 08:30 IST, Mon–Fri | last 18 hours | the day's read, before the open |
| Sunday, 18:30 IST | last 7 days | covers the weekend, which is the case the owner cares about |
| The "Read the wire now" button | last 18 hours | on demand, outside the schedule |

A daily cap applies as everywhere else: no key, cap reached, or a failed call leaves the previous
read in place and logs why.

---

## 9. UI

- A **strip on the News page**: the risk word, the affected names as chips, and the note on hover.
  Not a new rail item.
- The model's note appears on the **Watching row** and on the **instrument page**.
- Low-confidence suggestions appear as a small pending group on the Watching segment with approve
  and reject.

---

## 10. Open questions

Answer these before the plan is written.

| # | Question | Proposed answer |
| --- | --- | --- |
| W1 | Do all three plans (`decide_v1`, `plan_stock_v1`, `plan_trade_v1`) consume the block? | Yes, all three |
| W2 | Daily 08:30 IST **and** a Sunday-evening read? | Yes, both |
| W3 | 50 headlines, ranked held/watched first, then sector/macro, then recency? | Yes |
| W4 | 18 hours for the daily read, 7 days for the Sunday read? | Yes |
| W5 | At most 5 article bodies per read? | Yes |
| W6 | Does "affects my portfolio" include watched names, or held only? | Held **and** watched |
| W7 | Confidence as `low`/`medium`/`high` from the model, not a 0–1 number? | Yes, the label |
| W8 | Pending suggestions in their own table, or a `suggested` state on `watchlist`? | Own table |
| W9 | Do unapproved suggestions expire after 7 days? | Yes |
| W10 | The strip lives on the News page? | Yes |
| W11 | A "Read the wire now" button, separate from the manual run? | Its own button |
| W12 | Is the note shown on both the Watching row and the instrument page? | Both |
| W13 | `news_reads` kept 30 days? | Yes |
| W14 | Two headlines naming the same symbol — merged into one item? | Merged, strongest wins |
| W15 | Does the triage see **money** per position (quantity, P&L, ATR%) or only symbols? | Money, else "big enough to matter" is unanswerable |
| W16 | Does a `severe` read raise a notification (ntfy), or only the strip? | Strip only for now |
| W17 | Are duplicate stories (same event, different publisher) deduped before the triage? | Yes, by title similarity, keep the earliest |
| W18 | If the read is confident about a symbol **not** in the universe, is it dropped or listed for review? | Dropped |
| W19 | Where does the read run — the poll loop, or its own scheduler entry with a marker? | Its own marker, `wire_read_last`, off the poll loop |

---

## 11. Acceptance (to be finalised once §10 is answered)

- A day with no material news costs exactly one triage call and fetches nothing.
- A day with one material story fetches its body and stores one `news_reads` row.
- A `medium` watch is added with its note; a `low` one waits for approval.
- Approving a suggestion adds the name and keeps the audit row.
- The three plans render the block; an empty read renders "(no wire read today)".
- No test touches the network: the triage, the fetch and the read are exercised through the fixture
  transport.
