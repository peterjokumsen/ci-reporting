# Contributing to ci-reporting

Shared contributor and maintainer guidance. AI-agent-specific requirements are
in [AGENTS.md](AGENTS.md), which builds on this file.

## Repository overview

- Go CLI (`cmd/ci-report`, `cmd/ci-dogfood`, `internal/...`) built with Go 1.27.
- Angular report viewer in `web/` (Angular 22, pnpm 10, Vitest via
  `@angular/build:unit-test`).
- Reusable GitHub Actions workflows in `.github/workflows`, composite action in
  `.github/actions`, and consumer example in `examples/consumer-repo`.
- Playwright browser end-to-end test in `e2e/`; release packaging/verification
  scripts in `scripts/`.
- Documentation lives in `README.md`, `docs/`, `web/README.md` and
  `examples/consumer-repo/README.md`.

## Pull requests and branch protection

All changes go through a pull request. Direct pushes to `main` are not allowed.

Apply these protections to `main` (Settings → Branches → Branch protection rules
or Rulesets):

- **Require a pull request before merging** — approvals: 0 (solo dev; CI is the
  gate); dismiss stale reviews if approvals are ever enabled.
- **Require status checks**: `ci-success` (aggregate job in
  `.github/workflows/ci.yml` covering `build`, `go-format`, `go-test`, `web`,
  `web-test`, `sonar` and `e2e`) and the SonarCloud quality gate. Do not
  bypass security checks, coverage or branch protection.
- **Require linear history** (squash or rebase merges only), **block force
  pushes**, **block branch deletion**, and restrict pushes to maintainers via PR.

### Conventions

- Branch names: `<type>/<issue-number>-<slug>` (e.g. `feat/42-oauth-login`).
- Commit messages follow Conventional Commits and reference the issue.
- Keep one independently reviewable responsibility per PR.
- Never commit directly to `main`; use PRs with `ci-success` passing.
- Pin third-party GitHub Actions to full commit SHAs (SonarCloud
  `githubactions:S7637`).
- Keep CLI and viewer release tags compatible (`ci_report_version`, viewer
  `version.json`, manifest schema); never use floating latest references in
  workflows or documentation.
- Publishing workflow assembly is artifact-based; deployment remains
  consumer-managed (no Pages deployment input or deployment inside reusable
  workflows).
- Update docs when behavior contracts change: `README.md`,
  `docs/quickstart.md`, `docs/architecture.md`, `docs/cli.md`,
  `docs/workflows.md`, `docs/release.md`, `docs/migration.md`,
  `docs/contracts.md`, `docs/troubleshooting.md`, `docs/dogfooding.md`,
  `docs/sonar-local.md`, `docs/ux-evidence/README.md`, `web/README.md`,
  `examples/consumer-repo/README.md`.
- Keep examples synchronized with actual workflows and CLI/schema behavior.

### Workflow

1. Create a branch from latest `origin/main`: `<type>/<issue-number>-<slug>`.
2. Open a PR using the template; link the issue (`Refs #N`; only the final PR
   completing the issue uses `Closes #N`).
3. Ensure `ci-success`, SonarCloud quality gate and E2E pass and a code owner
   approves.
4. Squash-merge to keep linear history.

## Local validation

### Go

```sh
go build ./...
go test ./...
go test ./... -covermode=atomic -coverprofile=coverage.out
go tool cover -func=coverage.out
go vet ./...
gofmt -l .   # must print nothing
go run ./cmd/ci-test validate-partition
```

CI runs Go tests with coverage (`coverage.out`) across four lanes discovered by
convention in `internal/citest/plan.go` (with explicit exceptions where needed):
`go-unit`, `go-release-lifecycle` (two shards), `go-cli-integration` and
`go-release-packaging`. The stable `go-test` job validates selected producer
attempts and artifact IDs, merges shard coverage and `go test -json` evidence
into the canonical `coverage.out` / `go-test.json`, and records a failure marker
instead of leaving stale canonical evidence. Validate discovery with
`go run ./cmd/ci-test validate-partition` after adding or renaming a test; local
full-suite commands above remain supported.

### Angular (web/)

```sh
cd web
pnpm install --frozen-lockfile
pnpm test --watch=false
pnpm test:coverage --watch=false
pnpm build
```

CI runs `pnpm test:coverage --watch=false`, producing LCOV coverage.

### Browser E2E

```sh
cd e2e
pnpm install --frozen-lockfile
pnpm exec playwright install chromium
pnpm test
```

E2E builds the production Angular viewer, packages/extracts/verifies its release
archive, runs the Go CLI build/assembly with synthetic consumer data, and checks
browser rendering of dashboard, screenshot matrix, gallery, viewer and shared
theme persistence.

### Release packaging and verification

```sh
cd web && pnpm build && cd ..
./scripts/package-viewer.sh v0.3.0 web/dist/browser /tmp/ci-release
# package/verify CLI or run the Go release asset tests
go test ./cmd/ci-report -run 'TestPackageViewer|TestVerifyReleaseAssets'
```

`scripts/package-viewer.sh`, `scripts/package-sonar-local.sh` and
`scripts/verify-release-assets.sh` are also covered by Go tests. Never publish a
release without authorization.

### Isolated local Sonar preflight

