# CLI reference

`ci-report` is a standalone Go CLI shipped with the versioned release assets.
Install the exact matching tag with Go (or download the release CLI archive):

```sh
go install "github.com/peterjokumsen/ci-reporting/cmd/ci-report@v0.5.0"
ci-report version
```

Use an explicit published release tag and keep CLI and viewer on the same tag;
see [release.md](release.md). The generic `reusable-report.yml` workflow
installs and verifies the CLI automatically, so consumers using it need not run
these commands. Viewer UX behavior and report schemas are documented in
[web/README.md](../web/README.md); published `v0.5.0` assets include the viewer
UX enhancements, and `v0.3.0` predates them. Public schemas and compatibility
rules are in [contracts.md](contracts.md).

## Commands

### `ci-report version`

Prints the CLI version as `ci-report <version>` where `<version>` comes from
build metadata or the release tag used by `go install`/`-ldflags`.

- Aliases: `--version`, `-version`
- Exit: `0`

### `ci-report build`

Builds a report directory containing the viewer app (when `--app-dir` is
supplied), copied screenshot assets and `manifest.json`. Optional expected
coverage and provenance metadata enrich the manifest. It does not create
`dashboard.json`: use `ci-report dashboard` (as `reusable-report.yml` does) or
supply a custom `dashboard.json` in an advanced prebuilt report.

| Flag | Default | Description |
|---|---|---|
| `--current` | `dist/.playwright/screenshots` | Current screenshot directory (`<app>/<device>/<state>.png`). Missing directory produces an empty manifest. |
| `--diff-dir` | directory of `--results` when set | Visual diff assets directory (`previous`, `current`, `diff` PNGs referenced by results). |
| `--results` | `""` | Visual diff results JSON. Missing file or missing comparison evidence produces explicit `not-compared` entries rather than inferring unchanged. |
| `--app-dir` | `""` | Built viewer app directory copied into the report. When omitted, only report files/assets are written. |
| `--output` | `dist/ci-report/report` | Report output directory. |
| `--baseline-label` | `""` | Overrides baseline label metadata/results; falls back to `none (no baseline found)`. |
| `--expected-coverage` | `""` | Consumer-defined expected coverage JSON file (see [web/README.md](../web/README.md)). |
| `--metadata` | `""` | Optional provenance metadata JSON (`baseline`, `current`, `capture`, `comparison`). |

Failure behaviour:

- Invalid flags: exit `2`.
- Invalid expected coverage/metadata JSON, unreadable screenshot/diff assets,
  invalid manifest, or incompatible viewer version metadata: exit `1`.
- When `--app-dir` contains `version.json` (as in release viewer assets),
  `manifestSchemaVersion` must equal the CLI manifest schema (`1`) and the
  viewer major version must match the CLI major version. Local source builds
  without `version.json` remain supported.

### `ci-report assemble`

Assembles one report into a static site snapshot, updating `nightly/` or
`pr/<number>/`, pruning older PR reports, preserving nightly reports, and
regenerating the root landing page and shared theme assets.

| Flag | Default | Description |
|---|---|---|
| `--report` | required | Report directory containing `manifest.json` and/or `dashboard.json`. |
| `--output` | `dist/ci-report/site` | Output site snapshot directory. Must differ from `--site`. |
| `--site` | `""` | Optional existing site snapshot to copy before adding/replacing the report. |
| `--kind` | `pr` | `pr` or `nightly`. |
| `--pr-number` | `0` | Positive PR number required when `--kind=pr`. |
| `--max-prs` | `5` | Number of recent PR reports retained (most recently updated first). |
| `--run-url` | `""` | Optional source workflow run URL recorded in `meta.json`/root index. |
| `--updated-at` | current UTC | Optional RFC3339 report update timestamp. |
| `--retain-visual` | `false` | Retain the latest valid visual evidence per project from the restored nightly snapshot while publishing the latest dashboard. |
| `--retire-project` | `""` | Explicit project/app identity to retire from retained visual evidence (repeatable). |
| `--max-retained-projects` | `50` | Bound on retained/displayed visual projects (1–1000). |
| `--max-retained-age-days` | `30` | Bound on age of retained visual evidence in days (1–3650). |
| `--snapshot-unavailable-reason` | `""` | Optional diagnostic reason surfaced when a trusted snapshot could not be restored (for example `expired-snapshot`). |

