# Migration guide: legacy screenshot-report → ci-reporting

## Input contract

- Screenshots: `dist/.playwright/screenshots/<project>/<browser>/<state>.png`
- Visual diff results: JSON produced by `internal/visualdiff`.
- Expected coverage: consumer-provided JSON loaded with `--expected-coverage`.
- Report metadata: optional provenance JSON loaded with `--metadata`.
- Baseline: downloaded prior-run `web-screenshots` artifact.

## Workflow mapping

| legacy workflow | ci-reporting reusable |
|---|---|
| `screenshot-report.yml` | `.github/workflows/reusable-publish.yml` |
| composite publish step | `.github/actions/publish-report` |

## Steps

1. Replace legacy report action calls with `workflow_call` to `reusable-publish`.
2. Provide `--app-dir` pointing at built web assets.
3. Run `ci-report baseline` to select a baseline artifact.
4. Run `ci-report build` then `ci-report assemble`, passing `--pr-number` for PR reports.
