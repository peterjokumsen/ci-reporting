# Dogfooding ci-reporting

This repository is its own consumer. Repository-specific collection, reporting
and hosting live in its scripts, workflows and `cmd/ci-dogfood`; the generic
`ci-report` CLI, viewer and reusable workflows consume only the public contracts
documented in [workflows.md](workflows.md) and [web/README.md](../web/README.md).

## CI evidence

The authoritative `ci` workflow separates compilation (`build`, `web`) from
unit tests (`go-test`, `web-test`) so both pairs run concurrently. Ordinary Go
tests stay fast using native `go test`; full cross-platform release rehearsals
live behind the `release_validation` build tag in the `release-validation` job.
That job runs them only when
`scripts/detect-release-validation.sh` detects release-relevant changes
(including shared Go/script/web/workflow dependencies), fails closed on
detection errors, and `publish-release.yml` runs the same validation before
packaging. SonarCloud consumes only the two unit-test coverage artifacts, and
`ci-success` requires success of every mandatory job. Evidence is produced
alongside the required `ci-success` gate; this does not change consumer
contracts.

| Artifact | Produced by | Contents | Retention |
|---|---|---|---|
| `go-coverage` | `go-test` | `coverage.out` | 14 days |
| `go-test-results` | `go-test` | `go-test.json` (`go test -json`) | 14 days |
| `web-coverage` | `web-test` | `coverage-web.info` (LCOV) | 14 days |
| `web-test-results` | `web-test` | `unit-test-results.json` (Vitest JSON) | 14 days |
| `e2e-results` | `e2e` | `e2e-results.json` (Playwright JSON) | 14 days |
| `viewer-screenshots` | `e2e` | deterministic production viewer screenshots (baseline source) | 30 days |
| `dogfood-config` | `build` | `.github/ci-report/expected-coverage.json` | 14 days |
| `report-config` | `build` | generic reporting configuration (`internal/dogfood/config.json`) | 14 days |
| `candidate-tools` | `build` | candidate `ci-report` CLI from the tested commit | 14 days |
| `candidate-viewer` | `web` | candidate production viewer from the tested commit | 14 days |

Evidence uploads use `if: always()` so failed or partial runs retain available
evidence; missing evidence is reported as unavailable rather than inferred.

`scripts/fetch-ci-artifacts.sh` and trusted publication download inputs bind
each selected artifact to the requested source run, its successful producer job
and attempt window (for example `build` produces `candidate-tools`,
`candidate-viewer` comes from `web`, and `go-*`/`web-*`/`e2e-*` come from their
matching jobs), and the immutable numeric artifact ID. Ambiguous duplicate,
expired, missing, malformed or mismatched provenance fails closed; legitimate
partial-rerun reuse of an older artifact is accepted only when its older
producer job succeeded with valid attempt/timestamp provenance and no newer
producer attempt superseded it. Bounded metadata retries handle delayed
artifact visibility without reintroducing name-only selection, and
`evidence/artifact-provenance.json` records the verified IDs, run, attempts and
producer job windows. Trusted Pages publication downloads the verified
`candidate-tools` and source-report artifacts by immutable IDs from the same
source/current workflow run.

## Dashboard producer

`cmd/ci-dogfood dashboard` projects an evidence directory into `dashboard.json`
conforming to the public contract. It reads GitHub Actions API evidence
(`run.json`, `jobs.json`, `artifacts.json`, `checks.json`, `context.json`), test
results (`go-test.json`, `web-test.json`, `e2e-results.json`), coverage
(`coverage.out`, `lcov.info`), SonarCloud evidence (`sonar-gate.json`,
`sonar-analyses.json`, and `sonar-pull-requests.json` for PRs), plus
`manifest.json` and optional `visual-evidence.json`. Sonar evidence is accepted
only when the source `sonar` job succeeded and the PR/analysis revision matches
the source commit; skipped/failed jobs or mismatched revisions are recorded as
unavailable. Retries use the source run attempt. Nx is explicitly
`not-applicable` with null metrics because this repository does not use Nx.

## Viewer screenshots and visual reporting

