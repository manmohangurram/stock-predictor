# ADR-0004: Money writes are one transaction; ledger and audit are append-only

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

Recording a fill moves several pieces of state at once: the position projection, the trade row and
the cash ledger. Approving a plan posts several legs together. A crash or a failing leg that left
half a swap behind would corrupt the book and the cash balance.

## Decision

Every money write runs in one SQLite transaction. A fill writes position, trade and cash ledger
together (`trades.Record` / `RecordOn` and its edit/delete counterparts); a plan posts all its legs
atomically (`PostPlan` / `approvePlan`); a decision transitions from `pending` to a terminal state
inside the same transaction that records its fill. `cash_ledger` and `api_calls` are append-only:
nothing updates or deletes those rows.

## Alternatives Considered

### Best-effort multi-step writes

Rejected: a half-posted plan is worse than a refused one, and rebuilding a position from a partial
fill history is not safe.

### Free ownership of the SQLite connection in handlers

Rejected: transaction boundaries belong in the repo methods that own the tables.

## Consequences

- Approval endpoints take a transaction around status update, fill recording and position update;
  double-approval is rejected by the conditional status update.
- Corrections adjust the projection and cash by the difference rather than editing history.
- Audit and ledger rows remain a complete record; pruning policy is explicit and separate.
