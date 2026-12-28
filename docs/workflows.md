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
  `existing_site_run_id` (or the current run when omitted) to preserve reports
  across workflow runs.
- PR numbers are validated as positive integers; PR reports require them.

See the complete working example at
[`examples/consumer-repo`](../examples/consumer-repo/README.md).
