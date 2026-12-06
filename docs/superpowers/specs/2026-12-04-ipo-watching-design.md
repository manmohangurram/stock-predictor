# IPO tracking — design

Feature 3 of three. Feature 1 (prompt intelligence) and Feature 2 (the wire read) are built. This
document is the spec; the plan is `2026-12-04-ipo-watching.md`.

Revised 2026-12-06: the feed was re-measured and answers, the panel moved out of Watching into its
own tab, and an allotment now lands in the short-term book. Those three changes rewrite §2, §3 and
§5 below; the earlier text is superseded, not appended to.

Revised again the same day, after the UI pass: the subscription is copied onto the owner's row and
kept there, a missed allotment is decided by one model call instead of automatically, adding a row
_is_ the application (so there is no `open` and no `skipped`), the row opens a single add/edit popup,
and no page carries an add button — the header's search icon is the only way in.

---

## 1. Intent

One person, a retail investor on the NSE, does two things with an IPO: applies and waits for
allotment, or skips it and buys the listing pop. The app can track a stock; it cannot track an issue.

The tracker holds an application while the issue is open, and at allotment sends the name to the
right place: **allotted → the short-term book at the issue price**. **Not allotted → one model
call decides** whether the name is worth watching, and the subscription is the evidence it decides
on: an issue the market wanted 200 times over is a listing-pop candidate, one that scraped 0.4×
is not.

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

**The subscription outlives the cache.** It is the one number in the cache that a decision later
depends on, and NSE drops an issue from `ipo-current-issue` a few days after it closes. So the same
transaction that replaces the cache copies today's `noOfTime` onto the owner's row, and a symbol
absent from today's list keeps yesterday's value rather than losing it:

```sql
UPDATE ipos
   SET subscription = COALESCE(
        (SELECT n.subscription FROM nse_ipos n WHERE n.symbol = ipos.symbol), subscription);
```

A failed fetch rolls back both halves, so the cache and the record never disagree. The value is a
string in NSE's payload and may be absent; it parses to a float, and an absent value never
overwrites a stored one.

Search reads that table and never waits on NSE. The **lot** is in neither list endpoint, so it comes
from `/api/ipo-detail` on the one call that matters: when the owner picks a candidate. One request
per issue added, never per search.

---

## 3. The two facts, and the two routes

An application has a quantity and a price; an allotment has a quantity.

- **Before the close**: `applied_qty`, `applied_price` — what the owner sent. Both editable. The
  quantity starts at the bid lot, because one lot is the smallest application there is.
- **After the close**: `allotted_qty` — what was credited, `0` if nothing.

Setting the outcome is the trigger, and the route follows from it:

