# Workflow and action reference

## Responsibilities

| Area | ci-reporting | Consumer repository |
|---|---|---|
| Capture screenshots/visual diffs | Contract and validation | Runs Playwright/tests and produces screenshots |
| Expected coverage config | Loads/renders consumer JSON | Defines expected apps/devices/states |
| Dashboard report | Contract, validation, viewer sections | Generates and uploads `dashboard.json` |
| Report build | CLI `build`, compatibility checks | Invokes CLI and uploads report artifact |
| Publishing assembly | Reusable workflow/action, retention, pruning, root index | Supplies artifact names, `kind`, PR number, existing site snapshot |
| Hosting/deployment | None | Owns Pages/static hosting, credentials, permissions, environments |
| Release assets | Versioned CLI/viewer, checksums | Pins matching release tag and verifies checksums |

`publish_pages` is intentionally not a workflow input. The reusable workflow does
not request `pages: write` or `id-token: write` and never deploys. Consumers add
their own deployment job with only the permissions/hosting they choose. The
ci-reporting repository itself follows this split in its
[dogfooding workflow](dogfooding.md), keeping trusted Pages deployment separate
from reusable assembly.

## Reusable workflow

File: `.github/workflows/reusable-publish.yml`

Usage in a caller job (pin to the same release tag as the CLI/viewer):

```yaml
jobs:
  publish:
    permissions:
      contents: read
      actions: read
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@v0.1.0
    with:
      report_artifact_name: ci-report
      report_dir: dist/ci-report/report
      output_dir: dist/ci-report/site
      site_artifact_name: ci-report-site
      existing_site_artifact_name: ci-report-site
      existing_site_run_id: '123456789'
      kind: pr
      pr_number: '42'
      max_prs: '5'
      run_url: https://github.com/example-org/example-app/actions/runs/1001
      ci_report_version: v0.1.0
```

### Inputs

| Input | Required | Default | Description |
|---|---|---|---|
| `report_artifact_name` | no | `ci-report` | Artifact in the current workflow run containing the report directory. |
| `report_dir` | no | `dist/ci-report/report` | Extraction target for the report artifact. |
| `output_dir` | no | `dist/ci-report/site` | Output directory for the assembled site snapshot. |
| `site_artifact_name` | no | `ci-report-site` | Output artifact name for the assembled site. |
| `existing_site_artifact_name` | no | `''` | Optional existing site artifact restored before publishing. |
| `existing_site_run_id` | no | `''` | Run ID containing the existing site artifact. Empty means current run. |
| `existing_site_dir` | no | `dist/ci-report/existing-site` | Extraction target for the existing site artifact. |
| `kind` | no | `pr` | Report kind: `pr` or `nightly`. |
| `pr_number` | no | `''` | Positive PR number; required when `kind` is `pr`. |
| `max_prs` | no | `5` | Number of recent PR reports retained. |
| `run_url` | no | `''` | Optional workflow run URL recorded in metadata. |
| `updated_at` | no | `''` | Optional RFC3339 timestamp; CLI defaults to current UTC. |
| `ci_report_version` | no | `v0.1.0` | Exact release tag for the checksum-verified CLI and viewer release assets; CLI version is verified against this tag. |

### Outputs

| Output | Description |
|---|---|
| `site_artifact_name` | Name of the uploaded assembled site artifact (`inputs.site_artifact_name`). |

### Artifact handoff

1. An earlier job in the consumer workflow uploads the report directory as an
   artifact (for example `name: ci-report`, `path: dist/ci-report/report/`).
2. The reusable workflow downloads that artifact into `report_dir`.
3. If configured, it restores an existing site artifact:
   - current run when `existing_site_run_id` is empty;
   - another run when `existing_site_run_id` is provided (requires
     `actions: read` and `github.token` can read that artifact).
