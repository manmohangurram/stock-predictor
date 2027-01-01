# ADR-0013: Runtime settings live in the database; the environment has four variables

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

Budgets, limits, provider and keys, notification services, polling cadence, scan filters, entry
pricing, tax rates and plan run times are all tuned by the owner. Historically they were environment
variables, which required a restart and made the Settings page a second source of truth. The process
still needs deployment-level inputs (bind address, database path, public URL, secret key).

## Decision

Only `BIND`, `DB_PATH`, `PUBLIC_URL` and `SECRET_KEY` are environment variables. Everything else is a
`settings` row edited from the Settings page and read at the top of each tick, so changes apply
without restart. Retired environment variables are recognised at boot and warned about rather than
silently ignored. A developer `.env` may supply provider keys for local prompt work but never
overrides an exported variable or writes a setting; a stored key wins.

## Alternatives Considered

### Environment-only configuration

Rejected: every change would need a container restart and secret rotation in Compose files.

### Settings stored in a config file

Rejected: the database is already backed up and transactional; a second file adds drift and file
permissions concerns.

## Consequences

- The Settings page has six routed tabs plus Access and Logs.
- Settings validation happens on write and returns user-facing errors.
- Secrets among settings are encrypted; non-secrets are plain rows.