| Outcome                            | Destination                                                                                                                                             |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `allotted` with `allotted_qty > 0` | One fill at the **applied price** (the band's top, i.e. the cut-off) in the **short-term purse**, through `trades::record`. The name becomes a holding. |
| `not_allotted`                     | Nothing yet. The name is **reviewed on its listing date** (§5.3), when there is a listing price to judge it by.                                         |
| The row is deleted                 | Nowhere. No fill, no watch row.                                                                                                                         |

Adding an issue **is** the act of applying: there is no "open" state and no skip. A row exists
because money was sent, so the only outcomes are the two the registrar gives.

**An outcome left unset is visible.** Once the allotment date has passed — or, when that date was
not typed, the day after the close — a row with no outcome carries an amber **Update status** where
its status would be, so a row waiting on the owner never looks like a row that is fine. A row that
never gets an outcome is **never sent to the model**: the review needs the outcome, and there is
nothing to review without it.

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
    subscription  REAL,                 -- last figure NSE gave; never cleared
    opens_at      TEXT,
    closes_at     TEXT,
    allots_at     TEXT,                 -- typed: NSE has no basis-of-allotment date
    lists_at      TEXT NOT NULL,        -- typed, and required: the routing deadline
    status        TEXT NOT NULL DEFAULT 'applied', -- applied | allotted | not_allotted
    outcome_reason TEXT,                -- the pick's one sentence, whichever way it went
    picked_at     TEXT,                 -- when the review ran; null until the listing date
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
`ipos.subscription` is the copy that survives that, and `ipos.outcome_reason` is the record of what
the model said when it decided.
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

| Issue | Band | Bidding | Lists | Applied |
| ----- | ---- | ------- | ----- | ------- |

- **Issue** is the name, the symbol beneath it. No badge rides here: the one thing that changes is
  the outcome, and it belongs next to the date it happens on.
- **Band** is `₹163.00 – ₹172.00` with the subscription under it (`218.7×`). Both numbers are
  last-known, not live.
- **Bidding** is the issue window in one cell — `01 – 03 Dec`, and `28 Nov – 02 Dec` across a month
  boundary. Two columns for two dates that are always read together was two columns too many.
- **Lists** is the listing date with the **status** under it, in the app's tinted word — green
  **Allotted**, graphite **Not allotted**, amber **Update status** once the allotment date has passed
  with nothing set, nothing at all while the row is still waiting. The countdown that used to sit
  there is gone: a date and its state answer more than a date and a number of days.
- **There is no lot column and no status column.** The lot is not a fact the owner keeps — it is the
  smallest application, so it is the applied quantity's starting value (§5.4). `Applied` repeats the
  lot on a one-lot application, and the outcome lives under the listing date.
- **Applied** is the quantity with the price under it: `87` / `at ₹172.00`.
- **Only applications are listed.** An issue nobody applied for is not tracked, so the tab never
  holds a row the owner cannot act on.
- The panel head carries the sync's age (_list synced 2 h ago_) and a **Refresh** that runs the
  sync by hand, because a weekday of new issues should not wait for tomorrow morning. **There is no
  add button** — an issue enters through the search (§5.5), the same door a stock uses.
- **A row opens the popup** (§5.4). There are no per-row buttons and no web link: the whole row is
  the control, the way a holding row already is.
- The empty state is one sentence naming the way in — _No issue tracked. Search for one, ⌘K_ — not
  a button, and never a second door.
- On a phone the band and the bidding window drop away; three columns remain — the issue, the
  listing date with its status, and what was applied for — as the Watching table keeps three.
  Nothing is clipped and the panel never scrolls sideways.

### 5.2 Getting an issue in — the search is the only door

**No page carries an add control.** The app has one way in: the search (§5.5). Choosing a stock goes
to its page, where a fill is recorded; choosing an issue opens the application popup.

The issue path, in order:

1. **Lookup by name.** The search's Issues group calls `GET /api/ipos/lookup?q=…` over the local copy
   of NSE's lists — the table the daily sync replaces — by company name and by symbol. Every field it
   holds comes back instantly, with no network call.
2. **Prefill.** Choosing a candidate opens the popup with name, symbol, band, lot, open and close
   filled. The listing date and the allotment date stay empty, because NSE has neither, and the form
   will not save without a listing date.
3. **Manual.** When the search finds nothing — an issue that has dropped off both lists, or one the
   feed has stopped answering for — the same popup opens empty. That is not a fallback screen; it is
   the same form with nothing filled.

Applying is the row's whole point, so the form records `applied_qty` and `applied_price` at the same
time the issue is added. Those two are the owner's to choose; everything else is either prefilled
from NSE or typed because NSE does not have it. The quantity is picked in lots — a stepper that
moves by the bid lot — and the price inside the band, with the cost of the application shown as it
changes.

### 5.3 The pick — what a missed allotment is worth, on the listing day

`Not allotted` writes the outcome and nothing else. The review happens **on the listing date**, not
at the allotment: at allotment the stock has not traded, so there is no listing price to judge it by
and the only evidence would be the subscription. On the day it lists there is both.

So the row waits with its cross beside the name, and the first poll after the listing day's first
bar lands calls the model once. Three conditions, all required: `status = 'not_allotted'`,
`lists_at <= today`, `picked_at IS NULL`. A row whose outcome was never set is **never sent** — the
review needs a decision to review.

A new prompt, `prompts/watch_pick_v1.md`. `watch_v1` is a different question: it screens a batch of
candidates that already have a six-month series and answers `suggest | monitor | pass`. This is one
name, on its first day of trading, and the question is whether it is worth watching at all.

The block it is given:

```
Issue:      Matangi Rubber Limited (MATANGI)
Band:       ₹163.00 – ₹172.00
Applied:    87 at ₹172.00
Subscribed: 218.7× (NSE and BSE, at the close)
Listed:     08 Dec at ₹241.00, +40.1% on the issue price
Since:      ₹228.50 on 12 Dec, −5.2% from the listing price over 3 sessions
```

and the answer is JSON only: `{"watch": true|false, "confidence": "low|medium|high", "reason": "one sentence"}`.
The call is stored in `api_calls` like every other call, so the argument can be re-read on the Audit
page.

- A **watch** writes the Watching row with `added_by: model` and the reason the model gave.
- A **pass** writes nothing to Watching; the reason lands in `ipos.outcome_reason`, so the tab can
  say why the name was let go rather than going quiet.
- **A failure — no reply, a timeout, unparseable JSON — watches the name anyway**, with the reason
  recorded as the model being unavailable, and leaves `picked_at` null so the next poll tries again.
  A watch row is cheap and reversible; silently dropping a name the owner applied for is not.

The watch row and `picked_at` are written in **one transaction**. Nothing about this delays the
outcome: marking a row `not_allotted` is instant, and the review lands on its own days later.

### 5.4 The popup

One dialog serves both jobs: a search result that adds an issue, and a row's click. Same fields,
same order, differing only in what is filled and in what the footer offers:

1. **Name and symbol**, on one row — the two identifiers read together.
2. **The band, the bidding window, the allotment and the listing dates**, two to a row; the two
   dates NSE does not publish keep their hint under the field.
3. **One last row of three**: applied quantity, applied price, and **Costs** — the product of the
   two, read-only rather than a field, so the money is visible before anything is saved.

Then the outcome, then the footer.

- **Adding**: the name is looked up (§5.2), the facts arrive prefilled, the owner sets the quantity
  and the price, and the listing date is required. The outcome row explains what will happen at the
  close but cannot be set yet.
- **Editing**: every field is editable until the close. After it, the two outcome buttons appear, and
  the two dates NSE does not publish are still the owner's to correct.
- **The quantity starts at the lot** and a `−`/`+` pair moves it a lot at a time, because one lot is
  the smallest application and the number the owner almost always wants. The lot is not a field: it
  is the stepper's step and the starting value, read from `/api/ipo-detail` once. The **Costs** cell
  beside the price is that quantity times that price, under a label rather than in an input.
- The footer states one fact, not a warning: _Nothing is saved until you add it_, or _Editable until
  the close; after it, only the outcome_.
- On a phone the same two-column grid holds — name beside symbol, the band and the dates paired —
  with **Costs** dropping under quantity and price so no cell is left hanging. The dialog fits a
  390×844 screen without scrolling.

### 5.5 The global search

The header's search is **an icon, not a bar**. A field sitting in the top bar invites typing into the
page; the search opens a dialog, so the icon is what the dialog needs — an affordance for a door, not
a place to work. It carries `⌘K` (and `/`) as its shortcut, and it is the app's only way in.

One query, two groups:

- **Instruments** — the existing Yahoo search, unchanged: choosing one navigates to its page, where
  a fill can be recorded.
- **Issues** — the IPO lookup above: choosing one opens the application popup, prefilled.

A stock or fund result is a door to its overview page. An IPO result is a door to a form, because
there is no page an unlisted issue could have. A query that matches neither still offers the empty
issue form, so a name NSE has never heard of can be entered by hand.

### 5.6 Pending suggestions live in one place

Watching's "Suggested watches" group moves into the **Suggestions** tab as pending items, with the
same approve/reject. The group inside Watching is removed, not duplicated: two places showing one
pending decision is how one of them gets ignored.

---

## 6. Out of scope

- Polling NSE more than once a day. The list is pulled at 08:30 IST, replaced, and read locally;
  an issue that has dropped off NSE's list is typed by hand. The subscription is therefore this
  morning's figure, not a live one — after the close it is the final figure and stays put.
- Scraping InvestorGain, Chittorgarh or any aggregator; storing GMP.
- Parsing a subscription multiple out of prose.
- A second model call per issue: the pick runs once, at the outcome, and never again.
- Auto-buying on listing day; a fill the owner did not record.
- A separate rail item for IPOs; the tab lives inside the Book page.
- Allotment confirmation for a specific PAN.

---

## 7. Decisions

The original eleven questions, with the answers as they now stand.

| #   | Question                                                | Answer                                                                                                                                                             |
| --- | ------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| I1  | Feed: manual only, manual + lookup, or paid API?        | **NSE lookup, manual fallback.** Measured working 2026-12-06.                                                                                                      |
| I2  | Panel inside the Watching segment, or its own nav item? | **Its own segment** in the Book page — not a panel, and not a rail item.                                                                                           |
| I3  | Two facts — applied before listing, allotted at it?     | Yes: `applied_qty` / `applied_price`, then `allotted_qty`.                                                                                                         |
| I4  | Purse and price for an allotted fill?                   | **Short-term purse at the applied price** (the band's top). The earlier "long purse" answer is reversed.                                                           |
| I5  | Not allotted → what?                                    | **Reviewed on the listing date, by one model call.** Watch → a Watching row; pass → nothing, with the reason kept. Marking the outcome itself writes nothing else. |
| I6  | Deciding not to apply at all?                           | The row is deleted. There is no `skipped` state and no `open` state: adding a row is applying.                                                                     |
| I7  | Does the lookup write anything?                         | No. It returns candidates; only the form writes.                                                                                                                   |
| I8  | Does the issue's symbol join the wire universe?         | Only through Watching, after a missed allotment.                                                                                                                   |
| I9  | Allotted equal to applied — same row or a new state?    | The same row, status `allotted`.                                                                                                                                   |
| I10 | Keep the issue price after listing?                     | Yes — it is the fill price.                                                                                                                                        |
| I11 | Partial allotment: one row or two quantities?           | One row, a smaller `allotted_qty`.                                                                                                                                 |

Questions this revision added:

| #   | Question                                       | Answer                                                                                                                           |
| --- | ---------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| N1  | Does the owner have a symbol when adding?      | Usually not. `symbol` is nullable; `name` is the key.                                                                            |
| N2  | What is prefilled?                             | Whatever NSE holds: name, symbol, band, lot, open, close.                                                                        |
| N3  | Are the allotment and listing dates prefilled? | No — NSE has neither. Both are typed; the listing date is required.                                                              |
| N4  | Is the panel a table?                          | Yes, the same anatomy as the Stocks table.                                                                                       |
| N5  | Are the pending suggestions duplicated?        | No. They move to the Suggestions tab.                                                                                            |
| N6  | Where does the search read from?               | The local `nse_ipos` cache, replaced daily at 08:30 IST; no search touches NSE.                                                  |
| N7  | When is the lot fetched?                       | `/api/ipo-detail`, once, when a candidate is chosen — neither list endpoint carries it.                                          |
| N8  | Where does the subscription live?              | On the owner's row (`ipos.subscription`), refreshed by every sync and never cleared. The cache that carried it is emptied daily. |
| N9  | What does a failed pick do?                    | Watches the name anyway, with the failure as the reason. A watch row is reversible; a dropped candidate is not.                  |
| N10 | Is there a status column?                      | No. The status is a tinted word under the listing date, present only once decided or due. A row without one is waiting.          |
| N11 | Are quantity and price inline editable?        | No. The row opens the popup; quantity (in lots) and price are chosen there, at add time and after it.                            |
| N12 | Is there an add button anywhere?               | No. The search is the only door: a stock goes to its page, an issue opens the popup.                                             |
| N13 | Is the header search a bar or an icon?         | An **icon** that opens the dialog — it is a door, not a field in the page. `⌘K` and `/` open it.                                 |
| N14 | Is the status a word or a glyph?               | A **word in the app's tinted pill** — green Allotted, graphite Not allotted, amber Update status — under the listing date.       |
| N15 | Is the lot a field or a column?                | Neither. It is the applied quantity's starting value and the stepper's step, read once from `/api/ipo-detail`.                   |
| N16 | When does the review run?                      | The first poll after the listing day's first bar, once per row (`picked_at`). A row with no outcome is never reviewed.           |
| N17 | One date column or two?                        | One. `Opens` and `Closes` always read together, so they share a **Bidding** cell: `01 – 03 Dec`.                                 |
| N18 | What happened to the countdown?                | It is gone. The listing date carries its status instead; a date plus its state says more than a date plus a number of days.      |

---

## 8. Acceptance

- Searching a company name that NSE lists returns the issue with its band, lot and dates filled in.
- Searching a name NSE does not list still lets the row be added by hand, and refuses to save
  without a listing date.
- An application appears in the IPO tab with its bidding window and listing date, and its quantity
  and price are editable until the close. The quantity starts at one lot.
- An issue whose allotment date has passed with no outcome shows **Update status**; one whose
  outcome was never set is never sent to the model.
- Marking it allotted writes **one** fill at the applied price in the short-term purse, the name
  appears in the short-term book, and the Watching row for it is gone.
- Marking it not allotted writes the outcome and no fill. The review runs once, on the listing date:
  a watch leaves one Watching row, a pass leaves none, and both store the reason on the row.
- A review that cannot answer watches the name anyway, says so, and is retried on the next poll.
- The subscription survives the cache being emptied: an issue that has left NSE's list still shows
  the figure it had when it was last synced.
- Deleting the row writes neither a fill nor a watch row.
- Marking twice is refused (`409`), and a refused fill leaves the row untouched.
- The global search popup returns instruments and issues from one query, and selecting an issue
  opens the form prefilled.
- The daily sync replaces `nse_ipos` in one transaction; a failed sync leaves the previous rows
  and reports the error on its schedule card.
- A search answers from the cache with no network call.
- A duplicated name updates the row rather than inserting twice.
- No test touches the network; the NSE feed is exercised through the fixture transport.
