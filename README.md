<p align="center">
  <img src="docs/icon.png" width="120" alt="Stock Predictor: three rising candles under one trend line">
</p>

<h1 align="center">Stock Predictor</h1>

<p align="center">
  <a href="https://github.com/manmohangurram/stock-predictor/actions/workflows/ci.yml"><img src="https://github.com/manmohangurram/stock-predictor/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/manmohangurram/stock-predictor/actions/workflows/docker-publish.yml"><img src="https://github.com/manmohangurram/stock-predictor/actions/workflows/docker-publish.yml/badge.svg" alt="Docker"></a>
  <a href="https://github.com/manmohangurram/stock-predictor/blob/main/LICENSE"><img src="https://img.shields.io/github/license/manmohangurram/stock-predictor" alt="Licence"></a>
  <a href="https://github.com/manmohangurram/stock-predictor/tags"><img src="https://img.shields.io/github/v/tag/manmohangurram/stock-predictor?label=release" alt="Release"></a>
  <a href="https://github.com/manmohangurram/stock-predictor/pkgs/container/stock-predictor"><img src="https://img.shields.io/badge/GHCR-linux%2Farm64-blue" alt="Container image"></a>
</p>

**Stock Predictor** is a self-hosted portfolio ledger for Indian markets. It watches what you hold,
suggests buy and sell decisions with a full exit plan, and pushes **one notification** when
something actually needs doing — a stop breached, a target reached, or a new entry worth the money.

It is not a price oracle. The engine is a deterministic strategy plus a language model's judgement on
the news, and every number it suggests is validated against your cash, your limits and the price band
before you see it.

<img src="docs/screenshot.png" alt="The ledger: holdings split into stocks and mutual funds, with P&L and exit plans">

### Trying prompts locally

Copy `.env.example` to `.env` (gitignored) and put a key in it:

```sh
DEEPSEEK_API_KEY=sk-...
```

The server reads `.env` at start-up. A key stored in Settings wins over this one, and nothing
from `.env` is ever written into the database — it exists so a prompt can be run against a
real model without keeping a key at rest. Development convenience, not a deployment variable.

## Current Features

- **Three monthly allowances, not ceilings.** Long-term stocks, mutual funds and the short-term book
  each get their own purse — granted on the 1st, expiring at month end, and never sharing money: the
  fund purse cannot buy a stock and a leftover does not top up another pot — recorded as its own ledger kind, never as a trading loss. Raising the
  allowance mid-month tops the pot up; lowering it claws the unspent part back.
- **Decisions need your say-so.** Every suggestion is `pending` until you approve it — with the fill
  you actually got, quantity and price editable — or reject it with a reason. The ledger shows what
  is still under review; approved and rejected live behind a filter.
- **Swaps are book decisions.** A stock plan may sell one holding to fund another in one group,
  approved or refused as a unit, and a swap that does not balance is refused before any money
  moves.
- **The model sees the book, not one stock.** Every prompt carries the holdings and a plain sentence
  saying what the purse can spend, and once a day two book calls ask separately: `plan_stock_v1` may
  propose up to three **stock** moves that stand or fall together — sell one holding to fund another,
  approved as one plan — and `plan_mf_v1` up to two **fund** moves sized in rupees from the fund
  purse. The rules layer nominates and prices a candidate; it raises no buy of its own, so a stop,
  target or expiry SELL is the only signal written without a model call.
- **Three purses, one process.** Long-term stocks, mutual funds and the short-term book each have
  their own capital and history; the stock and trade books have their own limits. None can starve
  another, and the same stock can sit in both books.
- **Stocks and mutual funds, handled as what they are.** Funds are bought at NAV and held — no
  intraday exit exists, so they cannot be filled into the short-term pot, and their table has its own
  columns.
- **Buy _and_ sell.** A breached stop or a reached target is a SELL signal and a high-priority push
  on the very next poll. The model may explain that, never talk the app out of it.
- **Every suggestion is checked** against available cash, per-trade caps, one-instrument exposure,
  the profit band, ATR distance, stop side and positions actually held. A proposal that fails becomes
  `BLOCKED`, never silently resized.
- **Honest about silence.** A quiet instrument says why it is quiet — "rules see no entry (trend —
  close below SMA200)", "no DeepSeek key — no decision", "called 12 minutes ago".
- **One notification per actionable change**, deduplicated, with a deep link back to the ledger.
- **Cheap to run.** The model is called only when the price moved or the headlines changed — never
  just because time passed — and Audit records the exact reason for every call next to what you did
  with the decision it produced. The static prompt block is a cacheable prefix.
- **Best-fund discovery.** Once a day, a curated list of large equity funds is ranked by their
  trailing return (3-year, falling back to 1-year) and a fund you hold gets its NAV series stored for
  the chart. The scan proposes nothing: no decision is made without a model call.