Retention and preservation rules:

- `--site` copies all existing report directories and root assets first.
- The target `nightly/` or `pr/<number>/` report is replaced by `--report`.
- PR reports are sorted by `meta.updatedAt` (newest first) and pruned to
  `--max-prs`; ties sort by PR number descending.
- Nightly reports are preserved when publishing PR reports, and PR reports are
  preserved when publishing nightly reports.
- With `--retain-visual` on nightly reports, `visual-state.json` stores
  checksummed per-project valid evidence (entries, assets, exact capture and
  baseline provenance). Subsequent runs refresh only validated compatible
  current-project evidence; skipped, not-affected, failed, partial, empty,
  corrupt or stale-attempt evidence retains the previous valid project report
  and records the current capture outcome separately. Assets are copied into the
  assembled report and path collisions, corrupted state or provenance failures
  fail closed for retained evidence with diagnostic retention state. Retired
  projects are removed and recorded; bounded age/project limits prune earlier
  evidence. A delayed older run or lower attempt cannot overwrite a newer
  report or newer retained project evidence. PR publications never retain
  trusted snapshot state.
- The root `index.html`, `report-theme.css` and `report-theme.js` are regenerated.
  The root index and assembly `meta.json` record the consuming repository and
  run/candidate metadata (`candidateRef`, `runId`, `runUrl`) from authoritative
  `dashboard.json` when present; legacy/screenshot-only reports use truthful
  generic/unavailable fallbacks. Report index cards show status, short commit
  with full-SHA disclosure, ref/attempt, readable UTC dates with exact original
  timestamps, screenshot summaries and clear report/run links. An empty recent-PR
  state links to the latest nightly report when one exists.
- Report manifests/dashboard files must be regular non-symlink files; invalid
  or missing report inputs, invalid kind/PR number, invalid timestamps, or
  same source/output paths fail with exit `1`.

### `ci-report compare`

Compares current Playwright screenshots against a baseline directory, writes
pixel-diff assets and a comparison HTML report, and emits machine-readable
`results.json` consumed by `ci-report build --results`.

| Flag | Default | Description |
|---|---|---|
| `--current` | `dist/.playwright/screenshots` | Current screenshots directory (`<app>/<device>/<state>.png`). |
| `--baseline` | `""` | Baseline screenshots directory (typically downloaded with `ci-report baseline`). |
| `--output` | `dist/.playwright/visual-diff` | Output directory for diff assets and the HTML comparison report. |
| `--results` | `<output>/results.json` | Machine-readable results JSON path. |
| `--baseline-label` | baseline directory or `none (no baseline found)` | Label recorded for the baseline. |
| `--baseline-projects` | `""` | Optional comma-separated project/app identities with a compatible baseline; other current apps are recorded as `notCompared` rather than new/unchanged/removed. |
| `--baseline-selection` | `""` | Optional baseline selection JSON from `ci-report baseline`; supplies explicit overall/per-project awaiting or unavailable status and reason so un-compared current screenshots are recorded as `notCompared` rather than new. |
| `--expected-coverage` | `""` | Optional expected coverage JSON; incomplete current projects suppress false removed classifications. |

Current screenshots are only classified as `changed`, `new`, `removed`, or
`unchanged` when a compatible baseline comparison actually ran. Project
compatibility is validated from the baseline evidence (or explicit baseline
selection): absent, empty, unrelated and partially available baselines record
missing projects explicitly as `notCompared` entries with status/reason instead
of `new`; an explicit `available` selection without matching project files
fails closed as unavailable/`baseline-files-missing`. A genuine new screenshot
is still reported as `new` only when the same project has a valid compatible
baseline. All-baselines-unavailable runs never present current screenshots as
new. Missing screenshot directories are treated as empty. Invalid PNGs or write
failures exit `1`. Missing or unknown flags exit `2`.

