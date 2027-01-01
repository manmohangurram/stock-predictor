# ADR-0009: Decisions are pending until a human approves them; plans are atomic groups

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

Suggestions are proposals, not orders. The app never places trades; the owner records the fill that
actually happened. A book plan can contain several moves that only make sense together (sell one
holding to fund another). Approving one leg alone or posting two legs as separate requests would
leave the book half-changed.

## Decision

Every suggestion is stored as a `pending` decision with its qty/price/stop/target/expiry and reason.
Approval is the recorded fill — with editable quantity and price — or rejection with an optional
reason. A plan stores its legs under one `plan_id` and is approved/rejected as a unit; posting runs
in one transaction, so any failing leg rolls all legs back. An already-decided row refuses a second
approval.

## Alternatives Considered

### Auto-execute model proposals

Rejected: the owner wants explicit control over every fill, price and book change.

### Independent leg approvals

Rejected: a half-approved swap can leave the purse unbalanced and makes the plan's arithmetic
meaningless.

## Consequences

- The review queue is the single place a decision's state changes.
- Approval endpoints validate balance, cash and positions before any money moves.
- Rejected decisions carry a reason and create no fill; failed approval leaves the decision pending.
