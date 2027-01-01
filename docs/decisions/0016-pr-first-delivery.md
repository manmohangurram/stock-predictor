# ADR-0016: One change per pull request; releases need explicit consent

## Status

Accepted (retrospective)

## Date

2027-01-01

## Context

The repository has full CI runs on pull requests and limited GitHub Actions minutes. Direct commits
to `main` bypass the gates; cutting a release involves a tag, a GitHub release and a changelog
version bump, which are consequential actions. The owner wants to approve release timing.

## Decision

Every change lands as a pull request with CI green before merge; never commit straight to `main`.
Open the PR as a draft as soon as the first commit exists (draft runs no CI), then mark it ready to
run the gates; update/rebase the branch before merge so the tested tree is the merged tree. Small
changes that touch Go and Vue stay one PR with separate commits; a large feature may use a stacked
PR chain only when each slice is reviewable alone. A release (tag, GitHub release, version bump in
`CHANGELOG.md`) happens only when the user explicitly asks for a release in that turn; merging a PR
or green CI is not consent.

## Alternatives Considered

### Commit to main and release on merge

Rejected: no review point or CI gate on the branch, and release timing would be implicit.

### Every fix in its own PR even for multi-layer small changes

Rejected: each PR costs a full CI run; a small Go+Vue fix with a changelog entry is one change.

## Consequences

- Release candidates are verified by `go build`, `gofmt`, `go vet`, `govulncheck`, `go test`,
  frontend vitest/build/format, and browser flows before a release is cut.
- Branches use `<type>/<short-topic>` names.
- The changelog is appended to, never rewritten.
