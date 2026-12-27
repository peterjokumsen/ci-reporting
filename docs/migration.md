# Migration guide: memorywell screenshot-report → ci-reporting

## Input contract

- Screenshots: `dist/.playwright/screenshots/<project>/<browser>/<state>.png`
- Visual diff results: JSON array of `{name, status, ...}` produced by `visualdiff`.
- Baseline: downloaded prior-run `web-screenshots` artifact.

## Workflow mapping

| memorywell workflow | ci-reporting reusable |
|---|---|
| `screenshot-report.yml` | `.github/workflows/reusable-publish.yml` |
| composite publish step | `.github/actions/publish-report` |

## Steps

1. Replace `memorywell` report action calls with `workflow_call` to reusable-publish.
2. Provide `--app-dir` pointing at built web assets.
3. Run `ci-report baseline` to select baseline artifact.
4. Run `ci-report build` then `ci-report assemble`.
