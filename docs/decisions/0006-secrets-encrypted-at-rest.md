# ADR-0006: Secrets are encrypted at rest with the SECRET_KEY

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

Provider API keys, the ntfy token, PushGo channel password/gateway token and the complete proxy URL
(which may embed credentials) are required at runtime but should not be readable in a copied SQLite
file, a backup or a terminal `sqlite3` session.

## Decision

`internal/secrets` encrypts those values with XChaCha20-Poly1305 and stores them with an `enc:v1:`
prefix. The key comes from `SECRET_KEY` (32 bytes: 64 hex characters or base64); without it a
`secret.key` file is created beside the database. Settings rows hold either plain settings or
encrypted values; secrets are returned by the API as configured/not-configured only, never
plaintext.

## Alternatives Considered

### Plaintext settings rows

Rejected: a database copy would expose live provider and notification credentials.

### Environment-file-only secrets

Rejected: the owner edits keys in the UI and needs them to apply without a restart; the environment
has only the four deployment variables.

## Consequences

- Losing `SECRET_KEY` means re-entering stored secrets; rotating it ends sessions and invalidates
  readable secrets.
- Encryption protects data at rest only — not a compromised machine or process.
- Tests clear or mask secrets in audit output and MCP responses.
