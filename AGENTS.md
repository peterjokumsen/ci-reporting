# AGENTS.md

Guidance for AI agents and contributors working in `peterjokumsen/ci-reporting`.

## Repository overview

- Go CLI (`cmd/ci-report`, `internal/...`) built with Go 1.27.
- Angular report viewer in `web/` (Angular 22, pnpm, Vitest via `@angular/build:unit-test`).
- Reusable GitHub Actions workflows in `.github/workflows` and `.github/actions`.

## Conventions

- Branch names: `<type>/<issue-number>-<slug>` (e.g. `feat/42-oauth-login`).
- Commit messages: Conventional Commits, reference the issue.
- One independently reviewable responsibility per PR.
- Never commit directly to `main`; use PRs with `ci-success` passing.
- Pin third-party GitHub Actions to full commit SHAs (SonarCloud `githubactions:S7637`).
- Go code must be `gofmt`-clean; run `go build ./...`, `go test ./...`, `go vet ./...`.
- Web code: `pnpm install --frozen-lockfile`, `pnpm test --watch=false`, `pnpm build` from `web/`.

## Approved plans

- An explicitly approved implementation plan is binding. Do not disregard or silently deviate from it.
- Do not re-ask for approval of decisions already approved.
- If a plan must change, document the reason and obtain approval before proceeding.

## Validation

- Run the repository's defined validation commands before opening/updating a PR.
- Go: `go build ./... && go test ./... && go vet ./...` and `gofmt -l .` (must be empty).
- Web: from `web/`, `pnpm install --frozen-lockfile && pnpm test --watch=false && pnpm build`.
- Report results as passed/failed/not run/blocked; never fabricate.

## CI monitoring

- Monitor the entire stack (not just the head PR) and report per-PR CI and SonarCloud results.
- Required gate is `ci-success` (aggregate of `build`, `go-format`, `web`).
- SonarCloud quality gate must pass; do not bypass security checks, coverage, or branch protection.
- Use the `monitor-pr` skill to watch checks after push/PR creation.

## Atomic PRs and stacks

- Keep each PR independently reviewable and scoped to one responsibility.
- Use `gh stack` for stacked PRs; identify dependencies and target branches.
- Preserve existing PR review history when correcting stacks; prefer new commits over force-push unless approved.
- Every PR needs: meaningful description, issue reference, validation evidence, stack dependencies.

## GitHub mutations

- Do not create/modify issues, PRs, comments without user authorization. Summarize intended action first.