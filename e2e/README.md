# e2e

Playwright end-to-end validation for the real publication pipeline:

1. Build the Angular viewer with its production configuration (`web/dist/browser`).
2. Generate screenshots, expected coverage and provenance metadata, then run
   `ci-report build` with `--app-dir`.
3. Assemble a PR site with `ci-report assemble --pr-number`.
4. Serve the assembled site under a non-root base path, render it in Chromium
   and verify matrix coverage, responsive desktop/mobile gallery and Changes
   layouts, comparison viewer behaviours, loading/error states, section deep
   links/history, capability-aware sections, metadata readability and shared
   theme persistence with the Go landing page.
5. Capture deterministic production viewer screenshots for
   `dist/.playwright/screenshots/ci-report-viewer/<device>/<state>.png` across
   desktop (`desktop-1280`) and mobile (`mobile-390`) viewports and light/dark
   themes for the dashboard overview, coverage matrix and comparison viewer.
   The expected matrix is `.github/ci-report/expected-coverage.json`; the
   capture runs with fixed locale/timezone, device scale factor 1, reduced
   motion and disabled animations/transitions.
6. Build and render a minimal generic dashboard from arbitrary run/job
   evidence (no optional test/coverage/Sonar/screenshot integrations) using
   `ci-report build`, `ci-report dashboard` and `ci-report assemble`.
7. Exercise the real per-project retention sequence: run A captures alpha, run
   B captures beta while retaining alpha, run C skips capture entirely while
   retaining both, and run D recaptures alpha with its compatible baseline while
   retaining beta. Browser assertions verify the latest dashboard remains C/D,
   retained vs current labels and original run/attempt/SHA/baseline provenance,
   intact current/previous/diff assets and working side-by-side/overlay/pixel
   diff/comparison modes without broken images.
8. Exercise mixed-baseline and all-baselines-unavailable comparison through real
   `compare`, `build`, `dashboard`, retention `assemble` and the production
   browser: unchanged screenshots stay distinct from current-only
   `not-compared` evidence (never new), retained not-compared evidence stays
   current-only with explicit reasons, aggregate/dashboard counts include
   not-compared totals, and viewer mode controls stay truthful.
9. Render a truthful partial dashboard from a failed multi-attempt run with
   malformed test/coverage evidence: verify source failure is preserved,
   reporting completeness is partial, diagnostics are visible, unavailable
   counts are not fabricated as zero, and no screenshot manifest is presented as
   fabricated evidence.
