# Migration and consumer workflow guide

Start with the minimal one-call workflow. Add only the optional configuration
your repository actually needs; existing prebuilt-report and reusable publishing
workflows remain supported for advanced consumers.

## 1. Minimal adoption (one reusable workflow)

Use the normal CI workflow name in `workflow_run.workflows` and pin an exact
release tag:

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

`v0.2.0` was published before `reusable-report.yml` existed; `v0.3.0` is the
next exact target release tag, and live pinned-release validation is a
post-release check once that release is published. The exact tag is derived
from GitHub's actual `job.workflow_ref` (`@refs/tags/vX.Y.Z`); floating branch
refs are rejected. Never use a floating branch or `latest`.

What you must produce in basic mode:

- a normal GitHub Actions CI workflow (for example `ci.yml`) that runs on your
  normal triggers;
- nothing else: no source checkout in the report workflow, no consumer script,
  no custom artifact names, no dashboard JSON, no expected coverage file, no
  Go/Node installation.

What the reusable workflow does automatically:

- resolves the exact source run ID and attempt from `workflow_run` context
  (including PR/main/scheduled runs and reruns), or accepts an explicit
  validated `run_id`/`run_attempt` for manual replay;
- derives the exact release tag from its own pinned workflow reference; an
  explicit `ci_report_version` must match it if supplied;
- verifies published release assets, SHA-256 checksums, CLI version, viewer
  version/schema and rejects drafts/missing/mismatched assets with no source or
  floating-latest fallback;
- collects attempt-scoped run/job/check metadata, generates `dashboard.json`
  (run ID/attempt, SHA/PR/event/conclusion, jobs, durations, links, gate from
  run conclusion), builds the viewer report, assembles the site snapshot and
  uploads bounded-retention report/site artifacts;
- returns artifact names/IDs/URLs and dashboard/gate/visual/baseline states as
  workflow outputs and in the run summary.

Permissions are read-only (`contents`, `actions`, `checks`). No consumer
checkout, secrets, PR script execution, Pages write or OIDC permission is used.
Deployment stays consumer-managed in a separate job with only the hosting
credentials/permissions you choose. See
[`examples/consumer-repo/.github/workflows/minimal-report.yml`](../examples/consumer-repo/.github/workflows/minimal-report.yml).

## 2. Progressive enhancements

Add an optional JSON configuration through `report_config` or a single JSON
artifact from the source run (`report_config_artifact_name`). Each section is
independent; defaults work without any optional integration.

Example: [`examples/consumer-repo/.github/ci-report/report-config.json`](../examples/consumer-repo/.github/ci-report/report-config.json)

| Config section | Enables | Default when omitted |
|---|---|---|
| `gate` | Explicit required job names/gate job and labels | Source workflow run conclusion |
| `artifacts` | Download/map test, coverage, coverage config, screenshot and other evidence artifacts from the source attempt | No artifact downloads |
| `tests` | `go-test-json`, `vitest-json` or `playwright-json` test adapters with arbitrary job/file names | No test rows |
| `coverage` | `go-coverprofile` or `lcov` coverage adapters | `not-applicable` |
| `sonar` | SonarCloud project key and source job name | `not-applicable` |
| `visual` | Screenshot artifact, expected coverage file, workflow/branch baseline selection, comparison metadata | `not-applicable` |
| `links`, `producer`, `extension` | Custom links, producer label and non-reserved dashboard extension fields | Standard links/producer only |

Optional workflow inputs for progressive control include `report_config`,
`report_config_artifact_name` (untrusted data; security boundaries never come
from config artifacts), `trusted_branch` (default `main`), `max_prs`,
`artifact_retention_days`, `report_artifact_name`, `site_artifact_name`, and
opt-in trusted nightly restore via `existing_site_artifact_name` +
`existing_site_run_id` (validates repository, originating workflow, trusted
branch, completed successful run, source-report provenance, absence of `pr/`,
symlinks and non-regular files; callers enabling persistence must serialize runs
with a concurrency group).
Details and output names are in [docs/workflows.md](workflows.md) and
[docs/cli.md](cli.md).

The reusable workflow never fabricates evidence: missing/expired artifacts,
failed/skipped/cancelled jobs, missing baselines, skipped comparisons and
invalid JSON are reported honestly; API/provenance errors, untrusted artifact
shapes and signature/version mismatches fail closed.

