# ADR-0015: Vue 3 views, prefixed daisyUI and the paper/ink token system

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The front end migrated from hand-written DOM renderers to Vue 3 + vue-router. The app has a specific
paper-and-ink visual language (design system in `.interface-design/system.md` and `web/UI_STANDARDS.md`)
that should not be replaced by a stock component-library theme. Pages were ported incrementally
while the old renderer and the new views coexisted.

## Decision

Every page is a Vue view under `web/src/views`, with shared UI primitives in `web/src/components/ui`
(`AppButton`, `AppStamp`, `AppEmpty`, pager, date field, filters). `api.ts` and `format.ts` are the
typed contract. daisyUI is installed with the `d-` class prefix so ported pages use `d-btn`/`d-input`
without restyling unported markup; preflight is disabled and the theme is the app's own paper/ink
tokens, not a daisyUI preset. Alignment, typography and component rules from `web/UI_STANDARDS.md`
are binding. The legacy renderer layers (`pages/`, `wiring/`, `renderer.ts`, `LegacyView.vue`) are
deleted.

## Alternatives Considered

### Keep the vanilla TS renderers

Rejected: per-page DOM wiring and HTML string composition had become harder to share and test than
Vue views.

### Adopt a default component-library theme

Rejected: the visual identity is the product's; prefixed utilities let the port stay visually
consistent while keeping markup accessible.

## Consequences

- UI work is verified with vitest, the production build and browser screenshots at 1440 and 390 in
  light and dark themes.
- New components belong in `components/ui` when reused, and pages never hand-write stamps/pills.
- `call-detail.ts` remains a pure string renderer and must escape interpolated data.
