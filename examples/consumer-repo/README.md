# Consumer repository example

This directory is a complete example of a consuming repository using a pinned
`ci-reporting` release to generate, publish and deploy CI reports.

## Files and responsibilities

| File | Purpose |
|---|---|
| `.github/workflows/ci-report.yml` | Builds the report, calls the reusable publish workflow and contains a consumer-managed GitHub Pages deployment job. |
| `.github/ci-report/expected-coverage.json` | Consumer-defined expected screenshot matrix. |
| `.github/ci-report/dashboard.json` | Consumer-defined synthetic CI dashboard metrics. |
| `scripts/generate-example-screenshots.sh` | Synthetic screenshot producer; replace with your Playwright/real capture step. |

## What the workflow demonstrates

1. Downloading both `ci-report` CLI and viewer release assets at the exact
   pinned tag `CI_REPORT_VERSION`, verifying both SHA-256 checksums with
   `sha256sum -c`, extracting them and verifying `ci-report version`.
2. Passing the extracted compatible viewer with `--app-dir dist/viewer`.
3. Generating screenshots, expected coverage, metadata and `dashboard.json`.
4. Uploading the report directory as the `ci-report` artifact.
5. Resolving the latest existing `ci-report-site` artifact and passing its run
   ID so reports are preserved across runs.
6. Calling `.github/workflows/reusable-publish.yml@v0.1.0` with artifact handoff,
   PR/nightly kind, PR number, `max_prs` and `ci_report_version`.
7. Deploying the published site artifact in a separate consumer-managed job with
   its own `pages: write`/`id-token: write` permissions and `github-pages`
   environment.

## Adapting to your repository

- Change `CI_REPORT_VERSION` and the reusable workflow ref together to an exact
  released tag (never a floating latest reference).
- Replace `scripts/generate-example-screenshots.sh` with your application's
  Playwright/screenshot generation.
- Update `.github/ci-report/expected-coverage.json` for your apps/devices/states
  and replace `dashboard.json` with data generated from your CI jobs.
- Keep deployment in a separate consumer-owned job; use your own hosting
  provider/credentials or the GitHub Pages example as appropriate.
- The reusable workflow never needs `pages: write` or deployment secrets.
