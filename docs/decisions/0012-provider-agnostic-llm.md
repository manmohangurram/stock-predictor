# ADR-0012: Provider-agnostic LLM calls with file prompts, gates and audit rows

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The model is one input to a deterministic rules engine, not the engine itself. Provider APIs differ
in request/response shapes, the owner may switch provider or model from Settings, and every call
must be explainable after the fact. Calls that are not gated waste tokens; calls that are not
audited cannot be reviewed.

## Decision

Keep provider adapters under `internal/llm/provider` behind one call interface, prompt text in
`prompts/*.md` (embedded; a compatibility copy exists under `internal/llm/prompts/`), and one
parser/validator per prompt family. Every call writes an `api_calls` audit row (prompt, raw reply,
model, tokens, trigger, verdict). Per-stock decide calls pass a price-move/headline gate and a daily
cap; book plans are gated by their day/slot markers and `plan_times`. The rules layer runs before
any model call and can produce a blocked/refused record without spending a call.

## Alternatives Considered

### Hardcode one provider

Rejected: provider/model changes are a Settings row and the owner wants to switch without a code
change.

### Let the model be the primary decision engine

Rejected: deterministic limits, stops, cash checks and price-band validation must bound every
proposal; the model supplies judgement, not unchecked authority.

## Consequences

- Every model decision is reproducible from the stored prompt and raw reply.
- A missing key cleanly falls back to rules-only behaviour.
- New prompts/calls require a marker or window gate and a validator; a call without one is a bug.