- **The watch room.** A name that ran well and then fell waits here until it turns or its one-week
  lease ends; expired rows prune themselves on the next poll or read. Its refresh stores the
  two-year series and recomputes the fall, the tape and the turn, and a name that turned joins the
  stock plan's **Watching** group. A watch row resolves to the instrument's own listing, so a
  BSE-only name added as a bare ticker still gets its bars and quotes. Suggestions from the wire are
  deduped per symbol, hidden once the name is watched, expire after seven days, and approving or
  rejecting one settles its duplicates.
- **Freshly listed IPOs.** In their first week, stocks that just listed are priced every minute from
  their one-minute tape and shown in a **Freshly listed** panel on Watching with their IPO band and
  first-day move. A rise of at least ₹10 since the app last looked asks the short-term plan for a
  normal buy — including issues you never applied to — with the stop under the move it was bought on.
- **Short-term book.** Once per IST day the app stores NSE's gainers and the Nifty 50's own movers,
  then the scheduled `plan_trade_v1` call sees the trade purse and those candidates and may propose
  **0–2 moves** that only make sense together — every buy carries a stop and a target and an expiry
  no longer than three sessions. The app closes a trade at its stop, target or expiry in its own
  pending SELL decision, and pushes once per plan.
- **Everything is a settings row** — budget, limits, model and key, ntfy, polling cadence and an
  HTTP proxy — edited in the UI and applied on the next tick. Four environment variables remain.
- **Auditable.** Every outbound call stores its prompt and its raw reply; the Audit page renders the
  exchange as it happened.
- **Removable.** An instrument you never traded is deleted with its bars; one with fills is archived
  so its history survives; one you still hold is refused until it is sold.

## How it decides

```
                ┌───────────── poll every 15 min (2 h after the close) ─────────────┐
Yahoo Finance ──┤ prices, daily bars, intraday tape, headlines                      │
AMFI (India) ───┤ mutual fund NAV                                                │
                └────────────────────────┬──────────────────────────────────────────┘
                                         ▼
                            rules layer (trend, RSI, ATR, budget)
                                         │ candidate or "nothing here"
                                         ▼
                            DeepSeek: decide / ask for an article / pass
                                         │  one escalation, ≤3 articles, ≤7 days
                                         ▼
                            validator: ATR band, stop side, cash, holdings,
                                       profit expectation, citations
                                         ▼
                          ledger row + one ntfy push (deduplicated)
```

Long version, including why the three purses are separate: [`docs/how-it-works.md`](docs/how-it-works.md).

## Getting Started

```yaml
services:
  stock-predictor:
    image: ghcr.io/manmohangurram/stock-predictor:latest
    container_name: stock-predictor
    restart: unless-stopped
    ports:
      - "${PORT:-8080}:8080"
    environment:
      PUBLIC_URL: ${PUBLIC_URL:-}
      SECRET_KEY: ${SECRET_KEY:?set SECRET_KEY in .env — openssl rand -hex 32}
      TZ: ${TZ:-Asia/Kolkata}
    volumes:
      - ${DATA_DIR:-./data}:/data
```

```bash
cp .env.example .env      # then put an `openssl rand -hex 32` in SECRET_KEY
docker compose up -d
open http://localhost:8080
```

First run: set the budget on **Settings → Money**, add instruments from the ledger's search box, and
record what you already hold. The image is built for `linux/arm64` and is published
only from a `v*` tag.

Docker, Compose, a systemd unit, backups and the container's `/data` uid edge case:
[`docs/deployment.md`](docs/deployment.md).

## Sign in

The first time you open the app it asks you to set the admin password; every launch after that asks
you to sign in. There is one account, it holds one book, and the password cannot be recovered — only
replaced from inside the app once you are in.

Access is a short-lived JWT (fifteen minutes, signed with a key derived from `SECRET_KEY`) plus a
thirty-day refresh token in an HttpOnly cookie that rotates on every use. Signing out, or changing
the password, revokes it. Rotating `SECRET_KEY` ends every session, which is the emergency lever.

## Configuration

Four environment variables, and nothing else:

| Variable     | Default                   | Meaning                                                          |
| ------------ | ------------------------- | ---------------------------------------------------------------- |
| `BIND`       | `127.0.0.1:8080`          | Listen address; the image sets `0.0.0.0:8080`                    |
| `DB_PATH`    | `data/stock-predictor.db` | The SQLite file; the image sets `/data/stock-predictor.db`       |
| `PUBLIC_URL` | _(empty)_                 | The address you reach it at, for the deep link on a notification |
| `SECRET_KEY` | _(key file)_              | 32 bytes that encrypt the stored secrets: `openssl rand -hex 32` |

