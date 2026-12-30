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
| Screenshots and visual reporting | Baseline selection, comparison, manifest/report and responsive gallery/comparison rendering | Optionally captures screenshots and supplies expected coverage/config |
| Angular viewer | Renders repository identity, URL-backed section navigation, overview summary/coverage meters, capability-aware sections, readable metadata disclosures, responsive gallery/comparison layouts and shared themes | Supplies optional dashboard/visual data (and screenshots when enabled); no viewer code required |
| Publication assembly | Builds report sites, updates `nightly/` or `pr/<number>/`, prunes PRs, retains validated per-project visual evidence from trusted nightly snapshots with exact provenance/bounds/retirement, generates responsive root index cards with repository/candidate metadata and theme | Nothing in basic mode; advanced callers provide a prebuilt report artifact; opt-in nightly retention requires a serialized snapshot restoration group |
| Hosting and deployment | Never deploys or requests Pages/OIDC credentials | Owns hosting, permissions, environments and credentials in a separate job |
| Releases | Publishes versioned CLI/viewer archives, checksums and compatibility metadata | Pins one exact matching release tag; reusable workflows verify assets |

No consumer technology stack (Go, Angular, Nx, etc.) is assumed by the generic
path. Viewer and landing-page UX enhancements listed here are included in
published `v0.5.0` assets; `v0.3.0` predates them. See [workflows.md](workflows.md)
for exact workflow contracts/security boundaries and [contracts.md](contracts.md)
for versioned schemas, compatibility and migration.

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
- `cmd/sonar-local` and `internal/sonarlocal` — reusable standalone local
  SonarCloud preflight/analysis CLI, generalized coverage configuration,
  embedded pinned scanner metadata and canonical v1 result contract
  (developer tooling; see [`docs/sonar-local.md`](sonar-local.md)).
- `internal/reporting` — generic config-driven collection, adapters and
  dashboard generation.
- `internal/screenshotreport` — manifest/report build, site assembly, per-project
  visual retention/state validation, baseline selection, dashboard validation
  and viewer compatibility. `internal/snapshot` performs bounded trusted
  snapshot discovery.
- `internal/visualdiff` — visual comparison results and diff rendering.
- `internal/release` and `cmd/ci-release` — release resolution, validation,
  reconciliation and publication.
- `web` — Angular report viewer, report contracts and UX behavior (see
  [web/README.md](../web/README.md) and [UX evidence](ux-evidence/README.md)).
- `e2e` — Playwright production-build pipeline and browser validation of
  responsive gallery/comparison layouts, deep links, capability-aware sections,
  metadata readability and shared theme persistence.
- `examples/consumer-repo` — minimal, progressive and advanced consumer
  configurations.
- `scripts` — packaging, verification, dogfooding and shared coverage/local
  Sonar helpers; `contracts/sonar-local/v1` holds the local result schema and
  examples.
- `.github/workflows` and `.github/actions` — CI, reusable report/publish,
  release and dogfooding workflows and the composite publish action.
- `docs` — quickstart, architecture, CLI/workflow/migration/release/dogfooding
  references and before/after UX evidence in `docs/ux-evidence/`.