4. It downloads the versioned Linux AMD64 CLI release asset and checksum for
   `ci_report_version`, verifies SHA-256, extracts it and verifies
   `ci-report version` matches.
5. It runs `ci-report assemble` with `--site` (when restored), `--kind`,
   `--pr-number`, `--max-prs`, `--run-url` and `--updated-at`.
6. It uploads the output directory as `site_artifact_name` with
   `if-no-files-found: error`.

Use the download/upload artifact paths exactly as above; artifact contents are
extracted directly into the configured directory.

### Permissions and security

- The reusable workflow job requests only `contents: read` and `actions: read`.
- Caller jobs should grant `actions: read` when restoring an artifact from
  another workflow run.
- The workflow does not check out consumer code and does not invoke consumer
  scripts.
- Inputs are validated before downloading or running the CLI: exact semver
  `ci_report_version`, valid `kind`, positive `pr_number` for PR reports,
  positive `max_prs`, non-empty/different report/output paths, non-conflicting
  existing-site paths, and positive `existing_site_run_id` when present.
- The released CLI and viewer assets are fetched from GitHub Releases at the
  exact `ci_report_version` tag; `go install` is not used in workflows because
  the checksum-verified release archive is deterministic and compatible with
  the viewer asset.
- Invalid inputs fail with a clear message before mutation. CLI/assembly errors
  fail the job.

### Consumer-managed deployment contract

The reusable workflow only produces `site_artifact_name`. Consumers decide
whether and where to deploy. A GitHub Pages example (from
`examples/consumer-repo/.github/workflows/ci-report.yml`) uses a separate job:

```yaml
deploy-pages:
  needs: publish-report
  if: github.event_name != 'pull_request'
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
        name: ci-report-site
        path: _site
    - uses: actions/configure-pages@45bfe0192ca1faeb007ade9deae92b16b8254a0d # v6.0.0
    - uses: actions/upload-pages-artifact@184611a949513b20f61dfa428290541c8711cfdf # v5.0.1
      with:
        path: _site
    - id: deployment
      uses: actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346 # v5.0.1
```

For other hosting providers, download `site_artifact_name` and upload/extract it
with that provider's credentials. No deployment credentials are needed by
`ci-reporting`.

## Reusable report workflow

File: `.github/workflows/reusable-report.yml`

This end-to-end workflow generates a CI dashboard and report site directly
from a source workflow run without a consumer checkout, consumer scripts,
manual run IDs or custom evidence artifacts. The minimal caller is:

```yaml
jobs:
  report:
    permissions:
      contents: read
      actions: read
      checks: read
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.3.0
```

Use an exact release tag in live workflows. `v0.2.0` was published before
`reusable-report.yml` existed; `v0.3.0` is the next exact target tag and live
pinned-release validation is required once that release is published. The
workflow derives the release tag from GitHub's actual `job.workflow_ref`
format (`...reusable-report.yml@refs/tags/vX.Y.Z`); floating branch refs are
rejected. `ci_report_version` is optional and must match the derived tag when
provided — minimal callers need no redundant version input. Draft/missing
releases, checksum or version mismatches fail closed — there is no floating
latest or silent source fallback.

### Inputs

