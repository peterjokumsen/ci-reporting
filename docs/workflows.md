# Workflow and action reference

Authoritative reference for reusable workflow inputs/outputs, reporting
configuration, permissions and security boundaries. For adoption steps, see
[quickstart.md](quickstart.md); for architecture and path selection, see
[architecture.md](architecture.md).

## Responsibilities

| Area | ci-reporting | Consumer repository |
|---|---|---|
| Source CI run | Reads run/job/check metadata and configured artifacts via GitHub API | Runs its normal CI workflow; optionally emits evidence artifacts |
| Dashboard report | `reusable-report.yml` calls `ci-report collect` and `dashboard`, generating and validating `dashboard.json` automatically | Nothing in basic mode; optional evidence/config for progressive mode; advanced prebuilt reports may supply custom `dashboard.json` |
| Screenshots and visual reporting | Baseline selection, comparison, manifest/report generation, responsive gallery/Changes views and comparison viewer | Optionally captures screenshots and supplies expected coverage/config |
| Angular viewer and landing pages | Repository identity, URL-backed section navigation, overview summary/coverage meters, capability-aware sections, readable metadata disclosures, shared themes and metadata-rich root index cards | Supplies optional dashboard/visual data (and screenshots when enabled); no viewer code or hosting required |
| Expected coverage | Loads and renders optional consumer JSON | Defines expected apps/devices/states if desired |
| Publication assembly | Builds report, updates `nightly/` or `pr/<number>/`, prunes PRs and regenerates the responsive root index/theme | Nothing in basic mode; advanced callers provide a prebuilt report artifact |
| Hosting/deployment | None; never requests Pages/OIDC or write permissions | Owns GitHub Pages/static hosting, credentials, permissions and environments in a separate job |
| Release assets | Publishes versioned CLI/viewer archives and checksums | Pins one exact matching release tag; reusable workflows verify assets |

The viewer and landing-page UX features listed above are included in published
`v0.5.0` assets; published `v0.3.0` assets predate them. See
[contracts.md](contracts.md) for schemas, compatibility rules and migration.

