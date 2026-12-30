# AGENTS.md

Agent-specific requirements for AI agents working in
`peterjokumsen/ci-reporting`. Shared contributor requirements, conventions,
branch/PR rules, validation commands, coverage/SonarCloud thresholds and release
procedures live in [CONTRIBUTING.md](CONTRIBUTING.md) and apply in full; this
file only adds agent-specific rules.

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

## Isolated local Sonar preflight

- Discover and use the repository-local entry point `./scripts/sonar-local`
  and its versioned contract in
  [`docs/sonar-local.md`](docs/sonar-local.md) /
  `contracts/sonar-local/v1/result.schema.json`.
- Default invocation is read-only local preflight. Run it before publishing
  when the entry point is available and local preflight is authorized; it
  requires no live credential and prepares fresh full-scope coverage.
- Use `--submit` only with explicit authorization for isolated cloud
  submission and a developer-supplied `SONAR_TOKEN` from the environment.
  Never pass credentials as CLI arguments, never write them to tracked files,
  logs or results, and never extract or reuse CI credentials.
- Use only the reserved isolated local target namespace and a clean committed
  candidate; never target production/main, official PR analysis or fabricate an
  SCM revision/PR ID. Do not create projects, change settings, delete/clean up
  analyses, change plans or secrets without owner approval. If the current plan
  cannot isolate analysis, report blocked and use IDE Connected Mode.
- Report `blocked`, `unavailable`, `gate-failed`, `findings` and advisory
  status explicitly; never present a local advisory result as authoritative PR
  evidence. Still verify exact-head `ci-success` and SonarCloud checks after
  publishing. Keep offline tests credential-free; do not run full scans in
  commit hooks.
- Preserve CI's secretless OIDC authentication, `sonar`/`ci-success` job
  semantics, coverage thresholds and release/reporting behavior.

## CI, SonarCloud and PR stacks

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
