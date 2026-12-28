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

## Validation and reporting

- Run the repository's validation commands from [CONTRIBUTING.md](CONTRIBUTING.md)
  before opening or updating a PR.
- Report results explicitly as passed, failed, not run, blocked or pre-existing
  failure; never fabricate validation results.
- Never weaken coverage thresholds, test assertions, exclusions or security
  checks to make validation pass.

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
