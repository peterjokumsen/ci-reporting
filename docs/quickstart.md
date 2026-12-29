# Quickstart

Adopt `ci-reporting` from a normal GitHub Actions CI workflow. The minimal path
needs no checkout, scripts, custom JSON or tool installation; progressive
integrations and deployment are optional.

## 1. Minimal reusable workflow

Prerequisites:

- A GitHub Actions CI workflow, for example `ci.yml`, on the repository's
  default branch (required for `workflow_run`).
- Read-only job permissions `contents: read`, `actions: read` and `checks: read`.

Create `.github/workflows/report.yml` and use your CI workflow's actual name in
`workflow_run.workflows`:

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

Pin an exact published release tag, never a branch or `latest`.
`reusable-report.yml` derives the matching CLI/viewer version from its pinned
workflow reference, verifies release assets, checksums, CLI version and viewer
metadata, and rejects floating or mismatched references. `v0.3.0` is published
with all four matching assets and contains `reusable-report.yml`; see
[release verification](release.md#verification-and-extraction). The merged
viewer UX changes target the upcoming `v0.4.0` release; published `v0.3.0`
assets predate them.

The callback job automatically:

- resolves the source run ID and exact attempt (or uses validated `run_id` /
  `run_attempt` inputs for manual replay);
- collects attempt-scoped run, job, check and artifact metadata;
- generates `dashboard.json`, builds the viewer report and assembles the site
  snapshot;
- renders the Angular viewer (the upcoming `v0.4.0` viewer adds repository
  identity, URL-backed section navigation, overview summary/coverage meters,
  capability-aware sections, readable metadata disclosures and responsive
  gallery/comparison layouts; published `v0.3.0` predates them);
- uploads bounded-retention report and site artifacts, returning their names,
  IDs and URLs plus dashboard/gate/visual/baseline states as outputs and in the
  run summary.

Before/after UX/UI captures for the upcoming `v0.4.0` viewer are in
[UX evidence](ux-evidence/README.md); viewer behavior lives in
[web/README.md](../web/README.md).

It does not check out consumer code, run scripts, request write/OIDC
permissions, access secrets or deploy. See [workflows.md](workflows.md) for all
inputs, outputs, security boundaries and failure modes.

## 2. Progressive configuration

Add only the integrations your CI already produces. Supply JSON inline with
`report_config`, or upload one JSON config object from the source CI run and set
`report_config_artifact_name` (mutually exclusive). See the complete example in
[`examples/consumer-repo/.github/ci-report/report-config.json`](../examples/consumer-repo/.github/ci-report/report-config.json).

| Section | Enables |
|---|---|
| `gate` | Explicit aggregate gate job and required job labels; otherwise the source run conclusion is the gate. |
| `artifacts` | Maps source-run artifacts to test, coverage, coverage-config or screenshot files/directories. |
| `tests` | `go-test-json`, `vitest-json` or `playwright-json` adapters with consumer-defined IDs and paths. |
| `coverage` | `go-coverprofile` or `lcov` adapters. |
| `sonar` | SonarCloud project key and source job. |
| `visual` | Screenshot artifact/baseline selection, expected coverage and comparison metadata. |
| `links`, `producer`, `extension` | Extra links, producer identity and non-reserved dashboard fields. |

Useful workflow inputs include `trusted_branch` (default `main`), `max_prs`
(default `5`, range 1–100), `artifact_retention_days` (default `14`, range
1–90), `report_artifact_name`, `site_artifact_name`, and opt-in trusted nightly
restore through `existing_site_artifact_name` + `existing_site_run_id`.
Snapshot restore requires a successful trusted non-PR run on `trusted_branch`,
validates repository/workflow/source-run provenance, rejects `pr/` content and
symlinks, and needs caller-side concurrency serialization. Missing or expired
optional evidence is reported as unavailable rather than fabricated; invalid
config, unsafe artifacts, provenance errors and release mismatches fail closed.

### Optional per-project visual retention

For nightly reports that capture affected projects only, opt into trusted
snapshot discovery/restoration with a caller concurrency group so skipped
projects keep their latest valid visual report while the dashboard always
reflects the latest run. Use the exact release tag containing the feature:

```yaml
jobs:
  report:
    permissions:
      contents: read
      actions: read
      checks: read
    concurrency:
      group: ci-report-${{ github.repository }}-nightly
      cancel-in-progress: false
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@<exact-release-tag>
    with:
      existing_site_artifact_name: ci-report-site
      discover_existing_site: 'true'
      retain_visual_evidence: 'true'
```

Retention defaults to one latest valid report per project, max 50 projects and
30 days; use `retire_visual_projects`, `max_retained_projects` and
`max_retained_age_days` to control it. PR reports never retain trusted state.
See [workflows.md](workflows.md#trusted-snapshot-retention-recovery-and-cost-bounds)
for provenance, recovery/rollback and R0 cost bounds.

## 3. Optional consumer-managed deployment

The reusable workflow only produces artifacts; it never requests deployment
permissions. Add a separate job with the hosting permissions you choose and
deploy only trusted successful same-repository reports. A GitHub Pages example
(matching
[`examples/consumer-repo/.github/workflows/minimal-report.yml`](../examples/consumer-repo/.github/workflows/minimal-report.yml)):

```yaml
deploy-pages:
  needs: report
  if: >-
    github.event_name == 'workflow_run' &&
    github.ref == 'refs/heads/main' &&
    github.event.workflow_run.head_repository.full_name == github.repository &&
    needs.report.outputs.kind == 'nightly' &&
    needs.report.outputs.conclusion == 'success' &&
    needs.report.outputs.head_ref == 'main'
  runs-on: ubuntu-latest
  permissions:
    pages: write
    id-token: write
  environment:
    name: github-pages
    url: ${{ steps.deployment.outputs.page_url }}
  steps:
    - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
      with:
        name: ${{ needs.report.outputs.site_artifact_name }}
        path: _site
    - uses: actions/configure-pages@45bfe0192ca1faeb007ade9deae92b16b8254a0d # v6.0.0
    - uses: actions/upload-pages-artifact@184611a949513b20f61dfa428290541c8711cfdf # v5.0.1
      with:
        path: _site
    - id: deployment
      uses: actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346 # v5.0.1
```

Adjust the `refs/heads/main` and `head_ref == 'main'` branch checks if your
trusted branch differs from `main`. The condition verifies the deployment
workflow runs from the trusted branch, the source run belongs to this repository
(not a fork), the report is a non-PR nightly report with a successful
conclusion, and the source run was on the trusted branch.

For another host, download `site_artifact_name` and deploy with that provider's
credentials. Deployment is never inside `ci-reporting`.

## Upgrades and cost boundaries

- Keep the reusable workflow tag, CLI and viewer on the same exact release.
  `reusable-report.yml` consumers only update the pinned workflow reference;
  advanced `reusable-publish.yml` callers also update `ci_report_version`.
- See [release.md](release.md) for published assets and verification, and
  [migration.md](migration.md) for legacy/prebuilt-report adoption.
- R0 means no new paid infrastructure, services or secrets. Existing GitHub
  Actions runner minutes, artifact/storage quotas and consumer hosting remain
  the consumer's responsibility.
