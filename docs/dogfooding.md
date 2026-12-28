# Dogfooding ci-reporting

This repository is its own consumer of `ci-reporting`. Repository-specific
data collection and hosting live in this repository's scripts, workflows and
`cmd/ci-dogfood`; the generic `ci-report` CLI, report viewer and reusable
publishing workflow only consume the public contracts documented in
[`docs/workflows.md`](workflows.md) and [`web/README.md`](../web/README.md).

## CI evidence

The authoritative `ci` workflow emits machine-readable evidence alongside the
existing required checks. The `ci-success` gate and its required jobs are
unchanged.

| Artifact | Produced by | Contents | Retention |
|---|---|---|---|
| `go-coverage` | `build` | `coverage.out` | 14 days |
| `go-test-results` | `build` | `go-test.json` (`go test -json`) | 14 days |
| `web-coverage` | `web` | `coverage-web.info` (LCOV) | 14 days |
| `web-test-results` | `web` | `unit-test-results.json` (Vitest JSON reporter) | 14 days |
| `e2e-results` | `e2e` | `e2e-results.json` (Playwright JSON reporter) | 14 days |
| `viewer-screenshots` | `e2e` | deterministic production viewer screenshots (baseline source) | 30 days |
| `dogfood-config` | `build` | `.github/ci-report/expected-coverage.json` | 14 days |
| `report-config` | `build` | rich generic reporting configuration (`internal/dogfood/config.json`) | 14 days |
| `candidate-tools` | `build` | candidate `ci-report` CLI built from the tested commit | 14 days |
| `candidate-viewer` | `web` | candidate production viewer built from the tested commit | 14 days |

Evidence upload steps use `if: always()` so failed or partially completed runs
keep whatever evidence was produced. When an artifact is missing, the report
records that evidence as unavailable instead of inferring success or zero
counts.

## Dashboard producer

`cmd/ci-dogfood dashboard` projects an evidence directory into
`dashboard.json` conforming to the public dashboard contract. It reads:

- `run.json`, `jobs.json`, `artifacts.json` and `checks.json` from the GitHub
  Actions API (run/attempt ID, event, commit/PR, job durations and required gate
  outcomes).
- `context.json` for base-ref/base-SHA and lane provenance when available.
- `go-test.json`, `web-test.json`, `e2e-results.json` for test totals.
- `coverage.out` and `lcov.info` for coverage groups.
- `sonar-gate.json`, `sonar-analyses.json` and (for PRs)
  `sonar-pull-requests.json` from the public SonarCloud API for quality-gate
  and analysis provenance. Sonar evidence is only accepted when the source
  run's `sonar` job succeeded and the PR/analysis revision matches the source
  commit; skipped/failed jobs or mismatched revisions are reported as
  unavailable instead of borrowing another commit's result.
- `manifest.json` and optional `visual-evidence.json` for visual evidence.

Retries are represented by the source run attempt and current-attempt job
records. Failed, skipped, cancelled and missing evidence is reported as such;
Nx is explicitly marked `not-applicable` with null metrics because this
repository does not use Nx.

## Viewer screenshots and visual reporting

The `e2e` job renders the production viewer with deterministic fixture data and
captures the report viewer itself on desktop (`desktop-1280`) and mobile
(`mobile-390`) viewports in light and dark themes. States cover the dashboard
overview, screenshot coverage matrix and comparison viewer. Captures use a
fixed locale/timezone, device scale factor 1, reduced motion, disabled
animations/transitions and the committed expected matrix in
`.github/ci-report/expected-coverage.json`.

Do not commit baseline screenshots. The consumer workflow selects a baseline
from the latest successful trusted `main` run of `ci.yml` using
`ci-report baseline --artifact-name viewer-screenshots --branch main
--exclude-run-id <current run>`, then compares with `ci-report compare` and
passes the resulting metadata, results and diff assets to `ci-report build`.
Missing, expired, failed or empty baseline artifacts are recorded honestly as
awaiting/unavailable rather than silently falling back to source or a fake
baseline. The server-side view of the viewer remains the production build.

`ci-report baseline` invokes the GitHub CLI (`gh`) to list completed runs and
artifacts. Workflow steps that run baseline selection must receive
`GH_TOKEN: ${{ github.token }}` (jobs already need `actions: read`), and local
runs need an authenticated `gh` or `GH_TOKEN`/`GITHUB_TOKEN`. Without working
auth/API access the selector returns `unavailable` with reason
`baseline-query-failed`; that is a query failure, not a first run. A genuine
first run with no prior trusted `main` baseline returns `awaiting-baseline`
with reason `no-prior-baseline`. Baseline selection is excluded from comparing
the current run against itself via `--exclude-run-id`.

To capture locally:

```sh
cd e2e
pnpm install --frozen-lockfile
pnpm exec playwright install chromium
pnpm test
# screenshots are written to ../dist/.playwright/screenshots
```

