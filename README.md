# ci-reporting

[![CI](https://github.com/peterjokumsen/ci-reporting/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/ci.yml)
[![Dogfood minimal](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-minimal.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-minimal.yml)
[![Dogfood source report](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-report.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-report.yml)
[![Dogfood released report](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-released.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-released.yml)
[![Dogfood rich report](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-rich.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-rich.yml)
[![Release automation](https://github.com/peterjokumsen/ci-reporting/actions/workflows/release.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/release.yml)
[![Publish release](https://github.com/peterjokumsen/ci-reporting/actions/workflows/publish-release.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/publish-release.yml)

Reusable CI reporting tooling for generating, viewing and publishing static CI
dashboards and screenshot reports from GitHub Actions evidence without consumer
scripts.

## Architecture

```mermaid
flowchart LR
  CI[Consumer CI workflow run] -->|workflow_run context + existing evidence| R[reusable-report workflow]
  R -->|verified CLI/viewer release assets| C[ci-report CLI vX.Y.Z]
  C -->|collect + dashboard + optional visual| D[report artifact + site artifact]
  D --> H{Consumer-managed deployment}
  H -->|GitHub Pages or any static host| V[Published report viewer]
  P[Advanced: consumer prebuilt report] -->|reusable-publish-report| S[assembled site artifact]
  S --> H
```

`ci-report` owns generic evidence collection, dashboard/report generation,
publication layout, retention/pruning, landing-page generation and the Angular
viewer. Consumers own their normal CI workflow and, optionally, screenshot
capture, expected coverage configuration, hosting permissions and deployment.
No consumer technology stack (Go, Angular, Nx, etc.) is assumed by the generic
path.

## Capabilities

- One-call minimal CI dashboard from any GitHub Actions `workflow_run`: run
  ID/attempt, SHA/PR/event/conclusion, jobs, durations, gate status, links and
  artifacts, with no checkout, scripts, custom JSON or artifact uploads from the
  consumer.
- Optional progressive adapters configured through JSON: standard Go/Vitest/
  Playwright test results, Go/LCOV coverage, SonarCloud evidence, screenshot
  baseline selection/comparison, explicit required gate jobs, custom links,
  producer labels and non-reserved dashboard extension fields.
- Deterministic release pinning: the reusable workflow derives the exact
  semantic release tag from GitHub's `job.workflow_ref` `refs/tags/` format,
  rejects floating branch refs and version mismatches, verifies release assets,
  SHA-256 checksums, CLI version, viewer `version.json` and manifest schema; no
  floating `latest` or silent source fallback.
- Security-bounded evidence handling: exact attempt windows and artifact IDs
  prevent mixing attempts (including historical replays), commit-level check
  attribution and fork PR identification are verified, source artifacts are
  treated as untrusted data (paths, symlinks, size and formats validated),
  candidate tooling provenance is trusted-branch non-PR/non-fork only, and
  snapshot restore validates repository/workflow/source-run provenance; API or
  provenance errors fail closed and absence is distinguished from access
  failure.
- Angular viewer with accessible comparison modes (side-by-side, overlay, pixel
  diff, blink, current, baseline), filtering/sorting, shareable URLs, coverage
  matrix, light/dark/system themes and structured dashboard sections.
- Existing advanced publishing contract (`.github/workflows/reusable-publish.yml`
  and `.github/actions/publish-report`) remains available for prebuilt report
  directories and custom deployment pipelines.
- Versioned release assets with SHA-256 checksums and compatibility metadata;
  Playwright production-build browser E2E validation.

## Prerequisites

- For consumers: a normal GitHub Actions CI workflow and read-only job
  permissions `contents: read`, `actions: read` and `checks: read`. Optional
  integrations may require access to artifacts already produced by that CI run.
- Deployment credentials and hosting permissions remain with the consuming
  repository and are never required or requested by `reusable-report.yml`.
- For local development: Go 1.27+, Node 22+, pnpm 10 and Playwright Chromium.

## Installation

### Released assets

Reusable report workflow callers do not manually install assets. Pin the
workflow to an exact release tag; the same tag is used for the CLI and viewer
assets automatically. To use release assets directly, download and verify the
same tag for both CLI and viewer:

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

On other platforms install the exact CLI version with Go:

```sh
go install "github.com/peterjokumsen/ci-reporting/cmd/ci-report@<exact-tag>"
```

Never use a floating `latest` reference; see [docs/release.md](docs/release.md).

### Local source checkout

```sh
go build ./...
cd web
pnpm install --frozen-lockfile
pnpm build
```

## Quick start

Create `.github/workflows/report.yml` in your repository:

```yaml
name: CI Report

on:
  workflow_run:
    workflows: [ci]
    types: [completed]

jobs:
  report:
    permissions:
      contents: read
      actions: read
      checks: read
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.3.0
```

Use your CI workflow's actual name in `workflow_run.workflows` and pin an exact
release tag. `v0.2.0` was published before `reusable-report.yml` existed;
`v0.3.0` is the next exact target release tag, and post-release validation is
required once it is published. The exact tag is derived from GitHub's actual
`job.workflow_ref` (`@refs/tags/vX.Y.Z`); no redundant version input is needed.
No consumer checkout, scripts, custom dashboard/evidence artifacts or tool
installation are needed for basic mode. The workflow returns report/site artifact names, IDs, URLs and
reporting states as outputs and in the run summary. Add a separate
consumer-managed deployment job only if you want to host the assembled site;
see [examples/consumer-repo](examples/consumer-repo/README.md).

### Progressive enhancements

Add only the integrations your CI already produces using `report_config` JSON
or a single JSON config artifact from the source run (see
[examples/consumer-repo/.github/ci-report/report-config.json](examples/consumer-repo/.github/ci-report/report-config.json)):
required jobs/gate names, artifact mappings for tests/coverage/screenshots,
SonarCloud project key, screenshot baseline/comparison settings, custom links,
artifact names/retention and extension fields. Defaults work without any of
these. Detailed inputs, outputs, config behavior, security rules and failure
modes are in [docs/workflows.md](docs/workflows.md).

### Advanced prebuilt-report path

Repositories that already produce custom prebuilt reports can keep using
`.github/workflows/reusable-publish.yml@<exact-tag>` with
`ci_report_version`, `report_artifact_name`, `kind`, `pr_number`, `max_prs` and
optional existing-site inputs. The existing example in
[`examples/consumer-repo`](examples/consumer-repo/README.md) remains supported;
deployment remains consumer-managed.

## Reduced consumer complexity

| | Advanced prebuilt example | Minimal reusable call |
|---|---|---|
| Workflow size | 150 lines, 4 jobs | 15 lines, 1 job |
| Consumer scripts | screenshot script + inline shell/Python | 0 |
| Checkout / manual downloads / checksum steps | 7+ steps | 0 |
| Consumer evidence/config required | screenshots, coverage, metadata, dashboard JSON | none for basic mode |
| Additional CI runs | 0 (reuses CI evidence) | 0 (reuses CI evidence) |
| Additional runner time | 1 assembly job (existing path) | 1 standard-runner report job bounded by a 20-minute timeout; no CI rerun |
| Additional infrastructure cost | R0 (GitHub Actions/consumer hosting) | R0 (no paid services, secrets or extra infrastructure) |

## Self-hosted dogfooding reports

This repository consumes its own tooling: `ci` emits real test/coverage/visual
evidence; `dogfood-report.yml` and `dogfood-released.yml` preserve the existing
rich source and pinned-release lanes; `dogfood-minimal.yml` exercises the public
`reusable-report.yml` interface against real CI runs with no consumer-side
scripts; and `dogfood-rich.yml` provides an opt-in documented rich config path.
The repository also publishes trusted `main`/scheduled reports to
consumer-managed GitHub Pages. See [docs/dogfooding.md](docs/dogfooding.md) for
report locations, retention, Pages setup, rollback, pre-release candidate
validation boundaries and local reproduction.

## Documentation

- [CLI reference](docs/cli.md) — `collect`, `dashboard`, `visual`, `build`,
  `assemble`, `baseline`, `compare`, options, exit codes and failure modes.
- [Workflow and action reference](docs/workflows.md) — minimal/progressive
  reusable workflow inputs/outputs, permissions, security boundaries,
  retention and deployment contract.
- [Release guide](docs/release.md) — versioning, asset names, checksums,
  compatibility, verification and post-release validation.
- [Migration and consumer workflow guide](docs/migration.md) — minimal first
  adoption, progressive enhancements, advanced prebuilt migration and failure
  modes.
- [Angular viewer and report contracts](web/README.md) — manifest, dashboard,
  expected coverage and metadata schemas.
- [Contributing](CONTRIBUTING.md) and [AGENTS.md](AGENTS.md) — repository
  validation, coverage, SonarCloud and E2E requirements.
- [Consumer example](examples/consumer-repo/README.md) — minimal, progressive
  and advanced working configurations with consumer-managed deployment.
- [Dogfooding guide](docs/dogfooding.md) — how this repository reports its own
  CI results as a real consumer.

## Layout

- `cmd/ci-report` — CLI entrypoint (`collect`, `dashboard`, `visual`, `build`,
  `assemble`, `baseline`, `compare`, `version`).
- `internal/reporting` — generic config-driven evidence collection, dashboard
  projection, adapters and visual metadata.
- `internal/dogfood` — repository-specific dogfooding configuration wrapper.
- `internal/screenshotreport` — manifest, site assembly, dashboard validation,
  baseline selection and preflight checks.
- `internal/visualdiff` — visual diff result model.
- `web` — Angular report viewer and report/dashboard contracts.
- `e2e` — Playwright production-build report pipeline and minimal dashboard
  browser tests.
- `examples/consumer-repo` — minimal, progressive and advanced consumer
  examples.
- `scripts` — viewer packaging, release asset verification and local helpers.
- `.github/workflows` — CI, release, reusable report/publish and dogfooding
  workflows.
- `.github/actions/publish-report` — composite action wrapper for site assembly.
