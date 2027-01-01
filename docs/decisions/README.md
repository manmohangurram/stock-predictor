# Architecture decision records

| ADR | Decision |
| --- | --- |
| [0001](0001-go-rewrite.md) | Rewrite the server in Go |
| [0002](0002-one-process-sqlite-migrations.md) | One process, one SQLite database, ordered embedded migrations |
| [0003](0003-repository-owns-sql.md) | The repository layer owns every SQL query |
| [0004](0004-money-transaction-and-append-only.md) | Money writes are one transaction; ledger and audit are append-only |
| [0005](0005-uuidv7-text-ids.md) | Every identity is a UUIDv7 stored as text |
| [0006](0006-secrets-encrypted-at-rest.md) | Secrets are encrypted at rest with the SECRET_KEY |
| [0007](0007-db-only-proxy.md) | The outbound proxy is chosen only by database settings |
| [0008](0008-three-purses.md) | Three purses with separate cash and limits |
| [0009](0009-human-approved-decisions.md) | Decisions are pending until approved; plans are atomic groups |
| [0010](0010-admin-auth-and-mcp-keys.md) | One admin login for the UI/API, scoped API keys for MCP |
| [0011](0011-mcp-http-rest-dispatch.md) | Expose MCP at POST /mcp over Streamable HTTP |
| [0012](0012-provider-agnostic-llm.md) | Provider-agnostic LLM with file prompts, gates and audit rows |
| [0013](0013-db-settings-four-env.md) | Runtime settings live in the database; four environment variables |
| [0014](0014-scheduled-jobs-markers.md) | Scheduled work is gated by settings markers and recorded as runs |
| [0015](0015-vue-web-tokens.md) | Vue 3 views, prefixed daisyUI and the paper/ink token system |
| [0016](0016-pr-first-delivery.md) | One change per pull request; releases need explicit consent |

These records are retrospective: they capture decisions already implemented in the repository, with
their source specs in `docs/superpowers/` and code/tests as the evidence.
