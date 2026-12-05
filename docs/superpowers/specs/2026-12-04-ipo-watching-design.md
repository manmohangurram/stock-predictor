# IPO watching — design and open questions

Feature 3 of three. Feature 1 (prompt intelligence) is built; Feature 2 is the wire read.
This document is a **spec and its open questions only**. The plan and the code wait until §9 is
answered.

---

## 1. Intent

One person, a retail investor on the NSE, does two things with an IPO: applies and waits for
allotment, or skips the application and buys the listing pop because the debut is worth a few
sessions. Today neither has a home — the app can track a stock, not an issue.

The tracker holds the issue while it is open, and at listing sends the name to the right place: into
the book when the owner was allotted, into Watching when they were not, so the model can suggest the
buy.

---

## 2. Data source — what was verified

NSE and BSE keep IPO data behind Akamai, and the public aggregators serve a JavaScript shell or an
empty body. Measured 2026-12-04 from the machine that runs the app:

| Source                                                 | Result                                   |
| ------------------------------------------------------ | ---------------------------------------- |
| `nseindia.com/api/all-upcoming-issues?category=ipo`    | 301 → `nseindia.in` → **403**            |
| `nseindia.com/` (the homepage, for the cookie)         | **403**                                  |
| `api.bseindia.com/.../IPO_Upcoming/w`                  | **403**                                  |
| `chittorgarh.com/report/live-ipo-subscription-status/` | 200, body is `__next_error__` — no table |
| `investorgain.com/report/live-ipo-gmp/331/ipo`         | 200, **29 bytes** — empty                |
| `moneycontrol.com/ipo/`                                | 200, JavaScript-rendered                 |

The app reaches the exchange only through the proxy in `settings`; the probe had no proxy, so this
does not prove the app cannot reach NSE in production. It does mean an exchange-backed feed could
not be built or tested here.

**Therefore:** the issue is entered by the owner. No scraper ships, and no number the app has not
seen is written into a prompt.

Verified anchors for the worked examples and the manual form: Zomato (issue ₹76, listed ₹116,
closed day one ₹125.30), Paytm (band ₹2,080–2,150, listed ₹1,950, −9.3%, subscription 1.95×),
LIC (band ₹902–949, listed ₹872, −8.1%, subscription 2.95×).

---

## 3. The two facts

`subscribed` alone cannot decide where a listing goes, because an application can succeed or fail.
The row carries two facts:

- **Before listing**: `applied` (yes/no), `applied_qty`, `applied_price` — what the owner sent.
- **At listing**: `allotted` — the quantity actually credited, `0` if nothing.

At listing the owner **marks it in the UI**, and the mark routes the name:

| Allotted | Destination                                                                                    |
| -------- | ---------------------------------------------------------------------------------------------- |
| `> 0`    | A fill at the issue price → the instrument becomes active → the stock plan sees it in the book |
| `0`      | A Watching row, so the model can suggest the listing-pop buy                                   |

**There is no automatic promotion.** The owner's mark is the trigger.

---

## 4. Data (proposed)

```sql
CREATE TABLE IF NOT EXISTS ipo_issues (
    id            TEXT PRIMARY KEY,
    symbol        TEXT NOT NULL UNIQUE,   -- Yahoo form, e.g. XYZ.NS
    name          TEXT NOT NULL,
    price_low     REAL,
    price_high    REAL,
    lot           INTEGER,
    applied       INTEGER NOT NULL DEFAULT 0,
    applied_qty   INTEGER,
    applied_price REAL,
    allotted      INTEGER NOT NULL DEFAULT 0,
    subscribed    REAL,                   -- times subscribed, owner-entered
    opens_on      TEXT,                   -- YYYY-MM-DD
    closes_on     TEXT,
    lists_on      TEXT NOT NULL,          -- YYYY-MM-DD
    note          TEXT,
    status        TEXT NOT NULL DEFAULT 'open',  -- open | listed | skipped
    source        TEXT NOT NULL DEFAULT 'manual',
    created_at    TEXT NOT NULL,
    listed_at     TEXT
);
CREATE INDEX IF NOT EXISTS ipo_issues_by_listing ON ipo_issues (lists_on);
```

---

## 5. Behaviour

### 5.1 The panel

- A third panel in the Book's **Watching** segment, above Stocks and Funds — an open issue is
  time-critical.
- Columns: name and symbol, band, lot, applied (qty and price), `closes` / `lists` countdown,
  subscription, status, actions.
- Status: `OPEN` (closes in N sessions), `LISTED`, `SKIPPED`.
- The add form takes symbol, name, band, lot, dates, applied quantity and price, subscription.
  Only symbol, name and `lists_on` are required.
- The countdown is computed in IST.

### 5.2 At listing

The row offers two actions, prefilled:

- **"Allotted"** — defaults to `applied_qty` at the issue price; recording it uses the existing fill
  path (`trades.Record`, mode per §9 Q4) and makes the instrument active.
- **"Not allotted — watch it"** — `watchlist.AddWith` with `added_by = 'user'`, so the model can
  suggest the buy on the pop.

A row removed or skipped before listing never reaches either destination.

### 5.3 Subscription lookup

The panel may ask the model's existing `v1/tools/search` (the same client `trending_v1` uses) and
show the hits as links. **The owner reads the number and types it.** The app never parses a multiple
out of search prose, because a wrong multiple is worse than a blank one.

---

## 6. Out of scope

An exchange or paid-API feed; parsing a subscription number out of prose; allotment confirmation for a
specific PAN; an IPO in the ledger before a fill exists; auto-buying on listing day; a separate nav
item.

---

## 7. Open questions

| #   | Question                                                                                                                                 | Proposed answer                                |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------- |
| I1  | Feed: manual only, manual + a "look up" button, or pay for an API?                                                                       | Manual + lookup                                |
| I2  | Panel inside the Watching segment, or its own nav item?                                                                                  | Inside Watching                                |
| I3  | Two facts — `applied` before listing, `allotted` at listing?                                                                             | Yes                                            |
| I4  | The allotted fill is recorded at the **issue price**, mode `long`? A listing-day buy for a skipped issue is at **market**, mode `trade`? | Yes to both                                    |
| I5  | Not allotted → a Watching row that the plan may propose buying? Does it enter the plan as `turning`, or stay `watching` until it turns?  | `watching`, the scan promotes it when it turns |
| I6  | Removing or skipping an issue before listing means it never routes anywhere?                                                             | Yes                                            |
| I7  | Does the lookup write anything, or only display?                                                                                         | Display only                                   |
| I8  | Is the IPO's symbol added to the universe for the wire read after listing?                                                               | Only via Watching, not the universe            |
| I9  | What does the panel show when `allotted` equals `applied_qty` — the same row, or a separate "listed" state?                              | Same row, status `LISTED`                      |
| I10 | Should the row keep the issue price after listing, so the fill can be pre-filled later?                                                  | Yes                                            |
| I11 | Is a partially allotted issue one row with two quantities, or is the shortfall just a smaller `allotted`?                                | A smaller `allotted`                           |

---

## 8. Acceptance (to be finalised once §7 is answered)

- An issue added today appears in the Watching segment with an IST countdown.
- Marking it allotted records a fill at the issue price and the plan sees the holding.
- Marking it not allotted adds a Watching row and the plan may propose the buy.
- A skipped issue routes nowhere and leaves no watchlist row.
- A duplicated symbol updates the row rather than inserting twice.
- No test touches the network; the lookup is exercised through the fixture transport.