Developer-triggered preflight/analysis uses `./scripts/sonar-local` or an
installed standalone `sonar-local` release binary; see
[`docs/sonar-local.md`](docs/sonar-local.md) and the canonical
[`contracts/sonar-local/v1/result.schema.json`](contracts/sonar-local/v1/result.schema.json).
Default invocation is read-only local preflight and requires no live
credential; it prepares fresh full-scope coverage through the configured native
commands in `sonar-local.json`. External consumers use the checksum-verified
release archive with `--repo-root`/`--config`; CI keeps the shared coverage
scripts and secretless OIDC sonar gate.
Explicit `--submit --target <reserved-local-target>` uploads source/coverage
data and requires a developer-supplied `SONAR_TOKEN` in the environment only.
The local result is advisory, never authoritative PR evidence; CI keeps its
pinned secretless OIDC authentication, `sonar` job and `ci-success` gates.
Offline Go tests cover the runner, contract and adapters without live scans.

```sh
./scripts/sonar-local
# Explicit, authorized isolated cloud submission only:
# SONAR_TOKEN=... ./scripts/sonar-local --submit --target local-<sha12>-<run-id>
```

### Documentation

Keep documentation aligned with actual CLI and workflow behavior. Documentation
contract tests check CLI flags, workflow/action inputs, release asset
references, report contracts, links/anchors and the synchronized minimal
workflow snippet.

## CI, coverage and SonarCloud

- Required gate: `ci-success`, aggregating `build`, `go-format`, `go-test`,
  `web`, `web-test`, `sonar` and `e2e` in `.github/workflows/ci.yml`.
  Compilation (`build`, `web`) runs concurrently with the independent Go lanes
  (`go-unit`, `go-release-lifecycle`, `go-cli-integration`,
  `go-release-packaging`) and `web-test`; `go-test` validates and merges all Go
  shard artifacts, and `sonar` depends only on `go-test` and `web-test`.
- Go shard coverage/result artifacts are attempt-scoped and retained 7 days;
  canonical `go-coverage` / `go-test-results` are produced by `go-test` with
  14-day retention, overwrite semantics and explicit unavailable markers on
  failure. `go-test` and `go-release-packaging` resolve authoritative producer
  jobs and immutable artifact IDs through the GitHub API, supporting full and
  partial reruns while rejecting failed, stale, duplicate or unverifiable
  evidence. `go-release-packaging` consumes a matrix-built, five-target
  `sonar-local` set plus versioned `ci-report` CLI; local packaging/rehearsal
  paths remain unchanged.
- Go and Angular coverage are uploaded as artifacts and imported by SonarCloud
  CI-based analysis (secretless auth); Automatic Analysis is disabled.
- Quality gate requires at least 80% new-code coverage and no more than 3%
  new-code duplication. Add tests rather than weakening thresholds, exclusions
  or security checks.

## Releases

Releases are automated with release-please. Use Conventional Commits (`fix:`,
`feat:`, `!`/`BREAKING CHANGE:`) so the release PR contains the expected version
bump and changelog entry, then merge the release PR when ready. Do not push
`v*` tags manually; pre-releases, draft recovery and asset verification use the
`publish-release` workflow (pending stable drafts are also redispatched
automatically on successful `main` CI). See [docs/release.md](docs/release.md)
for lifecycle, recovery/diagnostics, verification evidence and required GitHub
App secrets.

## Stacked PRs

- Use `gh stack` for dependent changes; identify dependencies and target
  branches.
- Keep each PR independently reviewable with one responsibility.
- Preserve existing PR review history; prefer new commits over force-push
  unless approved.
- Every PR needs a meaningful description, issue reference, validation evidence
  and stack dependencies.
- Monitor the entire stack and report per-PR CI and SonarCloud results.

## Code ownership

See `.github/CODEOWNERS`. Changes to any path require approval from the listed
owner(s).

## Agent workflow

See [AGENTS.md](AGENTS.md) for agent-specific requirements: approved-plan
adherence, validation/reporting, monitoring the full PR stack with the
`monitor-pr` skill, release/publishing safety and GitHub mutation approvals.

## VS Code

Open the repository root with `code .`. Install the Go toolchain from go.mod
and the Node/pnpm versions in CI; run `pnpm install --frozen-lockfile` in
both web/ and e2e/ and install Chromium as described above.

- **Dev: Start** starts the viewer from web/. Once ready, run **Debug:
  Angular viewer**. Select the workspace TypeScript version from web/node_modules.
- **Debug: CLI help** and **Debug: Go package tests** (open a Go file first)
  use Delve through the Go extension and make no release or deployment.
- **Validate** tasks run the existing Go, viewer and E2E commands in their
  owning directories. Run all documented contributor checks before publishing.
- Optional SonarQube for IDE Connected Mode is recommended in
  `.vscode/extensions.json`; use it when the current SonarCloud plan cannot
  isolate local branch analysis. Keep tokens in the IDE secret store, never in
  repository files. See [docs/sonar-local.md](docs/sonar-local.md).
- Go uses gofmt on save. Viewer formatting remains unchanged by default
  because CI does not enforce a viewer formatter. Worktrees have separate
  dependency installs but share listening ports; stop another viewer first.