`publish_pages` is never a workflow input. Consumers deploy only from their own
job with the permissions/hosting they choose; see
[quickstart.md](quickstart.md#3-optional-consumer-managed-deployment).

## Reusable report workflow

File: `.github/workflows/reusable-report.yml`

End-to-end workflow that generates a dashboard and report site from an existing
source workflow run. See [troubleshooting.md](troubleshooting.md) for state
semantics, diagnostic codes, bounded retries and exact-attempt replay. It needs no consumer checkout, scripts, custom evidence or
tool installation in basic mode. Minimal caller:

```yaml
jobs:
  report:
    permissions:
      contents: read
      actions: read
      checks: read
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@v0.5.0
```

`v0.5.0` is published with all four matching CLI/viewer assets and contains this
workflow. Use an exact semantic release tag. The workflow derives the release
tag from GitHub's `job.workflow_ref` (`...reusable-report.yml@refs/tags/vX.Y.Z`),
binds helper retrieval to the executing workflow's immutable `job.workflow_sha`
commit, rejects floating/moved branch or tag refs, and rejects an
`ci_report_version` input that does not match. Draft/missing releases,
checksum/version mismatches and source or floating fallbacks fail closed.

### Inputs

| Input | Required | Default | Description |
|---|---|---|---|
| `run_id` | no | `workflow_run` run | Explicit validated source run ID for manual replay. |
| `run_attempt` | no | triggering attempt / latest | Exact source attempt; for explicit `run_id` replay, the latest attempt is resolved once and pinned for config resolution and evidence collection. |
| `ci_report_version` | no | workflow reference tag | Optional redundant exact release tag; must match the tag derived from `job.workflow_ref`. |
| `report_config` | no | `''` | Inline JSON config enabling artifact mappings, adapters, visual comparison, links and extensions. |
| `report_config_artifact_name` | no | `''` | Source-run artifact containing exactly one JSON config object file (validated as untrusted data). Cannot be combined with `report_config`. |
| `pre_release_tooling_run_id` | no | `''` | Pre-release validation only (ci-reporting repository): exact trusted same-repository CI run providing `candidate-tools`/`candidate-viewer`, or `auto` for the latest successful trusted-branch CI run. |
| `pre_release_tooling_run_attempt` | no | latest | Exact attempt of the trusted pre-release tooling run. |
| `trusted_branch` | no | `main` | Trusted branch for candidate tooling provenance, visual baseline selection and snapshot restore. |
| `max_prs` | no | `5` | PR reports retained in the assembled site snapshot (1–100). |
| `artifact_retention_days` | no | `14` | Bounded retention for uploaded artifacts (1–90). |
| `report_artifact_name` | no | `ci-report-report` | Uploaded report directory artifact name (`[A-Za-z0-9._-]+`). |
| `site_artifact_name` | no | `ci-report-site` | Uploaded assembled site artifact name (`[A-Za-z0-9._-]+`, must differ from report name). |
| `existing_site_artifact_name` | no | `''` | Optional trusted nightly site snapshot restored before nightly assembly. |
| `existing_site_run_id` | no | `''` | Explicit run ID for the restored site artifact; required with `existing_site_artifact_name` unless `discover_existing_site` is true. |
| `discover_existing_site` | no | `'false'` | Opt-in discovery of the latest trusted successful caller-workflow snapshot artifact on `trusted_branch` (nightly reports only; cannot be combined with `existing_site_run_id`). |
| `retain_visual_evidence` | no | `'true'` | Retain the latest valid visual evidence per project during nightly assembly from a restored trusted snapshot. |
| `retire_visual_projects` | no | `''` | Comma-separated project/app identities to retire explicitly from retained nightly visual evidence. |
| `max_retained_projects` | no | `'50'` | Maximum retained/displayed visual projects (1–1000). |
| `max_retained_age_days` | no | `'30'` | Maximum retained visual evidence age in days (1–3650). |

### Outputs

| Output | Description |
|---|---|
| `run_id`, `run_attempt` | Exact source run and attempt. |
| `head_sha`, `head_ref`, `event`, `conclusion`, `pr_number`, `kind` | Source provenance and derived `pr`/`nightly` kind. |
| `tooling_source` | `release` for checksum-verified release assets or `pre-release-candidate` for pre-release validation. |
| `ci_report_version` | Verified exact release tag in release mode; empty in candidate mode. |
| `report_state` | Report generation state (`built` when complete; `failed` when report build failed; `not-run` when skipped before build). Independent of evidence completeness, site assembly (`assembly_state`) and artifact availability (`report_artifact_status`, `site_artifact_status`). |
| `evidence_completeness` | Evidence completeness from the generated dashboard (`complete`, `partial`, `incomplete`, or `unknown` when no report was built). Kept separate from source CI conclusion and report generation. |
| `assembly_state` | Site assembly state (`assembled`, `failed`, or `not-run`). |
| `report_artifact_status` | Report artifact availability (`available`, `failed`, or `not-attempted`). |
| `site_artifact_status` | Site artifact availability (`available`, `failed`, or `not-attempted`). Artifact IDs/URLs remain empty when upload fails or is skipped. |
| `dashboard_status`, `gate_status`, `visual_status`, `baseline_status` | Dashboard, gate, visual and baseline reporting states. |
| `retention_status` | Visual retention status for nightly assembly (`applied`, `none`, `unavailable`, or `not-applicable`). |
| `report_artifact_name`, `report_artifact_id`, `report_artifact_url` | Uploaded report directory artifact details. |
| `site_artifact_name`, `site_artifact_id`, `site_artifact_url` | Uploaded assembled site artifact details. |

### Report configuration

All sections are optional and strictly validated. Unknown fields, unsafe paths,
duplicate identifiers, unsupported adapters and malformed JSON fail closed. A
config artifact must contain exactly one regular non-symlink JSON object file
(max 2 MiB) and cannot be combined with `report_config`. Complete example:
[`examples/consumer-repo/.github/ci-report/report-config.json`](../examples/consumer-repo/.github/ci-report/report-config.json).

| Field | Description |
|---|---|
| `schemaVersion` | Must be `0` or `1` when provided; `0`/omitted defaults to `1` (only version 1 is supported after defaults). |
| `gate` | Explicit aggregate `job`, `producer` and `requiredJobs` (objects or job-name strings). `job` requires at least one required job. When omitted, the source run conclusion is the gate. |
| `artifacts` | Source artifact mappings: `{name, path}` for a directory or `{name, file, target?}` for one file; `path`/`file` are mutually exclusive and `target` requires `file` (empty `target` defaults to `file`). Missing/expired artifacts are recorded; download/API errors fail closed. |
| `tests` | Test adapters `go-test-json`, `vitest-json`, `playwright-json` with `id`, `label`, `platform`, `producer?`, `job`, `path`, `adapter` and optional `diagnosticKey`. |
| `coverage` | Coverage adapters `go-coverprofile`, `lcov` with `id`, `label`, `job`, `path`, `adapter`, optional `source`, `reportName` and `diagnosticKey`. |
| `sonar` | `{provider: "sonarcloud", job, projectKey}` quality evidence configuration (`job` defaults to `sonar`). |
| `visual` | Visual settings `{job, artifactName, workflows, screenshotsPath?, expectedCoveragePath?, branch?, scope?, maxRuns?}` (`scope` defaults to `full`; set `affected` for affected-only capture; `maxRuns` `0`/omitted defaults to 30, max 100). `artifactName` and non-empty `workflows` are required; baseline selection uses only trusted successfully completed runs on `trusted_branch` (repository-scoped queries work without a checkout), validates attempt metadata and revalidates it after bounded paginated name-filtered artifact enumeration, records run ID, commit SHA and attempt, and downloads the exact attempt artifact by ID after attribution from half-open attempt metadata windows. Current screenshots scope compatible baseline selection per project so mixed/alternating affected projects use exact per-project baseline provenance. Reusable workflows pass the verified source run ID/creation timestamp to baseline selection, pass configured expected coverage to both baseline selection and comparison, pass the validated baseline selection JSON to comparison (when the CLI supports it) and derive comparison `--baseline-projects` only from validated compatible project selections so mixed baseline availability does not fabricate new/removed classifications and incomplete captures suppress false removals. Current screenshots whose project baseline is awaiting/unavailable are recorded as explicit `not-compared` evidence with the baseline state/reason, never counted as unchanged or new; all-baselines-unavailable runs produce no `new` entries. Un-compared entries keep their current-only image accessible and have no comparison/diff assets. Concurrent reruns, partial-rerun artifacts from another attempt, ambiguous boundaries/duplicates and oversized/truncated/corrupt/non-regular PNGs are incompatible or rejected safely with accurate reason/label metadata; `visual.branch` must be omitted or match it. Missing/expired/incompatible/failed states are recorded honestly. Capability detection probes the installed CLI help for each new flag: supporting CLIs always receive the safeguards, while older published CLIs receive an explicit legacy-compatible invocation with warnings instead of silently dropping supported checks. |
| `links` | Additional `{label, url, kind}` dashboard links; HTTP(S) URLs and supported kinds (`run`, `job`, `artifact`, `cloud`, `report`, `docs`, `check`, `pages`). |
| `producer` | Producer `id`/`label` override. |
| `extension` | Non-reserved top-level custom dashboard fields merged after generation; replacing contract fields fails. |
| `nx` | Optional explanation strings (`reason`, `executionReason`, `cloudReason`) for the explicit Nx not-applicable section. |
| `maxArtifactBytes` | Per-artifact extraction bound (`0`/omitted defaults to 256 MiB; negative values are rejected). |
| `trustedBranch` | Optional branch value defaulting to `main`; security checks always use the workflow `trusted_branch` input. |

Basic mode requires no evidence artifacts: consumers only need a normal CI
workflow. Progressive modes consume artifacts that CI already produces.

### Permissions, retention and security boundary

- The job requests only `contents: read`, `actions: read` and `checks: read`,
  has a 20-minute timeout, and never checks out consumer/PR code, uses secrets,
  or requests Pages/OIDC/write permissions.
- Source artifacts are untrusted data: mappings use shared attempt validation
  and revalidation after artifact enumeration, safe paths, exact half-open
  attempt windows and artifact IDs (historical replays cannot consume later
  attempts), bounded complete pagination, unique artifact IDs, and fail closed
  on ambiguous boundaries/duplicates; corrupt archives, symlinks, non-regular
  files, unsafe paths and size limits are classified as incompatible. Check
  attribution must match the source commit; gate checks must also match the
  source run and a verified job. API, provenance and attribution errors fail
  closed; missing/expired optional artifacts are recorded as unavailable.
- Config artifacts are untrusted data; security boundaries come from workflow
  inputs, never config fields.
- Candidate tooling is validated before download/execution: only successful
  trusted-branch `push` CI on the same non-fork repository is accepted, and
  PR/fork runs never execute candidate binaries. Release mode uses only
  non-draft exact-tag release metadata tied to the exact resolved workflow-ref
  commit, immutable release/asset IDs, bounded streaming downloads and strict
  full release asset-set checksum/archive verification; moved tags or mismatched
  workflow/tooling versions fail closed. Consumer workflows fetch the shared
  `archive-verification.sh` helper from the exact resolved workflow commit and
  revalidate that the ref did not move, without checking out consumer code.
  Downloaded release/tooling executables run only in isolated credential-free
  environments for version tests.
- Report/site artifacts use `artifact_retention_days` and return native
  upload-artifact IDs/URLs. Snapshot restore is opt-in for nightly reports only
  and validates repository, caller workflow path, trusted branch, completed
  successful run, source report provenance (`nightly/meta.json` run URL resolved
  to a successful trusted branch run), absence of `pr/` content, symlinks and
  non-regular files. `discover_existing_site` uses bounded 50-run/5-page
  lookback, same-repository non-PR attempt-validated caller-workflow runs,
  exact artifact run/attempt/commit binding, verified `report` publication-job
  attempt windows, bounded complete artifact/job pagination and immediate
  revalidation of the exact artifact ID before download; explicit
  `existing_site_artifact_name`/`existing_site_run_id` references use the same
  validation. Ambiguous, incomplete, expired, shifted or unverifiable evidence
  never substitutes for a trusted snapshot. Callers
  enabling persistence must serialize restoration and publication with a
  concurrency group (for example one shared group per site artifact/branch);
  nightly assembly also rejects delayed older runs and lower attempts, and
  failed/corrupt/expired sealed snapshots surface retention diagnostics instead
  of overwriting newer retained evidence. Nightly retention refreshes only
  validated complete per-project evidence, preserves the exact prior capture and
  baseline provenance/assets for retained projects, records current capture
  status separately, never attributes historical evidence to the latest run,
  and bounds storage with project/age limits plus explicit retirement. PR
  reports never consume or write trusted snapshot state.
- Artifacts are artifact-only; deployment to Pages or another host requires a
  separate consumer-owned job with its own credentials and permissions.

## Advanced reusable publish workflow

File: `.github/workflows/reusable-publish.yml`

Assembles an existing prebuilt report artifact into a site snapshot. It verifies
and uses the checksum-pinned CLI release asset and never deploys. Caller example:

```yaml
jobs:
  publish:
    permissions:
      contents: read
      actions: read
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-publish.yml@v0.5.0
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
      ci_report_version: v0.5.0
```

### Inputs

| Input | Required | Default | Description |
|---|---|---|---|
| `report_artifact_name` | no | `ci-report` | Artifact in the current run containing the report directory. |
| `report_dir` | no | `dist/ci-report/report` | Extraction target for the report artifact. |
| `output_dir` | no | `dist/ci-report/site` | Output directory for the assembled site snapshot. |
| `site_artifact_name` | no | `ci-report-site` | Output artifact name for the assembled site. |
| `existing_site_artifact_name` | no | `''` | Optional existing site artifact restored before publishing. |
| `existing_site_run_id` | no | `''` | Run ID containing the existing site artifact; empty means the current run. |
| `existing_site_dir` | no | `dist/ci-report/existing-site` | Extraction target for the existing site artifact. |
| `kind` | no | `pr` | Report kind: `pr` or `nightly`. |
| `pr_number` | no | `''` | Positive PR number; required when `kind` is `pr`. |
| `max_prs` | no | `5` | Number of recent PR reports retained. |
| `run_url` | no | `''` | Optional workflow run URL recorded in metadata. |
| `updated_at` | no | `''` | Optional RFC3339 timestamp; CLI defaults to current UTC. |
| `ci_report_version` | no | `v0.5.0` | Exact release tag for the checksum-verified CLI release asset; must match the exact reusable-publish workflow tag (`job.workflow_ref`), and the CLI version is verified against this tag. |
| `retain_visual_evidence` | no | `'false'` | Opt-in per-project visual evidence retention for nightly report assembly. |
| `retire_visual_projects` | no | `''` | Comma-separated project/app identities to retire explicitly from retained nightly visual evidence. |
| `max_retained_projects` | no | `'50'` | Maximum retained/displayed visual projects (1–1000). |
| `max_retained_age_days` | no | `'30'` | Maximum retained visual evidence age in days (1–3650). |
| `snapshot_unavailable_reason` | no | `''` | Optional diagnostic reason surfaced when a trusted snapshot could not be restored. |

### Output and artifact handoff

`site_artifact_name` — name of the uploaded assembled site artifact.

1. A consumer job uploads the report directory as an artifact (for example
   `name: ci-report`, `path: dist/ci-report/report/`).
2. The reusable workflow downloads that artifact into `report_dir`.
3. If configured, it restores an existing site artifact from the current run
   (empty `existing_site_run_id`) or another run (requires `actions: read` and a
   token able to read that artifact).
4. It requires the exact published release metadata to match the resolved
   workflow-ref commit, non-draft/prerelease flags and the exact immutable
   named assets with positive asset IDs; it downloads bounded assets by asset
   ID, verifies strict checksum format, extracts through the shared hardened
   archive helper and runs the isolated credential-free CLI version check
   against `ci_report_version`.
5. It runs `ci-report assemble` with `--site` (when restored), `--kind`,
   `--pr-number`, `--max-prs`, `--run-url` and `--updated-at`, then uploads the
   output as `site_artifact_name` with `if-no-files-found: error`.

Inputs are validated before downloading or running the CLI: exact semver
`ci_report_version`, valid `kind`, positive `pr_number` for PR reports, positive
`max_prs`, non-empty/different report/output paths, non-conflicting existing-site
paths, and positive `existing_site_run_id` when present. Invalid inputs and
CLI/assembly errors fail the job.

For consumer-owned deployment, download `site_artifact_name` in a separate job
with only your hosting permissions; see
[quickstart.md](quickstart.md#3-optional-consumer-managed-deployment).

## Composite action

File: `.github/actions/publish-report/action.yml`

Assembles a site snapshot in a caller job that already has a version-pinned
`ci-report` on `PATH`. It does not deploy.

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
| `cli-version` | no | `v0.5.0` | Exact expected CLI version; fails if the CLI is missing or mismatched. |
| `retain-visual-evidence` | no | `'false'` | Opt-in nightly per-project visual evidence retention. |
| `retire-visual-projects` | no | `''` | Comma-separated project/app identities to retire explicitly. |
| `max-retained-projects` | no | `'50'` | Maximum retained/displayed visual projects (1–1000). |
| `max-retained-age-days` | no | `'30'` | Maximum retained visual evidence age in days (1–3650). |
| `snapshot-unavailable-reason` | no | `''` | Optional diagnostic reason when a trusted snapshot could not be restored. |

The action validates `cli-version`, verifies `ci-report version`, then calls
`ci-report assemble` with the supplied options.

## Retention and preservation

- Reusable report and dogfood workflows pass verified source-run identity and
  timestamps, expected coverage, validated compatible baseline project scopes
  and capability-aware CLI flags through baseline selection, comparison and
  visual metadata. Released-mode dogfooding remains compatible with pinned
  older CLIs that lack newer flags, with explicit warnings for unavailable
  legacy safeguards rather than silent bypass of supported safeguards.
- PR reports use `kind: pr`, `pr_number` and `max_prs`; the target PR report is
  replaced and older PRs are pruned (newest retained by metadata timestamp; ties
  sort by PR number descending).
- Nightly reports use `kind: nightly`; existing PR reports are preserved, and
  PR reports preserve nightly content. With `retain_visual_evidence`, nightly
  assembly merges validated current-project evidence with the latest valid
  retained evidence per project, preserves exact per-project capture/baseline
  provenance and assets, labels retained evidence separately from current
  capture status and rejects stale older runs/attempts, path collisions and
  unverifiable sealed snapshots with diagnostic retention state. Explicit
  `retire_visual_projects` removes projects and records retirement; project and
  age bounds prune older evidence deterministically.
- Restore an existing site artifact with `existing_site_artifact_name` plus
  `existing_site_run_id` to preserve reports across runs. `reusable-report.yml`
  validates trusted snapshot provenance (exact artifact ID/run/attempt/commit
  and verified `report` publication-job window) and optionally discovers the
  latest trusted snapshot with `discover_existing_site`, revalidating the
  selection immediately before downloading that exact artifact ID;
  `reusable-publish.yml` accepts the caller-selected run ID. Callers must
  serialize snapshot restoration/publication with a concurrency group.
- See [`examples/consumer-repo`](../examples/consumer-repo/README.md) for runnable
  configurations.

### Trusted snapshot retention, recovery and cost bounds

Manifest and dashboard contracts remain `schemaVersion: 1`; per-project
`projects`/`retention` metadata is optional and backward compatible. Existing
snapshots without `visual-state.json` are migrated on the next retained nightly
assembly after validating their manifest, assets, checksums and provenance.

Consumer retention pattern (pin an exact published release tag that contains
per-project retention; never use a branch or floating latest):

```yaml
jobs:
  report:
    permissions:
      contents: read
      actions: read
      checks: read
    # Serialize restoration/publication for the same trusted snapshot target.
    concurrency:
      group: ci-report-${{ github.repository }}-nightly
      cancel-in-progress: false
    uses: peterjokumsen/ci-reporting/.github/workflows/reusable-report.yml@<exact-release-tag>
    with:
      existing_site_artifact_name: ci-report-site
      discover_existing_site: 'true'
      retain_visual_evidence: 'true'
      max_retained_projects: '50'
      max_retained_age_days: '30'
```

Recovery and rollback:

- A delayed older run/attempt is rejected for replacement of a newer nightly
  report; the newer dashboard/evidence remains published.
- Expired snapshot discovery surfaces `snapshot_unavailable_reason:
  expired-snapshot` through `retention.status=unavailable`; no unverified
  snapshot is restored. Re-run the report from the desired trusted source run
  with an explicit `existing_site_run_id` containing a valid snapshot artifact
  (within its retention window) to rebuild retained evidence.
- Corrupt state/assets/provenance fail closed for retained evidence and surface
  `retention.reason=invalid-snapshot-state`; untrusted historical evidence is
  discarded while valid current evidence and the latest dashboard still publish
  and are persisted into a fresh state (so the next skipped capture retains that
  fresh evidence). Restore a known-good prior snapshot via explicit
  `existing_site_run_id`/`existing-artifact-dir` and rebuild.
- Per-project current capture status is preserved distinctly: `partial` with
  `affected-project-not-captured` for an affected project missing from a
  successful capture, `not-affected` for projects known outside the affected
  scope, and distinct `not-run`, `failed`, `partial`, `unknown` states; missing
  capture evidence never silently resets retained evidence or fabricates a
  current capture.
- Explicitly retire a project with `retire_visual_projects` (or repeatable
  `--retire-project`). Retirement is recorded; an older snapshot cannot
  resurrect it, while a genuinely newer validated capture can reactivate it.
- Roll back content by reassembling from an earlier trusted snapshot artifact
  and the desired report artifact in a consumer-owned job; state/history inside
  prior snapshot artifacts is immutable. Do not overwrite a newer snapshot with
  an older run unless intentionally restoring/rolling back outside normal
  publication ordering.
- `retention.expiredProjects` and `retention.prunedProjects` distinguish age
  expiry from `max_retained_projects` eviction; retired project IDs remain in
  `retention.retiredProjects`.

Bounded cost model (R0 — no additional paid services, secrets, jobs or source
CI reruns):

| Area | Bound / measured behavior |
|---|---|
| Trusted snapshot discovery | Bounded to 5 pages × 50 workflow runs (250 runs) and bounded 10-page artifact/job pagination. Stops at the first trusted matching snapshot; each candidate checks run/attempt metadata, exact artifact run/attempt/commit binding and the verified `report` publication-job window, then restore revalidates the exact artifact ID once immediately before download. Explicit references use the same validated path. Complete enumeration is required; failures/ambiguity/provenance drift fail closed. |
| Baseline selection | Existing default `maxRuns=30` per workflow; one attempt validation + bounded artifact pagination per candidate; each selected historical artifact is downloaded once (≤256 MiB) and only applicable project files are copied into the baseline directory. |
| Retained visual state | One latest valid snapshot per project; default max 50 projects / 30 days (configurable 1–1000 / 1–3650). `visual-state.json` metadata is bounded to 16 MiB; retained current/previous/diff assets are copied once into the assembled report and unreferenced image assets are removed. No unbounded project history is stored. |
| API/runtime | Existing single read-only report job with existing 20-minute timeout; retention adds bounded snapshot/attempt/job verification reads plus filesystem validation/copy/checksum work only. No extra workflow jobs or source CI reruns; snapshot artifacts retain existing bounded `artifact_retention_days` (default 14 days), and downloads target the verified exact artifact ID. |
| Storage | No duplicate per-project history; assembled nightly report contains the current report plus retained project assets needed for the latest snapshot. PR reports never store trusted snapshot state. |

All validation runs offline or against existing GitHub Actions APIs using the
existing read-only token; no additional paid service is introduced.