The `e2e` job renders the production viewer with deterministic fixture data and
captures desktop (`desktop-1280`) and mobile (`mobile-390`) viewports in light
and dark themes for the dashboard overview, coverage matrix and comparison
viewer. It also verifies responsive desktop/mobile gallery and Changes layouts,
comparison viewer behaviours, loading/error states, section deep links/history,
capability-aware sections, metadata readability and shared theme persistence.
Captures use fixed locale/timezone, scale factor 1, reduced motion and disabled
animations/transitions against `.github/ci-report/expected-coverage.json`. The
UX behaviors covered here are included in published `v0.5.0`/`v0.6.0`/`v0.7.0`
viewer assets; the published `v0.3.0` viewer predates them. See
[`e2e/README.md`](../e2e/README.md), [`web/README.md`](../web/README.md) and
[UX/UI evidence](ux-evidence/README.md).

Baseline screenshots are not committed. The consumer workflow selects a
baseline from the latest successful trusted `main` `ci.yml` run with
`ci-report baseline --artifact-name viewer-screenshots --branch main
--exclude-run-id <current-run>`, passing the verified source run ID and
creation timestamp, configured expected coverage, and compatible per-project
scope. Comparison receives expected coverage and derives `--baseline-projects`
only from validated compatible baseline projects so mixed availability does not
fabricate new/removed classifications and incomplete current captures suppress
false removals. Metadata/results/diff assets are passed to `ci-report build`.
Missing, expired, incompatible, failed or empty baselines are recorded honestly
with distinct labels/reasons propagated to manifest metadata and the dashboard;
the server-side view remains the production build. Missing or malformed source
provenance fails the workflow before baseline selection.

`ci-report baseline` invokes `gh`. Workflows must provide `GH_TOKEN` (jobs need
`actions: read`); local runs need authenticated `gh` or
`GH_TOKEN`/`GITHUB_TOKEN`. Without auth/API access it returns `unavailable` with
reason `baseline-query-failed`, not a first-run `awaiting-baseline`; a genuine
first run returns `awaiting-baseline`/`no-prior-baseline`. `--exclude-run-id`
prevents self-comparison. Source-mode and released-mode dogfood steps probe CLI
help capabilities before using newer baseline/comparison/visual flags: a CLI
that supports a safeguard always receives it, while pinned older published CLIs
stay compatible through an explicit warning and legacy-compatible invocation.

```sh
cd e2e
pnpm install --frozen-lockfile
pnpm exec playwright install chromium
pnpm test
# screenshots are written to ../dist/.playwright/screenshots
```

## Consumer lanes

Downstream workflows consume `ci` runs without changing `ci-success`, release
eligibility or release automation. All internal lanes live in the single
`dogfood.yml` workflow with conditional jobs and job-scoped permissions.

### Trigger and lane execution matrix

| Trigger / dispatch input | Jobs that execute | Intentionally skipped |
|---|---|---|
| `workflow_run` (`ci` completed, PR/fork or failed run) | `resolve`, `source-report`, `report-minimal` | `publish-pages`, `deploy-pages`, `prepare`, released jobs and `released-summary`, `report-rich` |
| `workflow_run` (`ci` push to `main` success) | `resolve`, `source-report`, `publish-pages` and `deploy-pages` (when trusted source report built), `prepare`, released jobs when release available, `released-summary`, `report-minimal` | `report-rich` |
| `schedule` (03:23 UTC) | `resolve`, `source-report`, `publish-pages`, `deploy-pages` (trusted `main` push run) | `prepare`, released jobs and `released-summary`, `report-minimal`, `report-rich` |
| `workflow_dispatch` `lane=source` (default) | `resolve`, `source-report`, `publish-pages`, `deploy-pages` only when invoked from `main` with a trusted successful `main` push run | released jobs and `released-summary`, `report-minimal`, `report-rich` |
| `workflow_dispatch` `lane=released` from `main` | `resolve`, `prepare`, released jobs when release available, `released-summary` | `source-report`, `publish-pages`, `deploy-pages`, `report-minimal`, `report-rich` |
| `workflow_dispatch` `lane=released` from non-`main` | none | all jobs |
| `workflow_dispatch` `lane=minimal` | `report-minimal` | all source, released, publishing and rich jobs |
| `workflow_dispatch` `lane=rich` | `report-rich` | all source, released, publishing and minimal jobs |

Intentionally inapplicable released lanes (`prepare` skipped) do not run
`released-summary` and are never labelled as blocked. When `prepare` runs,
`released-summary` reports a blocked release only if preparation failed or the
pinned release is unavailable.

### Source lane (`dogfood.yml`)

