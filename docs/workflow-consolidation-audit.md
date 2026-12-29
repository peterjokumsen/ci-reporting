# Workflow Consolidation Audit and Architecture (#116)

## Before (9 workflow files)

- `ci.yml` — Go, web, E2E, SonarCloud and required `ci-success` gate.
- `dogfood-report.yml`, `dogfood-minimal.yml`, `dogfood-rich.yml`, `dogfood-released.yml` — overlapping source/candidate, minimal, rich and pinned-release lanes with separate triggers.
- `release.yml`, `publish-release.yml` — release-please orchestration and guarded packaging/publication.
- `reusable-report.yml`, `reusable-publish.yml` — public consumer contracts.

## After (6 workflow files)

- `ci.yml` — authoritative validation workflow, unchanged required checks and evidence artifacts.
- `dogfood.yml` — single internal dogfooding entrypoint with conditional lanes:
  - `resolve` — shared source CI run context (skipped for rich-only dispatch).
  - `source-report` — candidate source lane (all CI conclusions, trusted main/PR).
  - `publish-pages` — trusted GitHub Pages publishing (successful trusted main only, pages/id-token permissions).
  - `prepare`, `released-report`, `released-publish`, `released-summary` — pinned-release smoke lane with release availability gating, immutable tag verification and no candidate fallback.
  - `report-minimal`, `report-rich` — public reusable-report consumer lanes (automatic minimal, manual rich).
- `release.yml`, `publish-release.yml` — retained separate: different event/dispatch boundaries, GitHub App token for release-please vs. checks-read packaging/recovery.
- `reusable-report.yml`, `reusable-publish.yml` — unchanged public consumer contracts.

## Event-to-job matrix

| Event | Jobs |
|---|---|
| `workflow_run` (`ci` completed) | `resolve`, `source-report`, `prepare`, `released-report` (only successful trusted `main` + release available), `released-publish`, `released-summary`, `report-minimal` |
| `schedule` (daily 03:23 UTC) | `resolve`, `source-report`, `prepare`, `released-report`, `released-publish`, `released-summary`, `report-minimal` |
| `workflow_dispatch` (`lane=minimal`) | same as schedule (for trusted successful `main` run; `publish-pages` limited to `main`) |
| `workflow_dispatch` (`lane=rich`) | `report-rich` only |

`publish-pages` requires `needs.source-report.result == 'success'`, `report_state == 'built'`, trusted `main` push/schedule/dispatch and `github.ref == 'refs/heads/main'`. It has job-level `pages: write` and `id-token: write`; all other jobs are read-only. Workflow-level concurrency serializes per source run; `ci-report-pages-publish` serializes Pages publication.

## Security boundaries and regression tests

`cmd/ci-report/dogfood_workflow_contract_test.go` verifies workflow triggers, conditional job chain, job-scoped permissions (Pages/OIDC only on `publish-pages`), no top-level permissions, no `pull_request_target`, no secrets, no event-ref checkout, explicit retention on every artifact upload, exact pinned `CI_REPORT_VERSION`, release availability gating, candidate-tool exclusion from the released lane, and trigger/job matrix coverage.

## Runner usage impact

Four separate dogfood workflows previously duplicated workflow startup and, on `workflow_run` completion, each resolved CI context independently (three separate `resolve`/`prepare` jobs plus minimal/rich reusable calls). The consolidated entrypoint resolves source context once (`resolve`) and shares it between `source-report` and `publish-pages`, while `prepare` handles release availability gating. It eliminates three workflow-level startups and duplicated source-resolution runners per CI completion, with no extra CI runs, artifacts or publishes.
