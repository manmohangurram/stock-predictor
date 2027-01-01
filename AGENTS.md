# stock-predictor — agent notes

## Comments: never add noise

**Do not add explanatory comments.** No narration of what the code does, no paragraph above a
CSS rule or a branch saying why it is nicer this way, no "this fixes X" beside a line. If a change
needs a story, the story belongs in `CHANGELOG.md` or the commit message.

**Nothing on a declaration.** A field, a var, a constant, a struct member and a one-line helper are
named well enough by their name. A comment over them that says what they are — `// The owner's
profit expectation for this instrument, if any.`, `// staleDaily is set when …` — is noise, and it
is removed when found. Rename the field instead.

The only comment allowed is one line at a point of non-obvious logic — a boundary that looks
arbitrary (`// 15:30 IST == 10:00 UTC; NSE has no DST`), a trap (`// The WHERE 1 = 1 anchor is
load-bearing`), an ordering rule (why this write comes before that one), or a trade-off with a
number behind it. One line. If it needs two, it is not a comment, it is a changelog entry.

The declarations were swept once and that is the baseline: do not restore a field comment "for
clarity", and do not add one to a field you introduce.

## Reading code: always load `code-read`, never open a whole file for one function

**Every session, before touching code: load the `code-read` skill** (`skill` tool, name
`code-read`; it lives in `~/.agents/skills/code-read/SKILL.md`). It is the required route into this
repo — locate by name, file name or keyword, outline the file, read one function. The commands
below are the concrete spelling for when the skill is already loaded.

**1. Index** (once per checkout; re-index when `index_status` is older than the last commit):

```sh
codebase-memory-mcp cli index_status --project stock-predictor
codebase-memory-mcp cli index_repository --repo-path "C:/Users/Mohan/Documents/Projects/stock-predictor"
```

**2. Locate.** Never guess a path:

```sh
codebase-memory-mcp cli search_graph --project stock-predictor --name-pattern '<symbol>'
codebase-memory-mcp cli search_graph --project stock-predictor --file-pattern '<file fragment>'
codebase-memory-mcp cli search_graph --project stock-predictor --query '<what it does>'
codebase-memory-mcp cli search_code  --project stock-predictor --pattern '<exact string>'
```

**3. Resolve a symbol to its source range:**

```sh
codebase-memory-mcp cli get_file_outline --project stock-predictor --file-path internal/llm/orchestrate.go
codebase-memory-mcp cli trace_path --project stock-predictor --function-name <Name> --direction both --depth 2
codebase-memory-mcp cli get_code_snippet --project stock-predictor --qualified-name <qn>
```

`--qualified-name` is the flag; `--name` silently returns nothing. The `qn` column from step 2 is
the argument.

**4. Read only those ranges**, batched into one turn. Read a whole file only if it is under
~120 lines or the question genuinely spans it. `search_code` confirms an exact literal — then
read the range around the hit.

A stale graph is worse than no graph: it answers with code that no longer exists. If a lookup for a
file you know is missing, re-index before concluding anything.

Markdown (docs, specs, `.interface-design/`) is indexed by the graph too, but for prose read the
files directly when you need exact wording.

## Project facts worth not rediscovering

- Spec: `docs/superpowers/specs/2026-10-27-stock-predictor-design.md` (binding).
- Plan: `docs/superpowers/plans/2026-10-27-stock-predictor.md` (binding, task by task).
- Design system: `.interface-design/system.md` (binding for all front-end work).
- No test may hit the network. Fixtures only.
- **Every identity is a UUIDv7 in text** (`internal/ids`, a wrap over `google/uuid`), and every
  foreign key is that text — a plan's `plan_id`, a fill's `instrument_id`, a notification's
  `signal_id`. There is no integer key and no second `uuid` column: the id sorts in creation order,
  so `ORDER BY id DESC` still means "newest first". The migrations are only in
  `internal/db/migrations` (the tree the embed reads); do not recreate `migrations/` at the root.

