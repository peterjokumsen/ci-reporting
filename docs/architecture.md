# Architecture

`ci-reporting` separates generic reusable reporting from consumer CI and
hosting responsibilities.

```mermaid
flowchart LR
  CI[Consumer CI workflow run] -->|workflow_run context + existing evidence| R[reusable-report workflow]
  R -->|verified CLI/viewer release assets| C[ci-report CLI vX.Y.Z]
  C -->|collect + dashboard + optional visual| D[report artifact + site artifact]
  D --> H{Consumer-managed deployment}
  H -->|GitHub Pages or any static host| V[Published report viewer]
  P[Advanced: consumer prebuilt report] -->|reusable-publish.yml or action| S[assembled site artifact]
  S --> H
```

## Responsibilities

| Area | ci-reporting | Consumer repository |
|---|---|---|
| Source CI execution | Reads run/job/check metadata and configured artifacts through the GitHub API | Runs its normal CI workflow and publishes optional evidence artifacts |
| Generic evidence and dashboard | `reusable-report.yml` / `ci-report collect` + `dashboard` generate `dashboard.json` automatically | Nothing in basic mode; optional evidence/config for progressive mode; advanced custom prebuilt reports may supply their own `dashboard.json` |
| Screenshots and visual reporting | Baseline selection, comparison, manifest/report/viewer rendering | Optionally captures screenshots and supplies expected coverage/config |
| Publication assembly | Builds report sites, updates `nightly/` or `pr/<number>/`, prunes PRs, generates the root index/theme | Nothing in basic mode; advanced callers provide a prebuilt report artifact |
| Hosting and deployment | Never deploys or requests Pages/OIDC credentials | Owns hosting, permissions, environments and credentials in a separate job |
| Releases | Publishes versioned CLI/viewer archives, checksums and compatibility metadata | Pins one exact matching release tag; reusable workflows verify assets |

No consumer technology stack (Go, Angular, Nx, etc.) is assumed by the generic
path. See [workflows.md](workflows.md) for exact contracts and security
boundaries.

## Paths

- **Basic:** one `reusable-report.yml` caller job. The workflow derives the
  exact release tag, collects attempt-scoped GitHub Actions metadata, generates
  the dashboard, builds the report, assembles the site and uploads artifacts.
  Consumers write no scripts, checkout no code and need no custom evidence.
- **Progressive:** basic path plus an optional `report_config` object or
  single source-run config artifact. Optional mappings enable test/coverage
  adapters, SonarCloud evidence, screenshot baseline/comparison, explicit gate
  jobs, links and extension fields. See [quickstart.md](quickstart.md).
- **Advanced prebuilt report:** repositories that already build a report
  directory can run `ci-report build` themselves, optionally supply a custom
  `dashboard.json` and metadata, then call `reusable-publish.yml` or use the
  `publish-report` composite action. Deployment remains consumer-managed. See
  [migration.md](migration.md).

## Repository layout

- `cmd/ci-report` — generic CLI (`collect`, `dashboard`, `visual`, `build`,
  `assemble`, `baseline`, `compare`, `version`).
- `cmd/ci-dogfood` and `internal/dogfood` — repository-specific dogfooding
  configuration and dashboard/visual projection.
- `internal/reporting` — generic config-driven collection, adapters and
  dashboard generation.
- `internal/screenshotreport` — manifest/report build, site assembly, retention,
  baseline selection, dashboard validation and viewer compatibility.
- `internal/visualdiff` — visual comparison results and diff rendering.
- `internal/release` and `cmd/ci-release` — release resolution, validation,
  reconciliation and publication.
- `web` — Angular report viewer and report contracts.
- `e2e` — Playwright production-build pipeline and browser validation.
- `examples/consumer-repo` — minimal, progressive and advanced consumer
  configurations.
- `scripts` — packaging, verification and dogfooding helpers.
- `.github/workflows` and `.github/actions` — CI, reusable report/publish,
  release and dogfooding workflows and the composite publish action.
- `docs` — quickstart, architecture, CLI/workflow/migration/release/dogfooding
  references.
