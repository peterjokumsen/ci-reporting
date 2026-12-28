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
| `viewer-screenshots` | `e2e` | deterministic production viewer screenshots | 30 days |
| `dogfood-config` | `build` | `.github/ci-report/expected-coverage.json` | 14 days |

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

Local reproduction (requires a directory containing the evidence files):

```sh
go run ./cmd/ci-dogfood dashboard \
  --evidence dist/dogfood/evidence \
  --repository peterjokumsen/ci-reporting \
  --output dist/dogfood/dashboard.json
```
