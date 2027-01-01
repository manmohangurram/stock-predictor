# ADR-0005: Every identity is a UUIDv7 stored as text

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

Tables previously used integer keys or ad-hoc text ids. Ids cross API JSON, MCP inputs, plan groups
and foreign keys, and sorting by id mattered for newest-first order. Mixed key types made
conversions error-prone at boundaries.

## Decision

Every identity is a UUIDv7 created by `internal/ids` and stored as text. Every foreign key is that
same text value (`plan_id`, `instrument_id`, `signal_id`, …). There is no integer key and no second
`uuid` column. UUIDv7 sorts in creation order, so `ORDER BY id DESC` means newest first.

## Alternatives Considered

### Auto-increment integer primary keys

Rejected: ids leak sequence and make merging/importing and opaque URLs harder; the codebase also
wanted one id type across audit, money and signal tables.

### Random UUIDv4

Rejected: random ids destroy index locality and cannot stand in for `created_at` ordering.

## Consequences

- Migrations 0024–0028 moved existing keys and foreign keys to UUID text.
- Repo scans must read ids as `string`; the test suite guards text round-trips through the poll path.
- New rows use `ids.New()` and never an integer counter.