- Runs on `workflow_run` completion of `ci` (all conclusions), the daily
  schedule, and manual `workflow_dispatch` with `lane=source` (default) and an
  explicit run ID.
- Resolves run/attempt/event/commit/PR/base context and downloads existing CI
  artifacts through `scripts/fetch-ci-artifacts.sh`; missing/failed evidence is
  recorded honestly.
- Uses candidate CLI (`candidate-tools`) and production viewer
  (`candidate-viewer`) built by CI from the tested commit, selects a trusted
  `main` baseline with `ci-report baseline`, compares with `ci-report compare`,
  builds visual metadata with `ci-dogfood visual`, builds the report with
  `ci-report build`, generates `dashboard.json` with
  `ci-dogfood dashboard --lane source`, and assembles the site with the
  candidate CLI.
- PR reports are artifact-only (`ci-report-source-pr-<n>` / site plus dashboard
  artifacts, 7-day retention, read-only permissions, no secrets/Pages
  credentials). Main reports upload `ci-report-source-report` /
  `ci-report-source-site` (14-day retention) and `dashboard.json` for trusted
  publishing.
- Appends an Actions summary with source run, attempt, commit, visual state,
  artifact names and links.

### Released lane (`dogfood.yml`)

- Runs only for successful trusted `main` CI push runs or manual
  `workflow_dispatch` from `main` with `lane=released`; other triggers skip the
  released jobs and their summary entirely (no false blocked status).
- Pins `CI_REPORT_VERSION` (`v0.7.0`) and uses the same exact tag for verified
  CLI/viewer assets and `reusable-publish.yml@v0.7.0` /
  `ci_report_version: v0.7.0`. There is no fallback to candidate source,
  floating latest or partial assets.
- Reuses the shared `resolve` source context instead of resolving the source
  run twice, then checks release availability and fails closed into an explicit
  blocked summary if preparation failed or the release is missing, draft,
  incomplete or unusable; release recovery is never bypassed silently.
- Verifies assets with `scripts/verify-release-assets.sh`, builds the report
  with released tools using `scripts/fetch-ci-artifacts.sh` and dogfood helpers,
  and assembles via `reusable-publish.yml@v0.7.0`.
- Uploads `ci-report-released-<tag>-report` and `...-site` (14-day report
  retention; publish workflow uses its default artifact retention) and never
  deploys to Pages. It is isolated from source report failures, release
  automation and writes.

### Minimal lane (`dogfood.yml`)

The `report-minimal` job in `dogfood.yml` is the zero-script proof for the public
`reusable-report.yml` interface. It runs on every completed `ci` run and via
manual `workflow_dispatch` with `lane=minimal` and explicit run ID/attempt
(never on schedule or other manual lanes), calling the same-revision local
workflow with no checkout, scripts, dogfood helpers, custom evidence, dashboard
JSON or manual run resolution:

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

Basic mode uses run/attempt/job/duration/link/run-conclusion gate evidence
without test/coverage/Sonar/screenshot adapters. The checked-in lane currently
uses same-revision orchestration and explicitly trusted pre-release candidate
tooling resolved from the latest successful trusted-branch `push` CI run
(same-repository, non-fork provenance); it never executes candidate binaries
from PR/fork runs. This is pre-release candidate tooling validation, distinct
from a pinned-release consumer smoke test. It uses default
`ci-report-report`/`ci-report-site` artifact names with bounded retention and is
non-blocking for `ci-success` and release eligibility.

### Rich opt-in lane (`dogfood.yml`)

The `report-rich` job in `dogfood.yml` is manual-dispatch only (`lane=rich`) and exercises progressive features
through `reusable-report.yml` and source-run `report-config` artifact. It
resolves trusted pre-release candidate tooling from the latest trusted-branch CI
run, never from the source PR run, and enables Go/Vitest/Playwright adapters,
Go/LCOV coverage, SonarCloud evidence, viewer screenshot baseline/comparison and
standard links/extensions. It uses `ci-report-rich-report` and
`ci-report-rich-site`; it is never triggered automatically, preserving existing
lanes and cost.

### Post-release live validation requirement