## 3. Advanced prebuilt-report and legacy migration

Existing custom screenshot/dashboard builders and hosting pipelines remain fully
supported. The reusable publishing workflow contract is unchanged.

| Legacy piece | Preserved replacement |
|---|---|
| Legacy screenshot report workflow | `ci-report build` job + `.github/workflows/reusable-publish.yml` |
| Legacy composite publish step | `.github/actions/publish-report` or reusable workflow artifact handoff |
| Legacy custom landing page | `ci-report assemble` root index and theme assets |
| Consumer deployment action | consumer-managed deployment job (GitHub Pages or your host) |
| One-call minimal reporting | `.github/workflows/reusable-report.yml` |

The complete advanced working example is
[`examples/consumer-repo/.github/workflows/ci-report.yml`](../examples/consumer-repo/.github/workflows/ci-report.yml).
It demonstrates:

1. Pinning `CI_REPORT_VERSION` to an exact release tag for CLI and viewer
   assets, verifying `sha256sum -c`, extracting and checking
   `ci-report version` / viewer metadata.
2. Producing screenshots, `.github/ci-report/expected-coverage.json`, optional
   metadata and dashboard JSON, then calling `ci-report build` and uploading
   the report artifact.
3. Calling `.github/workflows/reusable-publish.yml@<exact-tag>` with
   `ci_report_version`, `report_artifact_name`, `kind`, `pr_number`, `max_prs`
   and optional `existing_site_artifact_name`/`existing_site_run_id`.
4. Deploying the assembled site in a consumer-owned job with `pages: write` and
   `id-token: write` (or your host's credentials).

Advanced input/artifact contracts:

- Screenshots: `dist/.playwright/screenshots/<app>/<device>/<state>.png`.
- Visual diff results: JSON matching `internal/visualdiff` / CLI `compare`.
- Expected coverage: optional JSON consumed by `ci-report build
  --expected-coverage` (read [web/README.md](../web/README.md)).
- Report metadata: optional JSON consumed by `ci-report build --metadata`.
- Baseline selection: `ci-report baseline --workflows ... --repository ...
  --destination ... --exclude-run-id ... --output ...`.
- Dashboard JSON: optional consumer-defined data conforming to the versioned
  dashboard contract (unknown extension fields preserved/ignored).

## 4. Versions, artifacts and failure modes

- **Pinning/upgrades:** `reusable-report.yml` derives the exact release tag from
  its workflow reference, so consumers do not duplicate version inputs; explicit
  `ci_report_version` must match. `reusable-publish.yml` callers update the
  workflow reference and `ci_report_version` together. Upgrade CLI/viewer
  together and never use a floating latest reference.
- **Artifacts/retention:** `reusable-report.yml` uploads bounded-retention
  report and site artifacts (default 14 days, configurable 1-90) and returns
  names, IDs and URLs. `reusable-publish.yml` retains its existing site artifact
  behavior; `max_prs` bounds retained PR reports.
- **Hosting separation:** reusable workflows never deploy and never request
  Pages/OIDC credentials. Consumer deployment may use GitHub Pages or any static
  host.
- **Failure modes:** missing/expired/invalid optional evidence produces an
  honest unavailable/partial dashboard; release availability/checksum/version
  mismatches, floating refs, API/provenance failures, attempt mismatches,
  ambiguous artifacts/check attribution, symlink/size/path violations, unsafe
  candidate tooling provenance and unsafe snapshot restore fail closed before
  publishing. PR/fork source reports use release assets only (candidate tooling
  is never executed from PR/fork runs).
- **Cost/time:** both reusable paths reuse the existing CI execution rather
  than rerunning CI. Minimal reporting adds one standard-runner job bounded by
  a 20-minute timeout and no paid infrastructure (R0); it has no consumer
  scripts, no checkout and no manual asset download/checksum steps.

## 5. Reduced caller complexity

| Measure | Advanced prebuilt example | Minimal reusable call |
|---|---|---|
| Workflow size | 150 lines / 4 jobs | 15 lines / 1 job |
| Consumer scripts | screenshot script + inline shell/Python | 0 |
| Checkout / downloads / checksum steps | 7+ steps | 0 |
| Consumer evidence files | screenshots, expected coverage, metadata, dashboard JSON | 0 for basic mode |
| Additional infrastructure | R0 existing GitHub Actions/Pages | R0 one standard runner job |
