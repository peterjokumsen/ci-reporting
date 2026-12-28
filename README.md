# ci-reporting

[![CI](https://github.com/peterjokumsen/ci-reporting/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/ci.yml) [![Dogfood minimal](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-minimal.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-minimal.yml) [![Dogfood source](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-report.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-report.yml) [![Dogfood released](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-released.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-released.yml)
[![Dogfood rich](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-rich.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/dogfood-rich.yml) [![Release automation](https://github.com/peterjokumsen/ci-reporting/actions/workflows/release.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/release.yml) [![Publish release](https://github.com/peterjokumsen/ci-reporting/actions/workflows/publish-release.yml/badge.svg?branch=main)](https://github.com/peterjokumsen/ci-reporting/actions/workflows/publish-release.yml)

Reusable CI reporting for GitHub Actions: automatically generate, view and
publish static CI dashboards and screenshot reports from existing CI evidence.

[Live demo](https://peterjokumsen.github.io/ci-reporting/) · [Quickstart](docs/quickstart.md) · [Architecture](docs/architecture.md) · [Workflow reference](docs/workflows.md)

![Preview of the upcoming v0.4.0 CI report dashboard showing repository identity, section navigation, overview summary and coverage meters](docs/assets/dashboard.jpg)

## Architecture

`ci-report` owns evidence collection, dashboard/report generation, publication
layout, retention, landing pages and the Angular viewer. The upcoming `v0.4.0`
viewer adds repository identity, URL navigation, summary/coverage meters,
capability-aware sections, readable metadata and responsive gallery/comparison
layouts; published `v0.3.0` predates them. Consumers own CI/deployment; see [docs/architecture.md](docs/architecture.md).

## Prerequisites

- A normal GitHub Actions CI workflow (for example `ci.yml`).
- Read-only job permissions `contents: read`, `actions: read`, `checks: read`.
- Optional integrations use artifacts CI already produces; hosting credentials
  and deployment permissions remain consumer-managed.

## Installation

Reusable workflow callers install nothing: pin an exact release tag and matching
CLI/viewer assets are verified automatically. Standalone installs use the
release assets or `go install github.com/peterjokumsen/ci-reporting/cmd/ci-report@<exact-tag>`.
Local development requires Go 1.27+, Node 22+, pnpm 10 and Playwright Chromium.
See [docs/release.md](docs/release.md).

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

Use your CI workflow's name and pin an exact release tag. The workflow derives
the tag from its pinned reference, generates the dashboard/report automatically
and uploads report/site artifacts without consumer checkout, scripts, custom
JSON or tool installation. `v0.3.0` is published with matching CLI/viewer assets
and includes `reusable-report.yml`;
[post-release validation](docs/release.md) verified the pinned path. See [docs/quickstart.md](docs/quickstart.md) for progressive config
and consumer-managed deployment to GitHub Pages or any static host. Advanced
prebuilt reports remain supported via `reusable-publish.yml` and the
`reusable-publish-report` composite action.

### Progressive enhancements

Add only what your CI already produces via `report_config` or a source-run JSON
config artifact: gates, test/coverage adapters, SonarCloud evidence, screenshot
baselines/comparison, links and extension fields. Defaults work unchanged. Costs
remain R0 (no new paid services or secrets); consumers remain responsible for
GitHub Actions minutes, artifact quotas and hosting costs. See
[docs/workflows.md](docs/workflows.md).

## Documentation

- [Quickstart](docs/quickstart.md) · [Architecture](docs/architecture.md) · [Workflow reference](docs/workflows.md) · [CLI reference](docs/cli.md)
- [Migration](docs/migration.md) · [Release guide](docs/release.md) · [Viewer contracts](web/README.md) · [UX/UI evidence](docs/ux-evidence/README.md) · [Consumer example](examples/consumer-repo/README.md)
- [Dogfooding](docs/dogfooding.md) · [Contributing](CONTRIBUTING.md) · [Agent requirements](AGENTS.md)
