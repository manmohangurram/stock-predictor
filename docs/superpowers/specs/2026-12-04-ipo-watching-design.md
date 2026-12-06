# IPO tracking — design

Feature 3 of three. Feature 1 (prompt intelligence) and Feature 2 (the wire read) are built. This
document is the spec; the plan is `2026-12-04-ipo-watching.md`.

Revised 2026-12-06: the feed was re-measured and answers, the panel moved out of Watching into its
own tab, and an allotment now lands in the short-term book. Those three changes rewrite §2, §3 and
§5 below; the earlier text is superseded, not appended to.

---

## 1. Intent

One person, a retail investor on the NSE, does two things with an IPO: applies and waits for
allotment, or skips it and buys the listing pop. The app can track a stock; it cannot track an issue.

The tracker holds an application while the issue is open, and at allotment sends the name to the
right place by itself: **allotted → the short-term book at the issue price**, **not allotted →
Watching**, so the scan can suggest the listing-pop buy.

---

## 2. Data source — measured 2026-12-06

NSE's own JSON endpoints answer from the machine that runs the app, with no key and no cookie:

| Endpoint                                | Answers                                                                  | Covers                          |
| --------------------------------------- | ------------------------------------------------------------------------ | ------------------------------- |
| `/api/all-upcoming-issues?category=ipo` | name, symbol, price band, open, close, board, status                     | issues not yet open             |
| `/api/ipo-current-issue`                | the same plus live subscription per category                             | issues open today               |
| `/api/ipo-detail?symbol=X&series=EQ`    | lot, minimum order, face value, issue type, registrar, RHP, subscription | any issue whose symbol is known |

Measured on Matangi Rubber Limited (symbol `MATANGI`, closed 03-Dec-2026) the detail endpoint
returned the full sheet: band ₹163–₹172, bid lot 87, issue period 01–03 Dec, face value ₹10, registrar
Bigshare, and 218.65× subscribed across NSE and BSE.

**What NSE does not give: the basis-of-allotment date and the listing date.** All three endpoints
were checked; neither date appears in any of them, and the issue sheet ends at the RHP and the
registrar's address. Both dates are therefore typed by the owner.

The earlier note in this document said every exchange and aggregator answered 403 or served a
JavaScript shell. That was measured 2026-12-04 without a browser User-Agent. The same endpoints
answered 200 two days later, so the block is not permanent — but it is not a promise either. The
feed is **best-effort**: it prefills a form, and a form that gets nothing prefills nothing.

No aggregator is scraped. InvestorGain's GMP table and Google News' RSS both answer, and neither is
a source of record: GMP is an unregulated market, and a listing date read out of a headline is prose.

### The daily sync

The two list endpoints are pulled once a day, at 08:30 IST, into `nse_ipos`. The table is replaced
wholesale, in one transaction, so yesterday's rows never survive into today — a closed issue leaves
the cache exactly as it left NSE's list. Two requests a day is the whole cost, and no model call.

Search reads that table and never waits on NSE. The **lot** is in neither list endpoint, so it comes
from `/api/ipo-detail` on the one call that matters: when the owner picks a candidate. One request
per issue added, never per search.

---

## 3. The two facts, and the two routes

An application has a quantity and a price; an allotment has a quantity.

- **Before the close**: `applied_qty`, `applied_price` — what the owner sent. Both editable.
- **After the close**: `allotted_qty` — what was credited, `0` if nothing.

Setting the outcome is the trigger, and the route follows from it:

| Outcome                                         | Destination                                                                                                                                             |
| ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `allotted` with `allotted_qty > 0`              | One fill at the **applied price** (the band's top, i.e. the cut-off) in the **short-term purse**, through `trades::record`. The name becomes a holding. |
| `not_allotted`                                  | A Watching row added by the owner, so the scan may promote it when it turns.                                                                            |
| `skipped` (before the close) or the row deleted | Nowhere. No fill, no watch row.                                                                                                                         |

**A name cannot be in two places.** An allotment removes the Watching row for that symbol, because
`watchlist.Add` refuses a name in the book and the book now holds it.

**The trade purse's ceiling applies.** An allotment larger than `LimitsTrade.MaxTradeAmount`, or one
that does not fit the purse's cash, is refused by `trades::RecordOn`; the refusal is shown in the
panel and the row keeps its pre-status state, because the fill and the status are one transaction.

---

## 4. Data

SQLite; every id is a UUIDv7 in text; every timestamp is `tstamp`'s fixed-width UTC string.

```sql
CREATE TABLE IF NOT EXISTS ipos (
    id            TEXT PRIMARY KEY,
    symbol        TEXT,                 -- nullable until NSE names it, or until the issue lists
    name          TEXT NOT NULL,
    price_low     REAL,
    price_high    REAL,
    lot           REAL,
    applied_qty   REAL NOT NULL DEFAULT 0,
    applied_price REAL,                 -- defaults to price_high
    allotted_qty  REAL NOT NULL DEFAULT 0,
    opens_at      TEXT,
    closes_at     TEXT,
    allots_at     TEXT,                 -- typed: NSE has no basis-of-allotment date
    lists_at      TEXT NOT NULL,        -- typed, and required: the routing deadline
    status        TEXT NOT NULL DEFAULT 'open',  -- open | applied | allotted | not_allotted | skipped
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ipos_by_listing ON ipos (lists_at);
CREATE INDEX IF NOT EXISTS ipos_by_symbol ON ipos (symbol);
CREATE UNIQUE INDEX IF NOT EXISTS ipos_by_name ON ipos (name COLLATE NOCASE);
```

```sql
CREATE TABLE IF NOT EXISTS nse_ipos (
    symbol       TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    price_low    REAL,
    price_high   REAL,
    board        TEXT,              -- Equity | SME
    opens_at     TEXT,
    closes_at    TEXT,
    status       TEXT,              -- Forthcoming | Active
    subscription REAL,              -- combined NSE+BSE, while open
    synced_at    TEXT NOT NULL
);
```

`nse_ipos` is a cache, not a record: it holds no owner intent and is emptied by the next sync.
Migration `0037` has not shipped, so it is rewritten rather than amended.

`symbol` is nullable on purpose: the owner usually has a name, not a symbol, and refusing the row
would lose the note. `name` is the key until a symbol arrives, which is why its unique index is
case-insensitive.

---

## 5. Behaviour

### 5.1 The tab

The Book page gains a fourth segment: **Long-term · Short-term · IPO · Watching**. IPOs are not a
panel inside Watching — an open issue is time-critical and a different kind of object.

The IPO segment is a **table with the same anatomy as the Stocks and Funds tables**:

| Issue | Symbol | Information | Opens | Closes | Lists | Status | Actions |
| ----- | ------ | ----------- | ----- | ------ | ----- | ------ | ------- |

- **Information** is the band, the lot and the subscription — the three facts NSE supplies and the
  three that fit one cell: `₹163–₹172 · lot 87 · 218.6×`.
- **Only applications are listed.** An issue nobody applied for is not tracked, so the tab never
  holds a row the owner cannot act on.
- The countdown is computed on the server in IST and shipped with the row, like the schedule strip.
- The panel head carries the sync's age (*list synced 2 h ago*) and a **Refresh** that runs the
  sync by hand, because a weekday of new issues should not wait for tomorrow morning.
- Editing: `applied_qty` and `applied_price` are inline editable until `closes_at`; after it, the row
  offers **Allotted** (with a quantity, defaulting to the applied) and **Not allotted**.

### 5.2 Getting an issue in — search first

`Add an issue` and the global search lead to the same place, in this order:

1. **Lookup by name.** `GET /api/ipos/lookup?q=…` searches the local copy of NSE's lists — the
   table the daily sync replaces — by company name and by symbol, and returns every field it holds,
   instantly and without a network call.
2. **Prefill.** Choosing a candidate fills name, symbol, band, lot, open and close. The listing date
   and the allotment date are left empty, because NSE does not have them, and the form will not save
   without a listing date.
3. **Manual.** When nothing is found — an issue that has dropped off both lists, or one the feed has
   stopped answering for — every field is typed. That path is not a fallback screen: it is the same
   form, full of empties.

Applying is the row's whole point, so the form records `applied_qty` and `applied_price` at the same
time the issue is added.

### 5.3 The global search

The header's search field becomes an **icon that opens a popup**. One query, two sources:

- **Instruments** — the existing Yahoo search, unchanged: choosing one navigates to its page, where
  a fill can be recorded.
- **Issues** — the IPO lookup above: choosing one opens the application popup, prefilled.

A stock or fund result is a door to its overview page. An IPO result is a door to a form, because
there is no page an unlisted issue could have.

### 5.4 Pending suggestions live in one place

Watching's "Suggested watches" group moves into the **Suggestions** tab as pending items, with the
same approve/reject. The group inside Watching is removed, not duplicated: two places showing one
pending decision is how one of them gets ignored.

---

## 6. Out of scope

- Polling NSE more than once a day. The list is pulled at 08:30 IST, replaced, and read locally;
  an issue that has dropped off NSE's list is typed by hand.
- Scraping InvestorGain, Chittorgarh or any aggregator; storing GMP.
- Parsing a subscription multiple out of prose.
- Auto-buying on listing day; a fill the owner did not record.
- A separate rail item for IPOs; the tab lives inside the Book page.
- Allotment confirmation for a specific PAN.

---

## 7. Decisions

The original eleven questions, with the answers as they now stand.

| #   | Question                                                | Answer                                                                                                   |
| --- | ------------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| I1  | Feed: manual only, manual + lookup, or paid API?        | **NSE lookup, manual fallback.** Measured working 2026-12-06.                                            |
| I2  | Panel inside the Watching segment, or its own nav item? | **Its own segment** in the Book page — not a panel, and not a rail item.                                 |
| I3  | Two facts — applied before listing, allotted at it?     | Yes: `applied_qty` / `applied_price`, then `allotted_qty`.                                               |
| I4  | Purse and price for an allotted fill?                   | **Short-term purse at the applied price** (the band's top). The earlier "long purse" answer is reversed. |
| I5  | Not allotted → what?                                    | A **Watching row, written automatically** when the outcome is set. The scan promotes it later.           |
| I6  | Skipping routes nowhere?                                | Yes: `skipped` writes no fill and no watch row.                                                          |
| I7  | Does the lookup write anything?                         | No. It returns candidates; only the form writes.                                                         |
| I8  | Does the issue's symbol join the wire universe?         | Only through Watching, after a missed allotment.                                                         |
| I9  | Allotted equal to applied — same row or a new state?    | The same row, status `allotted`.                                                                         |
| I10 | Keep the issue price after listing?                     | Yes — it is the fill price.                                                                              |
| I11 | Partial allotment: one row or two quantities?           | One row, a smaller `allotted_qty`.                                                                       |

Questions this revision added:

| #   | Question                                       | Answer                                                              |
| --- | ---------------------------------------------- | ------------------------------------------------------------------- |
| N1  | Does the owner have a symbol when adding?      | Usually not. `symbol` is nullable; `name` is the key.               |
| N2  | What is prefilled?                             | Whatever NSE holds: name, symbol, band, lot, open, close.           |
| N3  | Are the allotment and listing dates prefilled? | No — NSE has neither. Both are typed; the listing date is required. |
| N4  | Is the panel a table?                          | Yes, the same anatomy as the Stocks table.                          |
| N5  | Are the pending suggestions duplicated?        | No. They move to the Suggestions tab.                               |
| N6  | Where does the search read from?               | The local `nse_ipos` cache, replaced daily at 08:30 IST; no search touches NSE. |
| N7  | When is the lot fetched?                       | `/api/ipo-detail`, once, when a candidate is chosen — neither list endpoint carries it. |

---

## 8. Acceptance

- Searching a company name that NSE lists returns the issue with its band, lot and dates filled in.
- Searching a name NSE does not list still lets the row be added by hand, and refuses to save
  without a listing date.
- An application appears in the IPO tab with its IST countdown, and its quantity and price are
  editable until the close.
- Marking it allotted writes **one** fill at the applied price in the short-term purse, the name
  appears in the short-term book, and the Watching row for it is gone.
- Marking it not allotted writes one Watching row and no fill.
- Marking it skipped writes neither.
- Marking twice is refused (`409`), and a refused fill leaves the row untouched.
- The global search popup returns instruments and issues from one query, and selecting an issue
  opens the form prefilled.
- The daily sync replaces `nse_ipos` in one transaction; a failed sync leaves the previous rows
  and reports the error on its schedule card.
- A search answers from the cache with no network call.
- A duplicated name updates the row rather than inserting twice.
- No test touches the network; the NSE feed is exercised through the fixture transport.
