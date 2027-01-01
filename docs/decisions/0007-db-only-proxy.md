# ADR-0007: The outbound proxy is chosen only by database settings

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The app makes outbound calls to market sources, model providers and push services. On a machine or
container, `HTTP_PROXY`/`HTTPS_PROXY` can silently override an application's intended routing, which
makes the Network settings page lie about what is actually used.

## Decision

`internal/httpx` is the single outbound client builder. Every client's transport gets its `Proxy`
function from the stored `proxy_url` setting (nil for direct), and it does not consult environment
proxy variables. The proxy URL, including credentials, is stored encrypted like other secrets.

## Alternatives Considered

### Let `http.ProxyFromEnvironment` decide

Rejected: environment proxies would outrank the UI and could send requests through an unintended
path. A direct connection must mean direct.

### Per-source proxy configuration

Rejected: one setting for all outbound traffic is simpler to explain and test.

## Consequences

- `HTTP_PROXY`/`HTTPS_PROXY` cannot affect the app.
- Every network-using package must build clients through `internal/httpx`.
- The Network settings tab can test the saved proxy with one real request.
