# ci-reporting

Reusable CI reporting tooling: build, baseline selection, and Pages site assembly for screenshot (and future test-result) reports.

## Commands

- `ci-report build` — build a report from Playwright screenshots + visual-diff results
- `ci-report assemble` — assemble a Pages site snapshot
- `ci-report baseline` — select/download a baseline artifact from GitHub Actions

## Reusable workflows

Consuming repositories call `.github/workflows/reusable-publish.yml` via `workflow_call`.

## Layout

- `cmd/ci-report` — CLI entrypoint
- `internal/screenshotreport` — report build/assemble/baseline logic
- `internal/visualdiff` — visual diff result types
- `web` — Angular report viewer (build to provide `--app-dir`)
- `e2e` — Playwright proof-of-concept generating screenshots