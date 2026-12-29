# Workflow Consolidation Audit (#116)

## Before

Nine workflow files:

1. `ci.yml` — Go, web, E2E, SonarCloud, required `ci-success` gate.
2. `dogfood-report.yml` — source/candidate lane + trusted GitHub Pages publishing.
3. `dogfood-minimal.yml` — zero-script proof for public reusable-report interface.
4. `dogfood-rich.yml` — manual opt-in progressive lane.
5. `dogfood-released.yml` — pinned-release smoke lane.
6. `release.yml` — release-please orchestration.
7. `publish-release.yml` — guarded packaging/publication.
8. `reusable-report.yml` — public consumer contract.
9. `reusable-publish.yml` — public consumer contract.

## Inventory

| Workflow | Trigger | Jobs | Permissions | Concurrency | Artifacts |
|---|---|---|---|---|---|
| ci.yml | PR/push main | build, go-format, web, sonar, e2e, ci-success | contents read + id-token | none | 9 evidence artifacts |
| dogfood-report.yml | workflow_run(ci completed), schedule, dispatch | resolve, source-report, publish-pages | read + pages write on publish job only | ci-report-pages-publish | source PR/main artifacts |
| dogfood-minimal.yml | workflow_run(ci), dispatch | report-minimal (reusable) | contents/actions/checks read | none | default reusable |
| dogfood-rich.yml | dispatch only | rich report (reusable) | contents/actions/checks read | none | rich artifacts |
| dogfood-released.yml | workflow_run(ci), dispatch | prepare, released-report | read only | dogfood-released-... | released artifacts |
| release.yml | workflow_run, dispatch | release-please | app token | none | none |
| publish-release.yml | repository_dispatch, dispatch | publish | contents read, checks read | none | release assets |
| reusable-report.yml | workflow_call | many | read only | caller-managed | report/site artifacts |
| reusable-publish.yml | workflow_call | publish | read only | caller-managed | site artifact |

## Target architecture (proposed)

- Keep `ci.yml` authoritative.
- Keep public reusable entrypoints stable.
- Consolidate internal dogfooding into a single `dogfood.yml` with conditional jobs:
  - `source-report` (trusted main/PR)
  - `minimal-report` (all completed ci runs)
  - `rich-report` (manual only)
  - `released-report` (successful trusted main only)
  - `publish-pages` (trusted main success only)
- Consolidate release orchestration only if dispatch/privilege boundaries allow; otherwise keep `release.yml` and `publish-release.yml` separate (current: separate due to app-token vs packaging boundaries).

## Status

Consolidation not yet applied. Current workflows and contract tests remain authoritative. This document records the audit and proposed matrix; implementation requires updating contract tests and is deferred pending maintainer approval of the migration.

## Retained separate workflows (justification)

- `dogfood-report.yml` and `dogfood-released.yml` remain separate because:
  - Released lane requires `check-release-availability.sh` and immutable exact-tag verification before any report work; source lane must run on all conclusions and never block on release availability.
  - Source lane holds Pages write + id-token permissions only on `publish-pages`; released lane is strictly read-only and must never receive deployment credentials.
  - Combining would require conditional permission elevation within one workflow, increasing risk of credential leakage to untrusted source context. Job-level permissions are preserved by separation.
- `release.yml` and `publish-release.yml` remain separate: release-please uses a GitHub App token for PR creation; packaging uses repository_dispatch and checks read. Mixing app-token creation with artifact packaging would violate least privilege and recovery boundaries.
- `reusable-report.yml` and `reusable-publish.yml` remain public contracts (backward compatibility).
