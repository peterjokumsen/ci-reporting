# Consumer repository example

This directory shows the progressive consumer configurations for
`ci-reporting`:

1. **Minimal (recommended default):** one reusable workflow call, no consumer
   scripts, checkout, artifact naming, dashboard JSON or evidence files.
2. **Progressive enhancements:** optional JSON config enabling standard test,
   coverage, SonarCloud, screenshot/baseline and custom dashboard extension
   fields.
3. **Advanced prebuilt-report path:** existing custom report build plus the
   pinned reusable publishing workflow and consumer-managed deployment.

## Minimal workflow

File: `.github/workflows/minimal-report.yml`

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

What the consumer must produce for basic mode: only a normal GitHub Actions CI
workflow named `ci`. No repository-specific artifacts, source checkout,
consumer script or build tool installation are required. The reusable workflow:

- resolves the exact source run ID and attempt from `workflow_run` context and
  selects artifacts only from the exact attempt window (historical replays
  cannot consume later-attempt artifacts);
- grants itself only read-only `contents`, `actions` and `checks` permissions;
- installs the checksum- and version-verified CLI/viewer release assets at the
  exact release tag in the workflow reference;
- fetches run, job, check and attempt metadata with commit-level check
  attribution and fork PR identification, then generates a dashboard with run
  ID/attempt, commit/PR/event/conclusion, jobs, durations and links;
- records failed/partial/cancelled results honestly while the caller keeps its
  own required CI gates unchanged; does not rerun CI;
- uploads bounded-retention report and site artifacts and returns their native
  upload-artifact IDs/URLs plus names and dashboard/gate/visual states as
  workflow outputs and in the run summary.

`v0.2.0` was published before `reusable-report.yml` existed; `v0.3.0` is the
exact next target release tag and is not a floating reference. The workflow
derives that exact tag from GitHub's `job.workflow_ref` (`@refs/tags/`) so the
minimal caller needs no redundant `ci_report_version` input. Live pinned-release
validation is a post-release acceptance step once `v0.3.0` is published.

### Optional consumer-managed deployment

The reusable report workflow never deploys and never requests `pages: write`
or `id-token: write`. Add a separate job with only the hosting permissions you
choose:

```yaml
deploy-pages:
  needs: report
  if: github.event_name == 'workflow_run' && needs.report.outputs.kind == 'nightly'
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

For another hosting provider, download `site_artifact_name`/use
`site_artifact_url` and deploy with your own credentials. No deployment
credentials are ever passed to `ci-reporting`.

## Progressive enhancements

Configure only what your CI already produces. The reusable workflow defaults
work without any optional integration; missing artifacts are reported honestly
as unavailable and never fabricated as success or zero counts.

Example config: `.github/ci-report/report-config.json`

- `gate`: explicit required job names and optional aggregate gate job (default
  basic mode uses the overall source run conclusion).
- `artifacts`: maps source-run artifact names to standard evidence paths for
  single files or directories; missing/expired artifacts are recorded, while
  symlinks/non-regular files/size violations/API failures fail closed.
- `tests` / `coverage`: generic adapters (`go-test-json`, `vitest-json`,
  `playwright-json`, `go-coverprofile`, `lcov`) work with any job/file names;
  no Go/Angular/Nx assumptions are required.
- `sonar`: optional SonarCloud project key and source job name.
- `visual`: optional screenshot artifact name, expected coverage file,
  workflow(s)/branch for trusted successful baseline selection, and capture job.
  `visual.branch` must match the workflow `trusted_branch` input; baseline and
  comparison states remain explicit when missing, expired or failed.
- `links`, `producer`, `extension`: optional standard links and non-reserved
  custom dashboard fields; consumer-defined dashboard/schema contracts remain
  preserved.

Pass JSON inline with `report_config`, or upload a single JSON config artifact
from the source CI run and set `report_config_artifact_name`. Use
`artifact_retention_days`, `report_artifact_name`, `site_artifact_name`,
`max_prs` and optional `existing_site_artifact_name`/`existing_site_run_id`
(trusted nightly snapshots only, with caller-side concurrency serialization)
to control artifacts and retention.

Run `ci-report dashboard --config <file>` locally after `ci-report collect` to
validate a config against captured evidence.

## Advanced prebuilt-report path

File: `.github/workflows/ci-report.yml` preserves the existing advanced
contract for repositories that already generate custom screenshot reports or
dashboard data:

1. Pin `CI_REPORT_VERSION` to an exact release tag and download/verify both CLI
   and viewer assets (`ci-report-cli-${CI_REPORT_VERSION}-linux-amd64.tar.gz`
   and `ci-report-viewer-${CI_REPORT_VERSION}.tar.gz`) with `sha256sum -c`.
2. Generate screenshots, `expected-coverage.json`, metadata and optional
   `dashboard.json`, then run `ci-report build` and upload the report artifact.
3. Call `.github/workflows/reusable-publish.yml@v0.1.0` with the report
   artifact and retention/existing-site inputs.
4. Deploy the assembled site artifact in a separate consumer-owned job with
   `pages: write`/`id-token: write` and the `github-pages` environment.

## Before/after caller complexity

| Measure | Advanced prebuilt caller (`ci-report.yml`) | Minimal reusable caller (`minimal-report.yml`) |
|---|---|---|
| Consumer workflow files/lines | 150 lines | 15 lines |
| Consumer jobs | 4 (`build-report`, `resolve-existing-site`, `publish-report`, `deploy-pages`) | 1 (`report`); add deployment only if hosting |
| Consumer scripts | screenshot generator + inline shell/Python | 0 |
| Checkout / asset download / checksum steps | 7+ steps | 0 |
| Required consumer evidence files | screenshots, expected coverage, metadata, dashboard JSON | none for basic mode |
| CI reruns / extra services | 0 / 0 | 0 / 0 |
| Additional runner time | 1 assembly-related job set | 1 standard runner report job bounded by a 20-minute timeout; no CI rerun |
| Additional infrastructure cost | R0 (existing GitHub Actions/Pages) | R0; reuses existing CI run, no paid services or deployment secrets |

## Adapting to your repository

- Replace the workflow name `ci` in `workflow_run.workflows` with your normal
  CI workflow name.
- Keep deployment in a separate consumer-owned job with your own permissions,
  environment and hosting credentials.
- Add only the optional config sections for artifacts/adapters your CI emits;
  use any job and artifact names you choose.
- Pin the reusable workflow reference and release assets to one exact semantic
  release tag; never use `latest`. With `reusable-report.yml` the exact tag is
  derived from the workflow reference; `reusable-publish.yml` callers set the
  matching `ci_report_version` input explicitly.