### `ci-report baseline`

Selects and downloads the latest successful baseline screenshot artifact from
GitHub Actions.

| Flag | Default | Description |
|---|---|---|
| `--workflows` | required | Comma-separated workflow file names to inspect. |
| `--destination` | required | Destination directory for baseline screenshots. |
| `--repository` | required | `owner/repo` to query. |
| `--branch` | `main` | Branch to query. |
| `--artifact-name` | `web-screenshots` | Artifact name to download. |
| `--exclude-run-id` | `0` | Run ID to skip (typically the current run). |
| `--max-runs` | `30` | Maximum runs per workflow to inspect. |
| `--source-run-id` | `0` | Source workflow run ID being reported; excludes that run and newer runs from historical baseline selection. |
| `--source-created-at` | `""` | Optional RFC3339 source run creation timestamp; excludes baseline runs created after the source run. |
| `--current` | `""` | Optional current screenshot directory used to derive the compatible per-project comparison scope. |
| `--projects` | `""` | Optional comma-separated project/app identities for compatible per-project baseline selection. |
| `--expected-coverage` | `""` | Optional expected screenshot coverage JSON; historical baselines must match each project's required scenario set exactly. |
| `--token` | env `GH_TOKEN`/`GITHUB_TOKEN` | Optional GitHub token. |
| `--output` | `""` | Optional path to write the selection JSON. |

Missing required flags exit `2`; GitHub API/artifact validation errors exit `1`.
Every `gh run list` query is scoped with `--repo` from `--repository`, so baseline
selection works without a Git checkout. Selected provenance records the run ID,
head commit SHA, run attempt, branch and capture timestamp. Attempt metadata
must match the repository, run ID, attempt number and head SHA and must be a
successfully completed attempt; selections fail closed when metadata is
incomplete, failed, ambiguous, or changes during artifact enumeration (for
example a concurrent rerun). Artifacts are attributed using the half-open
attempt time window (`run_started_at` through the next attempt start), enumerated
with bounded pagination and server-side name filtering where supported, and
downloaded by exact artifact ID. Incomplete or duplicate enumeration is never
treated as proof that an artifact is missing or unique; partial-rerun artifacts
from another attempt, ambiguous duplicate or unattributable artifacts, corrupt
archives, unsafe paths, symlinks and non-regular files are classified as
incompatible and skipped. Genuine GitHub download failures are distinct from
incompatible artifacts and local filesystem failures. Screenshot PNG dimensions
are bounded to `16384` pixels per side and `33554432` pixels total before full
decoding; truncated, corrupt, oversized or non-regular screenshots mark the
artifact incompatible and selection falls back to the next older successful run.
When `--current` or `--projects` is provided, selection is scoped per project:
the latest compatible successful trusted run is chosen independently for each
project, only selected project files are copied, and `projects` records exact
run/attempt/commit/artifact provenance for each project. Mixed selections omit a
single top-level run attribution and use a per-project baseline label. An
unavailable or partial selection remains explicit per project; a genuinely new
project is `awaiting-baseline` rather than an operational failure. Invalid
project identities, expired/corrupt/incompatible artifacts, download failures
and incomplete pagination fall back or fail closed without fabricating a
compatible baseline.
Selection statuses include available, awaiting baseline, and unavailable reasons
(missing, expired, incompatible, download failed, empty, or query failed) with
distinct labels; the reason propagates into manifest metadata and dashboard
visual provenance. A first run with no prior trusted baseline returns
`awaiting-baseline`/`no-prior-baseline`; if `gh` cannot query runs because
`GH_TOKEN`/`GITHUB_TOKEN` is missing or lacks access, the selector returns
`unavailable` with reason `baseline-query-failed` instead of treating the
failure as an empty baseline.

