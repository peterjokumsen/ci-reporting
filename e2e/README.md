# e2e

Playwright end-to-end validation for the real publication pipeline:

1. Build the Angular viewer with its production configuration (`web/dist/browser`).
2. Generate screenshots, expected coverage and provenance metadata, then run
   `ci-report build` with `--app-dir`.
3. Assemble a PR site with `ci-report assemble --pr-number`.
4. Serve the assembled site, render it in Chromium and verify matrix coverage,
   the screenshot gallery/viewer and shared theme persistence with the Go
   landing page.
