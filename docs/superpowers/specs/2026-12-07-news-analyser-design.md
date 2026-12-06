# News analyser and link editing — design

2026-12-07. Three things that belong together: the matcher stopped guessing, a model now reads the
headlines during the session, and the owner can fix a link by hand. Plus the one-day chart, which
was asking for the last 24 hours instead of the last session.

## 1. Intent

A headline is the only input this system gets without asking for it, and until now it was attached
to a stock by counting words. "Indigo Paints falls 4%" landed on **INDIGO**, the airline, because
the airline's ticker is a word in the sentence — and because that story then sat in the airline's
prompt for a week, the harm was not cosmetic. A name the book does not hold was invisible entirely.

So: a model reads the headlines during the session and says which listed company each moves; the
owner can correct any link; and a name worth owning is pushed to the phone as a suggestion instead
of being created behind his back.

## 2. The matcher

`news.Match` keeps three ways to recognise a company and gains a fourth rule that governs all of
them.

| Rule       | Evidence                                                                                |
| ---------- | --------------------------------------------------------------------------------------- |
| full name  | the name, lowercased, appears in the title (≥ 4 chars)                                  |
| bare name  | the name with its company suffix dropped ("Indigo Paints" from "Indigo Paints Limited") |
| first word | ≥ 5 chars, not a stop word, **and matched as a whole word** — no longer a substring     |
| ticker     | the bare ticker as its own word, ≥ 3 chars                                              |

A word claimed by **two** tracked names — as a first word or as a ticker — is evidence for neither.
That is what stops the airline matching a paints story, and it also means "IndiGo grounds thirty
flights" links to nothing rather than to the wrong one. Under-linking is the accepted cost.

`engine.RefreshNews` used the single-target `news.Matches` as its guard, which cannot see a
collision. It now reads the whole instrument table and asks `news.Match`, keeping a headline only
when its own instrument is in the answer.

## 3. The analyser

One pass, `news_analyse_v1`, from the poll loop.

- **When:** **every day, 09:00–15:30 IST** (`schedule.AnalyseWindow`), weekends and holidays
  included — the marker, not a calendar, decides what is new. The 09:00 run is the catch-up: it
  reads everything published since the last pass, and every tick after it reads what arrived since.
  The loop wakes at 09:00 (`schedule.UntilOpen`) rather than at the end of an off-hours sleep.
- **What:** the headlines stored since the last pass, oldest first, in batches of 40 and up to four
  batches per run, titles only. Article bodies stay with the daily wire read, which is the expensive
  half. The marker advances to the **last headline actually read**, so a backlog drains over
  consecutive runs instead of being skipped.
- **Answer:** one item per headline — `i`, `symbol`, `name`, `direction`, `confidence`, `why`.
- **Resolution:** a symbol the book already knows is used as-is. A new one must be found by the
  market search before it is believed, so an invented ticker is dropped.
- **Routing:**

| The answer names               | What happens                                                                                                          |
| ------------------------------ | --------------------------------------------------------------------------------------------------------------------- |
| an instrument that exists      | the automated links are replaced; the fingerprint moves, so the decide gate fires                                     |
| a listed company nobody tracks | **no instrument is created**; the automated links are cleared (unless confidence is `low`) and a suggestion is stored |
| nothing usable                 | the story keeps whatever it had                                                                                       |

- **Suggestions** go into the existing `watch_suggestions` row set with `confidence` of `medium` or
  `high`, and carry the day's read id only when there is one — the row is not tied to a wire read,
  so a day whose read failed still produces suggestions. `Approve` puts the name on the watchlist;
  reject leaves the audit. A `low` one is stored on the story but does not become a suggestion.
- **Notification:** one push per suggestion, `DedupeKey` on the symbol, body `good news — <why>` or
  `bad news — <why>`. Tapping it opens the app on that symbol.

The analyser owns `news_links` for the stories it answers: it replaces the row's `match`/`model`
links and never touches `user` ones.

## 4. Editing a link

`POST /api/news/{id}/links {symbol, name}` and `DELETE /api/news/{id}/links/{symbol}`, both writing
`added_by = 'user'`, both answering with the story's chips. The UI is the popover on the row: a `+`
chip beside the chips opens the current links with `Remove`, then a search field that reuses the
market search.

`news_links.added_by` is what makes this safe: without it a later read could not tell the owner's
link from its own, and the next analyser run would silently undo a hand edit.

## 5. The one-day chart

`1D` built its window as `now - 24h`. Before the open, at a weekend, or on a holiday that window
contains no session at all — which is what "No data to show" was. The chart now asks for seven days
of 15-minute bars and keeps the newest day present (`models.LastSession`). The same helper trims the
intraday tape the prompt reads, which had the same hole.

## 6. Data

- Migration `0039`: `news_links.added_by TEXT NOT NULL DEFAULT 'match'`.
- Migration `0040`: `watch_suggestions.read_id` becomes nullable, so a suggestion no longer depends on
  the day's wire read having run.
- Markers: `news_analyse_last` (this pass). `news_poll_last` is unchanged.
- No new table: suggestions reuse `watch_suggestions`.

## 7. Decisions

| #   | Question                                                   | Answer                                                                   |
| --- | ---------------------------------------------------------- | ------------------------------------------------------------------------ |
| N1  | Does a model replace the word rules?                       | No. It runs beside them, on the automatic links.                         |
| N2  | Does a suggested name become an instrument?                | No. Only approval does that.                                             |
| N3  | Title or article?                                          | Title. Bodies stay with the daily wire read.                             |
| N4  | When does the analyser run?                                | Weekdays 09:00–15:30 IST, nothing outside.                                         |
| N5  | Does the decide gate still fire at night or at a weekend?  | No — it is weekday 09:00–15:30 (`SessionWindow`), the hours money moves. |
| N6  | Who owns `news.instrument_id`?                             | Every link write recomputes it: one link → that id, otherwise null.      |
| N7  | Can a read delete an owner's link?                         | No. `ReplaceLinks` only removes `match`/`model` rows.                    |
| N8  | Does a suggestion need a wire read?                        | No. `read_id` is nullable; the id is stored when the day has one.        |
| N9  | What happens to a name that cannot be resolved?            | It is logged with its symbol and dropped; the run note keeps its counts. |
| N10 | Which company does an answer name?                         | The one the headline is about, never a peer that moves more.             |
| N11 | Does one run clear a weekend?                              | Up to four batches of 40, and the marker moves to the last headline read — never to the clock. |

## 8. Out of scope

A per-stock news path for the short-term book, article-body reads at 15 minutes, auto-creating a
suggested instrument, and any change to the daily wire read's own cadence.
