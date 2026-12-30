# web

Angular report viewer for published CI report directories. The viewer is built
from this directory and packaged as a versioned release asset
(`ci-report-viewer-<tag>.tar.gz`); it reads `manifest.json`, optional
`dashboard.json` and optional `version.json` from the report directory.
Before/after desktop and mobile captures are in
[docs/ux-evidence/README.md](../docs/ux-evidence/README.md). The UX behavior
documented below is included in published `v0.5.0` viewer assets; the published
`v0.3.0` viewer predates these UX changes. Schemas and compatibility rules are
in [docs/contracts.md](../docs/contracts.md).

## Build and test

```sh
pnpm install --frozen-lockfile
pnpm test --watch=false
pnpm test:coverage --watch=false
pnpm build
```

Production output is written to `web/dist/browser` and served via a relative
base path so it can be hosted under `nightly/` or `pr/<number>/`.

## Report directory contract

A report directory contains one or both of:

- `manifest.json` — screenshot/visual comparison report written by
  `ci-report build` (see below).
- `dashboard.json` — structured CI workflow/metrics report conforming to the
  contract below. `reusable-report.yml` and `ci-report dashboard` generate it
  automatically from collected evidence; advanced prebuilt-report consumers may
  supply their own conforming file.

Plus copied image assets under `images/current`, `images/previous`,
`images/diff` and optional `version.json` for release viewer compatibility.
Site assembly adds `meta.json`.

## Screenshot manifest (`manifest.json`)

Top-level fields:

| Field | Required | Description |
|---|---|---|
| `schemaVersion` | yes | Must be `1`. |
| `generatedAt` | yes | RFC3339 timestamp. |
| `baseline` | no | `{ label, reason?, workflow?, artifactName?, artifactId?, run?, projects? }`; label must be non-empty if present; optional reason preserves unavailable/incompatible baseline causes. Mixed captures set a per-project `projects` array and avoid attributing one historical run/commit to every project. |
| `current` | no | Source run provenance (`runId`, `attempt?`, `runUrl`, `commit`, `branch`, `pullRequest`, `capturedAt`, `status`, `scope`). |
| `capture` | no | `{ status, scope, complete?, apps?, run? }`; statuses: `succeeded`, `failed`, `partial`, `not-run`, `not-affected`, `unknown`; scopes: `full`, `affected`, `unknown`. |
| `comparison` | no | `{ status, complete?, run? }`; statuses: `compared`, `awaiting-baseline`, `unavailable`, `failed`, `not-run`, `unknown`. |
| `projects` | no | Per-project visual metadata: `{ app, capture, evidence?, baseline? }`. `capture` records the **current run** status/scope/completeness/reason/run separately; `evidence` records the displayed screenshots' exact source `run`, `retained`, `reason`, `refreshed`; `baseline` records the compatible baseline provenance for that project. Backward-compatible optional extension. |
| `retention` | no | `{ status, reason?, retainedProjects?, retiredProjects?, expiredProjects?, prunedProjects?, maxProjects?, maxAgeDays?, snapshotRun? }`; statuses: `applied`, `none`, `unavailable`. Records bounded nightly retention/merge decisions and diagnostics. |
| `expected` | no | Expected screenshot coverage metadata (see below). Never creates screenshot entries or changes summary counts. |
| `summary` | yes | `{ changed, new, removed, unchanged, total }` matching `entries`. |
| `entries` | yes | Array of screenshot entries. |

Entry fields: `platform` (`web`/`mobile`), `app`, `device`, `state`, `status`
(`changed`/`new`/`removed`/`unchanged`/`not-compared`), `comparisonStatus` and
`comparisonReason` (required for `not-compared` entries with status
`awaiting-baseline`/`unavailable`/`not-run`/`failed`/`unknown`), `images`
(`current`/`previous`/`diff` safe relative paths inside the report),
`diffPixels` and `comparisonPixels` (required positive for changed entries;
absent for not-compared entries). `not-compared` entries require a current-only
image and must not reference previous/diff assets; their result counts appear
in `summary.notCompared` rather than `unchanged` or `new`. Legacy manifests
without the new status/field remain valid. Asset paths reject absolute paths,
backslashes, colons, percent-encoded input, `.`/`..` segments and encoded
traversal.