Budget, currency, the three purses' settings, the limits, the model provider and its key, ntfy/PushGo,
the polling cadence, plan run times and the proxy are **settings rows edited in the UI**, applied on
the next tick. Provider keys, the ntfy token, the PushGo secrets and the proxy URL are encrypted at
rest.

Full reference — every setting, the proxy, the secrets, the risk limits, the provider table:
[`docs/configuration.md`](docs/configuration.md). Every endpoint, and which the UI uses:
[`docs/api.md`](docs/api.md).

## MCP access (for an assistant)

The app is an MCP server at `POST /mcp`, so an assistant can read the book and, with the right key,
act on it. It speaks Streamable HTTP in stateless JSON mode: each request stands alone, and a
restart costs a session nothing.

**1. Create a key.** Settings -> Access -> name it, pick a scope and a lifetime (1, 7, 30, 90, 365
days, or never). The token (`spk_...`) is shown once and never again; only its hash is stored.

**2. Point the client at it.**

```json
{
  "mcpServers": {
    "stock-predictor": {
      "type": "http",
      "url": "https://your-host/mcp",
      "headers": { "Authorization": "Bearer spk_..." }
    }
  }
}
```

**3. Use it.** A `read` key sees the whole book and its surrounding pages: `get_dashboard`,
`list_positions`, `list_decisions`, `list_trades`, `get_instrument`, `get_instrument_chart`,
`list_archived`, `get_market`, `list_runs`, `get_settings`, `list_watchlist`, `list_watch_symbols`,
`list_fresh_listings`, `list_ipos`, `lookup_ipo`, `get_ipo_sheet`, `list_news`, `get_wire`,
`list_calls`, `get_call`, `list_call_facets`, `list_mcp_calls` and `search_instruments`. A `write`
key also gets `approve_decision`, `reject_decision`, `record_trade`, `edit_trade`, `delete_trade`,
`delete_position`, `add_instrument`, `restore_instrument`, `archive_instrument`, `delete_instrument`,
`refresh_instrument`, `set_target_profit`, `add_watch`, `remove_watch`, `add_ipo`, `update_ipo`,
`remove_ipo`, `sync_ipos`, `link_news`, `unlink_news`, `approve_wire_suggestion`,
`reject_wire_suggestion`, `start_run`, `test_notify`, `test_proxy` and `update_settings`.

A `write` key can move money: it approves proposals and records fills. It can also write settings,
including the provider key, the ntfy token and the proxy password -- **written but never returned**.
A key cannot mint or list keys, so a token cannot extend itself. Every tool call is recorded, and
revoking is one click on the same tab.

Keys guard `/mcp` only. The web UI and `/api/...` use the admin session token from `/api/auth/login`.

## Development

```bash
go build ./...                   # must compile
gofmt -l cmd internal            # must print nothing
go vet ./...                     # must be warning-free
go run golang.org/x/vuln/cmd/govulncheck@latest ./...   # no known vulnerabilities
go test ./...                    # no test touches the network
go test ./internal/rules/ -bench . -run XXX   # indicators, prompt render, bar upsert
cd web && npx vitest run && npm run build
```

Logs: `go run ./cmd/server --debug` writes stderr plus `data/logs/app.log` (10 MB per file, three
old files kept). See [deployment](docs/deployment.md#logs) for the file, rotation and flags.

Spec and plan live in [`docs/superpowers/`](docs/superpowers/), the design system in
[`.interface-design/system.md`](.interface-design/system.md).

## Support

- Bug reports and feature requests: [GitHub Issues](https://github.com/manmohangurram/stock-predictor/issues)
- Before asking: the [configuration reference](docs/configuration.md) and
  [deployment notes](docs/deployment.md) cover most of it.

## Security

One admin account guards the app: the first visit sets its password, the browser holds a short-lived
access token and a rotating HttpOnly refresh cookie, and every `/api/...` route except health and the
auth routes refuses an unauthenticated request. MCP clients use separate scoped bearer keys that guard
`/mcp` only. Put it on a trusted LAN or behind a VPN rather than the open internet. Secrets are
encrypted at rest, which protects a copied database — not a machine. The full note is in
[`docs/deployment.md`](docs/deployment.md#security).

## Limitations worth knowing

- **Indian markets only.** NSE/BSE via Yahoo, mutual fund NAV via AMFI. The session window is IST.
- **Yahoo and AMFI are unofficial.** A shape change breaks the fetch; the parsers fail loudly rather
  than inventing a number.
- **The short-term book is a model plan, not a backtested strategy.** Entries come from the day's
  movers and freshly listed IPOs, carry an expiry of at most three sessions, and stop, target and
  expiry exits are emitted as pending SELL decisions on the poll tick.
- **No order automation.** The app never places a trade; it records the fills you approve.
- **One process, one SQLite file.** No clustering, no read replicas. That is the point.

## Licence

Apache 2.0 — see [LICENSE](LICENSE).
