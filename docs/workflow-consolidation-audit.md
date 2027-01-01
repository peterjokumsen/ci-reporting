# Workflow Consolidation Audit and Architecture (#116)

## Before (9 workflow files)

- `ci.yml` — Go, web, E2E, SonarCloud and required `ci-success` gate.
- `dogfood-report.yml`, `dogfood-minimal.yml`, `dogfood-rich.yml`, `dogfood-released.yml` — overlapping source/candidate, minimal, rich and pinned-release lanes with separate triggers.
- `release.yml`, `publish-release.yml` — release-please orchestration and guarded packaging/publication.
- `reusable-report.yml`, `reusable-publish.yml` — public consumer contracts.

## After (6 workflow files)

- `ci.yml` — authoritative validation workflow, unchanged required checks and evidence artifacts.
- `dogfood.yml` — single internal dogfooding entrypoint with conditional lanes:
  - `resolve` — shared source CI run context (skipped for minimal/rich dispatch and non-`main` released dispatch).
  - `source-report` — candidate source lane (all CI conclusions, trusted main/PR).
  - `publish-pages`, `deploy-pages` — trusted GitHub Pages upload and deployment in separate jobs (successful trusted main only; workflow-level publication concurrency serializes restore/assembly/upload/deployment while PR runs stay isolated; upload/configure has pages write and revalidates the latest trusted source before assembly; deploy verifies the bounded artifact identity/availability, revalidates latest source immediately before deployment, and uses pages/OIDC permissions plus the environment; attempt-specific Pages artifact names and deploy retry discovery handle retries safely).
  - `prepare`, `released-report`, `released-publish`, `released-summary` — pinned-release smoke lane with release availability gating, immutable tag verification and no candidate fallback.
  - `report-minimal`, `report-rich` — public reusable-report consumer lanes (automatic minimal, manual rich).
- `release.yml`, `publish-release.yml` — retained separate: different event/dispatch boundaries, GitHub App token for release-please vs. checks-read packaging/recovery.
- `reusable-report.yml`, `reusable-publish.yml` — unchanged public consumer contracts.

## Event-to-job matrix

| Trigger / lane | Jobs that run | Notes |
|---|---|---|
| `workflow_run` (`ci` completed PR/fork/failed) | `resolve`, `source-report`, `report-minimal` | `publish-pages`/`deploy-pages` require trusted `main` success; released jobs not applicable |
| `workflow_run` (`ci` push `main` success) | `resolve`, `source-report`, `publish-pages`, `deploy-pages`, `prepare`, released jobs when release available, `released-summary`, `report-minimal` | `released-summary` reports blocked only when `prepare` ran and failed or release unavailable |
| `schedule` (daily 03:23 UTC) | `resolve`, `source-report`, `publish-pages`, `deploy-pages` | No released lane, minimal lane or released summary |
| `workflow_dispatch` `lane=source` (default) | `resolve`, `source-report`, `publish-pages`, `deploy-pages` only from `main` with trusted successful `main` push run | Other lanes skipped |
| `workflow_dispatch` `lane=released` (from `main`) | `resolve`, `prepare`, released jobs when available, `released-summary` | No source/pages/minimal/rich jobs |
| `workflow_dispatch` `lane=released` (non-`main`) | none | Resolve/prepare are gated; all jobs skipped |
| `workflow_dispatch` `lane=minimal` | `report-minimal` | No source/released/pages jobs |
| `workflow_dispatch` `lane=rich` | `report-rich` | No source/released/pages/minimal jobs |

`publish-pages` requires `needs.source-report.result == 'success'`, `report_state == 'built'`, trusted `main` push/schedule/dispatch and `github.ref == 'refs/heads/main'`; `deploy-pages` runs only after `publish-pages` succeeds without skipping publication in a separate job. `publish-pages` checks the latest trusted `main` CI run before restore/assembly/upload and has job-level `pages: write`; it outputs the actual uploaded Pages artifact ID and attempt-specific name. `deploy-pages` has `contents: read`, `actions: read`, `pages: write` and `id-token: write` plus the `github-pages` environment; it verifies uploaded artifact identity/availability with bounded polling, revalidates the latest trusted `main` source immediately before deployment, and uses the resolved artifact name. `publish-pages`/`deploy-pages` share workflow-level `ci-report-pages-publish` concurrency for publication-capable runs with `queue: max` (bounded FIFO queue) and stale-source guards, while PR/failed/non-publication runs use isolated per-source/per-run groups; other jobs remain read-only. Trusted snapshot discovery queries only the `dogfood.yml` and legacy `dogfood-report.yml` workflow endpoints (with separate page budgets), requires an exact trusted workflow path (missing/mismatched identities rejected), rejects missing attempt metadata, tolerates missing legacy after rename, accepts trusted `workflow_run` publications with same-repository/PR-safe provenance, verifies `publish-pages` job success for the run's current attempt with valid consistent job timestamps, binds the artifact to that run/attempt by ID and job time window, downloads it by immutable artifact ID, and can recover a trusted snapshot artifact from a run whose overall conclusion failed due to an unrelated lane.

## Security boundaries and regression tests

`cmd/ci-report/dogfood_workflow_contract_test.go` verifies workflow contracts, job-scoped permissions (Pages/OIDC only on `publish-pages`/`deploy-pages`), no top-level permissions, no `pull_request_target`, no secrets, no event-ref checkout, explicit retention on every artifact upload, exact pinned `CI_REPORT_VERSION`, release availability gating and candidate-tool exclusion from the released lane.

`cmd/ci-report/dogfood_trigger_matrix_test.go` parses `dogfood.yml` jobs/conditions and simulates the complete trigger matrix (workflow_run PR, main success/failure, release available/unavailable/prepare failure, schedule, and every manual lane including non-main refs) to assert executing and skipped jobs behaviorally rather than only via YAML substring checks.

## Runner usage impact

Structural savings (confirmed by workflow/job graph):

- Automatic workflow runs per completed CI run: 3 (`dogfood-report`, `dogfood-minimal`, `dogfood-released`) reduced to 1 (`dogfood`).
- On non-main or failed CI completions and on `schedule`/manual source/minimal/rich lanes, the previously `always()` released summary job no longer provisions a runner; only applicable lanes run.
- Duplicate source resolution in the released lane (`prepare` ran `resolve-dogfood-source.sh` separately) is removed; `prepare` reuses `resolve` outputs. `resolve-dogfood-source.sh` executes once per applicable automatic run instead of twice.
- Manual runs execute only the selected lane; rich dispatch no longer starts any source/released/pages runner.

Unmeasured savings: actual wall-clock runner minutes are not retrievable from the repository tooling in this environment, so per-run minute totals are not claimed. The structural reductions above translate directly to fewer workflow starts, fewer skipped-lane runners and one fewer source-resolution step per released-lane run; savings scale with CI completion frequency (every PR and main run).
