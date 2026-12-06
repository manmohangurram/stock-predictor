# Plan — news analyser and link editing

Implements `2026-12-07-news-analyser-design.md`. One PR, one migration, no new table.

Every slice: `go build ./...`, `gofmt -l cmd internal`, `go vet ./...`, `go test ./...`. Slice 5 also
runs `cd web && npx vitest run && npm run build && npm run format:check` and takes screenshots at
1440 and 390.

---

## Slice 1 — the matcher

- `internal/news/news.go`: `Match` builds a corpus of every target's first word and bare ticker; a
  word two targets claim is evidence for neither. The first word is matched as a word, the name is
  also tried without its company suffix.
- `engine.RefreshNews` asks `news.Match` over the whole instrument table instead of `news.Matches`.

## Slice 2 — links with a source

- Migration `0039`: `news_links.added_by`.
- `internal/news/links.go`: `AddLink`, `RemoveLink`, `ReplaceLinks`, `InstrumentFor`, and the
  `recompute` that re-derives `news.instrument_id` on every write.
- Tests: one link is the prompt's column, two leave it null, a read replaces its own links and keeps
  the owner's.

## Slice 3 — the analyser

- `prompts/news_analyse_v1.md` in both copies, registered in `templates`.
- `internal/schedule`: `AnalyseWindow` — weekdays, 09:00–15:30 IST.
- `internal/news/analyse.go`: the pass — pending headlines, one call, resolve, replace links, collect
  suggestions.
- `engine.AnalyseNews` + `suggestName`: store the suggestion against the day's wire read, push one
  notification per name.
- `cmd/server`: the call beside `news.Poll`.
- `pollInstrument`: the headline trigger is confined to `AnalyseWindow`.

## Slice 4 — editing links

- `POST /api/news/{id}/links`, `DELETE /api/news/{id}/links/{symbol}`, both answering with the row's
  chips.
- `api.ts`: `addNewsLink`, `removeNewsLink`.
- `NewsView.vue`: the `+` chip and the popover — current links with `Remove`, then a search field.

## Slice 5 — the one-day chart

- `models.LastSession`; `1d` asks for seven days and keeps the newest session; the prompt's intraday
  tape is trimmed the same way.
- Test: the newest day survives, an empty list stays empty.

## Slice 6 — docs

- `AGENTS.md`: the prompt list gains `news_analyse_v1`.
- `docs/testing/flows.md`: a News section for the `+` popover and the window rule.
- `CHANGELOG.md`: `v1.8.0`.

## Slice 7 — what the live run taught us

Run against a real key, three things showed up that no test could have:

- A suggestion needed the day's wire read (`read_id NOT NULL`), so a name found before the read ran,
  or after it failed, was dropped. Migration `0040` makes `read_id` nullable.
- An unresolvable name vanished silently. It is now logged with its symbol and name.
- The model answered "Indigo Paints falls 4%" with a paint **peer** that "moved more". The prompt
  now says the item is the company the headline is about, never a peer.

`CHANGELOG.md`: `v1.8.1`.

## Slice 8 — the schedule you actually wanted

- The window is **every day 09:00–15:30**, so Saturday and Sunday each read their own overnight
  and Monday never faces a three-day backlog. The per-stock decide stays weekday-only (`SessionWindow`).
- The loop wakes at 09:00 (`schedule.UntilOpen`) instead of at the end of a two-hour sleep, so the
  first run is on the hour.
- A run reads up to **four batches of 40**, oldest first, and the marker moves to the last headline
  read rather than to the clock — otherwise everything past the 40th would never be analysed. A
  Monday 09:00 catch-up spans the weekend and would have lost most of it.
- Tests: a 45-headline backlog is fully read over two calls and the marker lands on the 45th;
  nothing is asked or marked before 09:00.

`CHANGELOG.md`: `v1.8.2`.