Not-compared cards and viewer/dashboard states show their baseline status and
reason, stay available in gallery/filter views and the Changes toggle, and
disable baseline/diff modes without inventing comparison assets.

### Per-project visual evidence and retention (manifest schema v1, backward compatible)

`manifest.schemaVersion` remains `1`. Existing manifests without `projects` or
`retention` remain valid and render with truthful legacy fallbacks. New optional
fields distinguish:

- **Current run capture** (`projects[].capture`): `succeeded`, `failed`,
  `partial`, `not-run`, `not-affected` or `unknown`, with explicit reason and
  scope. A skipped/not-affected project is never inferred from missing screenshots
  alone.
- **Displayed evidence** (`projects[].evidence`): exact original capture run ID,
  attempt, commit, branch, capture time, status and scope. `retained: true`
  labels historical evidence carried from a trusted snapshot; it is never
  attributed to the latest CI run. Current-run evidence is labeled separately.
- **Baseline** (`projects[].baseline` and mixed `baseline.projects[]`): exact
  compatible baseline label, workflow, artifact name/ID, run ID, attempt,
  commit, branch and capture time. Mixed baselines do not fake a single
  top-level run.
- **Retention** (`retention`): explicit applied/none/unavailable state,
  retained/retired/expired/pruned projects and the trusted snapshot source run.
  Invalid, corrupted, path-colliding or expired snapshots fail closed for
  retained evidence and surface `unavailable` diagnostic state while the latest
  CI dashboard and current validated evidence continue to publish.

The viewer renders a per-project panel separating current capture from retained
evidence and original provenance, labels retained cards/groups and comparison
viewer provenance, preserves all current/previous/diff image assets and
comparison modes (side-by-side, overlay, pixel diff, blink, current/baseline
only), and surfaces retention notices/diagnostics in screenshots and dashboard
quality views.

## Expected screenshot coverage

Consumer-defined JSON passed to `ci-report build --expected-coverage <file>`.
Both a bare array and an object with an `expected` array are accepted:

```json
{
  "expected": [
    {
      "platform": "web",
      "app": "consumer-web",
      "device": "desktop-chrome",
      "state": "ready",
      "theme": "light"
    },
    {
      "platform": "web",
      "app": "consumer-web",
      "device": "tablet-chrome",
      "state": "ready",
      "theme": "light",
      "outcome": "not-applicable"
    }
  ]
}
```

Fields:

- `platform`: `web` or `mobile`.
- `app`, `device`, `state`: non-empty strings.
- `theme` (optional): `light`, `dark`, `both`, `any`.
- `outcome` (optional): `expected`, `unsupported`, `not-applicable`, `not-run`,
  `unknown`. Default/empty outcomes are resolved from capture metadata.

Duplicate `platform/app/device/state/theme` cells are rejected. The matrix view
distinguishes `captured`, `expected-missing` (Missing), `failed`, `unsupported`,
`not-applicable`, `not-run`, `unknown` and `not-present`; expected-but-missing
cells remain visible with zero captures or when filters match no captures.

## Report metadata (`--metadata`)

Optional JSON consumed by `ci-report build`:

```json
{
  "baseline": { "label": "nightly run #100", "run": { "runId": 100, "commit": "abc1234" } },
  "current": { "runId": 101, "pullRequest": 42, "commit": "def5678", "runUrl": "https://github.com/example-org/example-app/actions/runs/101" },
  "capture": { "status": "succeeded", "scope": "full", "complete": true },
  "comparison": { "status": "compared", "complete": true },
  "projects": [
    {
      "app": "consumer-web",
      "capture": { "status": "succeeded", "scope": "affected", "complete": true },
      "evidence": { "run": { "runId": 101, "attempt": 1 }, "refreshed": "captured" },
      "baseline": { "label": "nightly run #100", "run": { "runId": 100, "attempt": 1 } }
    }
  ]
}
```

## Dashboard contract (`dashboard.json`)