Verified published stable releases through `v0.7.0` have matching
downloaded/checksum/version-verified CLI/viewer assets (`v0.4.0`–`v0.7.0`;
historical `v0.7.0` and `v0.8.0` releases also published standalone
`sonar-local` assets, which were removed for future releases in #176).
`v0.3.0` introduced `reusable-report.yml` and a historical pinned-release
consumer run verified that path; `v0.4.0`, `v0.4.1`, `v0.5.0`, `v0.6.0` and
`v0.7.0` were subsequently published. `v0.1.0`/`v0.2.0` predate the reusable
report workflow. The released dogfood lane is now pinned to exact verified
`v0.7.0` for `CI_REPORT_VERSION`, released CLI/viewer assets and
`reusable-publish.yml@v0.7.0` / `ci_report_version: v0.7.0`; the checked-in pin
is ready, and live released-lane execution occurs after the pin change is
merged and runs on trusted `main` (owner-gated merge; no authorization claimed
here). No v1 RC has been published yet. The checked-in minimal/rich lanes
remain pre-release candidate lanes until switched to an exact published tag;
that switch and verification is the post-release live validation requirement
for future releases. When validating a pinned upgrade, use the exact tag with
no `pre_release_tooling_run_id`, verify derived tag, checksums and native
artifact outputs, and do not treat pre-release candidate runs as released
consumer evidence. Never present an unpublished release as consumable.

## Per-project visual retention (source dogfooding)

The source lane uses compatible per-project baseline selection (`--current
evidence/viewer-screenshots` when supported), verified source-run cutoffs,
expected-coverage baseline/comparison validation, validated compatible
baseline-project comparison scopes and trusted nightly snapshot publishing with
per-project retention (`--retain-visual --max-retained-projects 50
--max-retained-age-days 30`). The released lane applies the same argument and
capability handling to the pinned published CLI so older releases remain
compatible with explicit warnings while supporting versions retain every
safeguard. On each trusted nightly publication:

- The latest dashboard/run provenance always reflects the latest trusted source
  run, even when that run skipped E2E and uploaded no screenshots.
- Previously valid per-project screenshot evidence, current/previous/diff
  assets, original run/attempt/commit, baseline artifact/run provenance and
  comparison status remain intact and are labeled as retained/stale separately
  from the current run's `not-run`/`not-affected`/failed/partial/unknown capture
  status.
- Expired snapshots (`expired-snapshot`) surface `retention.status=unavailable`
  instead of silently restoring unverified data; corrupt state/checksums/path
  collisions fail closed for retained evidence. Re-run the report with an
  explicit valid snapshot run/artifact to recover.
- PR source artifacts remain artifact-only and never read or write trusted
  snapshot state. Publication-capable trusted `main` runs share the
  workflow-level `ci-report-pages-publish` concurrency group across snapshot
  restore, assembly, upload and deployment, while PR/failed/non-publication runs
  stay on isolated per-run groups so pending PR reports are not blocked.
  `publish-pages` revalidates the latest trusted `main` source run before
  restore/assembly/upload, and both publish and deploy write explicit
  `skip_publication=true` diagnostics instead of publishing delayed older runs
  or lower attempts.
- The released lane remains pinned to its exact published release tag
  (`v0.7.0`); no floating fallback is used.
- Cost bounds remain R0: no new jobs/services/secrets/CI reruns; bounded
  snapshot discovery (≤5 pages × 50 report runs), existing baseline lookback
  (30 runs/workflow, ≤256 MiB artifact downloads), one latest snapshot per
  project, default ≤50 projects/30 days, metadata state ≤16 MiB, with retained
  assets copied only when needed. See
  [workflows.md](workflows.md#trusted-snapshot-retention-recovery-and-cost-bounds).

## Trusted GitHub Pages publishing

`publish-pages` (assembly/upload) and `deploy-pages` (deployment) live in
`dogfood.yml` as separate privileged jobs from reusable workflow assembly. The
publish job emits the actual uploaded Pages artifact ID and attempt-specific
name; the deploy job verifies that exact identity through the GitHub API with a
bounded visibility wait (default 12 attempts × 5 seconds, 60 attempts max),
falling back in a bounded attempt window only to the latest successful
`publish-pages` job inside the current workflow run. This supports deploy-only
retries after a failed deployment and full workflow reruns with new
attempt-specific artifact names without deploying an unrelated or stale
artifact. Reusable workflows still have no deployment inputs or hosting
permissions.

### Repository setup and live locations

Confirmed owner-visible settings (workflows do not mutate repository settings):
public repository visibility; Pages enabled with **Source: GitHub Actions**
(`build_type: workflow`), public visibility and HTTPS enforced; `github-pages`
environment exists with allowed branch policy for `main` (owner may need to
allow/approve the environment). No extra services, paid infrastructure,
deployment secrets or custom domains are required.

Published locations: `https://peterjokumsen.github.io/ci-reporting/` (root
snapshot index with repository identity and report cards) and
`https://peterjokumsen.github.io/ci-reporting/nightly/` (latest trusted report).
The job appends actual URLs to the trusted Pages CI summary after successful
deployment. Viewer sections use URL-backed navigation, summary/coverage meters,
capability-aware sections, readable metadata disclosures and responsive
gallery/comparison layouts (included in published `v0.5.0`–`v0.7.0`); see
[web/README.md](../web/README.md).

### Publication rules and provenance

- `publish-pages` and its dependent `deploy-pages` run only when the source CI
  run is a trusted `main` CI push run with conclusion `success`, the candidate
  source report was built, and the trigger is not a PR (manual dispatch limited
  to `main`). A scheduled trigger resolves the latest successful `main` CI run
  rather than rerunning CI; the trigger event is recorded separately.
  Failed/cancelled main runs stay artifact-only and never deploy.
- `publish-pages` has `pages: write` for Pages configuration/upload;
  `deploy-pages` has explicit `contents: read`, `actions: read`,
  `pages: write` and `id-token: write` plus `environment: github-pages`; other
  source/PR jobs remain read-only without deployment credentials or secrets.
- The workflow-level concurrency group uses `ci-report-pages-publish` for
  trusted publication-capable runs (including schedule and manual main source
  lane) with `cancel-in-progress: false` and `queue: max` (bounded FIFO queue
  instead of replacing a pending run), serializing snapshot restore,
  assembly, upload and deployment. PR/failed/non-publication runs use a
  per-source/per-run group and remain isolated from publication waiting.
  Freshness guards revalidate the latest trusted `main` run before assembly and
  deployment, so an older queued run skips publication after a newer run wins
  and cannot displace newer published state.
- `publish-pages` revalidates the latest successful trusted `main` CI run
  before restore/assembly/upload; `deploy-pages` verifies the uploaded Pages
  artifact identity/availability and then revalidates the latest trusted source
  run again immediately before deployment. If a newer trusted run or attempt is
  latest, deployment is skipped with diagnostics rather than deploying stale
  content.
- The published snapshot uses supported `kind: nightly`; provenance records the
  trusted `main` CI push run and separate trigger event—never PR/fork content.
- PR reports (`ci-report-source-pr-<n>` and artifact-only site) are never
  restored into the Pages snapshot and have no deployment job. The Pages job
  rejects any snapshot containing `pr/` or symbolic links.
- The trusted Pages job never checks out an event/PR ref; it uses default-branch
  tooling and the candidate CLI artifact from the trusted CI run for assembly.
- The durable `ci-report-pages-snapshot` artifact is uploaded only by this job
  with 14-day retention. Restore queries only the current `dogfood.yml` and
  legacy `dogfood-report.yml` workflow endpoints, requires an exact matching
  workflow path (missing or mismatched identities are rejected), and applies a
  separate bounded page budget per workflow so unrelated workflow runs cannot
  exhaust discovery. It considers trusted `main` runs on `push`, `schedule`,
  `workflow_dispatch` and `workflow_run`, requires same-repository provenance
  and excludes PR-controlled workflow runs, ignores the current run, skips
  expired snapshots and requires valid attempt metadata (missing attempt data
  is rejected rather than assumed to be attempt 1). It verifies that the
  `publish-pages` job succeeded in the run's current attempt, that its start
  and completion timestamps are present, valid and consistent, that the
  artifact belongs to that run and was created within that attempt's job
  window, and then downloads it by immutable artifact ID. The deployment check
  is independent of unrelated lane failures in the overall run. Legacy
  `dogfood-report.yml` snapshots remain compatible when the same attempt,
  deployment job and artifact provenance checks pass. Missing legacy endpoints
  are tolerated after the rename; other API failures, unexpected snapshot shape
  or deployment errors fail closed. Missing or expired snapshots assemble
  cleanly from an empty site.

### Bounded retention

Per-project visual retention stores one latest valid snapshot per project in
`nightly/visual-state.json` (checksummed assets, default max 50 projects / 30
days), with explicit retirement/expiry/pruning diagnostics and no extra paid
storage or CI runs. See
[workflows.md](workflows.md#trusted-snapshot-retention-recovery-and-cost-bounds).

| Artifact | Retention | Notes |
|---|---|---|
| CI evidence (`go-*`, `web-*`, `e2e-results`, `dogfood-config`, candidate tools/viewer) | 14 days | `viewer-screenshots` 30 days for baselines |
| PR source report/site/dashboard artifacts | 7 days | artifact-only |
| Main source report/site/dashboard artifacts | 14 days | source lane |
| `ci-report-pages-snapshot` | 14 days | trusted Pages job only |
| Released report artifact | 14 days | released lane; artifact-only |
| Released site artifact from pinned reusable-publish workflow | GitHub default retention | workflow upload without Pages deployment |
| Published snapshots | current `nightly/` replaced; `max_prs: 5` in assembly | PR reports not hosted on Pages |

### Failure handling and rollback

Retained visual failures fail closed: invalid/expired/corrupt snapshots never
replace trusted evidence and surface `retention.status=unavailable`. Restore a
known-good snapshot run explicitly (`existing_site_run_id` / explicit artifact
download) and reassemble; state inside prior snapshot artifacts remains
immutable. Explicitly retired projects are removed from retained evidence and
recorded; delayed older runs/attempts cannot overwrite newer snapshots.

- Failed/missing upstream jobs produce a truthful dashboard/report where
  feasible; missing/cancelled evidence is reported as incomplete, never
  fabricated as success or zero counts.
- Missing/expired/incompatible/failed baselines are reported honestly with no
  silent fallback to old or untrusted runs; attempt metadata is validated and
  revalidated after bounded complete artifact enumeration, artifacts are
  attributed to the recorded attempt and downloaded by ID, and concurrent
  reruns, ambiguous boundaries, oversized/truncated/corrupt or non-regular
  screenshot artifacts are skipped before selection continues to older
  successful runs.
- Missing/expired previous Pages snapshots assemble a fresh `nightly/` snapshot
  without restoring.
- Manual replay from `main` uses
  `gh workflow run dogfood.yml --ref main -f lane=source -f run_id=<run-id>`
  (`lane=source` is the default). The request is serialized with publication
  and revalidates trusted provenance, but deployment is skipped when a newer
  successful trusted `main` source run or attempt is latest; it cannot replace
  newer Pages content with an older snapshot.
- Rollback beyond retained snapshots requires rerunning trusted CI for the
  desired commit so that run becomes the latest trusted source; PR-controlled
  snapshots are never accepted as rollback sources.

### Version upgrades

- Source lane uses candidate CLI/viewer from the tested CI commit; release
  recovery cannot block it.
- Released lane: update `CI_REPORT_VERSION`, the
  `reusable-publish.yml@<tag>` reference and `ci_report_version` together in
  `dogfood.yml`, then run workflow contract and trigger-matrix tests. Never use
  `latest`; missing/draft/incomplete releases are reported blocked, while
  inapplicable triggers are skipped without a blocked summary.
- Minimal/rich lanes currently use local same-revision pre-release candidate
  tooling; once updated to pinned release references, `reusable-report.yml`
  derives the exact tag so callers do not duplicate version inputs. Never use a
  floating branch or `latest`. Generic compatibility rules are in
  [release.md](release.md).

## Local reproduction

Requires an evidence directory containing the fetched evidence files:

```sh
go run ./cmd/ci-dogfood dashboard \
  --evidence evidence \
  --repository peterjokumsen/ci-reporting \
  --output dist/dogfood/dashboard.json
```

Full local report flow with fetched evidence and E2E screenshots:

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
  timings, public links), not raw logs or credentials. Screenshots show the
  deterministic public viewer fixture, not private application data.
- Trusted tooling checks out default-branch code; the source report job does not
  checkout or execute PR source. Candidate CLI/viewer artifacts are built by the
  authoritative CI run and executed only in read-only reporting; Pages runs
  only for trusted `main`/scheduled successful reports from a trusted resolved
  `main` commit.
- Pages hosting and GitHub Actions standard runners use existing GitHub
  capabilities; no new paid infrastructure, cloud service, deployment secrets or
  other services are introduced. R0 means no new paid infrastructure or
  services—existing GitHub Actions runner minutes, artifact/storage quotas and
  consumer hosting remain subject to consumer plan quotas. Downstream workflows
  reuse existing CI evidence, do not rerun full CI and are non-blocking for
  `ci-success` and release eligibility.