### `ci-report collect`

Fetches exact-attempt GitHub Actions run metadata (`run.json`), jobs,
check runs, artifact metadata, a provenance `context.json`, and any configured
optional evidence artifact mappings into an evidence directory. Attempt
metadata must match repository, run ID, attempt number, head SHA and status;
failed conclusions remain supported for collection reporting. Attempt metadata
is revalidated after artifact enumeration so concurrent reruns fail closed.
Artifact enumeration uses bounded pagination and requires complete `total_count`
coverage with unique artifact IDs; configured artifacts are scoped to the
current attempt window and validated for symlinks, size and destination paths.

| Flag | Default | Description |
|---|---|---|
| `--repository` | `GITHUB_REPOSITORY` | Source repository `owner/repo`. |
| `--run-id` | required | Positive workflow run ID. |
| `--run-attempt` | latest attempt | Positive run attempt to fetch; defaults to the run's latest attempt. |
| `--output-dir` | `evidence` | Evidence output directory. |
| `--config` | `""` | Optional reporting config JSON file (artifact mappings and quality settings). |
| `--event` | `""` | Optional event override, validated against run metadata. |
| `--ref` | `""` | Optional branch override, validated against run metadata. |
| `--head-sha` | `""` | Optional commit SHA override, validated against run metadata. |
| `--base-ref` | `""` | Optional base branch override, validated against run metadata. |
| `--base-sha` | `""` | Optional base SHA override, validated against run metadata. |
| `--pull-request` | `0` | Optional positive PR number override, validated against run metadata. |
| `--run-url` | `""` | Optional run URL override, validated against run metadata. |
| `--conclusion` | `""` | Optional conclusion override, validated against run metadata. |
| `--workflow` | `""` | Optional source workflow name override. |
| `--lane` | `""` | Optional reporting lane label. |
| `--release-tag` | `""` | Optional verified release tag for a released lane. |

Configured artifacts are selected by artifact ID within the exact half-open
attempt time window (`run_started_at` through the next attempt start for
historical replays), never by name across attempts; overlapping/ambiguous
boundaries, incomplete pagination and duplicate artifacts fail closed. Corrupt
archives, unsafe paths, symlinks and non-regular files are classified as
artifact-incompatible, while download and local filesystem failures remain
distinct error classes. Check
runs must be attributed to the source commit, and gate-authoritative checks must
also reference the exact source workflow run and a job verified in the
attempt-scoped jobs evidence; otherwise gate status remains unknown/unavailable
with an attribution diagnostic. When GitHub omits pull request
association metadata for a PR/fork run, `collect` discovers the association via
the commit pull-request and head-branch APIs, failing closed on ambiguity or API
errors. Missing or expired optional artifacts are recorded in
`artifact-status.json` without fabricating evidence. API, provenance, download
and untrusted-artifact validation failures exit non-zero.

### `ci-report dashboard`

Projects the evidence directory into a `dashboard.json` conforming to the
versioned dashboard contract. `reusable-report.yml` invokes this automatically
after `collect`; standalone and advanced users can run it directly. With no
config, it reports run/attempt, provenance, jobs, durations, links and a gate
from the workflow run conclusion; optional adapters add required gates, tests,
coverage, SonarCloud and visual fields. Missing or invalid evidence is reported
as unavailable rather than invented.

| Flag | Default | Description |
|---|---|---|
| `--evidence` | `evidence` | Evidence directory containing `run.json` and optional evidence. |
| `--manifest` | `<evidence>/manifest.json` | Screenshot manifest path used for visual summary counts. |
| `--output` | `dashboard.json` | Output `dashboard.json` path. |
| `--config` | `""` | Optional reporting config JSON file. |
| `--extension` | `""` | Optional JSON object file merged as non-reserved extension fields. |
| `--repository` | `GITHUB_REPOSITORY` | Repository `owner/repo` recorded in the report. |
| `--lane` | `source` | Reporting lane label. |
| `--release-tag` | `""` | Optional verified release tag. |
| `--generated-at` | now | Optional RFC3339 generation timestamp. |