- `api_calls` and `cash_ledger` are append-only. Nothing updates or deletes those rows.
- **Every money write is one transaction.** A fill moves the position, the trade row and the
  cash ledger together (`trades::record`), a correction does the same (`trades::edit`), and a whole
  plan posts inside one transaction (`approve_plan`). A leg that cannot post rolls the others back —
  half a swap is worse than none.
- The environment is four variables only: `BIND`, `DB_PATH`, `PUBLIC_URL`, `SECRET_KEY`.
- A developer's `.env` (gitignored; `.env.example` is the template) is read at start-up and may
  carry `DEEPSEEK_API_KEY` (`OPENAI_API_KEY`, `GEMINI_API_KEY`, `CUSTOM_API_KEY`) so prompts can
  be exercised without a key at rest. It never writes a setting: a stored key wins, and an
  already-exported variable is not overridden. Nothing from `.env` ships.
- Provider keys, the ntfy token, the PushGo channel password and gateway token, and the complete
  proxy URL are encrypted at rest (`internal/secrets`, `enc:v1:` prefix). Losing the key means
  re-entering them. Everything else — budget, limits, provider and keys, ntfy/PushGo toggles,
  polling cadence, the proxy bypass — is a `settings` row, edited on the Settings page and applied
  without a restart.
- The settings page is six settings tabs (`/settings/:tab`), each stamped on its own, plus `/settings/access` and `/settings/logs`.
- Prompt files: `prompts/{decide_v1,escalate_v1,rotate_v1,plan_stock_v1,plan_mf_v1,plan_trade_v1,watch_v1,news_analyse_v1,wire_read_v1,wire_triage_v1}.md`.
  Two book calls, two books, three purses: `plan_stock_v1` (whole stock book, 0–3 moves, every buy
  carries a stop and target, stored as one `plan_id` group) and `plan_mf_v1` (fund book only, 0–2
  moves sized in rupees, no stops — a fund has no price to stop at). Both daily plans are asked on
  the first tick at or after 09:05 IST (`stock_plan_last` / `mf_plan_last`), whether or not the scan
  ran that tick — so a restart at noon still asks. **Both** plans are once-a-day book decisions (`stock_plan_last` /
  `mf_plan_last`); per-stock calls cover the intraday. `plan_v1` still resolves to the stock prompt
  for old audit rows.
