# Configuration

Everything the app reads, and where to change it. The short version: four environment variables,
and everything else is a settings row edited on the Settings page.

**Four environment variables. Everything else is a settings row, edited in the UI.**

| Variable     | Default                   | Meaning                                                                                            |
| ------------ | ------------------------- | -------------------------------------------------------------------------------------------------- |
| `BIND`       | `127.0.0.1:8080`          | Listen address (`0.0.0.0:8080` in a container; the image already sets it).                         |
| `DB_PATH`    | `data/stock-predictor.db` | SQLite file. The parent directory is created on boot.                                              |
| `PUBLIC_URL` | _(empty)_                 | The address the app is reachable at, used only for the deep link on a notification.                |
| `SECRET_KEY` | _(generated file)_        | 32 bytes — 64 hex characters or base64 — that encrypts the stored secrets. `openssl rand -hex 32`. |

Logging is not an environment variable: `--debug` adds per-request detail and `--log-file` moves
the rotating file (see [deployment](deployment.md#logs)).

A developer's `.env` in the working directory **is** read at start-up, but only for variables that
are not already exported, and nothing from it is ever written to a setting. In production the four
variables above are the whole surface.

### Where did the rest go?

Every knob that used to be an environment variable is now a tab on the Settings page, applied
without a restart — the scheduler reads them at the top of every tick:

| Tab               | What it holds                                                                                                                    |
| ----------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| **Money**         | the three purses (long-term stock, mutual fund, short-term), the currency and pause windows                                      |
| **Risk limits**   | both stock/trade limit sets side by side, entry slippage, the ATR limit band and the tax rates                                   |
| **Model**         | provider, model, base URL, API key                                                                                               |
| **Notifications** | ntfy and PushGo with an On/Off switch each, and a test button                                                                    |
| **Cadence**       | poll/off-hours seconds, news poll minutes, prompt window hours, daily call cap, minimum price move, scan filters, plan run times |
| **Network**       | the complete proxy URL (credentials encrypted) and a bypass list, with test and remove                                           |

The Settings rail also routes **Access** (`/settings/access`, the admin password, MCP keys and live
sessions) and **Logs** (`/settings/logs`, recent MCP tool calls).

| Retired variable              | Now                                                                                         |
| ----------------------------- | ------------------------------------------------------------------------------------------- |
| `POLL_SECS`, `OFF_HOURS_SECS` | Cadence tab (default 900 s / 7200 s)                                                        |
| `LLM_MIN_PRICE_MOVE`          | Cadence tab (default 2.0) — below this move, and with no new headline, no call              |
| `LLM_DAILY_CAP`               | Cadence tab (default 200 calls)                                                             |
| `LLM_MAX_SILENCE_SECS`        | retired — no silent-gap call; per-stock calls follow the gate and the book plans their slot |
| `PROMPT_WINDOW_HOURS`         | Cadence tab (default 4 hours of tape)                                                       |
| `DEEPSEEK_BASE_URL`           | gone — the Model tab's Base URL, or the provider's default                                  |

If one of those is still set, the app logs a warning at boot and ignores it. That is deliberate: a
silently ignored `POLL_SECS=600` costs an evening of wondering why nothing changed.

### The proxy

One proxy for all outbound traffic — market data, the model API and phone pushes. It lives in the
settings, so **the environment is never consulted**: `internal/httpx` builds the one transport with
`Proxy` set only from the stored setting (nil for direct), which is what stops `HTTP_PROXY` from
quietly outranking what the page says.

Paste the complete URL, credentials included — they are sent as a proxy authorization header:

```
http://user:password@proxy.example.in:3128
```

The whole URL is stored encrypted at rest like the model key (`proxy_url`), never in a plain setting
row, and the API only ever returns the host (`proxy_host`) and `proxy_configured`. Leaving the field
blank keeps the stored proxy; **Remove proxy** clears it. **Test** on the Network tab sends one
request through it before you trust it; a wrong proxy otherwise shows up as silence.

### Secrets at rest

The model API key, the ntfy token, the PushGo channel password and gateway token, and the complete
proxy URL are stored encrypted with XChaCha20-Poly1305, as `enc:v1:…`. The key comes from
`SECRET_KEY`; without it, a `secret.key` file is created beside the database (mode 0600).

What this buys: a copied `stock-predictor.db`, a backup, or `sqlite3` open in a terminal shows
ciphertext instead of your keys. What it does **not** buy: protection from anyone who has the data
directory or `SECRET_KEY`. Authentication is a separate layer — one admin account with a
short-lived access token and a rotating refresh cookie. Lose the key and the stored secrets are gone;
they are re-entered on the Settings page.

## Phone notifications

Open **Settings → Notifications**. Two services are built in — [ntfy](https://ntfy.sh) and
[PushGo](https://pushgo.dev) — each with its own **On / Off** switch. Turn on one or both: every
push goes to every enabled service, and nothing is pushed while all of them are off. A provider
cannot be enabled until its required fields are filled.

**ntfy** — no account, works from a home server to a phone anywhere; self-hosted instances work the
same way.

| Field            | What it is                                                                                                                          |
| ---------------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| **Topic**        | The channel name. Make it long and random (`stock-predictor-7f3k9m2q`) — anyone who knows it can read your alerts.                  |
| **Server**       | `https://ntfy.sh`, or your own instance.                                                                                            |
| **Access token** | Optional, only for a protected topic (`tk_…`). Write-only: it is never returned by the API and an empty field keeps the stored one. |

**PushGo** — an open-source channel push service (iOS/Android clients, public or self-hosted
gateway). Create a channel in the PushGo app; the app shows the channel ID and the password you set.

| Field                | What it is                                                                      |
| -------------------- | ------------------------------------------------------------------------------- |
| **Channel ID**       | The channel the app created.                                                    |
| **Channel password** | The 8–128 byte password set with the channel. Write-only; stored encrypted.     |
| **Gateway**          | `https://gateway.pushgo.dev`, `https://gateway.pushgo.cn`, or your own gateway. |
| **Gateway token**    | Optional; only for a private gateway that sets `PUSHGO_TOKEN`. Write-only.      |

A notification's High priority maps to PushGo `severity: high` (ntfy `Priority: high`), and tapping
it opens that instrument's page when `PUBLIC_URL` is set. **Send test** uses the same send path as a
real signal and goes to every enabled service; one provider failing is logged and does not stop
the other, and the notification is only recorded as sent when at least one accepted it.

From a terminal, the equivalent is:

```bash
go run ./cmd/server --test-notify          # or /usr/local/bin/stock-predictor in the image
```

The notification settings live only in the database; there is no environment seeding. Edits apply on
the next poll.

**What gets sent:**

- `SELL · INFY 17 units` — high priority, red-light tag, with the stop that triggered it.
- `BUY · HDFCBANK 12 units · limit 1,650.00` — with `sell if ≤ 1,590 · take profit ≥ 1,735` and
  the cost, so the whole trade can be placed from the notification.

**What never gets sent:** `BLOCKED` signals (there is nothing to do about them), unchanged
signals, and `pass`. A signal already pushed is not pushed again, and a failed push leaves no
record so the next tick retries it rather than losing it.

## Risk limits

Settings carries a separate set for each pot, because a swing book and a long-term book should
not share a ceiling:

| Setting                  | Default | What it stops                                                   |
| ------------------------ | ------- | --------------------------------------------------------------- |
| Minimum profit %         | 5       | the floor for any stock's profit target                         |
| Maximum profit %         | 50      | a fantasy target that will never fill                           |
| Minimum per trade        | 500     | fills eaten by fees                                             |
| Maximum per trade        | 50,000  | one order becoming the portfolio                                |
| Maximum per instrument % | 25      | concentration — total exposure to one symbol, all fills counted |

**These bound a stock's target, not the pot.** `min` and `max` are the allowed band for any
single instrument's profit expectation; a stock's own target defaults to `min` and is set on its
page. A stock may raise its floor inside the band, never above `max` — the ceiling is global, so
0.5%-per-trade scalping and 200%-fantasy targets are both impossible. The
validator checks, in this order: cash and holdings, then the per-trade amount, then the
per-instrument total, then the profit band, then price sanity. A refused trade is recorded as
`BLOCKED` with the reason, never silently dropped. The rules layer clamps its own sizing to the
same numbers, so a fallback cannot sneak past them either.

## Choosing a model provider

**Settings → Model.** Any of these, with one key field for whichever is selected:

| Provider          | Default model      | Notes                                                                                                       |
| ----------------- | ------------------ | ----------------------------------------------------------------------------------------------------------- |
| **DeepSeek**      | `deepseek-chat`    | Cheapest of the four; the only one that can also fetch an article's body for the escalation step.           |
| **OpenAI**        | `gpt-4o-mini`      | OpenAI-compatible request, JSON response mode.                                                              |
| **Google Gemini** | `gemini-2.0-flash` | Different request and response shape, handled in `internal/llm/provider`.                                   |
| **Custom**        | —                  | Any OpenAI-compatible endpoint: OpenRouter, Groq, a local Ollama (`http://localhost:11434/v1`), or a proxy. |

Each provider's key is stored separately, so switching between them does not lose the others.
The base URL and model name are editable, which is what makes the custom option work. Without any
key the rules layer runs alone and no call is ever made.

---

Back to the [README](../README.md) · how it decides in [how-it-works.md](how-it-works.md) · deployment in [deployment.md](deployment.md)
