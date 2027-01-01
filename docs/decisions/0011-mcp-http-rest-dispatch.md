# ADR-0011: Expose MCP at POST /mcp as a stateless Streamable HTTP endpoint

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

Assistants need to read the book and, with permission, act on it. The project already has one HTTP
surface and one set of handlers; building a second internal API just for MCP would duplicate
validation and audit behaviour.

## Decision

Serve MCP at `POST /mcp` over Streamable HTTP in stateless JSON mode. Tool calls dispatch through
the existing REST handlers/interfaces where possible, with authorization by MCP key scope and an
audit row for each tool call (`mcp_calls`). The endpoint is not coupled to browser sessions.

## Alternatives Considered

### A local stdio MCP process

Rejected: the app runs in a container on a home server; a network endpoint is what clients connect
to, and stateless JSON means a restart does not lose a session.

### Duplicating the API in a separate MCP server package

Rejected: duplicated validation and auth would drift from the HTTP surface.

## Consequences

- The MCP catalogue must keep pace with REST handlers and scopes.
- Every tool call is visible in `/settings/logs` and the `mcp_calls` table.
- Secrets are redacted from tool arguments and results.