## Source and released consumer lanes

Two isolated downstream workflows consume the authoritative `ci` run without
changing `ci-success`, the release workflow or release eligibility:

### Source lane (`dogfood-report.yml`)

- Triggered by `workflow_run` for `ci` completion (all conclusions) and by
  `workflow_dispatch` for an explicit run ID.
- Resolves run ID, attempt, event, commit, PR and base context, then downloads
  existing CI evidence/artifacts from that run via `scripts/fetch-ci-artifacts.sh`.
  Failed/skipped jobs and missing artifacts are recorded honestly rather than
  blocking report generation.
- Uses the candidate CLI (`candidate-tools` artifact) and candidate production
  viewer (`candidate-viewer` artifact) built by CI from the same tested commit.
- Selects a trusted `main` screenshot baseline with `ci-report baseline`,
  compares with the candidate CLI, builds visual metadata with `ci-dogfood`,
  builds the report with `ci-report build`, generates `dashboard.json` with
  `ci-dogfood dashboard --lane source`, and assembles the site with the
  candidate CLI.
- PR reports are artifact-only (`ci-report-source-pr-<n>` /
  `ci-report-source-site-pr-<n>`, 7-day retention) with read-only permissions,
  no secrets and no Pages credentials. Main reports are uploaded as
  `ci-report-source-report` / `ci-report-source-site` (14-day retention) for
  trusted publishing; `dashboard.json` is also uploaded separately.
- Appends a concise Actions summary with source run, attempt, commit, visual
  evidence state, artifact names and run artifact links.

### Released lane (`dogfood-released.yml`)

- Runs only for successful trusted `main` CI runs (manual dispatch is also
  restricted to `main`).
- Pins one exact release tag in `CI_REPORT_VERSION` (`v0.1.0`) and uses that
  same exact tag for the checksum-verified CLI, viewer and reusable publishing
  workflow reference. There is no fallback to candidate source, floating latest
  or partial assets.
