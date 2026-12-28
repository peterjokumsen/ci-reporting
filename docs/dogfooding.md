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
- `sonar-gate.json` and `sonar-analyses.json` from the public SonarCloud API
  for quality-gate and analysis provenance.
- `manifest.json` and optional `visual-evidence.json` for visual evidence.

Retries are represented by the source run attempt and current-attempt job
records. Failed, skipped, cancelled and missing evidence is reported as such;
Nx is explicitly marked `not-applicable` with null metrics because this
repository does not use Nx.

Local reproduction (requires a directory containing the evidence files):

```sh
go run ./cmd/ci-dogfood dashboard \
  --evidence dist/dogfood/evidence \
  --repository peterjokumsen/ci-reporting \
  --output dist/dogfood/dashboard.json
```
