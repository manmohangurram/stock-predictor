# ADR-0010: One admin login for the UI/API, scoped API keys for MCP

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The app moved from a LAN-only tool with no authentication to one with two distinct access surfaces:
a browser UI/JSON API used by the owner, and `/mcp` used by external assistant clients. A single
mechanism would either over-privilege assistant keys or make browser sessions awkward.

## Decision

The browser/API uses one admin account. Setup creates it once; login returns a short-lived JWT
access token and sets a rotating HttpOnly refresh cookie. Every `/api/...` route except
`/api/health` and `/api/auth/*` requires a valid access token. `/mcp` uses separate bearer API keys
(`spk_…`) with `read` or `write` scope, stored hashed and never returned after creation. API keys
cannot mint or list keys, and guard `/mcp` only.

## Alternatives Considered

### One bearer token for both UI and MCP

Rejected: browser sessions need refresh/rotation and a logout/session list; assistant keys need
scope limits and revocation without affecting the owner's login.

### No authentication behind a reverse proxy

Rejected: the app is deployed on a home network and needed its own boundary; auth also enables
safe MCP access.

## Consequences

- Login rate limiting is keyed on the real client address; forwarded-proxy headers are not trusted.
- Changing the password or revoking sessions invalidates refresh tokens; rotating `SECRET_KEY`
  ends every session.
- MCP writes, including settings and provider keys, respect the key's scope and are audited.
