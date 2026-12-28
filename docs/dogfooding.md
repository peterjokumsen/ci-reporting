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
- `sonar-gate.json` and `sonar-analyses.json` from the public SonarCloud API
  for quality-gate and analysis provenance.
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

Local reproduction (requires a directory containing the evidence files):

```sh
go run ./cmd/ci-dogfood dashboard \
  --evidence dist/dogfood/evidence \
  --repository peterjokumsen/ci-reporting \
  --output dist/dogfood/dashboard.json
```
