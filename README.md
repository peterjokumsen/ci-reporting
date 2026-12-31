# ci-reporting

[![CI](https://github.com/peterjokumsen/ci-reporting/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/ci.yml) [![Dogfood](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood.yml)
[![Release automation](https://github.com/peterjokumsen/ci-reporting/actions/workflows/release.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/release.yml) [![Publish release](https://github.com/peterjokumsen/ci-reporting/actions/workflows/publish-release.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/publish-release.yml)

Reusable CI reporting for GitHub Actions: automatically generate, view and
publish static CI dashboards and screenshot reports from existing CI evidence,
preserving per-project visual evidence when affected-only runs skip capture.

[Live demo](https://peterjokumsen.github.io/ci-reporting/) · [Quickstart](docs/quickstart.md) · [Architecture](docs/architecture.md) · [Workflow reference](docs/workflows.md)

![Preview of the v0.5.0 CI report dashboard showing repository identity, section navigation, overview summary and coverage meters](docs/assets/dashboard.jpg)

## Architecture

`ci-report` owns evidence collection, dashboard/report generation, publication
layout, retention, landing pages and the Angular viewer (published `v0.5.0`
includes repository identity, navigation, summaries, capability sections and
responsive galleries; `v0.3.0` predates them). Consumers own CI/deployment; see
[docs/architecture.md](docs/architecture.md) and the [public contract guide](docs/contracts.md).

## Prerequisites

- A normal GitHub Actions CI workflow (for example `ci.yml`).
- Read-only job permissions `contents: read`, `actions: read`, `checks: read`.
- Optional integrations use existing CI artifacts; hosting credentials/deployment remain consumer-managed.

## Installation

Reusable workflow callers install nothing: pin an exact release tag and matching
CLI/viewer assets are verified automatically. Standalone installs use release assets or
`go install github.com/peterjokumsen/ci-reporting/cmd/ci-report@<exact-tag>`. Standalone
`sonar-local-<tag>-<platform>.tar.gz` assets run in consumer checkouts with only
`sonar-local.json` and `sonar-project.properties` (see [docs/sonar-local.md](docs/sonar-local.md)); local development requires Go 1.27+, Node 22+, pnpm 10 and Playwright Chromium. See [docs/release.md](docs/release.md).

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
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.5.0
```

Use your CI workflow's name and pin an exact release tag. The workflow derives
the tag from its pinned reference, generates the dashboard/report automatically
and uploads report/site artifacts without consumer checkout, scripts, custom
JSON or tool installation. `v0.5.0` is published with matching CLI/viewer assets
and includes `reusable-report.yml`; verified published release metadata and
post-release validation details are in [docs/release.md](docs/release.md). See [docs/quickstart.md](docs/quickstart.md) for progressive config
and consumer-managed deployment to GitHub Pages or any static host. Advanced
prebuilt reports remain supported via `reusable-publish.yml` and the
`reusable-publish-report` composite action.

### Progressive enhancements

Add only what your CI already produces via `report_config` or a source-run JSON
config artifact: gates, tests/coverage, SonarCloud, visual comparison, links and
extensions. Opt-in trusted nightly retention preserves per-project visual reports
(bounded projects/age, explicit retirement, schema v1 compatible) while always
publishing the latest dashboard; defaults/R0 costs remain unchanged. See
[docs/workflows.md](docs/workflows.md#trusted-snapshot-retention-recovery-and-cost-bounds).

## Documentation

- [Quickstart](docs/quickstart.md) · [Architecture](docs/architecture.md) · [Workflow reference](docs/workflows.md) · [CLI reference](docs/cli.md)
- [Migration](docs/migration.md) · [Public contracts](docs/contracts.md) · [Release guide](docs/release.md) · [Viewer contracts](web/README.md) · [UX/UI evidence](docs/ux-evidence/README.md) · [Consumer example](examples/consumer-repo/README.md)
- [Dogfooding](docs/dogfooding.md) · [Troubleshooting](docs/troubleshooting.md) · [Security](docs/security.md) · [Contributing](CONTRIBUTING.md) · [Agent requirements](AGENTS.md) · [Local Sonar preflight](docs/sonar-local.md)
