# AGENTS.md

Guidance for AI agents and contributors working in `peterjokumsen/ci-reporting`.

## Repository overview

- Go CLI (`cmd/ci-report`, `internal/...`) built with Go 1.27 (`internal/version`
  reports release-compatible CLI versions).
- Angular report viewer in `web/` (Angular 22, pnpm 10, Vitest via
  `@angular/build:unit-test`).
- Reusable GitHub Actions workflows in `.github/workflows` and
  `.github/actions`; consumer example in `examples/consumer-repo`.
- Playwright browser end-to-end test in `e2e/`.
- Release packaging/verification scripts in `scripts/`.

## Conventions

- Branch names: `<type>/<issue-number>-<slug>` (e.g. `feat/42-oauth-login`).
- Commit messages: Conventional Commits, reference the issue.
- One independently reviewable responsibility per PR.
- Never commit directly to `main`; use PRs with `ci-success` passing.
- Pin third-party GitHub Actions to full commit SHAs (SonarCloud `githubactions:S7637`).
- Go code must be `gofmt`-clean; run `go build ./...`, `go test ./...`, `go vet ./...`.
- Web code: `pnpm install --frozen-lockfile`, `pnpm test --watch=false`, `pnpm build` from `web/`.
- Keep CLI and viewer release tags compatible (`ci_report_version`, viewer
  `version.json`, manifest schema); never use floating latest references in
  workflows or documentation.
- Publishing workflow assembly is artifact-based; deployment remains
  consumer-managed (no Pages deployment input or deployment inside the reusable
  workflow).
- Update docs when CLI flags, workflow inputs/outputs or report contracts change
  (`README.md`, `docs/cli.md`, `docs/workflows.md`, `docs/release.md`,
  `docs/migration.md`, `web/README.md`).

## Approved plans

- An explicitly approved implementation plan is binding. Do not disregard or silently deviate from it.
- Do not re-ask for approval of decisions already approved.
- If a plan must change, document the reason and obtain approval before proceeding.

## Validation

- Run the repository's defined validation commands before opening/updating a PR.
- Go: `go build ./... && go test ./... && go vet ./...` and `gofmt -l .` (must be empty). CI
  runs Go tests with coverage (`coverage.out`).
- Web: from `web/`, `pnpm install --frozen-lockfile && pnpm test --watch=false && pnpm build`.
  CI runs `pnpm test:coverage --watch=false`, producing LCOV coverage.
- E2E: from `e2e/`, `pnpm install --frozen-lockfile && pnpm exec playwright install chromium && pnpm test`.
  The test uses the production Angular build, packaged viewer extraction, Go CLI
  build/assembly and real browser rendering.
- Release assets: test `scripts/package-viewer.sh` and
  `scripts/verify-release-assets.sh` (also covered by Go tests); never publish a
  release without authorization.
- Report results as passed/failed/not run/blocked; never fabricate.

## CI, coverage and SonarCloud

- Required gate is `ci-success`, aggregating `build`, `go-format`, `web`,
  `sonar` and `e2e` jobs in `.github/workflows/ci.yml`.
- Go and Angular coverage are uploaded as artifacts and imported by the
  SonarCloud CI-based analysis (secretless auth). Automatic Analysis is disabled
  for the project.
- SonarCloud quality gate requires at least 80% new-code coverage and no more
  than 3% new-code duplication; do not weaken thresholds, exclusions or
  security checks to pass.
- Monitor the entire stack (not just the head PR) and report per-PR CI and
  SonarCloud results.
- Use the `monitor-pr` skill to watch checks after push/PR creation.

## Atomic PRs and stacks

- Keep each PR independently reviewable and scoped to one responsibility.
- Use `gh stack` for stacked PRs; identify dependencies and target branches.
- Preserve existing PR review history when correcting stacks; prefer new commits over force-push unless approved.
- Every PR needs: meaningful description, issue reference, validation evidence, stack dependencies.
- Only the final PR completing an issue may use `Closes #<issue>`; earlier stack
  layers use `Refs #<issue>`.

## GitHub mutations

- Do not create/modify issues, PRs, comments without user authorization. Summarize intended action first.
