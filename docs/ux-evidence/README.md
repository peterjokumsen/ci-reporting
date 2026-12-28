# UX/UI stack before/after evidence

Baseline (`before-*`) captures were taken from the published dogfooding report
at `https://peterjokumsen.github.io/ci-reporting/` before the #69–#74 stack.
After (`after-*`) captures were taken from an assembled production site built
from the completed stack with representative desktop/mobile screenshot
fixtures, dashboard data and metadata.

All captures use Chromium at `desktop-1280` (1280×900) and `mobile-390`
(390×844), with explicit light/dark report-theme preferences. Images are
JPEG-compressed and very tall full-page captures are capped at 2600px height.

| Issue | Evidence | What it demonstrates |
|---|---|---|
| #69 | `69-repository-identity/` | Consumer repository identity in index/dashboard headers, single consistent header and theme placement, compact mobile header spacing |
| #70 | `70-navigation/` | Report-index return link, persistent section navigation and active section state |
| #71 | `71-capability-aware-sections/` | Explicitly non-applicable Nx/affected sections hidden in the non-Nx dogfooding report |
| #72 | `72-overview-summary/` | Top CI results summary, coverage bars and actionable links |
| #73 | `73-metadata-cards/` | Scannable landing report cards, compact provenance, shortened commits, readable timestamps and grouped links |
| #74 | `74-screenshot-gallery/` | Responsive Changes layout for desktop/mobile captures and enlarged comparison viewer with Baseline/Current/Diff labels |