- Verifies release availability through the GitHub API, failing closed into an
  explicit blocked summary when the release is missing, draft, published but
  incomplete or otherwise unusable. Release recovery (#55) is therefore never
  bypassed silently.
- Downloads the four release assets, verifies SHA-256 checksums and archive
  contents/versions with `scripts/verify-release-assets.sh`, extracts the
  released CLI/viewer, builds the report with those exact released assets and
  assembles the site via
  `reusable-publish.yml@v0.1.0` / `ci_report_version: v0.1.0`.
- Uploads clearly distinguishable artifacts
  (`ci-report-released-<tag>-report` and `ci-report-released-<tag>-site`) and
  never deploys to Pages. It is isolated from source report failures, release
  automation and release writes.

### Minimal lane (`dogfood-minimal.yml`)

`dogfood-minimal.yml` is the zero-script consumer proof for the public
`reusable-report.yml` interface. It runs on every completed `ci` workflow run
(including failed and cancelled runs) and via manual `workflow_dispatch` with an
explicit run ID/attempt. Its only job grants read permissions and calls the
same-revision local reusable workflow:

```yaml
report-minimal:
  permissions:
    contents: read
    actions: read
    checks: read
  uses: ./.github/workflows/reusable-report.yml
  with:
    pre_release_tooling_run_id: auto
```

It has no checkout, scripts, dogfood helpers, custom evidence artifacts,
dashboard JSON or manual run resolution. Basic mode uses the generic run,
attempt, jobs, durations, links and run-conclusion gate evidence; it does not
enable test/coverage/Sonar/screenshot adapters. Because `reusable-report.yml`
is not yet present in a published release, this lane uses same-revision local
workflow orchestration and explicitly trusted pre-release candidate tooling
resolved from the latest successful trusted-branch `push` CI run (validated
same-repository, non-fork provenance). It never executes candidate binaries
from PR or fork source runs, so PR/fork reports remain safe. That is pre-release
validation only and is clearly distinct from a real pinned-release consumer smoke test; it does not claim a released workflow was tested. Its report and
site artifacts use the default `ci-report-report` and `ci-report-site` names
with bounded retention.

### Rich opt-in lane (`dogfood-rich.yml`)

`dogfood-rich.yml` is a manual-dispatch-only lane that exercises progressive
enhancements through the public reusable workflow and a source-run config
artifact (`report-config`). It resolves pre-release candidate tooling from the
latest trusted-branch CI run, never from the source PR run. The config enables the existing Go/Vitest/
Playwright test adapters, Go/LCOV coverage adapters, SonarCloud evidence,
viewer screenshot artifact and baseline selection/comparison, plus the standard
dashboard links/extension behavior. It uses custom artifact names
`ci-report-rich-report` and `ci-report-rich-site`. It is never triggered
automatically, so existing source/released lanes and CI execution cost remain
unchanged.

### Post-release live validation requirement

The minimal lane validates basic mode offline and on real source evidence via
local workflow orchestration and candidate tooling. A live pinned-release
consumer smoke test for `reusable-report.yml` is a post-release validation
requirement that needs a subsequent human-merged release publishing the
workflow and matching CLI/viewer assets; `v0.2.0` predates the workflow and
`v0.3.0` is the next exact target tag. Once that release exists, update a live
consumer lane to reference `reusable-report.yml@<exact-tag>` with no
`pre_release_tooling_run_id` and verify the derived exact tag from `refs/tags/`,
checksum-verified assets, generated report and native artifact outputs. Do not
treat the pre-release candidate lane as released consumer evidence.

## Trusted GitHub Pages publishing

The repository owns its Pages deployment job (`publish-pages` in
`dogfood-report.yml`) separately from the reusable `reusable-publish.yml`
assembly workflow. The reusable workflow still has no deployment inputs or
hosting permissions.

### Repository setup (owner-visible settings)

Confirmed before publication (the workflow does not mutate repository settings):

- Repository visibility is public and Pages is enabled with **Source: GitHub
  Actions** (`build_type: workflow`), public visibility and HTTPS enforced.
- The `github-pages` environment exists with an allowed-branch policy; the
  owner must allow deployments from `main` (and approve/allow the environment
  if protection rules require it).
- No additional services, paid infrastructure, deployment secrets or custom
  domains are required.

Expected public locations once the workflow runs on `main`:
`https://peterjokumsen.github.io/ci-reporting/` (root snapshot index) and
`https://peterjokumsen.github.io/ci-reporting/nightly/` (latest trusted report).
The workflow appends these actual URLs to the trusted Pages CI summary after a
successful deployment; live deployment is a post-merge owner-visible action and
is not assumed to have happened merely because the workflow exists.

### Publication rules and provenance

- `publish-pages` runs only when the source CI run is a trusted `main` run with
  conclusion `success`, the candidate source report was built, and the trigger
  is not a PR (manual dispatch is restricted to `main`). A failed or cancelled
  main CI run still produces artifact-only source reports and never deploys.
- The job has explicit `pages: write` and `id-token: write` permissions plus
  `environment: github-pages`; other source/PR jobs remain read-only without
  deployment credentials or secrets.
- `concurrency: { group: ci-report-pages-publish, cancel-in-progress: false }`
  serializes snapshot restore, assembly, snapshot upload and Pages deployment so
  concurrent runs cannot lose updates.
- The published path is the existing supported `kind: nightly`. Provenance is
  explicit in the dashboard and CI summary: the snapshot comes from the trusted
  `main` CI push run (a scheduled trigger resolves the latest successful `main`
  CI run rather than rerunning full CI), and the report trigger event is
  recorded separately. It is not a PR or fork report.
- PR reports (`ci-report-source-pr-<n>` and its assembled artifact-only site)
  are never restored into the Pages snapshot and have no deployment job. The
  Pages job rejects any restored or assembled snapshot that contains a `pr/`
  directory or symbolic links.
- The trusted Pages job never checks out an event/PR ref; it uses the default
  branch tooling checkout and downloads the candidate CLI artifact produced by
  the trusted CI run for assembly.
- The durable `ci-report-pages-snapshot` artifact is uploaded only by the
  trusted Pages job with explicit 14-day retention. Restore resolves only
  successful `main` runs of `dogfood-report.yml` on `push`, `schedule` or
  `workflow_dispatch` (bounded to recent pages), ignores the current run and PR
  runs, skips expired artifacts and searches recent history for a non-expired
  trusted snapshot. Missing or expired snapshots assemble from an empty site
  snapshot cleanly. Any API failure, unexpected snapshot shape or deployment
  error fails closed rather than silently overwriting or restoring untrusted
  data.

### Bounded retention summary

| Artifact | Retention | Notes |
|---|---|---|
| CI evidence (`go-*`, `web-*`, `e2e-results`, `dogfood-config`, candidate tools/viewer) | 14 days | `viewer-screenshots` 30 days for baselines |
| PR source report/site/dashboard artifacts | 7 days | artifact-only |
| Main source report/site/dashboard artifacts | 14 days | source lane |
| `ci-report-pages-snapshot` | 14 days | trusted Pages job only |
| Released report artifact | 14 days | released lane; artifact-only |
| Released site artifact from pinned `reusable-publish.yml@v0.1.0` | GitHub default retention | pinned generic workflow upload (no Pages deployment) |
| Published site snapshots | current `nightly/` replaced; `max_prs: 5` in assembly | PR reports not hosted on Pages |

### Failure handling and rollback

- Failed/missing upstream CI jobs produce a truthful dashboard/report artifact
  where feasible; missing/cancelled evidence is reported as incomplete and
  never fabricated as success or zero counts.
- Baseline missing/expired/failed states are reported honestly and do not cause
  a silent fallback to source or an old untrusted run.
- If the previous Pages snapshot is expired or missing, a fresh `nightly/`
  snapshot is assembled and deployed without restoring anything.
- To redeploy an earlier trusted source run from `main` (within CI/artifact
  retention), manually dispatch `dogfood-report.yml` from `main` with that
  `run_id`, e.g.
  `gh workflow run dogfood-report.yml --ref main -f run_id=<run-id>`. The job
  revalidates trusted provenance, rebuilds the report from that run's available
  artifacts and restores the latest trusted Pages snapshot before deploying.
- Rollback beyond retained snapshots/artifacts requires re-running trusted CI
  for the desired commit; PR-controlled snapshots are never accepted as a
  rollback source.

### Version upgrades

- Source lane: candidate CLI/viewer always come from the tested commit's CI
  artifacts; no release pin is involved and release recovery cannot block it.
- Released lane: update `CI_REPORT_VERSION`, the
  `reusable-publish.yml@<tag>` reference and `ci_report_version` together in
  `dogfood-released.yml`, then run the workflow contract tests. Never use
  `latest`; a missing/draft/incomplete release is reported as blocked.
- Minimal/rich lanes: `reusable-report.yml` derives its exact release version
  from the pinned workflow reference when released, so consumers do not repeat
  the version in caller inputs; an explicit `ci_report_version` must match the
  workflow tag. `dogfood-minimal.yml` and `dogfood-rich.yml` are local
  pre-release validation lanes until replaced with an exact pinned release
  reference after a release containing the workflow is published. Never use a
  floating branch or `latest` reference in consumer examples.
- Generic workflow/CLI compatibility rules remain in
  [`docs/release.md`](release.md).

Local reproduction (requires a directory containing the evidence files):

```sh
go run ./cmd/ci-dogfood dashboard \
  --evidence dist/dogfood/evidence \
  --repository peterjokumsen/ci-reporting \
  --output dist/dogfood/dashboard.json
```

Full local report flow (using evidence/artifacts fetched by
`scripts/fetch-ci-artifacts.sh` and screenshots from the E2E run):

```sh
go build -o dist/tools/ci-dogfood ./cmd/ci-dogfood
go build -o dist/candidate/ci-report ./cmd/ci-report
bash scripts/write-dogfood-context.sh evidence/context.json peterjokumsen/ci-reporting
dist/candidate/ci-report baseline --workflows ci.yml --repository peterjokumsen/ci-reporting \
  --branch main --artifact-name viewer-screenshots --destination evidence/baseline-screenshots \
  --exclude-run-id 0 --output evidence/baseline.json
dist/candidate/ci-report compare --current evidence/viewer-screenshots \
  --baseline evidence/baseline-screenshots --output evidence/visual-diff \
  --results evidence/visual-results.json --baseline-label "local baseline"
dist/tools/ci-dogfood visual --baseline-selection evidence/baseline.json \
  --expected-coverage evidence/expected-coverage.json --screenshots evidence/viewer-screenshots \
  --context evidence/context.json --jobs evidence/jobs.json --capture-result success \
  --compare-result success --metadata-output evidence/visual-metadata.json \
  --evidence-output evidence/visual-evidence.json
dist/candidate/ci-report build --current evidence/viewer-screenshots \
  --app-dir evidence/candidate-viewer --expected-coverage evidence/expected-coverage.json \
  --metadata evidence/visual-metadata.json --results evidence/visual-results.json \
  --diff-dir evidence/visual-diff --output dist/report
dist/tools/ci-dogfood dashboard --evidence evidence --manifest dist/report/manifest.json \
  --output dist/report/dashboard.json --repository peterjokumsen/ci-reporting --lane source
dist/candidate/ci-report assemble --report dist/report --output dist/site --kind nightly
```

## Security and cost

- PR runs are read-only, artifact-only and have no deployment secrets or write
  credentials. No workflow uses `pull_request_target` to execute PR code.
- Reported data is an allowlisted structured projection (counts, statuses,
  timings, public run/report links), not raw logs or credentials. Screenshots
  show the deterministic public viewer fixture, not private application data.
- Trusted tooling is checked out from the default branch; the source report job
  does not check out or execute the PR source tree. Candidate CLI/viewer
  artifacts are produced by the authoritative CI run and executed only in the
  read-only report job; the Pages job runs only for trusted `main`/scheduled
  successful reports from a trusted resolved `main` commit.
- Pages hosting and GitHub Actions standard runners are existing free-tier
  GitHub capabilities; no paid infrastructure, additional cloud service or
  deployment secrets are introduced. Downstream report workflows reuse existing
  CI evidence instead of rerunning full CI, and are non-blocking for
  `ci-success` and release eligibility.
