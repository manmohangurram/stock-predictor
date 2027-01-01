# ADR-0002: One process, one SQLite database, ordered embedded migrations

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The app is a single-owner portfolio ledger that runs on a home server or a small container. It has
no horizontal scaling requirement and its state fits comfortably in SQLite. Schema changes ship with
the binary and must apply deterministically to an existing database.

## Decision

Run the poll loop, HTTP API, scheduled jobs and static Vue app in one process (`cmd/server`), backed
by one SQLite file at `DB_PATH`. Migrations live only in `internal/db/migrations/`, are embedded into
the binary and are applied in order at connection time; each migration is safe to run twice.

## Alternatives Considered

### A separate worker process and database server

Rejected: it adds deployment, backup and connection-pool complexity for a single-user application
whose writes are already serialised in short transactions.

### Runtime schema patching outside migrations

Rejected: schema changes in application code are hard to audit and easy to half-apply. The repo
keeps one ordered migration tree and tests the connection setup against a throwaway database.

## Consequences

- Backups are a copy of the data directory, including SQLite WAL files.
- The app cannot be clustered or spread across read replicas; that is accepted.
- Every new table or column requires a migration in `internal/db/migrations` and a repo method for
  its table family.