### `ci-report visual`

Derives truthful screenshot capture, baseline and comparison provenance from
selection, coverage, job and command-result evidence, writing generic report
metadata (`--metadata`) and dashboard visual evidence.

| Flag | Default | Description |
|---|---|---|
| `--baseline-selection` | `""` | Baseline selection JSON from `ci-report baseline`. |
| `--expected-coverage` | `""` | Expected screenshot coverage JSON file. |
| `--screenshots` | `""` | Captured screenshot directory. |
| `--context` | `""` | Workflow provenance `context.json`. |
| `--jobs` | `""` | Jobs evidence JSON used to infer capture status when omitted. |
| `--capture-job` | `e2e` | Job name used to infer capture status. |
| `--capture-result` | `""` | Capture command result (for example success/failure/skipped/cancelled). |
| `--compare-result` | `""` | Visual comparison command result (success/failure/skipped). |
| `--scope` | `full` | Visual capture scope: `full` or `affected`. Affected scope treats explicitly expected projects absent from the current capture as not affected while detecting incomplete scenarios within captured projects. |
| `--metadata-output` | `""` | Report provenance metadata JSON output path. |
| `--evidence-output` | `""` | Dashboard visual evidence JSON output path. |

### `ci-report snapshot`

Discovers the latest trusted successful caller-workflow snapshot artifact for
nightly retention. It uses bounded workflow-run lookback, exact attempt and
commit validation, same-repository non-PR provenance, verified publication-job
attempt windows, exact artifact-to-run/commit binding and bounded complete
artifact/job pagination. Ambiguous, untrusted, incomplete, unverifiable or
API-failing evidence fails closed; expired snapshots return a `none` selection
with reason `expired-snapshot` rather than falling back silently. `--run-id`
resolves an explicit trusted run reference with the same validation, and
`--verify-selection` revalidates a previously discovered selection immediately
before download, failing closed if any run/attempt/commit/artifact/job
provenance changed.

| Flag | Default | Description |
|---|---|---|
| `--repository` | required | GitHub repository `owner/repo`. |
| `--current-run-id` | required | Current report workflow run ID to exclude. |
| `--run-id` | `0` | Optional explicit trusted run ID to resolve instead of bounded discovery. |
| `--artifact-name` | required | Trusted snapshot artifact name. |
| `--workflow-path` | required | Caller workflow path (`.github/workflows/...`). |
| `--branch` | `main` | Trusted branch. |
| `--publication-job` | `report` | Verified publication job name (exact or reusable-workflow job suffix). |
| `--max-pages` | `5` | Maximum 50-run workflow pages to inspect (bounded at 10). |
| `--verify-selection` | `""` | Revalidate an exact previously discovered selection JSON before download. |
| `--output` | `""` | Optional path for selection JSON; otherwise prints JSON. |

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | Validation, file I/O, report contract, compatibility, or GitHub query failure |
| `2` | Missing/unknown command or required flag parsing failure |

## Report artifacts

A report directory produced by `ci-report build` contains:

- `index.html` and hashed viewer assets (when `--app-dir` is supplied)
- `version.json` when the viewer came from a packaged release asset
- `manifest.json` — generic screenshot/visual report contract. Entries whose
  project had no compatible baseline use `status: "not-compared"` with explicit
  `comparisonStatus`/`comparisonReason` and current-only images; aggregate
  counts include `summary.notCompared` separately from unchanged/new.
- `images/current|previous|diff/...` — copied image assets

The generic reusable workflow adds `dashboard.json` generated by
`ci-report dashboard`; advanced consumers may supply their own conforming
`dashboard.json`. `meta.json` is added during `ci-report assemble`.
