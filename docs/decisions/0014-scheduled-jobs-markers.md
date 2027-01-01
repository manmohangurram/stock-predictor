# ADR-0014: Scheduled work is gated by settings markers and recorded as runs

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The engine runs a poll loop, daily book plans, a short-term plan, a wire read, an IPO sync/settle,
watch-room refreshes, a news pass and a fund scan. Each must skip work safely on restarts or
overlapping ticks, and the UI must show what ran, what is due next and why something was skipped.

## Decision

Each scheduled job owns its domain work and a schedule gate: a day or slot marker in `settings`
(for example `stock_plan_last`, `mf_plan_last`, `trade_plan_last_slot`, `wire_read_last`,
`news_search_last`, `poll_last`) and/or an IST window from `internal/schedule`. The scheduler's
"next due" endpoint computes from the same markers and runtime settings, not a separate copy.
Deciding jobs that open/close work write a `runs` row (opened before work, finished/failed after);
failed orphans are closed at boot. Manual runs use the same loop through the manual channel.

## Alternatives Considered

### A separate cron/scheduler process

Rejected: one process owns the market clients and the loop; splitting would duplicate state and
race with manual runs.

### Writing a run row for every poll tick

Rejected: poll rows would flood the table with "nothing happened" entries; calls and markers
already record activity, so only deciding runs get a row.

## Consequences

- A restart at noon still asks a daily plan that was not asked today.
- `GET /api/schedule` and the Audit schedule cards share the scheduler's rules.
- New scheduled work needs a marker/window gate and, if it decides something, a run row.