| Input | Required | Default | Description |
|---|---|---|---|
| `run_id` | no | workflow_run run | Explicit validated source run ID for manual replay; defaults to the triggering `workflow_run` run. |
| `run_attempt` | no | workflow_run attempt / latest | Exact source attempt; defaults to the triggering attempt, or the latest attempt resolved once and pinned for both config-artifact resolution and evidence collection during explicit `run_id` replay. |
| `ci_report_version` | no | workflow reference tag | Optional redundant exact ci-reporting release tag; must match the exact tag derived from `job.workflow_ref`. |
| `report_config` | no | `{}` | Optional JSON config enabling artifact mappings, adapters, visual comparison, links and extension fields. |
| `report_config_artifact_name` | no | `''` | Optional source-run artifact containing exactly one JSON config object file (validated as untrusted data). Cannot be combined with `report_config`. |
| `pre_release_tooling_run_id` | no | `''` | Pre-release validation only: exact trusted same-repository CI run providing `candidate-tools` and `candidate-viewer` artifacts, or `auto` for the latest successful trusted-branch CI run. Restricted to the ci-reporting repository; provenance must be successful `push` CI on `trusted_branch`, same repository, non-fork, non-PR. |
| `pre_release_tooling_run_attempt` | no | latest | Optional exact attempt of the trusted pre-release tooling run. |
| `trusted_branch` | no | `main` | Trusted branch for candidate tooling provenance, visual baseline selection, and trusted snapshot restoration. |
| `max_prs` | no | `5` | PR reports retained in the assembled site snapshot (1-100). |
| `artifact_retention_days` | no | `14` | Bounded retention for uploaded artifacts (1-90). |
| `report_artifact_name` | no | `ci-report-report` | Uploaded report directory artifact name. |
| `site_artifact_name` | no | `ci-report-site` | Uploaded assembled site artifact name. |
| `existing_site_artifact_name` | no | `''` | Optional trusted nightly site snapshot restored before nightly assembly. |
| `existing_site_run_id` | no | `''` | Explicit run ID for the restored site artifact; required with `existing_site_artifact_name`. |

### Outputs

| Output | Description |
|---|---|
| `run_id`, `run_attempt` | Exact source run and attempt. |
| `head_sha`, `head_ref`, `event`, `conclusion`, `pr_number`, `kind` | Source provenance and derived `pr`/`nightly` kind. |
| `tooling_source` | `release` for checksum-verified release assets, or `pre-release-candidate` for pre-release validation. |
| `ci_report_version` | Verified exact release tag in release mode; empty in pre-release candidate mode. |
| `report_state` | Report generation state (`built` when complete). |
| `dashboard_status`, `gate_status`, `visual_status`, `baseline_status` | Dashboard/gate/visual/baseline reporting states. |
| `report_artifact_name`, `report_artifact_id`, `report_artifact_url` | Uploaded report directory artifact details. |
| `site_artifact_name`, `site_artifact_id`, `site_artifact_url` | Uploaded assembled site artifact details. |

### Report configuration (`report_config` / config artifact)

All sections are optional and strictly validated. Unknown fields, unsafe
paths, duplicate identifiers, unsupported adapters and malformed JSON fail
closed. A source-run config artifact may be used through
`report_config_artifact_name`; it must contain exactly one regular non-symlink
JSON config object file, bounded in size. See
[`examples/consumer-repo/.github/ci-report/report-config.json`](../examples/consumer-repo/.github/ci-report/report-config.json)
for a complete progressive example.

| Field | Description |
|---|---|
| `schemaVersion` | Must be `1` when provided. |
| `gate` | Explicit `job` (aggregate gate job), `producer`, and `requiredJobs` (objects or job name strings); when omitted the source run conclusion is the gate. |
| `artifacts` | Source artifact mappings: `{name, path}` for directory artifacts or `{name, file, target?}` for one file. Missing/expired artifacts are recorded; download/API errors fail closed. |
| `tests` | Test adapters `go-test-json`, `vitest-json`, `playwright-json` with arbitrary `id`, `label`, `platform`, `producer`, `job`, `path` and optional diagnostic key. |
| `coverage` | Coverage adapters `go-coverprofile`, `lcov` with job/path/source/report name. |
| `sonar` | `{provider: "sonarcloud", job, projectKey}` quality evidence configuration. |
| `visual` | Optional visual settings `{job, artifactName, workflows, branch?, screenshotsPath?, expectedCoveragePath?, maxRuns?}`. Baseline selection only uses trusted successful runs on `trusted_branch`; `visual.branch` must be omitted or match it. Missing/expired/failed states are recorded honestly. |
| `links` | Additional `{label, url, kind}` dashboard links (http/https URL validation). |
| `producer` | Producer `id`/`label` override. |
| `extension` | Non-reserved top-level custom dashboard fields merged after generation; replacing required contract fields fails. |
| `nx` | Optional explanation strings for the explicit Nx not-applicable section. |
| `maxArtifactBytes` | Per-artifact extraction bound (default 256 MiB). |

