# AGENTS.md

Agent-specific requirements for AI agents working in
`peterjokumsen/ci-reporting`. Shared contributor requirements, conventions,
branch/PR rules, validation commands, coverage/SonarCloud thresholds and release
procedures live in [CONTRIBUTING.md](CONTRIBUTING.md) and apply in full; this
file only adds agent-specific rules.


## Simplification-first delivery

- Deliver the smallest practical change with demonstrable user, operational,
  security or maintenance value. State the outcome before implementing.
- Prefer deleting obsolete code, configuration, dependencies and duplicate
  tooling over adding replacements. Reuse native capabilities and existing
  code; justify each new dependency or abstraction against a current need.
- All actionable work issues use [the work issue template](.github/ISSUE_TEMPLATE/work.md):
  What's changing?, Why?, Acceptance Criteria, and optional Out of Scope.
  Keep each issue small to medium, independently deliverable, and normally
  under 150 words with 1–4 short, testable outcomes (excluding essential
  references and handover). Split larger work before implementation.
  Brainstorming, coordination, and intake may use other formats; convert
  actionable ideas into scoped work issues before implementation. Consolidate
  overlaps and explicitly cancel obsolete work rather than treating it as completed.
- Keep PRs focused, independently deliverable and easy to review. Stack only
  genuine dependencies. Avoid unrelated refactors and metric-only changes.
- Test observable behavior and material regressions, not implementation
  details; remove redundant tests deliberately, never to evade a gate.
  Run affected checks first and avoid duplicate CI work. Preserve required
  checks, security, privacy, correctness and approval boundaries.
- Block review on evidenced material defects or unmet acceptance criteria.
  Defer worthwhile out-of-scope improvements; dismiss speculative or
  stylistic objections. Do not expand a PR simply to satisfy review churn.
- Prefer concise evidence links and one actionable handover over repeated
  plans, checklists and status reports. Measure meaningful outcomes,
  turnaround time, CI cost and complexity, not volume of code or tests.

- Own reporting only, not test execution, scanner orchestration or consumer-specific CI frameworks. Make adoption and removal of legacy reporting straightforward.

## Approved plans

- An explicitly approved implementation plan is binding. Do not disregard or silently deviate from it.
- Do not re-ask for approval of decisions already approved.
- If a plan must change, document the reason and obtain approval before proceeding.

## Engineering and pre-review guidance

- Prefer small, typed, deterministic transformations for collection,
  provenance validation, baseline selection, visual comparison and report
  assembly. Isolate GitHub APIs, artifact storage, filesystem and subprocess
  adapters from decision logic where useful; keep workflow YAML declarative.
- Model unknown, skipped, incomplete, failed and valid evidence explicitly.
  Never fabricate success or zero counts. Preserve exact run, attempt and
  commit provenance, stable identifiers, compatibility and trust boundaries.
  Keep historical snapshots immutable; make state transitions and publication
  idempotent and safe under concurrent or delayed runs.
- Prefer behavior-focused Go table tests, web unit tests, contract fixtures and
  production viewer browser tests as applicable. Reproduce defects and cover
  negative paths, malformed artifacts, historical replay and partial evidence.
- Before opening or updating a PR, inspect the complete diff for correctness,
  security, provenance, concurrency, compatibility, coverage, viewer
  accessibility, performance, cost and documentation. Resolve actionable
  findings, preserving the repository's authoritative validation and release
  rules; do not introduce repository-specific consumer assumptions.

## Validation and reporting

- Run the repository's validation commands from [CONTRIBUTING.md](CONTRIBUTING.md)
  before opening or updating a PR.
- Report results explicitly as passed, failed, not run, blocked or pre-existing
  failure; never fabricate validation results.
- Never weaken coverage thresholds, test assertions, exclusions or security
  checks to make validation pass.

## CI, SonarCloud and PR stacks

- Preserve CI's secretless OIDC authentication, `sonar`/`ci-success` job
  semantics, coverage thresholds and release/reporting behavior.
- Monitor the entire stack (not just the head PR) and report per-PR CI and
  SonarCloud results.
- Use the `monitor-pr` skill to watch checks after pushing or opening/updating a
  PR.
- Use `gh stack` for atomic stacked PRs as described in
  [CONTRIBUTING.md](CONTRIBUTING.md#stacked-prs); earlier layers use `Refs #N`
  and only the final completion PR uses `Closes #N`.
- Preserve existing PR review history when correcting stacks; prefer new commits
  over force-push unless approved.

## GitHub mutations and publishing

- Do not create or modify issues, PRs, comments or reviews without user
  authorization. Summarize the intended action and target first.
- Do not create or publish releases, tags, deployments or live data mutations
  without explicit authorization.
- Never merge pull requests, close issues or modify repository settings without
  explicit authorization.
