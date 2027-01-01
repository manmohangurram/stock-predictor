# ADR-0008: Three purses with separate cash and limits

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The book tracks long-term stocks, mutual funds and short-term trades. Sharing one cash balance or
one limit set would let a short-term trade starve a long-term buy, or let a fund-sized move consume a
stock trade's ceiling. Mutual funds also have different execution semantics: purchased at NAV, no
intraday stop/target, and no meaningful per-trade stock ceiling.

## Decision

Keep three purses — long-term stocks, mutual funds and the short-term trade book — each with its
own cash ledger bucket and never lending to another. The schedule, decisions, positions and prompts
are scope-aware (`ScopeStock`, `ScopeFund`, `ScopeTrade`). The stock and trade books each have a
five-number limit set; fund moves are sized in rupees and have no per-trade ceiling. The same
instrument may be held in both stock and trade books as separate position rows.

## Alternatives Considered

### One pot with a single limit set

Rejected: a momentum trade and a long-term holding have different risk appetites, and one ledger
cannot answer "how much is free to deploy in the fund book?".

### Two purses by asset class only

Rejected: the short-term book needs its own capital and expiry semantics even when it holds the
same stocks as the long-term book.

## Consequences

- Cash, exposure, limits and free-to-deploy figures are computed per purse and mode.
- Funds cannot be filled into the trade pot; the API and repository refuse it.
- Plan calls, decision queues and the Book tabs filter by purse/scope.
