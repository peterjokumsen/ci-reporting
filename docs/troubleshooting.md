# Troubleshooting, states, diagnostics and replay

This guide explains report states, diagnostic codes, bounded retry behavior,
fail-closed categories and exact-attempt replay. It preserves consumer CI gate
semantics: generating a report never changes, masks or reruns the consumer's
required checks.

## State model

Three states are tracked independently:

- **Source CI conclusion** (`dashboard.status`, source run output
  `conclusion`): `success`, `failure`, `cancelled`, `skipped` or `unknown`
  derived from the source workflow run. It is never rewritten to `success` by
  reporting.
- **Report generation state** (`report_state` workflow output): `built` when
  the report directory/dashboard/site were generated, otherwise `not-run`
  (earlier fail-closed step), `failed` or `unavailable` in internal dogfood
  lanes.
- **Evidence completeness** (`dashboard.reportingStatus` and
  `evidence_completeness` workflow output): `complete`, `partial`, `incomplete`
  or `unknown` (when no report was generated). Missing/unavailable evidence is
  never converted to zero counts or success.

| Scenario | Source CI conclusion | Report generation (`report_state`) | Evidence completeness | Expectation / availability |
|---|---|---|---|---|
| Success, all configured evidence present | `success` | `built` | `complete` | Complete report and artifacts. |
| Failed tests/checks, evidence present | `failure` | `built` | `complete` or `partial` (diagnostics record failed evidence) | Truthful failure report; gate remains failed; no masked success. |
| Failed/cancelled/skipped jobs with missing optional evidence | `failure`/`cancelled`/`skipped` | `built` | `partial` or `incomplete` | Useful basic report, per-section diagnostics and unavailable null counts; no fabricated zeros. |
| Skipped/cancelled source workflow | `skipped`/`cancelled` | `built` when reporting tooling/auth is valid | `incomplete` | Report shows incomplete status; optional evidence marked unavailable. |
| No affected projects/tasks | `success` | `built` | `complete` | Explicit verified no-affected scope, not missing evidence. |
| Rerun attempt N | source attempt N conclusion | `built` | `complete`/`partial` | Exact attempt identity, `run-retry` info diagnostic; no mixing with earlier/later attempts. |
| Missing or expired optional artifact | source conclusion | `built` | `partial` | `artifact-status.json` and dashboard diagnostics mark unavailable; report stays available. |
| Malformed optional evidence | source conclusion | `built` | `partial` | `invalid-*` / `missing-*` diagnostics; counts remain null/unavailable. |
| Unsafe artifact, invalid config, API/provenance/auth/tooling/checksum failure | any | `not-run` or failed step | `unknown` (no report) | Fail closed before publishing; no untrusted artifact or partial success. |
| Exact-attempt replay | original source conclusion | `built` | original/partial | Same run/attempt evidence; source CI is not rerun. |

## Diagnostic codes

Dashboard diagnostics are bounded to 100 entries and carry severity, code,
message and optional check/job URL. Stable groups include:

- **Gate/checks:** `missing-jobs-evidence`, `missing-job-<id>`,
  `gate-default-run-conclusion`, `gate-check-attribution-unavailable`,
  `gate-check-mismatch`, `gate-status-inferred`.
- **Adapters:** `missing-<id>-coverage`, `invalid-<id>-coverage`,
  `missing-<id>-test-results`, `invalid-<id>-test-results`,
  `empty-<id>-test-results`, `<id>-tests-failed`, `<id>-tests-<status>`,
  `invalid-<id>-results`, `empty-<id>-results`.
- **SonarCloud:** `missing-sonar-evidence`, `invalid-sonar-evidence`,
  `sonar-evidence-mismatch`, `sonar-gate-failed`.
- **Visual/screenshot:** `invalid-visual-evidence`, `invalid-visual-manifest`,
  `visual-baseline-<status>`, `visual-capture-<status>`,
  `visual-comparison-<status>`.
- **Run/lane/timing:** `missing-timings`, `run-retry`, `fork-pull-request`,
  `reporting-lane`.
- **Config/CLI validation:** invalid JSON/schema/path/config errors return exit
  code `1` without writing report artifacts; missing/unknown flags return exit
  code `2`.

The Actions summary prints report generation/evidence states, up to 10
error/warning diagnostics, artifact links and an exact replay command. Replay
uses the recorded `run_id` and `run_attempt`; no consumer CI rerun is needed.

## Fail-closed versus recoverable

**Recoverable (truthful partial report):** missing/expired optional artifacts,
optional test/coverage/Sonar/visual jobs skipped/failed/cancelled, malformed
optional evidence, unavailable baselines/comparisons, missing timings. The
report is generated with `unavailable`/`null` fields and diagnostics.

**Fail closed (no report/publication):** invalid configuration or CLI flags,
authentication/authorization errors, untrusted or unsafe artifact paths/
symlinks/oversized or corrupt archives, provenance/attempt mismatches, API
failures after bounded retries, unsafe candidate tooling, release tag/checksum/
version mismatch, invalid snapshot provenance and repository settings.

## Bounded retries

Read-only GitHub API calls (`collect`, baseline selection, snapshot discovery
and SonarCloud GET requests) retry transient failures with bounded exponential
backoff: default 3 attempts (maximum 5) with small bounded delays. Retryable:
network/timeout/EOF/reset/connection failures, HTTP `429`, rate-limited `403`,
and `5xx`. Non-retryable (fail immediately with explicit classification):
`401`, non-rate-limit `403`, `404`, `400`/`422`, invalid JSON/response shape
and other permanent validation errors. Write operations never use these retry
helpers.

## Exact-attempt replay and recovery

1. Read `run_id` and `run_attempt` from the failed/partial report summary or
   source evidence (`evidence/run.json`).
2. Re-run only the reporting workflow with those exact values:
   - `reusable-report.yml` callers supply `run_id` and `run_attempt` inputs
     (or a consumer dispatch workflow passes them through).
   - CLI: `ci-report collect --repository owner/repo --run-id <id> --run-attempt <attempt> --output-dir evidence`.
3. Never rerun source CI merely to regenerate a report. Replay pins the exact
   attempt window; later reruns/attempts are not mixed in.
4. For missing/expired baseline or snapshot evidence, follow the recovery steps
   in [workflows.md](workflows.md#trusted-snapshot-retention-recovery-and-cost-bounds).
   Expired snapshots fail closed for retained evidence; rebuild from a known
   valid trusted snapshot/run when authorized.
5. If a fail-closed error remains, fix the configuration/artifact/provenance
   cause and reuse the same exact replay inputs.

## Expected report/output availability

| Outcome | `report` artifact | `site` artifact | Dashboard/diagnostics |
|---|---|---|---|
| Built complete/partial/incomplete | Yes | Yes (unless assembly failed closed) | Yes, with explicit states and diagnostics |
| Fail closed before build | No | No | No report artifact; workflow exits failed and summary explains replay. |
| Replay of valid run/attempt | Yes (same exact attempt) | Yes | Deterministic states from that attempt. |

No reporting failure alters consumer required checks, branch protection or CI
gate conclusions; consumers remain responsible for protected checks and
consumer-owned deployment.