`dashboard.json` conforms to this versioned contract. It is generated by
`ci-report dashboard` (and automatically by `reusable-report.yml` from generic
evidence plus optional adapters), or supplied by an advanced custom producer.
Invalid files are reported separately while the screenshot report remains
available. Unknown consumer extension fields are preserved/ignored.

Top-level fields:

| Field | Description |
|---|---|
| `schemaVersion` | Must be `1`. |
| `kind` | Must be `ci-dashboard-report`. |
| `generatedAt` | RFC3339 timestamp. |
| `repository` | `owner/repo` string. |
| `status` | Overall report status string. |
| `reportingStatus` | Completeness indicator (for example `complete`, `partial`). |
| `noAffected` | Boolean or `null`. |
| `run` | `{ id, attempt >= 1, url, event, workflow, status, conclusion, title, elapsedSeconds }`. |
| `candidate` | `{ sha, ref, baseRef, baseSha, pullRequest }`. |
| `scope` | Scope modes/ranges (`mode`, `reason`, `validationMode`, `validationReason`, `base`, `head`, `incrementalBase`, `cumulativeBase`), `incremental`/`cumulative` sides (`mode`, `base`, `head`, `reason`, `status`, `planStatus`, `targets`, `taskCount`, `affectedProjects`, `affectedProjectCount`, `affectedProjectsKnown`, `affectedProjectsTruncated`) and `overlap`. |
| `gate` | `{ status, authoritative, required, failedJobs, results: [{ job, result, status, required, reason }] }`. |
| `checks` | Array of `{ id, label, producer, required, status, reason, durationSeconds }`. |
| `nx` | Nx execution metrics object, explicitly `not-applicable` with null metrics when no task-orchestrator data exists: status/execution/cloud/aggregate/invocations/slowest/failed tasks/by project/by target/timeline/critical path/resource usage/workers/credits. |
| `tests` | Array of test records `{ id, label, platform, producer, status, total, passed, failed, skipped, reason }`. |
| `coverage` | `{ status, reason, groups: [{ id, label, status, source, totals, reports, reason }] }`; totals include `linePercent`, `branchPercent`, covered/total lines and branches. |
| `sonar` | `{ status, gateStatus, analysisId, projectKey, reason, dashboardUrl }`. |
| `visual` | `{ status, scope, reason, baseline, capture, comparison, counts, projects?, retention? }` with explicit baseline/capture/comparison provenance and statuses. `projects` separates latest-run capture status from retained evidence/baseline provenance; `retention` carries bounded retention status, retained/retired/expired/pruned projects and trusted snapshot provenance. Optional and backward compatible. |
| `timings` | `{ status, elapsedSeconds, completedJobSeconds, reason, jobs }`. |
| `diagnostics` | Array of `{ severity, code, message, checkId, url }`. |
| `links` | Array of `{ label, url, kind }` where kind is `run`, `job`, `artifact`, `cloud`, `report`, `docs`, `check` or `pages`. |
| `producers` | Array of `{ producer, label, status }`. |

Supported viewer metrics:

- Overview: gate/candidate context, failed checks, diagnostics, run/candidate
  provenance, scope, no-affected status, elapsed time and links.
- Check matrix: gate dependency outcomes with consumer-defined job link labels
  (no hardcoded job-name mappings) and recorded checks.
- Affected projects: incremental/cumulative scopes, search/target filtering,
  identical-scope collapse, truncation/unknown/mismatch notices and full-scope
  fallback.
- Nx execution: aggregate task/cache counts, invocations/tasks, slowest/failed
  tasks, breakdowns, timeline/critical path/resource usage, workers and credits.
- Tests and quality: test totals/by-project records, coverage groups/reports,
  Sonar analysis details, visual counts and quality links.

URLs are validated as HTTP(S), bounded strings are length-limited, control
characters are rejected and unsafe links are not rendered as clickable actions.

## Repository identity and headers

The viewer displays the consuming repository from `dashboard.json`'s
authoritative `repository` field in the shared application header and in
document titles across dashboard and screenshot sections (including direct
screenshot links). Reports without repository metadata show a truthful generic
`CI Report Dashboard` fallback. The generated root index reads repository
identity from assembly `meta.json` (populated from `dashboard.json` and
preserved for older snapshots during root-index regeneration).

