# ADR-0001: Rewrite the server in Go

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The original Rust server was being maintained by one owner who wanted the API, engine, data layer and
build/deploy path to match the project's current structure. `docs/go-migration.md` records the port:
gin for HTTP, `github.com/glebarez/go-sqlite` (pure Go, `database/sql`) for SQLite, WAL mode in the
DSN, and `go:embed` for migrations and prompts.

## Decision

Replace the Rust tree with a single Go module whose server is `cmd/server`. Keep the SQLite schema,
API JSON, prompt files, the four environment variables and the `enc:v1:` secret format compatible
with existing databases. The Rust tree is deleted; `docs/go-migration.md` records the completed port.

## Alternatives Considered

### Keep maintaining Rust

Rejected: the owner had already decided the rewrite was the path forward, and the Go port could be
verified against the same schema, fixtures and browser flows.

### Change schema or API during the rewrite

Rejected: existing databases and the Vue client had to keep working; byte-compatible secrets and
the same JSON surface made the migration a behaviour-preserving port.

## Consequences

- One toolchain and one language for the server, engine, SQL and tests.
- `CGO_ENABLED=0` and a pure-Go SQLite driver keep the Docker cross-compile simple.
- Historical Rust notes remain only as migration history in `docs/go-migration.md`.