- The short-term list is asked once per IST day (`trend_list_last`) and stored in
  `trend_candidates`: NSE's `allSec` gainers and NSE's `NIFTY` group (the Nifty 50's own movers),
  deduped by symbol, the exchange winning. Each of the first four candidates is then given its own
  dated news as `{{web}}` — read from `news_links`, not from a search. A DeepSeek
  `/v1/tools/search` remains as the fallback for a name with no stored news, and only when the app
  knows the company's name: a bare ticker matches another exchange's listing (`LSE:BBOX` is not
  `BBOX.NS`), so a hit is checked against the name's own words and dropped when they are absent.
  The query carries the window as operators — `after:YYYY-MM-DD lang:en` — and a result older than
  three days, undated or untitled is dropped anyway.
- The proxy is chosen only by the database: `internal/httpx` is the one client builder and sets
  `Transport.Proxy` from the stored setting (nil for direct), so `HTTP_PROXY` can never win.

## Project structure: where a change goes

One process (`cmd/server`), one HTTP surface (`internal/api`), one engine (`internal/engine`), and one
repository layer every query goes through (`internal/db/repo`). A domain package composes what is
below it and never reaches around it.

| Path                                                                            | What lives there                                                                                            |
| ------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `cmd/server`                                                                    | `main.go`: env, wiring, `pollLoop`, manual runs, shutdown. No business rules.                               |
| `cmd/scenario`                                                                  | a local tool that renders real prompts for sample scenarios; never shipped.                                 |
| `internal/api`                                                                  | routes, handlers and the JSON shapes the Vue app reads.                                                     |
| `internal/engine`                                                               | one tick: gather, gate, decide, plan, record, push. Owns the decide gate and the three book plans.          |
| `internal/rules`                                                                | everything before a model call: settings, budgets, indicators, stops, bands, purses.                        |
| `internal/llm`                                                                  | provider clients, prompt render, reply parse, validation, the `api_calls` audit row.                        |
| `internal/market`                                                               | what the engine needs from outside — NSE, Yahoo, Google News, AMFI — behind `MarketSource`.                 |
| `internal/news`                                                                 | the India wire the News page reads, and the analyser that links a story to a company.                       |
| `internal/trend`                                                                | the short-term list and the evidence block `plan_trade_v1` reads.                                           |
| `internal/wire`                                                                 | the once-a-day wire read (`wire_read_v1`) every plan consumes.                                              |
| `internal/benchmark`                                                            | the long-term list: the Nifty 100 ranked by return.                                                         |
| `internal/listing`                                                              | fresh IPO listings: discovery, minute pricing, the listing-day trigger and the first-week panel.            |
| `internal/scan`, `internal/screen`, `internal/watchlist`                        | the watch scan, the turn test, and the waiting room the Book shows.                                         |
| `internal/fundscan`, `internal/ipo`                                             | fund discovery, and one issue from application to listing.                                                  |
| `internal/trades`                                                               | fills, the position projection and the cash ledger, in one transaction.                                     |
| `internal/tape`                                                                 | the tape text a prompt reads: volume note, event age, path.                                                 |
| `internal/db`                                                                   | the SQLite connection, the ordered migration list, and `migrations/` — the only migration tree.             |
| `internal/db/repo`                                                              | every query, one file per table family — news, bars, trades, signals, runs, wire, ipo, auth, jobs included. |
| `internal/models`                                                               | the value types every layer shares.                                                                         |
| `internal/{ids,tstamp,schedule,httpx,proxyurl,validate,logging,config,secrets}` | shared leaves — see below.                                                                                  |
| `internal/{auth,apikeys,notify,runs,housekeeping}`                              | the door, the bearer tokens, the push, the run record, the daily job.                                       |
| `internal/{ledger,seed}`                                                        | the holdings read the Book shows, and a demo watchlist.                                                     |
| `prompts/`                                                                      | prompt text by name (`decide_v1.md`, `plan_stock_v1.md`, …), embedded at build.                             |
| `web/src`                                                                       | the Vue app: `views/`, `components/`, `api.ts`, `format.ts`, `app.css`.                                     |
| `docs/`                                                                         | the spec, configuration and deploy notes, reference, and `testing/flows.md`.                                |

`data/` (the SQLite file, `logs/`, the key) and `Temp/` (builds, a throwaway database, screenshots)
are gitignored runtime trees; nothing in either is committed.

### Where does my change go?

- **A new endpoint** — handler in `internal/api`, the type it returns in `web/src/api.ts`, the screen in
  `web/src/views`. A query it needs is a repo method, not SQL in the handler.
- **A new model call** — one prompt file in `prompts/` (and `internal/llm/prompts/`, same bytes), render
  and parse in `internal/llm`, and the call site in the domain that owns the decision. The audit row is
  automatic; a call that is not gated by a window or a marker is a bug.
- **A new table or column** — a migration in `internal/db/migrations` plus a method on the repo struct
  for that table family. Migrations are applied in order and must be safe to run twice.
- **A new scheduled job** — the work in its domain, the gate in `internal/engine` or `internal/schedule`,
  the marker in `settings`, and an `internal/runs` row when it decides something.
- **A new reusable helper** — see the rule below; it does not go into a new `utils` package.

### Reusable helpers: there is no `utils` package

There is no `util`, `utils`, `common`, `helpers` or `misc`, and none is to be created. A helper that
more than one domain needs goes into the **smallest package that names its concern**:

| Package                        | The reusable concern                                                  |
| ------------------------------ | --------------------------------------------------------------------- |
| `ids`                          | the UUIDv7 text identity every row uses.                              |
| `tstamp`                       | the one timestamp format stored and served.                           |
| `schedule`                     | the market clock: IST days, session and analyser windows, plan slots. |
| `httpx`                        | the one outbound client, and the proxy decision.                      |
| `proxyurl`                     | proxy-URL parsing shared by settings and HTTP.                        |
| `validate`                     | the error vocabulary the rules layer and `llm` share.                 |
| `logging`, `config`, `secrets` | the process logger, env and `.env` parsing, encryption at rest.       |
| `models`                       | a value type, only when two layers really share it.                   |

A helper used in one place stays unexported where it is used. Exported is a decision that a second
package needs it, not a default.

### SQL rules

`internal/db/repo` is the only place a query is written. One struct per table family, all of them
built once per connection by `repo.For(pool)` — one file per family under `internal/db/repo` — and a
method per query that takes the values it needs as arguments. A domain package composes those
methods; it does not open a query of its own.

- **One set per connection.** `repo.For(pool)` returns the same pointers every time; `repo.NewX(pool)`
  in a call path is the defect this replaces. The transaction wrappers (`NewFillTx`,
  `NewCashLedgerTx`, `NewHousekeepingTx`) are the exception — they wrap an open `*sql.Tx`.

- **A new query is a new method** on the struct for its table. A `pool.Query`, `pool.QueryRow` or
  `pool.Exec` outside `internal/db/repo` is a defect, not a style choice.
- **One write is one method.** A write that spans tables owns its transaction inside the method
  (`Instruments.SweepUnusedGlances`), so no caller can half-do it.
- **The repository has no opinions.** Sizing, ordering by meaning, prompt text and "should this be
  asked" stay in the domain; the method returns rows and takes arguments.
- **Every query is a method on the repository.** `internal/trend`, `internal/wire`, `internal/trades`,
  `internal/engine`, `internal/api`, `internal/rules`, `internal/llm`, `internal/news`, `internal/auth`
  and the small packages have no SQL left; `TestNoSQLOutsideTheRepository` fails the build if a
  `Query`, `QueryRow`, `Exec` or `Prepare` carrying SQL appears anywhere but `internal/db/repo` (and
  `internal/db/db.go`, which owns the connection and the migration statements).

### Go conventions this repo follows

- Every package opens with a `// Package x is …` line that says what it owns. One sentence.
- Unexported by default; export when a second package uses it. A type is defined in the package that
  owns the concept, and a consumer declares the interface it needs.
- Errors are values: wrap with `%w` and name the subject (`fmt.Errorf("nse: status %d", code)`). A
  domain function returns an error; a panic there is a bug, not error handling.
- `context.Context` is threaded through the long-lived things — process start, the poll loop, the MCP
  tool calls — and is never stored in a struct. The market and model clients are called synchronously
  from the loop, which owns the tick.
- A nullable column is `sql.NullString`/`sql.NullFloat64` at the repo boundary and a pointer or zero
  value above it; a `*float64` in the API type mirrors a column that can be NULL.
- Time is a parameter, never `time.Now()` inside logic: `now time.Time` is passed in so a test can
  place the clock. Only the loop and the API read the real clock.
- Tests sit beside the code as `_test.go`, use fixtures, and **never hit the network**. A table-driven
  test where the cases are data; a benchmark in `internal/rules` for anything on the tick path.
- `EngineDeps` function fields (`DailyList`, `NewsSearch`, `CandidateBlock`) are how a test substitutes
  a dependency; `internal/market` interfaces are how it substitutes the exchange.
- JSON served to the app is snake_case and mirrors the column names; the field is documented by its
  name, not by a comment.
- `gofmt` is the formatter, and CI runs `gofmt -l cmd internal`, `go build ./...`, `go vet ./...`,
  `govulncheck ./...`, `go test ./... -count=1`, the `internal/rules` benchmarks, then `vitest` and
  `npm run build`.

## Front-end work: always use the `ui-ux-design-pro` skill

**A UI change is not done until screenshots exist — and they are shown.** Before you say a screen is
fixed, capture it at **1440 and 390**, in **light and dark**, and put the images in the conversation
(or the PR). Measure what matters with `getBoundingClientRect()` — shared left edges, right edges of
numbers, input widths, overflow — rather than describing it. A passing build, a green CI and a
type-check say nothing about how it looks; a screenshot that has not been taken is a claim you cannot
make. If a screenshot cannot be produced, say so plainly instead of implying the visual was checked.

Before any UI change, load `ui-ux-design-pro` (`/skill:ui-ux-design-pro`, or read its `SKILL.md`
and the reference it points at). It carries the token architecture, the type scale and the
checklist that keep this app looking like one hand drew it. Then obey `.interface-design/system.md`.

Non-negotiables it enforces here: one alignment rule per table (text left, numbers right), no
column whose content can force the table wider than the page (long text wraps in its own cell),
and no new navigation item appended to a growing list — a page joins a group.

A UI change is done when a headless screenshot shows it, at 1440 and 390, not when the file is
written — and when the alignment is measured, not eyeballed: `getBoundingClientRect()` on the
left edge of every line that is supposed to share one, and on the right edge of every number.

## Front end: Vue, one page at a time

The stack is **Vue 3 + vue-router** (design: `docs/superpowers/specs/2026-11-14-vue-migration-design.md`).
The migration is **finished**: every page is a view (`views/`), the renderers (`pages/`, `wiring/`,
`renderer.ts`, `LegacyView.vue`) are deleted, and `main.ts` is a router and nothing else.

**daisyUI is installed with the `d-` prefix** (`web/src/styles/tailwind.css`): a ported page writes
`d-btn`, `d-input`, `d-modal`; an unported page keeps its own classes, so neither can restyle the
other. The theme is this app's paper and ink, not a daisyUI preset. Preflight is off on purpose —
it would reset every page still drawn by a renderer.

**`web/UI_STANDARDS.md` is binding** — tokens, type scale, alignment rules, component rules, states,
copy, and the review checklist. It is the written form of this file's UI rules; when they disagree,
the standards document wins on presentation and this one wins on behaviour.

The kit lives in `web/src/components/ui/` — `AppButton`, `AppStamp`, `AppEmpty` today, one per
primitive we actually reuse. A page never hand-writes a `.btn` or a `.stamp`.

The design system did **not** change: `.interface-design/system.md` is still binding, paper and ink
are still the material, and Tailwind/daisyUI were deliberately not adopted.

The layers that mattered are still separate — a view holds state and behaviour, `components/ui/` and
the named components hold markup, `api.ts`/`format.ts` are the contract, and `call-detail.ts` is the
one module that still produces HTML strings (its bodies are pure and escaped). The old layering notes
follow for reference:

- `pages/*.ts` — render only: a payload in, markup out, no DOM access, no event listeners. This is
  why they can be unit-tested with `vitest` and why `renderLedger(d)` keeps its signature.
- `components/*.ts` — shared atoms: `stamp.ts` (`stamp`, `actionStamp`, `toneOf`, `pill`,
  `statusPill`), `decision-actions.ts`, `confidence.ts`, `risk.ts`, `shell.ts`, `call-viewer.ts`.
  A stamp or pill is never hand-written in a page; it goes through the atom, so a BUY looks the
  same on every screen.
- `wiring/*.ts` — behaviour: one module per feature (`settings`, `add-instrument`, `decisions`,
  `runs`, `fills`, `calls`). Each takes a `reload` callback instead of importing the router, which
  is what keeps `main.ts` a router and a timer (about 280 lines).
- `main.ts` — routing, the 60-second refresh, nothing else.

A list that is paged is filtered on the server: `/api/calls` takes `prompt`, `call`, `model` and
`review`, and `x-total-count` is the _filtered_ total, because a pager that counts the whole record
is worse than no filter. The `WHERE 1 = 1` anchor in that handler is load-bearing — without it the
first clause lands in the JOIN's `ON`, where it silently filters nothing.

## Delivery: every change is a PR

**Never cut a release without consent.** A tag, a GitHub release and a version bump in the CHANGELOG
are one action, and it happens only when the user asks for it in that turn ("release", "ship it",
"give me a release now"). Merging a PR is not consent. A green CI is not consent. "It is ready" is not
consent. If the work is finished, say it is finished and stop; the next release is the user's call.

**One change is one pull request, and the release rides in it.** The GitHub Actions minutes on
this repo are the free tier, and every PR is a full CI run — so a fix that touches Go and Vue is one
PR with two commits, not a stack, and the CHANGELOG entry for the version that fix earns is a third
commit in the same PR. The tag is cut on the merge commit afterwards, which costs no CI. A small
change therefore costs one CI run, not two.

**Never commit straight to `main`.** Every piece of work — a fix, a page, a migration — lands as a
pull request that passes the gates below. Open the PR as a **draft** the moment the first commit
exists: a draft costs no CI minutes, and marking it ready runs the gates once, on the change as it
actually is. CI triggers on `ready_for_review`, not on every commit (`.github/workflows/ci.yml`); a
fix pushed after that point needs `gh pr ready` again, or `gh workflow run CI`.

**CI does not run on `main` after the merge, so the branch must be current before it merges.** Run
`gh pr update-branch` (or rebase) first: with the branch up to date, the merge commit's tree is the
tree CI last tested. If that updated the branch, mark the PR ready again — the combined tree has not
been tested yet, and that run is the whole point of the rule.

**A stack is for a large feature, and only when each slice can be reviewed alone** — a schema
rebuild followed by a page that depends on it, not a two-file fix. Three slices is the usual ceiling;
if a slice cannot be explained in one sentence, fold it back into its neighbour. The tool is
`gh extension install github/gh-stack`, and the reference is
[`docs/reference/github-stacked-prs.md`](docs/reference/github-stacked-prs.md).

```sh
gh extension install github/gh-stack    # once
gh stack init                           # first branch of the stack
# work, commit
gh stack add BRANCH-NAME                # next layer
gh stack add -Am "message"              # stage + commit + next branch
gh stack push                           # all branches
gh stack submit                         # opens the PRs with chained bases
gh stack view                           # order, PR links, statuses
```

Without the extension, the same chain by hand: branch from the previous branch and
`gh pr create --base <previous-branch>`; the bottom PR targets `main`, and a stack merges bottom-up.

- Branches: `<type>/<short-topic>` — `feat/`, `fix/`, `chore/`, `docs/`.
- A PR says what changed, why, which spec/task it serves, and how it was verified (commands, flows
  walked); a stacked PR also says its position ("1/3").
- Unrelated work does not ride along: a dependency bump and a behaviour change are separate PRs.

## Quality gates

Before a release, **the browser flows must pass**: `docs/testing/flows.md` is the list — every
page, every control, what it must do — and it is walked with the Chrome DevTools MCP against a
throwaway database. CI does not run it (it needs a browser); a release is not cut until it is green.

**Every offered change runs build, fmt and audit** — not only a release, and not on every commit
into a draft. They are cheap, and a red one is always cheaper to fix now than after it lands.

```sh
go build ./...                               # must compile
gofmt -l cmd internal                        # must print nothing
go vet ./...                                 # must be warning-free
go run golang.org/x/vuln/cmd/govulncheck@latest ./...  # no known vulnerabilities
go test ./...                                # no network
go test ./internal/rules/ -bench . -run XXX  # indicators, prompt render, bar upsert
cd web && npx vitest run && npm run build
cd web && npm run format:check                # Prettier; `npm run format` writes
```

**The front end is formatted by Prettier** (`web/.prettierrc.json`: 100 columns, 4 spaces in
markup and styles, 2 in scripts). `web/UI_STANDARDS.md` and every other `.md` are excluded — prose
is written by hand, not reflowed by a tool. CI does not check the formatting (deliberately, per the
operator): run `npm run format` before pushing and `npm run format:check` when in doubt, and keep
the diff of a formatting pass to its own PR.

**Audit findings are fixed by updating dependencies**, not by ignoring them: bump the module
(`go get <module>@latest && go mod tidy`), and if a pin blocks the fix, say which pin and when it
lifts. CI runs `govulncheck ./...`; a suppression needs a reason and an **end
condition**, the same rule the old `.cargo/audit.toml` entry followed.

Indexes answer a query that exists. Every one was checked with `EXPLAIN QUERY PLAN` against the
real statements; three were dead (`runs_by_started`, `idx_api_calls_conversation`,
`idx_signals_status`) and are dropped. `runs_running` is a _partial_ index — only running rows —
because `runs` only grows and the audit page asks "anything running?" on every load.

Budgets to keep (Go, measured on the Windows dev box): `rules.ComputeIndicators` ~2.8 µs per 250 bars,
prompt render ~55 µs (the book block and cap line are the cheap part; the same benchmark read 43 µs
on an idle machine and 60 µs under load, so compare like with like), a poll's bar write ~220 µs for
the tail and ~5.3 ms cold for 250 rows — the tail number includes the fold read, which is the whole
series on every daily write. A poll is ten of those, so the write stays in milliseconds.

Token knobs: `PROMPT_WINDOW_HOURS` (default 4) is the intraday tape length, the biggest single
lever; the static prompt block is a prefix so DeepSeek's context cache can hit it.
Request count: one per page (`/api/dashboard` carries recent trades, `/analysis` carries signals
and fills), and the dashboard answers 304 when its version tag is unchanged.

A **run** (`internal/runs`, table `runs`) is one unit of scheduler work that _decides_ something —
stock plan, fund plan, short-term pass, or a run you started by hand. A scheduled poll writes no
row: at 15-minute ticks that was ninety-six "nothing happened" rows a day, and the calls it made are
already in `api_calls`. `GET /api/schedule` computes "last ran" and "next due" from the same markers
the scheduler uses (`stock_plan_last`, `mf_plan_last`, the NSE window, `poll_secs`) — the page must
not re-implement those rules.

A **run** (`internal/runs`, table `runs`) is one unit of scheduler work — poll, stock plan, fund
plan, short-term pass — opened _before_ the work and closed after it, because `api_calls` rows only
exist once a reply lands and therefore cannot show "running". Orphans left running by a killed
process are closed at boot. `AppState.manual` is the channel the API uses to ask the **loop** to run
something: the loop owns the market clients, so a manual run is the same code as a scheduled one.

The tag fingerprints the **data**, not row counts: an edited fill changes no id, an archive changes
no id, and a count-based tag answered 304 through both — the screen then looked frozen until a
hard refresh. Any new in-place write needs to be in that hash, or it will be invisible.

## Local testing and screenshots: everything in `Temp/`

`Temp/` is the scratch tree and it is gitignored. A throwaway database, the built binary, the demo
seed and every screenshot of a change go there. Nothing in it is committed, and it is deleted when
the run ends.

The order matters: the front end is served from `web/dist`, so build it before the Go binary, or the
screenshots show the previous CSS.

```sh
cd web && npm run build
go build -o Temp/sp.exe ./cmd/server
BIND=127.0.0.1:8091 DB_PATH=Temp/demo.db PUBLIC_URL=http://127.0.0.1:8091 \
  SECRET_KEY=<64 hex> ./Temp/sp.exe
curl -X POST localhost:8091/api/auth/setup -H 'content-type: application/json' \
  -d '{"username":"…","password":"…"}'
```

A page with no rows proves nothing about spacing, so seed the throwaway database (a `Temp/seed`
program that opens the same file through `db.ConnectAndMigrate` is the least surprising way).

Capture with Chrome `--headless=new --remote-debugging-port=9222`: log in over HTTP, take the
`sp_refresh` value from the login response's `Set-Cookie` (the **non-empty** one — the same response
retires the old `/api/auth` cookie first), `Network.setCookie` it on `/api`, then
`Emulation.setDeviceMetricsOverride` to 1440×900 and 390×844 and `Page.captureScreenshot`. Take each
screen light and dark (`document.documentElement.dataset.theme = 'dark'`). Show the images in the
conversation; a UI change is not done until they exist. Kill only the Chrome whose
`--user-data-dir` is under `Temp/`, never every `chrome.exe`.

`npm` is not on `PATH`:

```sh
export PATH="/c/Users/Mohan/AppData/Roaming/fnm/node-versions/v26.13.1/installation:$PATH"
```
