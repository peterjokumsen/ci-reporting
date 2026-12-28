# Contributing to ci-reporting

All changes must go through a pull request. Direct pushes to `main` are not allowed.

## Branch protection (configure in GitHub settings)

Apply the following to the `main` branch (Settings → Branches → Branch protection
rules, or Rulesets):

- **Require a pull request before merging**
  - Require approvals: 0 (solo dev; CI is the gate)
  - Dismiss stale reviews on new commits (if approvals are ever enabled)
- **Require status checks to pass before merging**
  - Required check: `ci-success` (aggregate job in `.github/workflows/ci.yml`)
    covering `build`, `go-format`, `web`, `sonar` and `e2e`
  - SonarCloud quality gate must pass; do not bypass security checks,
    coverage, or branch protection
- **Require linear history** (squash or rebase merges only)
- **Block force pushes**
- **Block branch deletion**
- **Restrict who can push to matching branches** (only maintainers via PR)

## Workflow

1. Create a branch from latest `origin/main`: `<type>/<issue-number>-<slug>`
   (e.g. `feat/42-oauth-login`).
2. Open a PR using the provided template; link the issue (`Refs #N`; only the
   final PR completing the issue uses `Closes #N`).
3. Ensure CI (`ci-success`), SonarCloud quality gate and E2E pass and a code
   owner approves.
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
```

### Angular (web/)

```sh
cd web
pnpm install --frozen-lockfile
pnpm test --watch=false
pnpm test:coverage --watch=false
pnpm build
```

Coverage reports are consumed by the SonarCloud CI-based analysis. The quality
gate requires at least 80% new-code coverage and no more than 3% new-code
duplication; add tests rather than weakening thresholds.

### Browser E2E

```sh
cd e2e
pnpm install --frozen-lockfile
pnpm exec playwright install chromium
pnpm test
```

The E2E test builds the production Angular viewer, packages/extracts/verifies
its release archive, runs the Go CLI build/assembly with synthetic consumer
data, and verifies browser rendering of dashboard, screenshot matrix, gallery,
viewer and shared theme persistence.

### Release packaging and checksums

```sh
cd web && pnpm build && cd ..
./scripts/package-viewer.sh v0.1.0 web/dist/browser /tmp/ci-release
# package/verify CLI or run the Go release asset tests
go test ./cmd/ci-report -run 'TestPackageViewer|TestVerifyReleaseAssets'
```

### Documentation

Keep `README.md`, `docs/cli.md`, `docs/workflows.md`, `docs/release.md`,
`docs/migration.md`, `web/README.md`, `AGENTS.md` and
`examples/consumer-repo/README.md` aligned with actual CLI and workflow
behavior. Documentation contract tests check option/input names and release
asset references.

## Releases

Releases are automated with release-please. Use Conventional Commits (`fix:`,
`feat:`, `!`/`BREAKING CHANGE:`) so the release PR contains the expected
version bump and changelog entry, then merge the release PR when ready. Do not
push `v*` tags manually; pre-releases, draft recovery and asset verification use
the `publish-release` workflow (pending stable drafts are also redispatched
automatically on successful `main` CI). See [docs/release.md](docs/release.md)
for the lifecycle, recovery/diagnostics, verification evidence and required
GitHub App secrets.

## Stacked PRs

- Use `gh stack` for dependent changes; identify dependencies and target branches.
- Keep each PR independently reviewable with one responsibility.
- Monitor the entire stack and report per-PR CI and SonarCloud results.
- Preserve existing review history; prefer new commits over force-push unless approved.

## Code ownership

See `.github/CODEOWNERS`. Changes to any path require approval from the listed owner(s).

## Agent workflow

See `AGENTS.md` for repository conventions, approved-plan adherence, validation, CI/SonarCloud/E2E monitoring, publishing/release rules and GitHub mutation expectations.