Consumers do not need to produce any evidence artifacts for basic mode; they
only need their normal CI workflow. Progressive modes use artifacts their CI
already produces.

### Permissions, retention and security boundary

- The job requests only `contents: read`, `actions: read` and `checks: read`.
- It does not check out consumer or PR code, does not use `secrets`, and has no
  Pages/OIDC/write permission or deployment step. Consumers own deployment.
- Source artifacts are untrusted data: configured mappings are validated, exact
  attempt windows and artifact IDs are used (historical replays cannot consume
  later-attempt artifacts), ambiguous duplicates fail closed, and extracted
  symlinks/non-regular files/unsafe paths/size limits are rejected. API,
  provenance and check-commit attribution failures fail closed;
  missing/expired optional artifacts are recorded as unavailable. Config
  artifacts are untrusted data; security boundaries come from workflow inputs,
  never config artifact fields.
- Candidate tooling is validated before download/execution: only trusted
  successful `push` CI provenance on `trusted_branch` in the same non-fork
  repository is accepted, and PR/fork source runs never execute candidate
  binaries. Release mode always uses checksum/version-verified release assets.
- Uploaded report/site artifacts use the bounded `artifact_retention_days` and
  return the native upload-artifact ID/URL outputs directly.
- Snapshot restore is opt-in and validates repository, originating caller
  workflow path, trusted branch, successful completed run status, source report
  run provenance (`nightly/meta.json` run URL resolved to a successful trusted
  branch run), absence of `pr/` content, symlinks and non-regular files.
  Callers enabling persistence must serialize deployments/runs with a workflow
  concurrency group.
- Report and site artifacts are artifact-only; deployment to Pages or another
  host uses a separate consumer-owned job with its own credentials and
  permissions.

## Composite action

File: `.github/actions/publish-report/action.yml`

This action assembles a site snapshot in a caller job that already has a
version-pinned `ci-report` on `PATH`. It does not deploy.

| Input | Required | Default | Description |
|---|---|---|---|
| `report-dir` | yes | — | Report directory containing `manifest.json` and/or `dashboard.json`. |
| `site-dir` | no | `dist/ci-report/site` | Output site directory. |
| `existing-site-dir` | no | `''` | Optional existing site snapshot passed as `--site`. |
| `kind` | no | `pr` | `pr` or `nightly`. |
| `pr-number` | no | `''` | Required positive PR number for `kind: pr`. |
| `max-prs` | no | `5` | PR retention count. |
| `run-url` | no | `''` | Optional source run URL. |
| `updated-at` | no | `''` | Optional RFC3339 update timestamp. |
| `cli-version` | no | `v0.1.0` | Exact expected CLI version; the action verifies `ci-report version` matches and fails if the CLI is missing/mismatched. |

The action validates `cli-version` format, verifies the installed CLI version,
then calls `ci-report assemble` with the supplied options. Missing/mismatched
CLI or invalid inputs fail the step.

## Retention and preservation

- Publish PR reports with `kind: pr`, `pr_number` and `max_prs` to replace that
  PR and prune older PRs (newest `max_prs` retained by metadata timestamp).
- Publish nightly reports with `kind: nightly`; existing PR reports are
  preserved.
- Restore an existing site artifact with `existing_site_artifact_name` +
  `existing_site_run_id` (explicit required trusted run provenance) to preserve
  reports across workflow runs.
- PR numbers are validated as positive integers; PR reports require them.

See the complete working example at
[`examples/consumer-repo`](../examples/consumer-repo/README.md).
