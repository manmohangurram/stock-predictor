# ADR-0003: The repository layer owns every SQL query

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

As the port grew, query code had started to appear in domain packages and handlers. That made
transactions hard to reason about, made schema knowledge spread across the tree and allowed small
pieces of table logic to drift apart.

## Decision

`internal/db/repo` is the only package that writes SQL. `repo.For(pool)` returns one pointer set per
connection, with one file and struct per table family. A domain package composes repo methods rather
than opening its own query. `TestNoSQLOutsideTheRepository` fails the build when `Query`, `QueryRow`,
`Exec` or `Prepare` carrying SQL appears elsewhere.

## Alternatives Considered

### Keep queries near their handlers

Rejected: it duplicates SQL and makes cross-table guarantees (especially money transactions)
invisible.

### Introduce an ORM

Rejected: the SQL is small and explicit, and the existing append-only and transaction rules are
easier to enforce directly than through generated query layers.

## Consequences

- Every persistence change is local to `internal/db/repo`.
- Cross-table writes are methods that own their transaction, so callers cannot half-do them.
- Handlers and domains receive rows and are responsible for presentation and business rules, not SQL.