## Navigation, section links and report index

Dashboard sections use the shareable `section` query parameter (`overview`,
`affected`, `nx`, `quality`, `screenshots`) and restore on reload and
browser back/forward navigation while preserving screenshot filter, sort,
view, `shot` and `mode` parameters. Invalid or unavailable section links fall
back to an available section with an announced notice without discarding valid
screenshot URL state. Assembled `nightly/` and `pr/<number>/` reports link back
to the generated report index at the site root (including repository subpath
hosting); standalone reports do not render a fabricated index link.

## Capability-aware dashboard sections

Nx execution and affected-project sections are hidden only when structured
report evidence explicitly marks the corresponding capability `not-applicable`
(for affected projects, both scope sides must be explicitly not applicable and
no project/task evidence may be retained). Partial, unknown, unavailable or
legacy data keeps sections visible with truthful warnings/states. Deep links to
non-applicable or unavailable sections fall back to an available section with
an announced notice and preserve other URL state. Measured zero-task reports
remain visible and clearly separated from unknown/not-applicable states.

## Overview results summary

The Overview opens with a compact summary of required gate outcomes (with
explicit required-check denominators), reporting completeness (kept distinct
from CI success), measured duration, test outcomes, visual change counts and
line/branch coverage by reported group. Coverage bars include text and
accessible progressbar semantics; original counts and report-level details
remain in Tests & quality, and Sonar new-code coverage is never conflated with
overall group coverage. Missing, partial or non-applicable evidence renders
neutral unavailable/N/A states instead of inferred zero or success values.
Actions link to the check matrix, Tests & quality and screenshot changes.

## Metadata readability and progressive disclosure

Candidate and baseline commits render as shortened IDs with an accessible
`Full SHA` disclosure containing the exact, selectable commit ID. Timestamps
display readable UTC text (`Dec 28, 2026, 17:47 UTC`) with the exact original
ISO value preserved in `<time datetime>`, `title` and an `Exact UTC` disclosure.
Baseline/current provenance layouts stay compact; secondary technical detail
(run state, scope bases and report status details) lives behind native
`<details>` disclosures while gate/baseline warnings remain visible. Report
links are grouped into workflow/checks, reports/artifacts and
analysis/documentation groups. Comparison views consistently use Baseline and
Current labels, and copied-link mutability warnings use one concise shared
notice component.

## Screenshot gallery and comparison layout

Gallery and Changes views consume available width with responsive cards and
natural-aspect previews: desktop captures render landscape previews side by
side, mobile/portrait captures use narrower cards and preserved full-image
aspect ratios (no stretch or misleading crop). Changed entries span the
available width and show Baseline, Current and Pixel diff previews with
change counts/percentages; new/removed entries are prioritized in Changes with
unchanged entries behind an explicit toggle. Matrix, Gallery and Changes views
remain available, the Changes view exposes visible and hidden result counts,
and the comparison viewer preserves a flex-filling image stage, responsive
toolbars, clear Baseline/Current/Diff captions, zoom/pan/download/deep links
and the existing overlay reveal slider behavior.

## Shared theme and compatibility

- Theme preference is stored under
  `localStorage['ci-screenshot-report-theme']` (`system`, `light`, `dark`) and
  shared with the Go-generated root landing page.
- Release viewer archives include `version.json`:

  ```json
  { "version": "v0.5.0", "manifestSchemaVersion": 1 }
  ```

  `ci-report build` requires a matching manifest schema version and major
  version when this file is present. Local builds without it are accepted.

## Consumer vs viewer responsibilities

The viewer renders and validates report data; it does not collect evidence,
generate dashboard metrics, choose expected coverage or host/deploy the site.
In the generic path `reusable-report.yml` and `ci-report` produce
`manifest.json` and `dashboard.json`; advanced consumers may supply a conforming
custom `dashboard.json`, expected coverage configuration and visual metadata.
Hosting and deployment permissions remain consumer-managed (see
[docs/quickstart.md](../docs/quickstart.md) and
[docs/workflows.md](../docs/workflows.md)).
