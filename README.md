# ci-reporting

Reusable CI reporting tooling for building, viewing and publishing static CI
report sites from Playwright screenshots, visual diffs, structured workflow
metrics and consumer-defined expected coverage.

## Architecture

```mermaid
flowchart LR
  A[Consumer CI jobs] -->|upload report artifact| B[reusable-publish-report workflow]
  B -->|download report artifact| C[ci-report CLI vX.Y.Z]
  B -->|optional existing site artifact| C
  C -->|assemble site| D[site artifact]
  D --> E{Consumer-managed deployment}
  E -->|GitHub Pages or any static host| F[Published report viewer]
  R[ci-reporting release vX.Y.Z] -->|install CLI| C
  R -->|download matching viewer asset| A
```

`ci-report` owns report generation, publication layout, retention/pruning,
landing-page generation and the Angular viewer. Consuming repositories own
screenshot capture, visual comparison, expected coverage, dashboard data,
artifact upload and deployment permissions/hosting.

## Capabilities

- Generic screenshot report manifest with changed/new/removed/unchanged entries,
  filtering, sorting, shareable URLs, gallery and coverage matrix views.
- Consumer-defined expected coverage that distinguishes captured, expected
  missing, failed, unsupported, not-applicable, not-run and unknown cells.
- Angular viewer with accessible comparison modes (side-by-side, overlay,
  pixel diff, blink, current, baseline), keyboard/focus handling and persistent
  light/dark/system themes shared with the generated landing page.
- Structured CI dashboard sections for workflow overview, check matrix,
  affected projects, optional Nx execution data, tests, coverage, SonarCloud,
  visual evidence, timings, diagnostics and links.
- Reusable workflow with report-artifact handoff, optional existing-site restore,
  PR retention/pruning and nightly report preservation.
- Versioned release assets for the CLI and Angular viewer with SHA-256 checksums
  and compatibility metadata.
- Playwright end-to-end validation of the production Angular build, CLI build
  and assembly, release viewer extraction and browser rendering.

## Prerequisites

- Go 1.27+ for building/running the CLI.
- Node 22+ and pnpm 10 for building/testing the Angular viewer and E2E tests.
- Playwright Chromium for browser E2E tests.
- For consumers: GitHub Actions with artifact read/write permissions, and a
  release tag of `ci-reporting` used consistently for the CLI and viewer.
- Hosting credentials and deployment permissions remain with the consuming
  repository.

## Installation

### Released assets

Download the same release tag for both the CLI and viewer. Verify checksums
before use:

```sh
VERSION=v0.1.0
gh release download "$VERSION" --repo peterjokumsen/ci-reporting \
  --pattern "ci-report-viewer-${VERSION}.tar.gz" \
  --pattern "ci-report-viewer-${VERSION}.tar.gz.sha256" \
  --pattern "ci-report-cli-${VERSION}-linux-amd64.tar.gz" \
  --pattern "ci-report-cli-${VERSION}-linux-amd64.tar.gz.sha256" \
  --dir dist/release
(cd dist/release && sha256sum -c ./*.sha256)
mkdir -p dist/viewer
tar -xzf "dist/release/ci-report-viewer-${VERSION}.tar.gz" -C dist/viewer
tar -xzf "dist/release/ci-report-cli-${VERSION}-linux-amd64.tar.gz" -C dist/release
dist/release/ci-report version
```

On other platforms, install the exact CLI version with Go:

```sh
VERSION=v0.1.0
go install "github.com/peterjokumsen/ci-reporting/cmd/ci-report@${VERSION}"
ci-report version
```

Pin CLI and viewer to compatible release tags; never use a floating latest reference. See
[docs/release.md](docs/release.md).

### Local source checkout

```sh
go build ./...
cd web
pnpm install --frozen-lockfile
pnpm build
```

## Quick start for a consuming repository

1. Copy/adapt the worked example in
   [`examples/consumer-repo`](examples/consumer-repo/README.md).
2. In a build job, download/verify/extract the pinned CLI and matching viewer
   release assets, capture screenshots, run
   `ci-report build --app-dir <viewer> ...` and upload the report directory as
   an artifact.
3. Call `.github/workflows/reusable-publish.yml@<version>` from a publishing job
   with `report_artifact_name`, `kind`, `pr_number` (for PRs), `max_prs`,
   `existing_site_artifact_name`/`existing_site_run_id` (if restoring an
   existing site snapshot) and `ci_report_version`.
4. In a separate consumer-managed deployment job, download the published site
   artifact and deploy it using your hosting provider and permissions.

Minimal local CLI flow:

```sh
ci-report build \
  --current dist/.playwright/screenshots \
  --app-dir dist/viewer \
  --expected-coverage .github/ci-report/expected-coverage.json \
  --metadata dist/ci-report/metadata.json \
  --output dist/ci-report/report
ci-report assemble \
  --report dist/ci-report/report \
  --output dist/ci-report/site \
  --kind pr --pr-number 42 --max-prs 5
ci-report assemble \
  --site dist/ci-report/site \
  --report dist/ci-report/report \
  --output dist/ci-report/site-next \
  --kind nightly
```

## Self-hosted dogfooding reports

This repository consumes its own tooling: `ci` emits real test/coverage/visual
evidence, `dogfood-report.yml` builds candidate-source reports (artifact-only
for PRs) and publishes trusted `main`/scheduled reports to consumer-managed
GitHub Pages, and `dogfood-released.yml` exercises the exact checksum-verified
released CLI/viewer plus the pinned reusable publishing workflow. See
[docs/dogfooding.md](docs/dogfooding.md) for report locations, retention,
Pages setup, rollback and local reproduction.

## Documentation

- [CLI reference](docs/cli.md) — commands, options, defaults and failure modes.
- [Workflow and action reference](docs/workflows.md) — artifact handoff,
  retention, inputs/outputs, permissions and deployment contract.
- [Release guide](docs/release.md) — versioning, asset names, checksums,
  compatibility and verification.
- [Migration and consumer workflow guide](docs/migration.md) — end-to-end
  migration from legacy report workflows.
- [Angular viewer and report contracts](web/README.md) — manifest, dashboard,
  expected coverage and metadata schemas.
- [Contributing](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md) — repository
  validation, coverage, SonarCloud and E2E requirements.
- [Consumer example](examples/consumer-repo/README.md) — complete working
  workflow with artifact handoff and consumer-managed Pages deployment.
- [Dogfooding guide](docs/dogfooding.md) — how this repository reports its own
  CI results as a real consumer.

## Layout

- `cmd/ci-report` — CLI entrypoint (`build`, `assemble`, `baseline`, `version`).
- `internal/screenshotreport` — manifest, site assembly, dashboard validation,
  baseline selection and preflight checks.
- `internal/visualdiff` — visual diff result model.
- `internal/version` — CLI version reporting compatible with release tags.
- `web` — Angular report viewer and its report/dashboard contracts.
- `e2e` — Playwright production-build report pipeline test.
- `examples/consumer-repo` — complete consumer workflow example.
- `scripts` — viewer packaging, release asset verification and local helpers.
- `.github/workflows` — CI, release and reusable publishing workflows.
- `.github/actions/publish-report` — composite action wrapper for site assembly.
