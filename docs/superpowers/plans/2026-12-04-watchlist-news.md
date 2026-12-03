# Plan — watchlist, news, housekeeping

Implements `docs/superpowers/specs/2026-12-04-watchlist-news-design.md`. All five slices ship as
one pull request: the CI minutes on this repo are the free tier, and a fix that touches Go and Vue
is one PR.

Every PR: `go build ./...`, `go vet ./...`, `go test ./...`, `cd web && npx vitest run &&
npm run build`, screenshots at 1440 and 390 in both themes for a UI change, a draft PR first and
`gh pr ready` only when the tree is final.

---

## PR 1 — Shell and Settings

**Why first.** No data, no schema, and it is the change every other screenshot will sit inside.

- `AppShell.vue`: `links` loses Settings, gains News at position 3. Account menu gains the theme
  toggle and Settings above Sign out; only Sign out keeps the oxide colour.
- Top bar: the search field takes the market state's slot; the market state becomes `● Open` with
  the full sentence in `title` and `aria-label`. On a phone the field becomes an icon.
- `SettingsView.vue`: page becomes a header + rail + scrolling pane; Save and Cancel move into the
  header beside the unsaved stamp; `.savebar` is removed.
- Screenshots: shell desktop and phone, account menu open, Settings top and scrolled.

**Risk.** The Settings page is the only consumer of `.savebar`; check `docs/testing/flows.md` for
the Save flow before removing it.

---

## PR 2 — News

**Why.** The News tab is empty until it has a source, and the source is the same Google News client
the prompts already use.

- Migration: `news_links` (spec §3.2); a partial index `news_by_published (published_at DESC)` for
  the unlinked wire.
- `internal/market/googlenews.go`: parse `<source>` for the publisher, strip `" - Publisher"` from
  the title. Test against a stored fixture, no network.
- `internal/news`: `Poll` — the business topic feed plus one query per followed name; dedupe by
  URL; store with `instrument_id` null unless exactly one link. Marker `news_poll_last`, ten
  minutes.
- `internal/api`: `GET /api/news?filter=&cursor=&limit=` with `x-total-count`, `WHERE 1 = 1` anchor,
  paged.
- `NewsView.vue`: one column, day headings, chips as links, headline to the publisher in a new tab.
- Tests: publisher parsing, title suffix, dedupe, paging count.

**Risk.** The 10-minute poll is 144 requests a day; count it against `daily_cap` and pause near it.

---

## PR 3 — Watchlist, storage and the Book segment

**Why.** This is the feature the owner asked for; it needs no model to be useful because the owner
may add names by hand.

- Migration: `watchlist` (spec §3.1).
- `internal/watchlist`: `List`, `Add`, `Remove`, `Lease`. `Add` refuses an active instrument with a
  typed reason; allows an archived one and a new symbol.
- `internal/api`: `GET /api/watchlist`, `POST /api/watchlist {symbol}`, `DELETE /api/watchlist/:id`.
- `LedgerView.vue`: third segment; Stocks and Funds panels; `All · Model · You` filter; rows on the
  holdings grid; trash on hover; empty states.
- Tests: the add rule (active refused, archived allowed, new allowed), the lease date, the filter
  counts.

---

## PR 4 — The steady screen and the scan

- Fix `sparkRequest`'s hardcoded `range=1mo` to `1y` — the steady screen is empty without it.
- `internal/screen`: the steady definition of spec §2, over the bars table.
- `internal/scan`: 20 symbols per batch, one batch per 15 minutes, rotation cursor in settings; the
  batch is numbers only and the model answers `suggest / monitor / pass`.
- Admit to `watchlist` with `added_by = 'model'`.
- The precise news matcher replaces `namesCompany`, with the alias map, place-name stoplist and
  exchange-context rule.

---

## PR 5 — Housekeeping

- `internal/housekeeping`: the windows of spec §5, in that order, behind `housekeeping_last`.
- The FK work: delete a rejected signal's notifications first and null any surviving `pair_id`.
- Amend `AGENTS.md` for `api_calls`.
- A test per window, on a seeded database.

---

## Deferred

None. The weekly review of model performance ships with the prune: housekeeping writes a `runs`
row (prompt `review`) with the week's decision counts and the top rejection reason before it
removes anything, so a rejected decision is never deleted unread.

---

## Picking this up

- Branch `feat/watchlist-and-news` off `main` (`1d607ea`, `v1.5.0`). One PR. One `## v1.6.0` entry
  in `CHANGELOG.md`.
- Already built and uncommitted in this tree: `web/src/views/SettingsView.vue` (header and rail
  alignment, save actions in the header, the mobile `display: none` fix). It is slice 1's second
  half; fold it into the PR rather than rebuilding it.
- Screenshots come from the running app, not a mockup: `go build -o Temp/sp.exe ./cmd/server`, run
  with `BIND=127.0.0.1:8091 DB_PATH=Temp/demo.db PUBLIC_URL=http://127.0.0.1:8091 SECRET_KEY=<64
hex>`, `POST /api/auth/setup` for a throwaway admin, then Chrome `--headless=new` with
  `--remote-debugging-port`, `Network.setCookie` for `sp_refresh`, and `Page.captureScreenshot`.
  Node is at `~/.fnm`-style path (`v26.13.1/installation`); `npm` is not on `PATH` by default.
  Verify with `getBoundingClientRect()` — the last run measured `left 130 / right 1310` and
  `top 197` for both columns at 1440, `16 / 374` at 390.
- `Temp/` must be deleted after the run.
- Resolved: the description line under each headline does **not** ship. Google News supplies
  `<source>` but no summary, and the page shows `body` only when it is present.
- Resolved: the weekly review ships in this PR. Housekeeping writes a `runs` row (prompt `review`)
  with the week's counts and top rejection reason before it deletes a rejected decision.
